//go:build darwin

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// appModeRequested is true when ScanDrop.app was opened from the Finder:
// no arguments (very old macOS versions pass -psn_...).
func appModeRequested(args []string) bool {
	if appBundle() == "" {
		return false
	}
	return len(args) == 1 || (len(args) == 2 && strings.HasPrefix(args[1], "-psn_"))
}

func installedApp() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Applications", "ScanDrop.app")
}

func launchPlist() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", launchLabel+".plist")
}

func launchDomain() string { return fmt.Sprintf("gui/%d", os.Getuid()) }

func samePath(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	if err1 != nil || err2 != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return ra == rb
}

// ---------- dialogs via AppleScript ----------

func asString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func osascript(script string) (string, error) {
	out, err := exec.Command("/usr/bin/osascript", "-e", "activate", "-e", script).Output()
	return strings.TrimSpace(string(out)), err
}

// dialog shows a message and returns the button that was clicked.
func dialog(text string, buttons []string, def, icon string) string {
	var bs []string
	for _, b := range buttons {
		bs = append(bs, asString(b))
	}
	out, err := osascript(fmt.Sprintf(`display dialog %s with title "ScanDrop" buttons {%s} default button %s with icon %s`,
		asString(text), strings.Join(bs, ", "), asString(def), icon))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(out, "button returned:")
}

func askText(text string) (string, bool) {
	out, err := osascript(fmt.Sprintf(`text returned of (display dialog %s with title "ScanDrop" default answer "" buttons {"Annuleren", "OK"} default button "OK" cancel button "Annuleren")`, asString(text)))
	return strings.TrimSpace(out), err == nil
}

func chooseFrom(items []string, prompt string) (string, bool) {
	var qs []string
	for _, it := range items {
		qs = append(qs, asString(it))
	}
	out, err := osascript(fmt.Sprintf(`choose from list {%s} with title "ScanDrop" with prompt %s OK button name "Kies" cancel button name "Annuleren"`,
		strings.Join(qs, ", "), asString(prompt)))
	if err != nil || out == "false" {
		return "", false
	}
	return out, true
}

func fail(what string, err error) {
	dialog(fmt.Sprintf("%s\n\n%v", what, err), []string{"OK"}, "OK", "stop")
}

// ---------- install, status, uninstall ----------

func runAppMode() {
	_, err := os.Stat(launchPlist())
	if err == nil && samePath(appBundle(), installedApp()) {
		appStatus()
		return
	}
	appInstall(appBundle())
}

// pickPrinter finds the printer. The first network access may trigger the
// macOS question about the local network, so a few retries give the user
// time to click Allow.
func pickPrinter() (string, bool) {
	var found []Found
	for start := time.Now(); time.Since(start) < 45*time.Second; {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		found = walkupOnly(Discover(ctx, true))
		cancel()
		if len(found) > 0 {
			break
		}
		time.Sleep(3 * time.Second)
	}
	switch len(found) {
	case 0:
		addr, ok := askText("ScanDrop vond geen printer op het netwerk.\n\nVul het IP-adres van de printer in. Je vindt het op het printerscherm onder Netwerk.")
		return addr, ok && addr != ""
	case 1:
		return found[0].Address, true
	}
	var items []string
	for _, f := range found {
		items = append(items, f.String())
	}
	choice, ok := chooseFrom(items, "Er zijn meerdere printers gevonden. Welke wil je gebruiken?")
	if !ok {
		return "", false
	}
	for _, f := range found {
		if f.String() == choice {
			return f.Address, true
		}
	}
	return "", false
}

