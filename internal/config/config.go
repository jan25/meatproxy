// Package config stores meatproxy's small local configuration in
// ~/.meatproxy/config.json.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jan25/meatproxy/internal/harness"
	"github.com/jan25/meatproxy/internal/paths"
)

const All = "all"

// Config holds user defaults. An empty DefaultHarness means search all
// harnesses and start new features with OpenCode.
type Config struct {
	DefaultHarness string `json:"default_harness,omitempty"`
}

func Load() Config {
	data, err := os.ReadFile(path())
	if err != nil {
		return Config{}
	}
	var c Config
	if json.Unmarshal(data, &c) != nil {
		return Config{}
	}
	return c
}

// Set validates and persists the default harness ("all" resets it).
func Set(name string) error {
	if name != All {
		if _, err := harness.Get(name); err != nil {
			return err
		}
	}
	data, err := json.MarshalIndent(Config{DefaultHarness: name}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(paths.Dir(), "config-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path())
}

// NewHarness returns the harness used by `new`.
func (c Config) NewHarness() string {
	if c.DefaultHarness == "" || c.DefaultHarness == All {
		return "opencode"
	}
	return c.DefaultHarness
}

func path() string { return filepath.Join(paths.Dir(), "config.json") }
