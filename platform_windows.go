//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// The Windows build is a GUI program (no console window while it runs in
// the background). For "scandrop test" and friends we attach to the console
// of the command prompt that started us, so the output is still visible.
func prepareConsole(args []string) {
	if len(args) < 2 {
		return
	}
	cmd := strings.ToLower(args[len(args)-1])
	if cmd == "start" || cmd == "run" {
		return
	}
	attach := syscall.NewLazyDLL("kernel32.dll").NewProc("AttachConsole")
	const attachParentProcess = ^uint32(0)
	if r, _, _ := attach.Call(uintptr(attachParentProcess)); r == 0 {
		return
	}
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		os.Stdout = f
		os.Stderr = f
	}
}

func computerName() string {
	if n := os.Getenv("COMPUTERNAME"); n != "" {
		return n
	}
	h, _ := os.Hostname()
	return h
}

func configDir() string {
	if d := os.Getenv("APPDATA"); d != "" {
		return filepath.Join(d, "ScanDrop")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "AppData", "Roaming", "ScanDrop")
}

func hidden(cmd *exec.Cmd) *exec.Cmd {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	return cmd
}

func psString(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// notify shows a Windows toast via PowerShell; no extra modules needed.
func notify(title, msg string) {
	script := `[Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime] > $null;` +
		`$t = [Windows.UI.Notifications.ToastNotificationManager]::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02);` +
		`$x = $t.GetElementsByTagName('text');` +
		`$x.Item(0).AppendChild($t.CreateTextNode(` + psString(title) + `)) > $null;` +
		`$x.Item(1).AppendChild($t.CreateTextNode(` + psString(msg) + `)) > $null;` +
		`[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show([Windows.UI.Notifications.ToastNotification]::new($t))`
	_ = hidden(exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command", script)).Start()
}

func revealFile(path string) {
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + path + `"`}
	_ = cmd.Start()
}

func openFile(path string) {
	_ = hidden(exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path)).Start()
}

// icloudDrive returns the folder of iCloud for Windows.
func icloudDrive() (string, error) {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "iCloudDrive")
	if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
		return "", errors.New("iCloud voor Windows is niet geinstalleerd of iCloud Drive staat uit")
	}
	return p, nil
}
