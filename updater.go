package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net/http"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// updatePublicKey checks the signature on manifest.json of every release.
// The private half lives only on the maintainer's Mac, so a release that
// was not signed there is never installed.
const updatePublicKey = "00rwjg08g1Pe0Hse/fbdFpKX+gL1FShciHk4oSpE/Gs="

const releaseBase = "https://github.com/DennisSiersma/scandrop/releases"

// busy counts scans in progress; an update waits until it is zero.
var busy atomic.Int32

type manifestFile struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

type manifest struct {
	Version string                  `json:"version"`
	Files   map[string]manifestFile `json:"files"`
}

// platformKey names this platform in the manifest.
func platformKey() string {
	if runtime.GOOS == "darwin" {
		return "mac"
	}
	return runtime.GOOS + "-" + runtime.GOARCH
}

// newerVersion reports whether version a is higher than b (x.y.z).
func newerVersion(a, b string) bool {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func versionParts(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	for i, p := range strings.SplitN(v, ".", 3) {
		n, _ := strconv.Atoi(p)
		out[i] = n
	}
	return out
}

// Updater fetches, verifies and installs new releases.
type Updater struct {
	base    string
	pubKey  ed25519.PublicKey
	hc      *http.Client
	log     *log.Logger
	install func(ctx context.Context, data []byte, f manifestFile) error
	// firstWait and busyPoll override the default pauses (tests).
	firstWait time.Duration
	busyPoll  time.Duration
}

func NewUpdater(logger *log.Logger) *Updater {
	key, _ := base64.StdEncoding.DecodeString(updatePublicKey)
	return &Updater{
		base:    releaseBase,
		pubKey:  ed25519.PublicKey(key),
		hc:      &http.Client{Timeout: 5 * time.Minute},
		log:     logger,
		install: installUpdate,
	}
}

func (u *Updater) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ScanDrop/"+version)
	resp, err := u.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is groter dan verwacht", url)
	}
	return data, nil
}

// Latest returns the signed manifest of the newest release.
func (u *Updater) Latest(ctx context.Context) (*manifest, error) {
	body, err := u.get(ctx, u.base+"/latest/download/manifest.json", 1<<20)
	if err != nil {
		return nil, err
	}
	sigText, err := u.get(ctx, u.base+"/latest/download/manifest.json.sig", 4096)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigText)))
	if err != nil || !ed25519.Verify(u.pubKey, body, sig) {
		return nil, errors.New("de handtekening van de update klopt niet; update geweigerd")
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("update-informatie onleesbaar: %w", err)
	}
	if m.Version == "" {
		return nil, errors.New("update-informatie zonder versienummer")
	}
	return &m, nil
}

// Apply downloads the file for this platform, checks it and installs it.
func (u *Updater) Apply(ctx context.Context, m *manifest) error {
	f, ok := m.Files[platformKey()]
	if !ok {
		return fmt.Errorf("versie %s heeft geen bestand voor %s", m.Version, platformKey())
	}
	if f.Name == "" || filepath.Base(f.Name) != f.Name || strings.ContainsAny(f.Name, `/\`) {
		return fmt.Errorf("ongeldige bestandsnaam in de update: %q", f.Name)
	}
	data, err := u.get(ctx, fmt.Sprintf("%s/download/v%s/%s", u.base, m.Version, f.Name), 300<<20)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), f.SHA256) {
		return errors.New("het gedownloade bestand komt niet overeen met de handtekening; update geweigerd")
	}
	return u.install(ctx, data, f)
}

// Loop checks for a new version shortly after start and then once a day.
// When an update is installed it closes restart and returns.
func (u *Updater) Loop(ctx context.Context, restart chan<- struct{}) {
	wait := 2*time.Minute + time.Duration(rand.Intn(120))*time.Second
	if u.firstWait > 0 {
		wait = u.firstWait
	}
	lastProblem := ""
	for {
		if sleepCtx(ctx, wait) != nil {
			return
		}
		wait = 24*time.Hour + time.Duration(rand.Intn(3600))*time.Second

		m, err := u.Latest(ctx)
		if err != nil {
			if err.Error() != lastProblem {
				u.log.Printf("controle op updates mislukt: %v", err)
				lastProblem = err.Error()
			}
			wait = 6 * time.Hour
			continue
		}
		lastProblem = ""
		if !newerVersion(m.Version, version) {
			continue
		}
		poll := 30 * time.Second
		if u.busyPoll > 0 {
			poll = u.busyPoll
		}
		for busy.Load() > 0 {
			if sleepCtx(ctx, poll) != nil {
				return
			}
		}
		u.log.Printf("nieuwe versie %s gevonden; bijwerken", m.Version)
		if err := u.Apply(ctx, m); err != nil {
			u.log.Printf("bijwerken naar %s mislukt: %v", m.Version, err)
			wait = 6 * time.Hour
			continue
		}
		u.log.Printf("bijgewerkt naar %s; ScanDrop start opnieuw", m.Version)
		close(restart)
		return
	}
}
