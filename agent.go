package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// errRegisterAgain asks Run to register again after a short pause, without
// treating it as a connection problem.
var errRegisterAgain = errors.New("opnieuw aanmelden")

// Agent keeps this computer registered on the printer panel and turns
// walkup events into files.
type Agent struct {
	cfg       *Config
	cl        *Client
	log       *log.Logger
	statePath string
	sub       string
	notify    func(title, msg string)
	afterSave func(files []string)
	// Timings are fields so the tests can shorten them.
	feederGrace  time.Duration
	platenGrace  time.Duration
	pollSeconds  int
	maxBackoff   time.Duration
	firstBackoff time.Duration
}

func NewAgent(cfg *Config, logger *log.Logger) *Agent {
	a := &Agent{
		cfg:          cfg,
		cl:           NewClient(cfg.Printer),
		log:          logger,
		statePath:    filepath.Join(configDir(), "aanmelding.txt"),
		feederGrace:  8 * time.Second,
		platenGrace:  60 * time.Second,
		pollSeconds:  100,
		maxBackoff:   60 * time.Second,
		firstBackoff: 5 * time.Second,
	}
	a.notify = func(title, msg string) {
		if cfg.Notify {
			notify(title, msg)
		}
	}
	a.afterSave = func(files []string) {
		if len(files) == 0 {
			return
		}
		switch cfg.AfterScan {
		case "open":
			openFile(files[0])
		case "toon_in_map":
			revealFile(files[0])
		}
	}
	return a
}

// Run blocks until ctx is cancelled. Network trouble (printer off, laptop
// away from home, sleep) is retried with a growing pause.
func (a *Agent) Run(ctx context.Context) {
	backoff := a.firstBackoff
	lastProblem := ""
	quickRetries := 0
	for ctx.Err() == nil {
		started := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			break
		}
		if errors.Is(err, errRegisterAgain) {
			if time.Since(started) < 30*time.Second {
				quickRetries++
			} else {
				quickRetries = 0
			}
			if quickRetries < 3 {
				lastProblem = ""
				if sleepCtx(ctx, 2*time.Second) != nil {
					break
				}
				continue
			}
			err = errors.New("de printer weigert de aanmelding steeds opnieuw")
		}
		if time.Since(started) > 2*time.Minute {
			backoff = a.firstBackoff
		}
		msg := "verbinding met de printer verbroken"
		if err != nil {
			msg = err.Error()
		}
		if msg != lastProblem {
			a.log.Printf("%s; ik probeer het opnieuw", msg)
			lastProblem = msg
		}
		if sleepCtx(ctx, backoff) != nil {
			break
		}
		backoff *= 2
		if backoff > a.maxBackoff {
			backoff = a.maxBackoff
		}
	}
	a.unregister()
}

func (a *Agent) unregister() {
	if a.sub == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if err := a.cl.Unsubscribe(ctx, a.sub); err != nil {
		a.log.Printf("afmelden bij de printer lukte niet: %v", err)
	} else {
		a.log.Printf("afgemeld bij de printer")
	}
	a.sub = ""
	_ = os.Remove(a.statePath)
}

// removeStale deletes a registration left behind by a crash, so the printer
// does not show this computer twice.
func (a *Agent) removeStale(ctx context.Context) {
	data, err := os.ReadFile(a.statePath)
	if err != nil {
		return
	}
	old := strings.TrimSpace(string(data))
	if old == "" || old == a.sub {
		return
	}
	if err := a.cl.Unsubscribe(ctx, old); err == nil {
		a.log.Printf("oude aanmelding opgeruimd")
	}
	_ = os.Remove(a.statePath)
}

func (a *Agent) register(ctx context.Context) error {
	a.removeStale(ctx)
	sub, err := a.cl.Subscribe(ctx, a.cfg.Name, a.cfg.shortcutNames())
	if err != nil {
		return err
	}
	a.sub = sub
	_ = os.MkdirAll(filepath.Dir(a.statePath), 0o755)
	_ = os.WriteFile(a.statePath, []byte(sub+"\n"), 0o644)
	return nil
}

