package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"ofam.dev/ochazuke/config"
	"ofam.dev/ochazuke/core"
	"ofam.dev/ochazuke/ui"
)

// The user's files beside config.json in ConfigDir: bindings.json (key rows
// over the embedded defaults), themes.json (a partial theme over the dark
// default) and settings.json (defaultSettings' keys). A file that does not
// parse is reported on the page's status line and the defaults stand.

// defaultSettings are the recognized settings.json keys and their defaults.
var defaultSettings = map[string]any{
	// tui.open-at-terminal: a bare o-qbt at a terminal opens the TUI;
	// false prints the command list and exits 1 as before the TUI existed.
	"tui.open-at-terminal": true,
	// footer.hints: the page's key footer; help.hints: the ? window's.
	"footer.hints": true,
	"help.hints":   true,
	// matchMode is how / filters a table: substring, fuzzy or regex.
	"matchMode": "substring",
}

// userConfig is what the user's files hold, and what could not be read.
type userConfig struct {
	Bindings []core.Binding
	Theme    *ui.Theme
	Settings *config.Settings
	Notes    []string
}

// loadConfig reads the user's files from dir; a missing file is no note.
func loadConfig(dir string) userConfig {
	var cfg userConfig
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			cfg.Notes = append(cfg.Notes, name+": "+err.Error())
		}
		return data
	}
	if data := read("bindings.json"); data != nil {
		if bs, err := config.LoadBindings(data); err != nil {
			cfg.Notes = append(cfg.Notes, "bindings.json: "+err.Error())
		} else {
			cfg.Bindings = bs
		}
	}
	if data := read("themes.json"); data != nil {
		if th, err := config.LoadTheme(data, ui.DefaultDarkTheme()); err != nil {
			cfg.Notes = append(cfg.Notes, "themes.json: "+err.Error())
		} else {
			cfg.Theme = &th
		}
	}
	set, err := config.LoadSettings(read("settings.json"), defaultSettings)
	if err != nil {
		cfg.Notes = append(cfg.Notes, "settings.json: "+err.Error())
		set, _ = config.LoadSettings(nil, defaultSettings)
	}
	cfg.Settings = set
	return cfg
}

// keyBindings are the effective key rows: the user's bindings.json over
// the defaults (binding list, binding check, inspect bindings).
func (t *Tool) keyBindings() []core.Binding {
	return config.MergeBindings(defaultBindings(), loadConfig(t.ConfigDir()).Bindings)
}

// exportConfig is config export: where the files are and the effective
// settings.
func (t *Tool) exportConfig(jsonl bool) ([]byte, error) {
	cfg := loadConfig(t.ConfigDir())
	values := map[string]any{
		"name":     "o-qbt",
		"version":  Version,
		"config":   t.ConfigDir(),
		"data":     t.DataDir(),
		"settings": cfg.Settings.Merged(),
	}
	if len(cfg.Notes) > 0 {
		values["notes"] = cfg.Notes
	}
	if !jsonl {
		return json.MarshalIndent(values, "", "  ")
	}
	var b strings.Builder
	for _, k := range []string{"name", "version", "config", "data", "settings", "notes"} {
		if _, ok := values[k]; !ok {
			continue
		}
		line, err := json.Marshal(map[string]any{"key": k, "value": values[k]})
		if err != nil {
			return nil, err
		}
		b.Write(append(line, '\n'))
	}
	return []byte(b.String()), nil
}
