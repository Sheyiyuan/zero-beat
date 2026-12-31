package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"zero-beat-pet/puppet"
)

const (
	SizeSmall  = 120
	SizeMedium = 168
	SizeLarge  = 224

	MusicCardCornerTopLeft     = "top-left"
	MusicCardCornerTopRight    = "top-right"
	MusicCardCornerBottomLeft  = "bottom-left"
	MusicCardCornerBottomRight = "bottom-right"

	MusicCardScreenCursor  = "cursor"
	MusicCardScreenPrimary = "primary"
	MusicCardScreenPet     = "pet"

	MusicCardDefaultDurationMS = 4000
	MusicCardMinDurationMS     = 1500
	MusicCardMaxDurationMS     = 15000

	MusicCardHoverNone    = "none"
	MusicCardHoverPause   = "pause"
	MusicCardHoverDismiss = "dismiss"

	MusicCardActionNone       = "none"
	MusicCardActionDismiss    = "dismiss"
	MusicCardActionTogglePlay = "toggle_play"
	MusicCardActionNext       = "next"
	MusicCardActionPrev       = "prev"
	MusicCardActionOpenTUI    = "open_tui"
)

// Config stores persistent Zero Beat Desktop Pet user preferences in ~/.config/zero-beat/pet.json.
type Config struct {
	X                    int             `json:"x"`
	Y                    int             `json:"y"`
	HasPosition          bool            `json:"has_position"`
	Size                 int             `json:"size"`
	VibeMode             puppet.VibeMode `json:"vibe_mode"`
	PersistentBubble     bool            `json:"persistent_bubble"`
	AlwaysOnTop          bool            `json:"always_on_top"`
	SleepAfterSec        int             `json:"sleep_after_sec"`
	MusicCardCorner      string          `json:"music_card_corner"`
	MusicCardScreen      string          `json:"music_card_screen"`
	MusicCardDurationMS  int             `json:"music_card_duration_ms"`
	MusicCardHover       string          `json:"music_card_hover"`
	MusicCardClick       string          `json:"music_card_click"`
	MusicCardDoubleClick string          `json:"music_card_double_click"`
}

// DefaultConfig returns sensible initial pet preferences.
func DefaultConfig() Config {
	return Config{
		Size:                 SizeMedium,
		VibeMode:             puppet.VibeAuto,
		PersistentBubble:     false,
		AlwaysOnTop:          true,
		SleepAfterSec:        20,
		MusicCardCorner:      MusicCardCornerTopLeft,
		MusicCardScreen:      MusicCardScreenCursor,
		MusicCardDurationMS:  MusicCardDefaultDurationMS,
		MusicCardHover:       MusicCardHoverNone,
		MusicCardClick:       MusicCardActionNone,
		MusicCardDoubleClick: MusicCardActionNone,
	}
}

// CardClickThrough reports whether the Galgame Music Card should be fully click-through
// at the OS window level (all pointer interactions disabled).
func (c Config) CardClickThrough() bool {
	return c.MusicCardHover == MusicCardHoverNone &&
		c.MusicCardClick == MusicCardActionNone &&
		c.MusicCardDoubleClick == MusicCardActionNone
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

func normalizeMusicCardAction(v string) string {
	switch strings.TrimSpace(v) {
	case MusicCardActionNone,
		MusicCardActionDismiss,
		MusicCardActionTogglePlay,
		MusicCardActionNext,
		MusicCardActionPrev,
		MusicCardActionOpenTUI:
		return strings.TrimSpace(v)
	default:
		return MusicCardActionNone
	}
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
	switch strings.TrimSpace(c.MusicCardCorner) {
	case MusicCardCornerTopLeft, MusicCardCornerTopRight, MusicCardCornerBottomLeft, MusicCardCornerBottomRight:
		c.MusicCardCorner = strings.TrimSpace(c.MusicCardCorner)
	default:
		c.MusicCardCorner = MusicCardCornerTopLeft
	}
	c.MusicCardScreen = strings.TrimSpace(c.MusicCardScreen)
	if c.MusicCardScreen == "" {
		c.MusicCardScreen = MusicCardScreenCursor
	}
	if c.MusicCardDurationMS <= 0 {
		c.MusicCardDurationMS = MusicCardDefaultDurationMS
	} else if c.MusicCardDurationMS < MusicCardMinDurationMS {
		c.MusicCardDurationMS = MusicCardMinDurationMS
	} else if c.MusicCardDurationMS > MusicCardMaxDurationMS {
		c.MusicCardDurationMS = MusicCardMaxDurationMS
	}
	switch strings.TrimSpace(c.MusicCardHover) {
	case MusicCardHoverNone, MusicCardHoverPause, MusicCardHoverDismiss:
		c.MusicCardHover = strings.TrimSpace(c.MusicCardHover)
	default:
		c.MusicCardHover = MusicCardHoverNone
	}
	c.MusicCardClick = normalizeMusicCardAction(c.MusicCardClick)
	c.MusicCardDoubleClick = normalizeMusicCardAction(c.MusicCardDoubleClick)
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
