//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// macTeamID is the Apple developer team that signs ScanDrop. An update
// signed by anyone else is refused.
const macTeamID = "SLFGKP8769"

const launchLabel = "nl.farcon.scandrop"

func autoUpdateDefault() bool { return true }

// appBundle returns the ScanDrop.app folder this program runs from, or "".
func appBundle() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	for dir := filepath.Dir(exe); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if strings.HasSuffix(dir, ".app") {
			return dir
		}
	}
	return ""
}

// checkSignature makes sure a downloaded app is intact and signed by us.
func checkSignature(app string) error {
	if out, err := exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		return fmt.Errorf("handtekening van de nieuwe versie ongeldig: %s", strings.TrimSpace(string(out)))
	}
	out, _ := exec.Command("/usr/bin/codesign", "-dv", "--verbose=2", app).CombinedOutput()
	if !strings.Contains(string(out), "TeamIdentifier="+macTeamID) {
		return errors.New("de nieuwe versie is niet door de juiste ontwikkelaar ondertekend")
	}
	return nil
}

// installUpdate swaps the app bundle. The running program keeps working
// from the old files until it exits; launchd then starts the new version.
func installUpdate(ctx context.Context, data []byte, f manifestFile) error {
	bundle := appBundle()
	if bundle == "" {
		return errors.New("ScanDrop draait niet als app; installeer de nieuwe versie met de zip")
	}
	tmp, err := os.MkdirTemp(filepath.Dir(bundle), ".scandrop-update-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	zipPath := filepath.Join(tmp, "update.zip")
	if err := os.WriteFile(zipPath, data, 0o600); err != nil {
		return err
	}
	out := filepath.Join(tmp, "uitgepakt")
	if msg, err := exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", zipPath, out).CombinedOutput(); err != nil {
		return fmt.Errorf("uitpakken mislukt: %s", strings.TrimSpace(string(msg)))
	}
	newApp := filepath.Join(out, "ScanDrop.app")
	if err := checkSignature(newApp); err != nil {
		return err
	}
	old := bundle + ".old"
	_ = os.RemoveAll(old)
	if err := os.Rename(bundle, old); err != nil {
		return fmt.Errorf("oude versie kon niet worden vervangen: %w", err)
	}
	if err := os.Rename(newApp, bundle); err != nil {
		_ = os.Rename(old, bundle)
		return fmt.Errorf("nieuwe versie kon niet worden geplaatst: %w", err)
	}
	_ = os.RemoveAll(old)
	return nil
}

// afterUpdate: nothing to do, launchd restarts us when we exit.
func afterUpdate() {}

func cleanupAfterUpdate() {}

// restartService makes the background service load a new version.
func restartService() error {
	return exec.Command("/bin/launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", os.Getuid(), launchLabel)).Run()
}
