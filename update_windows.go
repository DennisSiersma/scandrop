//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func autoUpdateDefault() bool { return true }

// exePath is where scandrop.exe lives; remembered before the update renames it.
var exePath string

func currentExe() string {
	if exePath == "" {
		exePath, _ = os.Executable()
	}
	return exePath
}

// installUpdate replaces scandrop.exe. Windows allows renaming a running
// program, so the old one moves aside and the new one takes its name.
func installUpdate(ctx context.Context, data []byte, f manifestFile) error {
	exe := currentExe()
	dir := filepath.Dir(exe)
	newPath := filepath.Join(dir, "scandrop.new.exe")
	if err := os.WriteFile(newPath, data, 0o755); err != nil {
		return err
	}
	oldPath := filepath.Join(dir, "scandrop.old.exe")
	_ = os.Remove(oldPath)
	if err := os.Rename(exe, oldPath); err != nil {
		_ = os.Remove(newPath)
		return fmt.Errorf("oude versie kon niet worden vervangen: %w", err)
	}
	if err := os.Rename(newPath, exe); err != nil {
		_ = os.Rename(oldPath, exe)
		return fmt.Errorf("nieuwe versie kon niet worden geplaatst: %w", err)
	}
	return nil
}

// afterUpdate starts the new version in the background; it waits until
// this process has released its lock.
func afterUpdate() {
	cmd := exec.Command(currentExe(), "start")
	const detachedProcess, newProcessGroup = 0x00000008, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess | newProcessGroup}
	_ = cmd.Start()
}

func cleanupAfterUpdate() {
	_ = os.Remove(filepath.Join(filepath.Dir(currentExe()), "scandrop.old.exe"))
}

// restartService stops and starts the scheduled task, so the new version runs.
func restartService() error {
	_ = hidden(exec.Command("schtasks.exe", "/End", "/TN", "ScanDrop")).Run()
	time.Sleep(2 * time.Second)
	if err := hidden(exec.Command("schtasks.exe", "/Run", "/TN", "ScanDrop")).Run(); err == nil {
		return nil
	}
	afterUpdate()
	return nil
}
