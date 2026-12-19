package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // juiste tijd in bestandsnamen, ook in een kale container
)

const version = "1.4.0"

func usage() {
	fmt.Fprintf(os.Stderr, `ScanDrop %s - scannen vanaf de HP-printer naar deze computer

Gebruik:
  scandrop [-config pad] start          draai op de achtergrond (standaard)
  scandrop [-config pad] init [adres]   stel de printer in (zonder adres: zelf zoeken)
  scandrop zoek                         zoek scanners op het netwerk
  scandrop bijwerken                    installeer nu de nieuwste versie
  scandrop [-config pad] doel           laat de doelen op het printerscherm zien
  scandrop [-config pad] doel toevoegen <naam> <map|icloud>
  scandrop [-config pad] doel verwijderen <naam>
  scandrop [-config pad] test           controleer de printer en de instellingen
  scandrop [-config pad] scan [naam]    scan nu meteen met een snelkoppeling
  scandrop [-config pad] afmelden       haal deze computer van het printerscherm
  scandrop versie
`, version)
}

// lenientWriter never fails, so a missing console (Windows) cannot stop the
// log file from being written.
type lenientWriter struct{ w io.Writer }

func (l lenientWriter) Write(p []byte) (int, error) {
	if l.w != nil {
		_, _ = l.w.Write(p)
	}
	return len(p), nil
}

func openLog() (*log.Logger, func()) {
	dir := configDir()
	_ = os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, "scandrop.log")
	if fi, err := os.Stat(path); err == nil && fi.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "logboek %s niet te openen: %v\n", path, err)
		return log.New(lenientWriter{os.Stderr}, "", log.LstdFlags), func() {}
	}
	w := io.MultiWriter(lenientWriter{f}, lenientWriter{os.Stdout})
	return log.New(w, "", log.LstdFlags), func() { _ = f.Close() }
}

func main() {
	if appModeRequested(os.Args) {
		// Op de Mac geopend vanuit de Finder: installeren of status tonen.
		runAppMode()
		return
	}
	prepareConsole(os.Args)
	fl := flag.NewFlagSet("scandrop", flag.ContinueOnError)
	fl.Usage = usage
	cfgPath := fl.String("config", "", "pad naar config.json")
	if err := fl.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	if *cfgPath == "" {
		*cfgPath = defaultConfigPath()
	}
	cmd := "start"
	if fl.NArg() > 0 {
		cmd = strings.ToLower(fl.Arg(0))
	}

	var err error
	switch cmd {
	case "start", "run":
		err = cmdStart(*cfgPath)
	case "init":
		err = cmdInit(*cfgPath, strings.TrimSpace(strings.Join(fl.Args()[1:], " ")))
	case "test":
		err = cmdTest(*cfgPath)
	case "bijwerken", "update":
		err = cmdUpdate()
	case "doel", "doelen":
		err = cmdTarget(*cfgPath, fl.Args()[1:])
	case "zoek", "search":
		err = cmdSearch()
	case "scan":
		err = cmdScan(*cfgPath, strings.Join(fl.Args()[1:], " "))
	case "afmelden":
		err = cmdUnregister(*cfgPath)
	case "versie", "version", "-v", "--version":
		fmt.Println("ScanDrop", version)
	case "help", "hulp", "-h", "--help":
		usage()
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Fout:", err)
		os.Exit(1)
	}
}

var errNoConfig = errors.New("nog geen printer ingesteld; voer eerst 'scandrop init' uit")

