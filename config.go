package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Shortcut is one choice the printer panel shows under this computer.
type Shortcut struct {
	Name       string `json:"naam"`
	Format     string `json:"formaat"`   // "pdf" of "jpeg"
	Color      string `json:"kleur"`     // "kleur", "grijs" of "zwartwit"
	Resolution int    `json:"resolutie"` // 75, 150, 200, 300, 400 of 600
}

// Target is an extra destination on the printer panel, for example
// "iCloud" next to the computer itself. Empty fields follow the main settings.
type Target struct {
	Name      string     `json:"naam_op_printer"`
	Folder    string     `json:"map"`
	AfterScan string     `json:"na_scan,omitempty"`
	Notify    *bool      `json:"melding,omitempty"`
	Shortcuts []Shortcut `json:"snelkoppelingen,omitempty"`
}

// Config is stored as JSON next to the log file.
type Config struct {
	Printer     string     `json:"printer"`
	PrinterUUID string     `json:"printer_uuid"`
	Name        string     `json:"naam_op_printer"`
	Folder      string     `json:"map"`
	Paper       string     `json:"papier"`  // "A4" of "Letter"
	AfterScan   string     `json:"na_scan"` // "toon_in_map", "open" of "niets"
	Notify      bool       `json:"melding"`
	Shortcuts   []Shortcut `json:"snelkoppelingen"`
	Extra       []Target   `json:"extra_doelen,omitempty"`
	AutoUpdate  *bool      `json:"automatisch_bijwerken,omitempty"`
}

// autoUpdate tells whether ScanDrop may install new versions by itself.
func (c *Config) autoUpdate() bool {
	if c.AutoUpdate != nil {
		return *c.AutoUpdate
	}
	return autoUpdateDefault()
}

// maxExtraTargets keeps room on the printer (10 destinations in total) for
// other computers.
const maxExtraTargets = 4

const maxShortcuts = 5

var validResolutions = map[int]bool{75: true, 150: true, 200: true, 300: true, 400: true, 600: true}

func defaultConfig() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Name:      cleanComputerName(computerName()),
		Folder:    filepath.Join(home, "Scans"),
		Paper:     "A4",
		AfterScan: "toon_in_map",
		Notify:    true,
		Shortcuts: []Shortcut{
			{Name: "PDF", Format: "pdf", Color: "kleur", Resolution: 300},
			{Name: "PDF zwart-wit", Format: "pdf", Color: "grijs", Resolution: 300},
			{Name: "Foto (JPEG)", Format: "jpeg", Color: "kleur", Resolution: 300},
		},
	}
}

func defaultConfigPath() string {
	return filepath.Join(configDir(), "config.json")
}

var trailingNumber = regexp.MustCompile(`\s*\(\d+\)\s*$`)

// cleanComputerName drops the " (108)" suffix macOS adds after name clashes.
func cleanComputerName(name string) string {
	name = strings.TrimSpace(trailingNumber.ReplaceAllString(name, ""))
	if name == "" {
		name = "Computer"
	}
	return name
}

func loadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := defaultConfig()
	cfg.Shortcuts = nil
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("configuratiebestand %s is geen geldige JSON: %w", path, err)
	}
	if len(cfg.Shortcuts) == 0 {
		cfg.Shortcuts = defaultConfig().Shortcuts
	}
	return cfg, cfg.normalize()
}

func (c *Config) normalize() error {
	c.Printer = strings.TrimSpace(c.Printer)
	c.Printer = strings.TrimPrefix(strings.TrimPrefix(c.Printer, "http://"), "https://")
	c.Printer = strings.TrimSuffix(c.Printer, "/")
	if c.Printer == "" {
		return errors.New("geen printer ingesteld (veld \"printer\")")
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		c.Name = cleanComputerName(computerName())
	}
	c.Folder = expandHome(strings.TrimSpace(c.Folder))
	if c.Folder == "" {
		c.Folder = defaultConfig().Folder
	}
	switch strings.ToLower(c.Paper) {
	case "letter":
		c.Paper = "Letter"
	default:
		c.Paper = "A4"
	}
	switch c.AfterScan {
	case "toon_in_map", "open", "niets":
	default:
		c.AfterScan = "toon_in_map"
	}
	c.Shortcuts = normalizeShortcuts(c.Shortcuts)
	if len(c.Shortcuts) == 0 {
		c.Shortcuts = defaultConfig().Shortcuts
	}
	return c.checkExtra()
}