func (a *Agent) checkPrinter(ctx context.Context) (*Capabilities, error) {
	caps, err := a.cl.Capabilities(ctx)
	if err != nil {
		return nil, fmt.Errorf("printer op %s niet bereikbaar (%v)", a.cfg.Printer, err)
	}
	if a.cfg.PrinterUUID != "" && !strings.EqualFold(caps.UUID, a.cfg.PrinterUUID) {
		return nil, fmt.Errorf("het apparaat op %s is niet de ingestelde printer (ander netwerk?)", a.cfg.Printer)
	}
	if !caps.Walkup {
		return nil, fmt.Errorf("%s ondersteunt geen scannen naar computer via eSCL", caps.Model)
	}
	return caps, nil
}

type scanSession struct {
	shortcut Shortcut
	started  time.Time
	pages    [][]byte
	dpi      int
	deadline time.Time
	problems []string
}

// session registers once and then handles events until something breaks.
func (a *Agent) session(ctx context.Context) error {
	caps, err := a.checkPrinter(ctx)
	if err != nil {
		return err
	}
	if err := a.register(ctx); err != nil {
		return fmt.Errorf("aanmelden bij de printer mislukt: %w", err)
	}
	a.log.Printf("aangemeld bij %s als %q met %s", caps.Model, a.cfg.Name, strings.Join(a.cfg.shortcutNames(), ", "))

	var sess *scanSession
	unavailable := 0
	defer func() {
		if sess != nil {
			a.finish(sess)
		}
	}()

	for ctx.Err() == nil {
		timeout := a.pollSeconds
		if sess != nil {
			left := int(time.Until(sess.deadline).Seconds() + 0.999)
			if left < timeout {
				timeout = left
			}
			if timeout < 1 {
				a.finish(sess)
				sess = nil
				continue
			}
		}

		ev, err := a.cl.NextEvent(ctx, a.sub, timeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			switch statusOf(err) {
			case 403, 404, 410:
				// Printer is herstart of heeft de aanmelding laten verlopen.
				a.log.Printf("de printer kent deze aanmelding niet meer; opnieuw aanmelden")
				a.sub = ""
				_ = os.Remove(a.statePath)
				return errRegisterAgain
			case 503:
				unavailable++
				if unavailable >= 3 {
					a.log.Printf("printer blijft 'bezet' melden; opnieuw aanmelden")
					a.unregister()
					return errRegisterAgain
				}
				wait := time.Second * 2
				var he *HTTPError
				if errors.As(err, &he) && he.RetryAfter > 0 {
					wait = he.RetryAfter
				}
				if sleepCtx(ctx, wait) != nil {
					return nil
				}
				continue
			}
			return err
		}
		unavailable = 0

		if ev == nil {
			if sess != nil && time.Now().After(sess.deadline) {
				a.finish(sess)
				sess = nil
			}
			continue
		}

		a.log.Printf("printer: %s %s", ev.Event, ev.Raw)
		switch ev.Event {
		case "HostSelected":
			if sess != nil {
				a.finish(sess)
				sess = nil
			}
		case "ScanRequested":
			if sess == nil {
				sc, ok := a.cfg.findShortcut(ev.Shortcut)
				if !ok && ev.Shortcut != "" {
					a.log.Printf("onbekende keuze %q van de printer; ik gebruik %q", ev.Shortcut, sc.Name)
				}
				sess = &scanSession{shortcut: sc, started: time.Now(), dpi: sc.Resolution}
			}
			source, err := a.scanInto(ctx, sess, ev)
			if err != nil {
				a.log.Printf("scannen mislukt: %v", err)
				sess.problems = append(sess.problems, err.Error())
			}
			grace := a.platenGrace
			if source == "Feeder" {
				grace = a.feederGrace
			}
			sess.deadline = time.Now().Add(grace)
		case "ScanPagesComplete":
			if sess != nil {
				a.finish(sess)
				sess = nil
			}
		default:
			a.log.Printf("onbekende gebeurtenis van de printer genegeerd: %q", ev.Event)
		}
	}
	return nil
}

