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
	"syscall"
	"time"
	_ "time/tzdata" // juiste tijd in bestandsnamen, ook in een kale container
)

const version = "1.2.0"

func usage() {
	fmt.Fprintf(os.Stderr, `ScanDrop %s - scannen vanaf de HP-printer naar deze computer

Gebruik:
  scandrop [-config pad] start          draai op de achtergrond (standaard)
  scandrop [-config pad] init [adres]   stel de printer in (zonder adres: zelf zoeken)
  scandrop zoek                         zoek scanners op het netwerk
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
		return log.New(lenientWriter{os.Stdout}, "", log.LstdFlags), func() {}
	}
	w := io.MultiWriter(lenientWriter{f}, lenientWriter{os.Stdout})
	return log.New(w, "", log.LstdFlags), func() { _ = f.Close() }
}

func main() {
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

	lock, err := net.Listen("tcp", "127.0.0.1:47819")
	if err != nil {
		logger.Printf("ScanDrop draait al; deze kopie stopt")
		return nil
	}
	defer lock.Close()

	cfg, err := loadExisting(path)
	if err != nil {
		logger.Printf("configuratie: %v", err)
		// Niet meteen stoppen: anders start de dienst elke paar seconden opnieuw.
		time.Sleep(time.Minute)
		return err
	}
	if err := os.MkdirAll(cfg.Folder, 0o755); err != nil {
		logger.Printf("map %s kan niet worden aangemaakt: %v", cfg.Folder, err)
	}
	logger.Printf("ScanDrop %s gestart (printer %s, map %s)", version, cfg.Printer, cfg.Folder)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	agent := NewAgent(cfg, logger)
	agent.cfgPath = path
	agent.Run(ctx)
	logger.Printf("ScanDrop gestopt")
	return nil
}

func cmdTest(path string) error {
	cfg, err := loadExisting(path)
	if err != nil {
		return err
	}
	fmt.Println("Configuratie:      ", path)
	fmt.Println("Printer:           ", cfg.Printer)
	fmt.Println("Naam op de printer:", cfg.Name)
	fmt.Println("Snelkoppelingen:   ", strings.Join(cfg.shortcutNames(), ", "))
	fmt.Println("Scans komen in:    ", cfg.Folder)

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
	if err := os.MkdirAll(cfg.Folder, 0o755); err != nil {
		return fmt.Errorf("map %s kan niet worden aangemaakt: %w", cfg.Folder, err)
	}
	probe := filepath.Join(cfg.Folder, ".scandrop-test")
	if err := os.WriteFile(probe, []byte("ok"), 0o644); err != nil {
		return fmt.Errorf("kan niet schrijven in %s: %w", cfg.Folder, err)
	}
	_ = os.Remove(probe)
	fmt.Println("Map beschrijfbaar:  ja")
	fmt.Println("Alles in orde.")
	return nil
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
	statePath := filepath.Join(configDir(), "aanmelding.txt")
	data, err := os.ReadFile(statePath)
	if err != nil {
		fmt.Println("Er staat geen aanmelding van deze computer open.")
		return nil
	}
	sub := strings.TrimSpace(string(data))
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := NewClient(cfg.Printer).Unsubscribe(ctx, sub); err != nil {
		return err
	}
	_ = os.Remove(statePath)
	fmt.Println("Afgemeld: deze computer staat niet meer op het printerscherm.")
	return nil
}
