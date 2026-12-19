//go:build !darwin && !windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func prepareConsole(args []string) {}

func computerName() string {
	h, _ := os.Hostname()
	return h
}

func configDir() string {
	if d := os.Getenv("SCANDROP_CONFIG_DIR"); d != "" {
		return d
	}
	if d, err := os.UserConfigDir(); err == nil {
		return filepath.Join(d, "scandrop")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "scandrop")
}

func notify(title, msg string) { _ = exec.Command("notify-send", title, msg).Start() }
func revealFile(path string)   { _ = exec.Command("xdg-open", filepath.Dir(path)).Start() }
func openFile(path string)     { _ = exec.Command("xdg-open", path).Start() }

func icloudDrive() (string, error) {
	return "", errors.New("iCloud Drive is alleen beschikbaar op een Mac of op Windows")
}