func (a *Agent) pickSource(ctx context.Context, ev *WalkupEvent) string {
	src := strings.ToLower(ev.InputSource)
	switch {
	case strings.Contains(src, "feeder") || strings.Contains(src, "adf"):
		return "Feeder"
	case strings.Contains(src, "platen") || strings.Contains(src, "flatbed"):
		return "Platen"
	}
	st, err := a.cl.Status(ctx)
	if err == nil && st.AdfLoaded() {
		return "Feeder"
	}
	return "Platen"
}

func colorModeFor(sc Shortcut) string {
	if sc.Color == "grijs" {
		return "Grayscale8"
	}
	return "RGB24"
}

// scanInto runs one eSCL job for a ScanRequested event and appends the pages.
func (a *Agent) scanInto(ctx context.Context, sess *scanSession, ev *WalkupEvent) (string, error) {
	source := a.pickSource(ctx, ev)
	w, h := paperSize(a.cfg.Paper, source)
	settings := JobSettings{
		InputSource: source,
		Duplex:      source == "Feeder" && strings.EqualFold(ev.Duplex, "true"),
		ColorMode:   colorModeFor(sess.shortcut),
		Resolution:  sess.shortcut.Resolution,
		Width:       w,
		Height:      h,
		ContextID:   lastSegment(a.sub),
	}
	sides := "enkelzijdig"
	if settings.Duplex {
		sides = "dubbelzijdig"
	}
	a.log.Printf("scan gestart: %s, %s, %d dpi, %s", sess.shortcut.Name, sourceNL(source), settings.Resolution, sides)
	job, err := a.cl.CreateJob(ctx, settings)
	if err != nil {
		return source, err
	}
	for n := 1; ; n++ {
		page, err := a.cl.NextDocument(ctx, job)
		if err != nil {
			return source, fmt.Errorf("pagina %d: %w", n, err)
		}
		if page == nil {
			break
		}
		sess.pages = append(sess.pages, page)
		a.log.Printf("pagina %d ontvangen (%d kB)", len(sess.pages), len(page)/1024)
	}
	return source, nil
}

func sourceNL(source string) string {
	if source == "Feeder" {
		return "documentinvoer"
	}
	return "glasplaat"
}

func lastSegment(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func (a *Agent) finish(sess *scanSession) {
	if len(sess.pages) == 0 {
		if len(sess.problems) > 0 {
			a.notify("Scannen mislukt", sess.problems[0])
		}
		a.log.Printf("geen pagina's ontvangen")
		return
	}
	files, err := saveScan(a.cfg.Folder, sess.shortcut.Format, sess.pages, sess.dpi, sess.started)
	if err != nil {
		a.log.Printf("opslaan mislukt: %v", err)
		a.notify("Scan niet opgeslagen", err.Error())
		return
	}
	pages := "1 pagina"
	if len(sess.pages) != 1 {
		pages = fmt.Sprintf("%d pagina's", len(sess.pages))
	}
	a.log.Printf("opgeslagen (%s): %s", pages, strings.Join(files, ", "))
	a.notify("Scan ontvangen", fmt.Sprintf("%s, %s", filepath.Base(files[0]), pages))
	a.afterSave(files)
}

// ScanNow is the manual "scandrop scan" command: no panel involved.
func (a *Agent) ScanNow(ctx context.Context, sc Shortcut) ([]string, error) {
	if _, err := a.cl.Capabilities(ctx); err != nil {
		return nil, fmt.Errorf("printer op %s niet bereikbaar: %w", a.cfg.Printer, err)
	}
	sess := &scanSession{shortcut: sc, started: time.Now(), dpi: sc.Resolution}
	saved := a.sub
	a.sub = ""
	defer func() { a.sub = saved }()
	ev := &WalkupEvent{Duplex: "false"}
	if _, err := a.scanInto(ctx, sess, ev); err != nil && len(sess.pages) == 0 {
		return nil, err
	}
	if len(sess.pages) == 0 {
		return nil, errors.New("de printer leverde geen pagina's")
	}
	return saveScan(a.cfg.Folder, sc.Format, sess.pages, sess.dpi, sess.started)
}
