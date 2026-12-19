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
}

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
	if len(c.Shortcuts) > maxShortcuts {
		c.Shortcuts = c.Shortcuts[:maxShortcuts]
	}
	seen := map[string]bool{}
	var kept []Shortcut
	for _, s := range c.Shortcuts {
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
	if len(kept) == 0 {
		kept = defaultConfig().Shortcuts
	}
	c.Shortcuts = kept
	return nil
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

func (c *Config) shortcutNames() []string {
	names := make([]string, 0, len(c.Shortcuts))
	for _, s := range c.Shortcuts {
		names = append(names, s.Name)
	}
	return names
}

// findShortcut matches the label the printer sends back; falls back to the first one.
func (c *Config) findShortcut(name string) (Shortcut, bool) {
	for _, s := range c.Shortcuts {
		if s.Name == name {
			return s, true
		}
	}
	for _, s := range c.Shortcuts {
		if strings.EqualFold(s.Name, name) {
			return s, true
		}
	}
	return c.Shortcuts[0], false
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
