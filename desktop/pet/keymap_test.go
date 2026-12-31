package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"zero-beat-pet/coreclient"
)

func TestDefaultPetKeymapMatchesTUIDefaults(t *testing.T) {
	km := DefaultPetKeymap()

	cases := []struct {
		name string
		ev   ui.InputEvent
		want PetAction
	}{
		{"play_pause", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySpace}, ActionPlayPause},
		{"next", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBracketRight}, ActionNext},
		{"previous", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBracketLeft}, ActionPrevious},
		{"restart", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyHome}, ActionRestart},
		{"seek_back_1", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyX}, ActionSeekBack1},
		{"seek_back_5", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyX, Mods: ui.Shift}, ActionSeekBack5},
		{"seek_fwd_5", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyV}, ActionSeekFwd5},
		{"seek_fwd_10", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyV, Mods: ui.Shift}, ActionSeekFwd10},
		{"volume_down", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyMinus}, ActionVolumeDown},
		{"volume_up_equal", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEqual}, ActionVolumeUp},
		// On Linux GTK3, shifted punctuation arrives as KeyUnknown + PhysicalKey + Shift
		{"volume_up_plus_raw", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUnknown, PhysicalKey: ui.KeyEqual, Mods: ui.Shift}, ActionVolumeUp},
		{"comp_down", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyComma}, ActionCompDown},
		{"comp_up", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyPeriod}, ActionCompUp},
		{"song_comp_down", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySemicolon}, ActionSongCompDown},
		{"song_comp_up", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyQuote}, ActionSongCompUp},
		{"mode", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP}, ActionMode},
		{"mute", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM}, ActionMute},
		{"like_track_raw", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUnknown, PhysicalKey: ui.Key8, Mods: ui.Shift}, ActionLikeTrack},
		{"fm_trash_raw", ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUnknown, PhysicalKey: ui.Key1, Mods: ui.Shift}, ActionFMTrash},
	}

	for _, tc := range cases {
		got, ok := km.Match(tc.ev)
		if !ok || got != tc.want {
			t.Errorf("%s: Match(%+v) = (%q, %v), want (%q, true)", tc.name, tc.ev, got, ok, tc.want)
		}
	}

	// Extra modifiers must not trigger plain single-key bindings
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM, Mods: ui.Ctrl}); ok {
		t.Fatalf("ctrl+m should not match plain mute, got %q", act)
	}
}

func TestKeymapTOMLOverridesConflictAndHotReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "keymap.toml")

	// 1) Missing file -> seamlessly loads defaults
	km := LoadPetKeymap(path)
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBracketRight}); !ok || act != ActionNext {
		t.Fatalf("missing keymap.toml should use default ']' for next, got (%q, %v)", act, ok)
	}

	// 2) Write custom overrides: rebind next -> ctrl+n, disable previous, and have a non-pet TUI
	// action steal default 'm' (ADR-0012: default mute 'm' must yield!)
	tomlContent := `
# Custom Zero Beat TUI keymap
[keys]
next = ["ctrl+n", "right"]
previous = []
local_search = ["m"]
volume_up = [
  "+",
  "up",
]
`
	if err := os.WriteFile(path, []byte(tomlContent), 0o600); err != nil {
		t.Fatalf("write keymap.toml: %v", err)
	}
	km.lastChecked = time.Time{} // bypass 1.5s stat throttle in test
	km.ReloadIfChanged()

	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyN, Mods: ui.Ctrl}); !ok || act != ActionNext {
		t.Fatalf("expected ctrl+n -> next, got (%q, %v)", act, ok)
	}
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyRight}); !ok || act != ActionNext {
		t.Fatalf("expected right -> next, got (%q, %v)", act, ok)
	}
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBracketLeft}); ok {
		t.Fatalf("disabled previous '[' should not match, got %q", act)
	}
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM}); ok {
		t.Fatalf("default mute 'm' stolen by local_search should be disabled, got %q", act)
	}
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUp}); !ok || act != ActionVolumeUp {
		t.Fatalf("expected up -> volume_up, got (%q, %v)", act, ok)
	}
	// Untouched actions stay on TUI defaults
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySpace}); !ok || act != ActionPlayPause {
		t.Fatalf("unspecified play_pause should remain space, got (%q, %v)", act, ok)
	}

	// 3) Invalid TOML (two user overrides colliding) -> gracefully falls back to defaults
	badTOML := "[keys]\nnext = [\"z\"]\nprevious = [\"z\"]\n"
	if err := os.WriteFile(path, []byte(badTOML), 0o600); err != nil {
		t.Fatalf("write bad keymap.toml: %v", err)
	}
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(path, future, future)
	km.lastChecked = time.Time{}
	km.ReloadIfChanged()
	if act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyBracketRight}); !ok || act != ActionNext {
		t.Fatalf("invalid keymap.toml should fall back to defaults, got (%q, %v)", act, ok)
	}
}

