package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testJPEG(t *testing.T, w, h int, gray bool) []byte {
	t.Helper()
	var img image.Image
	if gray {
		g := image.NewGray(image.Rect(0, 0, w, h))
		for i := range g.Pix {
			g.Pix[i] = uint8(i % 251)
		}
		img = g
	} else {
		r := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				r.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
			}
		}
		img = r
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const fakeCaps = `<?xml version="1.0"?>
<scan:ScannerCapabilities xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm" xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03">
	<pwg:Version>2.9</pwg:Version>
	<pwg:MakeAndModel>HP Color LaserJet Pro MFP 4302</pwg:MakeAndModel>
	<scan:UUID>11111111-2222-3333-4444-555555555555</scan:UUID>
	<scan:Adf><scan:AdfDuplexInputCaps><scan:MinWidth>1200</scan:MinWidth></scan:AdfDuplexInputCaps></scan:Adf>
	<scan:WalkupScanSupport>
		<scan:MaxNetworkDestinations>10</scan:MaxNetworkDestinations>
		<scan:MaxScanShortcuts>5</scan:MaxScanShortcuts>
	</scan:WalkupScanSupport>
</scan:ScannerCapabilities>`

func fakeEvent(event, shortcut, duplex string) string {
	return fmt.Sprintf(`<?xml version="1.0"?>
<scan:WalkupScanEvent xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03">
	<scan:ResourceURI>/eSCL/WalkupSubscriptions/abc</scan:ResourceURI>
	<scan:HostIdentifier>Testcomputer</scan:HostIdentifier>
	<scan:Event>%s</scan:Event>
	<scan:Shortcut>%s</scan:Shortcut>
	<scan:ScanSettings><scan:Duplex>%s</scan:Duplex></scan:ScanSettings>
</scan:WalkupScanEvent>`, event, shortcut, duplex)
}

type fakePrinter struct {
	mu            sync.Mutex
	events        []string // queued event bodies; empty -> 204
	pages         [][]byte
	busyOnce      bool
	jobBodies     []string
	subscriptions int
	deleted       []string
	expireNext    bool
}

