package main

import (
	"encoding/json"
	"os"
	"path/filepath"

	"zero-beat-pet/puppet"
)

const (
	SizeSmall  = 120
	SizeMedium = 168
	SizeLarge  = 224
)

// Config stores persistent Zero Beat Desktop Pet user preferences in ~/.config/zero-beat/pet.json.
type Config struct {
	X                int             `json:"x"`
	Y                int             `json:"y"`
	HasPosition      bool            `json:"has_position"`
	Size             int             `json:"size"`
	VibeMode         puppet.VibeMode `json:"vibe_mode"`
	PersistentBubble bool            `json:"persistent_bubble"`
	AlwaysOnTop      bool            `json:"always_on_top"`
	SleepAfterSec    int             `json:"sleep_after_sec"`
}

// DefaultConfig returns sensible initial pet preferences.
func DefaultConfig() Config {
	return Config{
		Size:             SizeMedium,
		VibeMode:         puppet.VibeAuto,
		PersistentBubble: false,
		AlwaysOnTop:      true,
		SleepAfterSec:    20,
	}
}

// ConfigPath returns ~/.config/zero-beat/pet.json.
func ConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join("/tmp", "zero-beat", "pet.json")
	}
	return filepath.Join(home, ".config", "zero-beat", "pet.json")
}

// LoadConfig reads pet preferences from path, falling back to DefaultConfig if missing or invalid.
func LoadConfig(path string) Config {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig()
	}
	cfg.Normalize()
	return cfg
}

// Normalize clamps fields to valid supported values.
func (c *Config) Normalize() {
	switch c.Size {
	case SizeSmall, SizeMedium, SizeLarge:
	default:
		c.Size = SizeMedium
	}
	switch c.VibeMode {
	case puppet.VibeAuto, puppet.VibeSoft, puppet.VibePop, puppet.VibeRock:
	default:
		c.VibeMode = puppet.VibeAuto
	}
	if c.SleepAfterSec < 5 {
		c.SleepAfterSec = 20
	}
}

// SaveConfig atomically writes cfg to path using a unique temp file in the same directory.
func SaveConfig(path string, cfg Config) error {
	cfg.Normalize()
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	f, err := os.CreateTemp(dir, ".pet-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := f.Name()
	cleanup := func(err error) error {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		return cleanup(err)
	}
	if _, err := f.Write(data); err != nil {
		return cleanup(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}