// loadExisting reads the config and explains what to do when there is none.
// SCANDROP_* environment variables override the file; with SCANDROP_PRINTER
// set, a missing config is created on the spot (handy in Docker).
func loadExisting(path string) (*Config, error) {
	cfg, err := loadConfig(path)
	if errors.Is(err, fs.ErrNotExist) {
		if strings.TrimSpace(os.Getenv("SCANDROP_PRINTER")) == "" {
			return nil, errNoConfig
		}
		cfg = defaultConfig()
		cfg.applyEnv()
		if err := cfg.normalize(); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if caps, err := NewClient(cfg.Printer).Capabilities(ctx); err == nil {
			cfg.PrinterUUID = caps.UUID
		}
		if err := cfg.save(path); err != nil {
			return nil, err
		}
		return cfg, nil
	}
	if err != nil {
		return nil, err
	}
	if cfg.applyEnv() {
		if err := cfg.normalize(); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

func cmdInit(path, printer string) error {
	cfg, err := loadConfig(path)
	created := false
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if printer == "" {
			found, err := findOnePrinter()
			if err != nil {
				return err
			}
			printer = found.Address
		}
		cfg = defaultConfig()
		created = true
	case err != nil:
		return err
	}
	if printer != "" {
		cfg.Printer = printer
		cfg.PrinterUUID = ""
	}
	if err := cfg.normalize(); err != nil {
		return err
	}
	// Remember which printer this is, so the agent never registers with
	// some other scanner that happens to use the same address elsewhere.
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if caps, err := NewClient(cfg.Printer).Capabilities(ctx); err == nil {
		cfg.PrinterUUID = caps.UUID
		fmt.Println("Printer gevonden:  ", caps.Model)
	} else if printer != "" {
		fmt.Println("Let op: printer nu niet bereikbaar op", cfg.Printer, "(", err, ")")
	}
	if created || printer != "" {
		if err := cfg.save(path); err != nil {
			return err
		}
	}
	if created {
		fmt.Println("Configuratie aangemaakt:", path)
	} else {
		fmt.Println("Configuratie:      ", path)
	}
	fmt.Printf("Naam op de printer: %s\nScans komen in:     %s\n", cfg.Name, cfg.Folder)
	return nil
}

// findOnePrinter searches the network during installation, so nobody has
// to look up the printer's address.
func findOnePrinter() (Found, error) {
	fmt.Println("Printer zoeken op het netwerk...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	found := walkupOnly(Discover(ctx, true))
	switch len(found) {
	case 0:
		return Found{}, errors.New("geen printer gevonden die scannen naar computer ondersteunt; geef het adres zelf op met 'scandrop init <adres>' (te vinden op het printerscherm onder Netwerk)")
	case 1:
		return found[0], nil
	}
	fmt.Println("Meerdere printers gevonden:")
	for _, f := range found {
		fmt.Println("  ", f)
	}
	return Found{}, errors.New("kies er een met 'scandrop init <adres>'")
}

func cmdSearch() error {
	fmt.Println("Scanners zoeken op het netwerk...")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	found := Discover(ctx, true)
	if len(found) == 0 {
		return errors.New("geen scanners gevonden")
	}
	for _, f := range found {
		walkup := "nee"
		if f.Walkup {
			walkup = "ja"
		}
		fmt.Printf("  %-16s %s (scannen naar computer: %s)\n", f.Address, f.Model, walkup)
	}
	return nil
}

func cmdStart(path string) error {
	logger, closeLog := openLog()
	defer closeLog()

	// Na een update start de nieuwe versie terwijl de oude nog afsluit:
	// dan even wachten tot die klaar is.
	var lock net.Listener
	var err error
	for deadline := time.Now().Add(30 * time.Second); ; {
		if lock, err = net.Listen("tcp", "127.0.0.1:47819"); err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Second)
	}
	if err != nil {
		logger.Printf("ScanDrop draait al; deze kopie stopt")
		return nil
	}
	defer lock.Close()
	cleanupAfterUpdate()

	cfg, err := loadExisting(path)
	if err != nil {
		logger.Printf("configuratie: %v", err)
		// Niet meteen stoppen: anders start de dienst elke paar seconden opnieuw.
		time.Sleep(time.Minute)
		return err
	}
	logger.Printf("ScanDrop %s gestart (printer %s)", version, cfg.Printer)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	restart := make(chan struct{})
	if cfg.autoUpdate() {
		go NewUpdater(logger).Loop(runCtx, restart)
		go func() {
			select {
			case <-restart:
				cancelRun()
			case <-runCtx.Done():
			}
		}()
	}
	runTargets(runCtx, path, cfg, logger)
	select {
	case <-restart:
		logger.Printf("ScanDrop herstart met de nieuwe versie")
		afterUpdate()
	default:
		logger.Printf("ScanDrop gestopt")
	}
	return nil
}

// cmdUpdate checks for a new version right away and installs it.
func cmdUpdate() error {
	u := NewUpdater(log.New(lenientWriter{os.Stdout}, "", 0))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	m, err := u.Latest(ctx)
	if err != nil {
		return err
	}
	fmt.Println("Geinstalleerd:", version)
	fmt.Println("Nieuwste:     ", m.Version)
	if !newerVersion(m.Version, version) {
		fmt.Println("ScanDrop is bijgewerkt.")
		return nil
	}
	if err := u.Apply(ctx, m); err != nil {
		return err
	}
	fmt.Println("Bijgewerkt naar", m.Version)
	if err := restartService(); err != nil {
		fmt.Println("Start ScanDrop opnieuw om de nieuwe versie te gebruiken:", err)
	}
	return nil
}

func modTime(path string) time.Time {
	if fi, err := os.Stat(path); err == nil {
		return fi.ModTime()
	}
	return time.Time{}
}

// runTargets runs one agent per destination and starts over when the
// config file changes, so a new destination shows up on the printer
// without restarting ScanDrop.
func runTargets(ctx context.Context, path string, cfg *Config, logger *log.Logger) {
	for ctx.Err() == nil {
		stamp := modTime(path)
		targets := cfg.targets()
		runCtx, cancel := context.WithCancel(ctx)
		var wg sync.WaitGroup
		for i, t := range targets {
			if err := os.MkdirAll(t.Folder, 0o755); err != nil {
				logger.Printf("map %s kan niet worden aangemaakt: %v", t.Folder, err)
			}
			l := logger
			if len(targets) > 1 {
				l = log.New(logger.Writer(), "["+t.Name+"] ", logger.Flags()|log.Lmsgprefix)
			}
			a := newTargetAgent(cfg, t, stateFileFor(i, t.Name), l)
			a.cfgPath = path
			wg.Add(1)
			go func() {
				defer wg.Done()
				a.Run(runCtx)
			}()
		}

		// Wait for shutdown or a changed config file.
		ticker := time.NewTicker(5 * time.Second)
		for changed := false; !changed; {
			select {
			case <-ctx.Done():
				changed = true
			case <-ticker.C:
				changed = !modTime(path).Equal(stamp)
			}
		}
		ticker.Stop()
		cancel()
		wg.Wait()
		if ctx.Err() != nil {
			return
		}

		for ctx.Err() == nil {
			next, err := loadExisting(path)
			if err == nil {
				logger.Printf("instellingen gewijzigd; doelen opnieuw aangemeld")
				cfg = next
				break
			}
			// Half-saved or broken file: wait for the next change.
			logger.Printf("instellingen niet te lezen (%v); ik wacht op een nieuwe versie", err)
			stamp = modTime(path)
			for ctx.Err() == nil && modTime(path).Equal(stamp) {
				_ = sleepCtx(ctx, 5*time.Second)
			}
		}
	}
}

func cmdTest(path string) error {
	cfg, err := loadExisting(path)
	if err != nil {
		return err
	}
	fmt.Println("Configuratie:      ", path)
	fmt.Println("Printer:           ", cfg.Printer)
	for _, t := range cfg.targets() {
		fmt.Printf("Doel op printer:    %s -> %s (%s)\n", t.Name, t.Folder, strings.Join(shortcutNames(t.Shortcuts), ", "))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := NewClient(cfg.Printer)
	caps, err := cl.Capabilities(ctx)
	if err != nil {
		return fmt.Errorf("printer niet bereikbaar: %w", err)
	}
	fmt.Println("Model:             ", caps.Model)
	if cfg.PrinterUUID != "" && !strings.EqualFold(cfg.PrinterUUID, caps.UUID) {
		return errors.New("dit is niet de printer uit de configuratie (printer_uuid wijkt af)")
	}
	ok, err := cl.WalkupSupported(ctx)
	if err != nil || !ok || !caps.Walkup {
		return errors.New("de printer biedt geen scannen naar computer via eSCL aan")
	}
	fmt.Println("Scannen naar computer: ondersteund")
	if st, err := cl.Status(ctx); err == nil {
		adf := "leeg"
		if st.AdfLoaded() {
			adf = "papier aanwezig"
		}
		fmt.Printf("Scanner: %s, documentinvoer: %s\n", st.State, adf)
	}
	for _, t := range cfg.targets() {
		if err := checkFolder(t.Folder); err != nil {
			return err
		}
	}
	fmt.Println("Mappen beschrijfbaar: ja")
	fmt.Println("Alles in orde.")
	return nil
}

func checkFolder(folder string) error {
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return fmt.Errorf("map %s kan niet worden aangemaakt: %w", folder, err)
	}
	probe := filepath.Join(folder, ".scandrop-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return fmt.Errorf("kan niet schrijven in %s: %w", folder, err)
	}
	return os.Remove(probe)
}

// cmdTarget lists, adds or removes extra destinations. A running ScanDrop
// picks up the change within a few seconds.
func cmdTarget(path string, args []string) error {
	cfg, err := loadConfig(path)
	if errors.Is(err, fs.ErrNotExist) {
		return errNoConfig
	} else if err != nil {
		return err
	}
	action := ""
	if len(args) > 0 {
		action = strings.ToLower(args[0])
	}
	switch action {
	case "":
		for i, t := range cfg.targets() {
			kind := "extra"
			if i == 0 {
				kind = "deze computer"
			}
			fmt.Printf("  %-14s %s  (%s)\n", t.Name, t.Folder, kind)
		}
		return nil
	case "toevoegen", "add":
		if len(args) != 3 {
			return errors.New("gebruik: scandrop doel toevoegen <naam> <map|icloud>")
		}
		folder, err := resolveFolder(args[2])
		if err != nil {
			return err
		}
		t := Target{Name: args[1], Folder: folder}
		if strings.EqualFold(args[2], "icloud") {
			t.AfterScan = "niets" // geen Finder-venster voor scans die naar de iPhone gaan
		}
		cfg.Extra = append(cfg.Extra, t)
		if err := cfg.normalize(); err != nil {
			return err
		}
		if err := checkFolder(folder); err != nil {
			return err
		}
		if err := cfg.save(path); err != nil {
			return err
		}
		fmt.Printf("Doel %q toegevoegd: scans komen in %s.\nHet verschijnt binnen een paar seconden op het printerscherm.\n", t.Name, folder)
		return nil
	case "verwijderen", "remove":
		if len(args) != 2 {
			return errors.New("gebruik: scandrop doel verwijderen <naam>")
		}
		i := cfg.findExtra(args[1])
		if i < 0 {
			return fmt.Errorf("er is geen extra doel %q", args[1])
		}
		cfg.Extra = append(cfg.Extra[:i], cfg.Extra[i+1:]...)
		if err := cfg.save(path); err != nil {
			return err
		}
		fmt.Printf("Doel %q verwijderd; het verdwijnt binnen een paar seconden van het printerscherm.\n", args[1])
		return nil
	}
	return errors.New("gebruik: scandrop doel [toevoegen <naam> <map|icloud> | verwijderen <naam>]")
}

func cmdScan(path, name string) error {
	cfg, err := loadExisting(path)
	if err != nil {
		return err
	}
	sc := cfg.Shortcuts[0]
	if name != "" {
		var ok bool
		sc, ok = cfg.findShortcut(name)
		if !ok {
			return fmt.Errorf("snelkoppeling %q bestaat niet (kies uit: %s)", name, strings.Join(cfg.shortcutNames(), ", "))
		}
	}
	logger := log.New(lenientWriter{os.Stdout}, "", log.LstdFlags)
	a := NewAgent(cfg, logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	files, err := a.ScanNow(ctx, sc)
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Println("Opgeslagen:", f)
	}
	return nil
}

func cmdUnregister(path string) error {
	cfg, err := loadExisting(path)
	if err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(configDir(), "aanmelding*.txt"))
	if len(files) == 0 {
		fmt.Println("Er staat geen aanmelding van deze computer open.")
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cl := NewClient(cfg.Printer)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if err := cl.Unsubscribe(ctx, strings.TrimSpace(string(data))); err != nil {
			return err
		}
		_ = os.Remove(f)
	}
	fmt.Println("Afgemeld: deze computer staat niet meer op het printerscherm.")
	return nil
}
