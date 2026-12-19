package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRelease struct {
	manifest []byte
	sig      string
	files    map[string][]byte
}

func (f *fakeRelease) server() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest/download/manifest.json":
			_, _ = w.Write(f.manifest)
		case "/latest/download/manifest.json.sig":
			_, _ = w.Write([]byte(f.sig))
		default:
			if data, ok := f.files[r.URL.Path]; ok {
				_, _ = w.Write(data)
				return
			}
			http.NotFound(w, r)
		}
	}))
}

func newSignedRelease(t *testing.T, ver string, name string, payload []byte, priv ed25519.PrivateKey) *fakeRelease {
	t.Helper()
	sum := sha256.Sum256(payload)
	m := manifest{Version: ver, Files: map[string]manifestFile{platformKey(): {Name: name, SHA256: hex.EncodeToString(sum[:])}}}
	body, _ := json.Marshal(m)
	return &fakeRelease{
		manifest: body,
		sig:      base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body)) + "\n",
		files:    map[string][]byte{"/download/v" + ver + "/" + name: payload},
	}
}

func testUpdater(srvURL string, pub ed25519.PublicKey, installed *[]byte) *Updater {
	u := NewUpdater(log.New(os.Stderr, "update: ", 0))
	u.base = srvURL
	u.pubKey = pub
	u.install = func(ctx context.Context, data []byte, f manifestFile) error {
		*installed = data
		return nil
	}
	return u
}

func TestNewerVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1.4.0", "1.3.0", true}, {"1.3.0", "1.3.0", false}, {"1.10.0", "1.9.9", true},
		{"v2.0.0", "1.99.99", true}, {"1.3.1", "1.4.0", false}, {"1.4.0-beta", "1.3.9", true},
	}
	for _, c := range cases {
		if got := newerVersion(c.a, c.b); got != c.want {
			t.Errorf("newerVersion(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestUpdateIsVerifiedAndInstalled(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rel := newSignedRelease(t, "9.0.0", "ScanDrop-9.0.0.bin", []byte("nieuwe versie"), priv)
	srv := rel.server()
	defer srv.Close()

	var installed []byte
	u := testUpdater(srv.URL, pub, &installed)
	m, err := u.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if string(installed) != "nieuwe versie" {
		t.Fatalf("installed %q", installed)
	}
}

func TestUpdateRejectsForgedManifest(t *testing.T) {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	rel := newSignedRelease(t, "9.0.0", "x.bin", []byte("kwaadaardig"), otherPriv)
	srv := rel.server()
	defer srv.Close()
	var installed []byte
	if _, err := testUpdater(srv.URL, pub, &installed).Latest(context.Background()); err == nil {
		t.Fatal("a manifest signed with another key must be refused")
	}
}

func TestUpdateRejectsWrongChecksumAndBadName(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rel := newSignedRelease(t, "9.0.0", "x.bin", []byte("origineel"), priv)
	rel.files["/download/v9.0.0/x.bin"] = []byte("onderweg gewijzigd")
	srv := rel.server()
	defer srv.Close()
	var installed []byte
	u := testUpdater(srv.URL, pub, &installed)
	m, err := u.Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Apply(context.Background(), m); err == nil || installed != nil {
		t.Fatal("a file with the wrong checksum must not be installed")
	}
	m.Files[platformKey()] = manifestFile{Name: "../../etc/x", SHA256: "00"}
	if err := u.Apply(context.Background(), m); err == nil {
		t.Fatal("a path in the file name must be refused")
	}
	delete(m.Files, platformKey())
	if err := u.Apply(context.Background(), m); err == nil {
		t.Fatal("missing platform must be an error")
	}
}

func TestLoopWaitsForRunningScanAndSignalsRestart(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	rel := newSignedRelease(t, "9.0.0", "x.bin", []byte("nieuw"), priv)
	srv := rel.server()
	defer srv.Close()

	var installs atomic.Int32
	u := NewUpdater(log.New(os.Stderr, "update: ", 0))
	u.base, u.pubKey, u.firstWait, u.busyPoll = srv.URL, pub, 10*time.Millisecond, 50*time.Millisecond
	u.install = func(ctx context.Context, data []byte, f manifestFile) error {
		installs.Add(1)
		return nil
	}

	busy.Add(1) // a scan is running
	restart := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go u.Loop(ctx, restart)

	time.Sleep(300 * time.Millisecond)
	if installs.Load() != 0 {
		t.Fatal("update must wait while a scan is running")
	}
	busy.Add(-1)
	select {
	case <-restart:
	case <-time.After(45 * time.Second):
		t.Fatal("no restart after the scan finished")
	}
	if installs.Load() != 1 {
		t.Fatalf("expected one install, got %d", installs.Load())
	}
}

func TestEmbeddedPublicKeyIsValid(t *testing.T) {
	key, err := base64.StdEncoding.DecodeString(updatePublicKey)
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatalf("embedded public key is not a valid ed25519 key: %v (%d bytes)", err, len(key))
	}
}