// normalizeShortcuts cleans up a list of shortcuts: unique names, valid
// values, at most five.
func normalizeShortcuts(in []Shortcut) []Shortcut {
	if len(in) > maxShortcuts {
		in = in[:maxShortcuts]
	}
	seen := map[string]bool{}
	var kept []Shortcut
	for _, s := range in {
		s.Name = strings.TrimSpace(s.Name)
		if s.Name == "" || seen[strings.ToLower(s.Name)] {
			continue
		}
		seen[strings.ToLower(s.Name)] = true
		s.Format = strings.ToLower(strings.TrimSpace(s.Format))
		if s.Format != "jpeg" && s.Format != "jpg" {
			s.Format = "pdf"
		} else {
			s.Format = "jpeg"
		}
		switch strings.ToLower(s.Color) {
		case "grijs", "zwartwit", "zwart-wit":
			s.Color = "grijs"
		default:
			s.Color = "kleur"
		}
		if !validResolutions[s.Resolution] {
			s.Resolution = 300
		}
		kept = append(kept, s)
	}
	return kept
}

// checkExtra validates the extra destinations without filling in the
// inherited values, so the file stays as the user wrote it.
func (c *Config) checkExtra() error {
	if len(c.Extra) > maxExtraTargets {
		return fmt.Errorf("maximaal %d extra doelen", maxExtraTargets)
	}
	names := map[string]bool{strings.ToLower(c.Name): true}
	for i := range c.Extra {
		t := &c.Extra[i]
		t.Name = strings.TrimSpace(t.Name)
		t.Folder = expandHome(strings.TrimSpace(t.Folder))
		if t.Name == "" || t.Folder == "" {
			return fmt.Errorf("extra doel %d heeft geen naam of map", i+1)
		}
		if names[strings.ToLower(t.Name)] {
			return fmt.Errorf("de naam %q wordt al gebruikt", t.Name)
		}
		names[strings.ToLower(t.Name)] = true
	}
	return nil
}

// targets returns the main destination followed by the extra ones, with
// the inherited settings filled in.
func (c *Config) targets() []Target {
	notify := c.Notify
	out := []Target{{Name: c.Name, Folder: c.Folder, AfterScan: c.AfterScan, Notify: &notify, Shortcuts: c.Shortcuts}}
	for _, e := range c.Extra {
		t := e
		if t.AfterScan == "" {
			t.AfterScan = c.AfterScan
		}
		if t.Notify == nil {
			t.Notify = &notify
		}
		t.Shortcuts = normalizeShortcuts(t.Shortcuts)
		if len(t.Shortcuts) == 0 {
			t.Shortcuts = c.Shortcuts
		}
		out = append(out, t)
	}
	return out
}

// findTarget looks up a destination by name (case-insensitive).
func (c *Config) findExtra(name string) int {
	for i, e := range c.Extra {
		if strings.EqualFold(e.Name, name) {
			return i
		}
	}
	return -1
}

// applyEnv lets containers configure ScanDrop without editing config.json.
// It returns true when at least one SCANDROP_* setting was applied.
func (c *Config) applyEnv() bool {
	applied := false
	set := func(name string, apply func(string)) {
		if v, ok := os.LookupEnv(name); ok && strings.TrimSpace(v) != "" {
			apply(strings.TrimSpace(v))
			applied = true
		}
	}
	set("SCANDROP_PRINTER", func(v string) { c.Printer = v })
	set("SCANDROP_NAME", func(v string) { c.Name = v })
	set("SCANDROP_FOLDER", func(v string) { c.Folder = v })
	set("SCANDROP_PAPIER", func(v string) { c.Paper = v })
	set("SCANDROP_NA_SCAN", func(v string) { c.AfterScan = v })
	set("SCANDROP_BIJWERKEN", func(v string) {
		on := true
		switch strings.ToLower(v) {
		case "0", "false", "nee", "no", "uit", "off":
			on = false
		}
		c.AutoUpdate = &on
	})
	set("SCANDROP_MELDING", func(v string) {
		switch strings.ToLower(v) {
		case "0", "false", "nee", "no", "uit", "off":
			c.Notify = false
		default:
			c.Notify = true
		}
	})
	return applied
}

func (c *Config) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func shortcutNames(list []Shortcut) []string {
	names := make([]string, 0, len(list))
	for _, s := range list {
		names = append(names, s.Name)
	}
	return names
}

// findShortcut matches the label the printer sends back; falls back to the first one.
func findShortcut(list []Shortcut, name string) (Shortcut, bool) {
	for _, s := range list {
		if s.Name == name {
			return s, true
		}
	}
	for _, s := range list {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return list[0], false
}

func (c *Config) shortcutNames() []string { return shortcutNames(c.Shortcuts) }

func (c *Config) findShortcut(name string) (Shortcut, bool) { return findShortcut(c.Shortcuts, name) }

// resolveFolder turns the shorthand "icloud" into the iCloud Drive folder.
func resolveFolder(folder string) (string, error) {
	if strings.EqualFold(strings.TrimSpace(folder), "icloud") {
		root, err := icloudDrive()
		if err != nil {
			return "", err
		}
		return filepath.Join(root, "Scans"), nil
	}
	return expandHome(folder), nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err == nil {
			return filepath.Join(home, p[1:])
		}
	}
	return p
}