func (f *fakePrinter) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/eSCL/ScannerCapabilities", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, fakeCaps)
	})
	mux.HandleFunc("/eSCL/ScannerStatus", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<?xml version="1.0"?><scan:ScannerStatus xmlns:pwg="http://www.pwg.org/schemas/2010/12/sm" xmlns:scan="http://schemas.hp.com/imaging/escl/2011/05/03"><pwg:State>Idle</pwg:State><scan:AdfState>ScannerAdfLoaded</scan:AdfState></scan:ScannerStatus>`)
	})
	mux.HandleFunc("/eSCL/WalkupSubscriptions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), "<HostIdentifier>Testcomputer</HostIdentifier>") {
				t.Errorf("unexpected subscription body: %s", body)
			}
			f.mu.Lock()
			f.subscriptions++
			f.mu.Unlock()
			// HP answers with an absolute URL on its own mDNS name.
			w.Header().Set("Location", "http://HPA1B2C3D4E5F6.local./eSCL/WalkupSubscriptions/abc")
			w.WriteHeader(http.StatusCreated)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/eSCL/WalkupSubscriptions/abc", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			f.mu.Lock()
			f.deleted = append(f.deleted, r.URL.Path)
			f.mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}
	})
	mux.HandleFunc("/eSCL/WalkupSubscriptions/abc/Event", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("timeout") == "" {
			t.Errorf("event poll without timeout")
		}
		f.mu.Lock()
		if f.expireNext {
			f.expireNext = false
			f.mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var ev string
		if len(f.events) > 0 {
			ev, f.events = f.events[0], f.events[1:]
		}
		f.mu.Unlock()
		if ev == "" {
			time.Sleep(20 * time.Millisecond)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, ev)
	})
	mux.HandleFunc("/eSCL/ScanJobs", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.jobBodies = append(f.jobBodies, string(body))
		f.mu.Unlock()
		w.Header().Set("Location", "/eSCL/ScanJobs/j1")
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/eSCL/ScanJobs/j1/NextDocument", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.busyOnce {
			f.busyOnce = false
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if len(f.pages) == 0 {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		p := f.pages[0]
		f.pages = f.pages[1:]
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(p)
	})
	return mux
}

func newTestAgent(t *testing.T, srvURL string, folder string) *Agent {
	t.Helper()
	t.Setenv("SCANDROP_CONFIG_DIR", t.TempDir())
	cfg := defaultConfig()
	cfg.Printer = strings.TrimPrefix(srvURL, "http://")
	cfg.Name = "Testcomputer"
	cfg.Folder = folder
	cfg.PrinterUUID = "11111111-2222-3333-4444-555555555555"
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	a := NewAgent(cfg, log.New(os.Stderr, "agent: ", 0))
	a.notify = func(title, msg string) {}
	a.afterSave = func(files []string) {}
	a.feederGrace = 300 * time.Millisecond
	a.platenGrace = 300 * time.Millisecond
	a.firstBackoff = 50 * time.Millisecond
	a.maxBackoff = 100 * time.Millisecond
	return a
}

func waitForFiles(t *testing.T, folder string, n int) []string {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		matches, _ := filepath.Glob(filepath.Join(folder, "Scan *"))
		if len(matches) >= n {
			return matches
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no scan file appeared in %s", folder)
	return nil
}

func TestWalkupDuplexFeederToPDF(t *testing.T) {
	fp := &fakePrinter{
		events: []string{
			fakeEvent("HostSelected", "", "false"),
			fakeEvent("ScanRequested", "PDF", "true"),
			"",
			fakeEvent("ScanPagesComplete", "", "false"),
		},
		pages:    [][]byte{testJPEG(t, 248, 351, false), testJPEG(t, 248, 351, false), testJPEG(t, 248, 351, true)},
		busyOnce: true,
	}
	srv := httptest.NewServer(fp.handler(t))
	defer srv.Close()
	folder := t.TempDir()
	a := newTestAgent(t, srv.URL, folder)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	files := waitForFiles(t, folder, 1)
	cancel()
	<-done

	if len(files) != 1 || !strings.HasSuffix(files[0], ".pdf") {
		t.Fatalf("expected one PDF, got %v", files)
	}
	data, _ := os.ReadFile(files[0])
	if !bytes.Contains(data, []byte("/Count 3")) {
		t.Errorf("PDF should have 3 pages")
	}
	if !bytes.Contains(data, []byte("/DeviceGray")) || !bytes.Contains(data, []byte("/DeviceRGB")) {
		t.Errorf("PDF should keep gray and colour pages as they are")
	}
	job := fp.jobBodies[0]
	for _, want := range []string{"<scan:ContextID>abc</scan:ContextID>", "<pwg:InputSource>Feeder</pwg:InputSource>", "<scan:Duplex>true</scan:Duplex>", "<pwg:Width>2480</pwg:Width>", "<scan:ColorMode>RGB24</scan:ColorMode>"} {
		if !strings.Contains(job, want) {
			t.Errorf("scan job is missing %s:\n%s", want, job)
		}
	}
	if len(fp.deleted) == 0 {
		t.Errorf("subscription was not removed on shutdown")
	}
	leftovers, _ := filepath.Glob(filepath.Join(folder, ".*.part"))
	if len(leftovers) > 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestReRegistersAfterPrinterForgetsSubscription(t *testing.T) {
	fp := &fakePrinter{
		expireNext: true,
		events: []string{
			fakeEvent("ScanRequested", "Foto (JPEG)", "false"),
		},
		pages: [][]byte{testJPEG(t, 100, 140, false)},
	}
	srv := httptest.NewServer(fp.handler(t))
	defer srv.Close()
	folder := t.TempDir()
	a := newTestAgent(t, srv.URL, folder)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.Run(ctx); close(done) }()
	files := waitForFiles(t, folder, 1)
	cancel()
	<-done

	if fp.subscriptions < 2 {
		t.Errorf("expected a second registration after 403, got %d", fp.subscriptions)
	}
	if !strings.HasSuffix(files[0], ".jpg") {
		t.Errorf("JPEG shortcut should give a .jpg, got %v", files)
	}
}

func TestWrongPrinterIsRefused(t *testing.T) {
	fp := &fakePrinter{}
	srv := httptest.NewServer(fp.handler(t))
	defer srv.Close()
	a := newTestAgent(t, srv.URL, t.TempDir())
	a.cfg.PrinterUUID = "00000000-0000-0000-0000-000000000000"
	if _, err := a.checkPrinter(context.Background()); err == nil {
		t.Fatal("expected refusal for a different printer")
	}
	if fp.subscriptions != 0 {
		t.Fatal("must not register with another device")
	}
}

func TestPDFStructure(t *testing.T) {
	pdf, err := buildPDF([][]byte{testJPEG(t, 300, 300, false)}, 300)
	if err != nil {
		t.Fatal(err)
	}
	// 300 px at 300 dpi = 1 inch = 72 pt
	if !bytes.Contains(pdf, []byte("/MediaBox [0 0 72.00 72.00]")) {
		t.Errorf("unexpected page size")
	}
	if !bytes.HasSuffix(pdf, []byte("%%EOF\n")) {
		t.Errorf("missing EOF marker")
	}
	_ = os.WriteFile(filepath.Join(os.TempDir(), "scandrop-test.pdf"), pdf, 0o644)
	multi, err := buildPDF([][]byte{testJPEG(t, 248, 351, false), testJPEG(t, 248, 351, true), testJPEG(t, 351, 248, false)}, 300)
	if err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(os.TempDir(), "scandrop-multi.pdf"), multi, 0o644)
}

func TestConfigNormalize(t *testing.T) {
	cfg := &Config{Printer: " http://192.168.0.50/ ", Name: "", Folder: "~/Scans",
		Shortcuts: []Shortcut{{Name: "A"}, {Name: "a"}, {Name: "B", Format: "JPG", Color: "zwart-wit", Resolution: 123}}}
	if err := cfg.normalize(); err != nil {
		t.Fatal(err)
	}
	if cfg.Printer != "192.168.0.50" {
		t.Errorf("printer = %q", cfg.Printer)
	}
	if len(cfg.Shortcuts) != 2 || cfg.Shortcuts[1].Format != "jpeg" || cfg.Shortcuts[1].Color != "grijs" || cfg.Shortcuts[1].Resolution != 300 {
		t.Errorf("shortcuts = %+v", cfg.Shortcuts)
	}
	if strings.HasPrefix(cfg.Folder, "~") {
		t.Errorf("home not expanded: %s", cfg.Folder)
	}
	if got := cleanComputerName("Mac Studio (108)"); got != "Mac Studio" {
		t.Errorf("cleanComputerName = %q", got)
	}
}

func TestEnvironmentCreatesAndOverridesConfig(t *testing.T) {
	fp := &fakePrinter{}
	srv := httptest.NewServer(fp.handler(t))
	defer srv.Close()

	dir := t.TempDir()
	scans := t.TempDir()
	path := filepath.Join(dir, "config.json")
	t.Setenv("SCANDROP_PRINTER", strings.TrimPrefix(srv.URL, "http://"))
	t.Setenv("SCANDROP_NAME", "Paperless")
	t.Setenv("SCANDROP_FOLDER", scans)
	t.Setenv("SCANDROP_NA_SCAN", "niets")
	t.Setenv("SCANDROP_MELDING", "false")

	cfg, err := loadExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "Paperless" || cfg.Folder != scans || cfg.AfterScan != "niets" || cfg.Notify {
		t.Errorf("environment not applied: %+v", cfg)
	}
	if cfg.PrinterUUID != "11111111-2222-3333-4444-555555555555" {
		t.Errorf("printer UUID not stored: %q", cfg.PrinterUUID)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("config was not written: %v", err)
	}

	// A later start keeps the file but lets the environment win.
	t.Setenv("SCANDROP_NAME", "Archief")
	cfg, err = loadExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "Archief" {
		t.Errorf("override not applied, name = %q", cfg.Name)
	}
}

func TestNoConfigWithoutPrinter(t *testing.T) {
	t.Setenv("SCANDROP_PRINTER", "")
	if _, err := loadExisting(filepath.Join(t.TempDir(), "config.json")); err != errNoConfig {
		t.Fatalf("expected errNoConfig, got %v", err)
	}
}