func TestPetAppKeyboardShortcutsExecution(t *testing.T) {
	app := loadTestPetApp(t)
	app.mu.Lock()
	app.core.online = true
	app.core.player = coreclient.PlayerState{
		State:      "playing",
		Mode:       "ordered",
		Volume:     0.50,
		Muted:      false,
		PositionMS: 30000,
		DurationMS: 200000,
		Current:    &coreclient.SongInfo{ID: "song-1", Title: "Demo Track", Artist: "Zero"},
	}
	app.core.polledAt = time.Now()
	app.core.compDB = 0
	app.core.songCompDB = 0
	app.mu.Unlock()

	// Volume up (+) via shifted raw key
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyUnknown, PhysicalKey: ui.KeyEqual, Mods: ui.Shift}) {
		t.Fatal("expected '+' to be handled")
	}
	app.mu.Lock()
	vol := app.core.player.Volume
	app.mu.Unlock()
	if vol < 0.54 || vol > 0.56 {
		t.Fatalf("expected volume 0.55 after '+', got %.2f", vol)
	}

	// Global volume compensation up (.) and down (,)
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyPeriod}) {
		t.Fatal("expected '.' to adjust global comp_db")
	}
	app.mu.Lock()
	comp := app.core.compDB
	toast := app.toast.text
	app.mu.Unlock()
	if comp != 1 || toast != "全局音量补偿 +1 dB" {
		t.Fatalf("comp_up got comp=%.1f toast=%q", comp, toast)
	}

	// Per-song volume compensation down (;)
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySemicolon}) {
		t.Fatal("expected ';' to adjust song_comp_db")
	}
	app.mu.Lock()
	scomp := app.core.songCompDB
	toast = app.toast.text
	app.mu.Unlock()
	if scomp != -1 || toast != "单曲音量补偿 -1 dB" {
		t.Fatalf("song_comp_down got scomp=%.1f toast=%q", scomp, toast)
	}

	// Seek forward 5s (v) and back 5s (X = Shift+x)
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyV}) {
		t.Fatal("expected 'v' to seek +5s")
	}
	app.mu.Lock()
	posAfterFwd := app.core.player.PositionMS
	app.mu.Unlock()
	if posAfterFwd < 34500 || posAfterFwd > 36000 {
		t.Fatalf("expected ~35000ms after seek +5s, got %d", posAfterFwd)
	}
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyX, Mods: ui.Shift}) {
		t.Fatal("expected 'X' to seek -5s")
	}
	app.mu.Lock()
	posAfterBack := app.core.player.PositionMS
	app.mu.Unlock()
	if posAfterBack < 29000 || posAfterBack > 31500 {
		t.Fatalf("expected ~30000ms after seek -5s, got %d", posAfterBack)
	}

	// Mute (m) toggles muted state, and key-repeat on mute must NOT toggle back!
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM}) {
		t.Fatal("expected 'm' to mute")
	}
	app.mu.Lock()
	muted1 := app.core.player.Muted
	app.mu.Unlock()
	if !muted1 {
		t.Fatal("expected Muted=true after 'm'")
	}
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyM, Repeat: true}) {
		t.Fatal("expected repeated 'm' to be consumed cleanly")
	}
	app.mu.Lock()
	muted2 := app.core.player.Muted
	app.mu.Unlock()
	if !muted2 {
		t.Fatal("key repeat on mute must not flip mute state")
	}

	// Play mode (p) cycles ordered -> list_loop
	if !app.handleKeyDown(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP}) {
		t.Fatal("expected 'p' to cycle play mode")
	}
	app.mu.Lock()
	mode := app.core.player.Mode
	app.mu.Unlock()
	if mode != "list_loop" {
		t.Fatalf("expected mode list_loop after 'p', got %q", mode)
	}
}

