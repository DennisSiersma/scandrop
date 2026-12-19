//go:build darwin

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func prepareConsole(args []string) {}

func computerName() string {
	if out, err := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output(); err == nil {
		if s := strings.TrimSpace(string(out)); s != "" {
			return s
		}
	}
	h, _ := os.Hostname()
	return strings.TrimSuffix(h, ".local")
}

func configDir() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "Application Support", "ScanDrop")
}

func appleScriptString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

func notify(title, msg string) {
	script := "display notification " + appleScriptString(msg) + " with title " + appleScriptString(title)
	_ = exec.Command("/usr/bin/osascript", "-e", script).Start()
}

func revealFile(path string) { _ = exec.Command("/usr/bin/open", "-R", path).Start() }
func openFile(path string)   { _ = exec.Command("/usr/bin/open", path).Start() }

// icloudDrive returns the local iCloud Drive folder.
func icloudDrive() (string, error) {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "Library", "Mobile Documents", "com~apple~CloudDocs")
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return "", errors.New("iCloud Drive staat niet aan op deze Mac (Systeeminstellingen > Apple Account > iCloud)")
	}
	return p, nil
}