func writeLaunchAgent(app string) error {
	home, _ := os.UserHomeDir()
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>start</string>
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ProcessType</key><string>Interactive</string>
  <key>LimitLoadToSessionType</key><string>Aqua</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, launchLabel, filepath.Join(app, "Contents", "MacOS", "scandrop"), filepath.Join(home, "Library", "Application Support", "ScanDrop", "stderr.log"))
	if err := os.MkdirAll(filepath.Dir(launchPlist()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(launchPlist(), []byte(plist), 0o644)
}

func stopService() {
	_ = exec.Command("/bin/launchctl", "bootout", launchDomain()+"/"+launchLabel).Run()
	time.Sleep(time.Second)
}

func startService() error {
	if out, err := exec.Command("/bin/launchctl", "bootstrap", launchDomain(), launchPlist()).CombinedOutput(); err != nil {
		return fmt.Errorf("%s", strings.TrimSpace(string(out)))
	}
	return nil
}

func serviceRunning() bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:47819", time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

func appInstall(bundle string) {
	if dialog("ScanDrop zet deze Mac op het scherm van je HP-printer. Kies je hem daar, dan komt de scan in de map Scans in je thuismap.\n\nScanDrop installeren?",
		[]string{"Annuleren", "Installeren"}, "Installeren", "note") != "Installeren" {
		return
	}
	dst := installedApp()
	stopService()
	if !samePath(bundle, dst) {
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			fail("De map Apps in je thuismap kon niet worden gemaakt.", err)
			return
		}
		_ = os.RemoveAll(dst)
		if out, err := exec.Command("/usr/bin/ditto", bundle, dst).CombinedOutput(); err != nil {
			fail("ScanDrop kon niet worden gekopieerd.", fmt.Errorf("%s", strings.TrimSpace(string(out))))
			return
		}
	}

	path := defaultConfigPath()
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		addr, ok := pickPrinter()
		if !ok {
			return
		}
		if err := cmdInit(path, addr); err != nil {
			fail("De printer kon niet worden ingesteld.", err)
			return
		}
	}
	if err := writeLaunchAgent(dst); err != nil {
		fail("ScanDrop kon niet automatisch worden gestart.", err)
		return
	}
	if err := startService(); err != nil {
		fail("ScanDrop kon niet worden gestart.", err)
		return
	}

	cfg, err := loadConfig(path)
	name, folder := "deze Mac", ""
	if err == nil {
		name, folder = cfg.Name, cfg.Folder
	}
	msg := fmt.Sprintf("ScanDrop is geinstalleerd en start voortaan vanzelf.\n\nKies op de printer: Scannen > Scannen naar computer > %s.\n\nVraagt macOS of ScanDrop het lokale netwerk mag gebruiken, kies dan Sta toe.", name)
	if dialog(msg, []string{"Map Scans openen", "OK"}, "OK", "note") == "Map Scans openen" && folder != "" {
		_ = os.MkdirAll(folder, 0o755)
		_ = exec.Command("/usr/bin/open", folder).Start()
	}
}

func appStatus() {
	cfg, err := loadConfig(defaultConfigPath())
	if err != nil {
		fail("De instellingen van ScanDrop zijn niet te lezen.", err)
		return
	}
	var lines []string
	for _, t := range cfg.targets() {
		lines = append(lines, fmt.Sprintf("  %s  >  %s", t.Name, t.Folder))
	}
	state, action := "draait", "Map Scans openen"
	if !serviceRunning() {
		state, action = "draait op dit moment niet", "Opnieuw starten"
	}
	msg := fmt.Sprintf("ScanDrop %s %s.\n\nOp de printer:\n%s", version, state, strings.Join(lines, "\n"))
	switch dialog(msg, []string{"Verwijderen...", action, "OK"}, "OK", "note") {
	case "Map Scans openen":
		_ = exec.Command("/usr/bin/open", cfg.Folder).Start()
	case "Opnieuw starten":
		stopService()
		if err := startService(); err != nil {
			fail("ScanDrop kon niet worden gestart.", err)
		}
	case "Verwijderen...":
		if dialog("ScanDrop verwijderen? Je scans en instellingen blijven bewaard.", []string{"Annuleren", "Verwijderen"}, "Annuleren", "caution") != "Verwijderen" {
			return
		}
		stopService()
		_ = cmdUnregister(defaultConfigPath())
		_ = os.Remove(launchPlist())
		_ = os.RemoveAll(installedApp())
		dialog("ScanDrop is verwijderd. Je scans staan nog in de map Scans.", []string{"OK"}, "OK", "note")
	}
}