func TestKeymapChordOverridesAliasesDuplicatesAndNonASCII(t *testing.T) {
	// 1) User `next = ["shift+x"]` deterministically overrides default `seek_back_5` ("X")
	for i := 0; i < 20; i++ {
		km, err := ParsePetKeymap([]byte("[keys]\nnext = [\"shift+x\"]\n"))
		if err != nil {
			t.Fatalf("ParsePetKeymap(shift+x) failed: %v", err)
		}
		act, ok := km.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyX, Mods: ui.Shift})
		if !ok || act != ActionNext {
			t.Fatalf("iter %d: Shift+X matched (%q, %v), want (%q, true)", i, act, ok, ActionNext)
		}
		if got := km.Keys(ActionSeekBack5); len(got) != 0 {
			t.Fatalf("iter %d: default seek_back_5 should yield 'X', still has %v", i, got)
		}
	}

	// 2) Two user overrides colliding across shifted representations ("shift+x" vs "X") -> error
	if _, err := ParsePetKeymap([]byte("[keys]\nnext = [\"shift+x\"]\nprevious = [\"X\"]\n")); err == nil {
		t.Fatal("expected conflict error when two user actions bind shift+x and X")
	}

	// 3) Named-key alias canonicalization & collision detection
	if _, err := ParsePetKeymap([]byte("[keys]\nnext = [\"return\"]\nprevious = [\"enter\"]\n")); err == nil {
		t.Fatal("expected alias collision error for return vs enter")
	}
	km, err := ParsePetKeymap([]byte("[keys]\nnext = [\"return\", \"enter\", \"escape\", \"del\", \"ctrl+pageup\", \"ctrl+pagedown\"]\n"))
	if err != nil {
		t.Fatalf("ParsePetKeymap aliases failed: %v", err)
	}
	wantLabels := []string{"enter", "esc", "delete", "ctrl+pgup", "ctrl+pgdown"}
	gotLabels := km.Keys(ActionNext)
	if len(gotLabels) != len(wantLabels) {
		t.Fatalf("canonical labels = %v, want %v", gotLabels, wantLabels)
	}
	for i := range wantLabels {
		if gotLabels[i] != wantLabels[i] {
			t.Fatalf("canonical label[%d] = %q, want %q (all=%v)", i, gotLabels[i], wantLabels[i], gotLabels)
		}
	}

	// 4) Duplicate keys inside [keys] must be rejected
	if _, err := ParsePetKeymap([]byte("[keys]\nnext = [\"ctrl+n\"]\nnext = [\"ctrl+m\"]\n")); err == nil {
		t.Fatal("expected error for duplicate key inside [keys]")
	}

	// 5) Unmatchable non-ASCII runes must be rejected
	if _, err := ParsePetKeymap([]byte("[keys]\nnext = [\"中\"]\n")); err == nil {
		t.Fatal("expected error for non-ASCII key binding")
	}

	// 6) ReloadIfChanged detects same-mtime file size changes
	dir := t.TempDir()
	path := filepath.Join(dir, "keymap.toml")
	fixedTime := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	if err := os.WriteFile(path, []byte("[keys]\nnext = [\"ctrl+n\"]\n"), 0o600); err != nil {
		t.Fatalf("write initial keymap: %v", err)
	}
	_ = os.Chtimes(path, fixedTime, fixedTime)
	hot := LoadPetKeymap(path)
	if act, ok := hot.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyN, Mods: ui.Ctrl}); !ok || act != ActionNext {
		t.Fatalf("initial ctrl+n match = (%q, %v), want next", act, ok)
	}

	// Rewrite with different size but identical mtime
	if err := os.WriteFile(path, []byte("[keys]\nnext = [\"ctrl+n\", \"ctrl+k\"]\n"), 0o600); err != nil {
		t.Fatalf("rewrite keymap: %v", err)
	}
	_ = os.Chtimes(path, fixedTime, fixedTime)
	hot.lastChecked = time.Time{}
	hot.ReloadIfChanged()
	if act, ok := hot.Match(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyK, Mods: ui.Ctrl}); !ok || act != ActionNext {
		t.Fatalf("same-mtime size-changed reload did not pick up ctrl+k: (%q, %v)", act, ok)
	}
}
