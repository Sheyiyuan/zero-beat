package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// PetAction mirrors Zero TUI's stable keymap action IDs (core/keymap/keymap.go)
// for current-track playback and audio controls.
type PetAction string

const (
	ActionPlayPause    PetAction = "play_pause"
	ActionNext         PetAction = "next"
	ActionPrevious     PetAction = "previous"
	ActionRestart      PetAction = "restart"
	ActionSeekBack1    PetAction = "seek_back_1"
	ActionSeekBack5    PetAction = "seek_back_5"
	ActionSeekFwd5     PetAction = "seek_forward_5"
	ActionSeekFwd10    PetAction = "seek_forward_10"
	ActionVolumeDown   PetAction = "volume_down"
	ActionVolumeUp     PetAction = "volume_up"
	ActionCompDown     PetAction = "comp_down"
	ActionCompUp       PetAction = "comp_up"
	ActionSongCompDown PetAction = "song_comp_down"
	ActionSongCompUp   PetAction = "song_comp_up"
	ActionMode         PetAction = "mode"
	ActionMute         PetAction = "mute"
	ActionLikeTrack    PetAction = "like_track"
	ActionFMTrash      PetAction = "fm_trash"
)

// petSupportedActions lists the subset of TUI actions executed by the desktop pet.
var petSupportedActions = map[PetAction]bool{
	ActionPlayPause:    true,
	ActionNext:         true,
	ActionPrevious:     true,
	ActionRestart:      true,
	ActionSeekBack1:    true,
	ActionSeekBack5:    true,
	ActionSeekFwd5:     true,
	ActionSeekFwd10:    true,
	ActionVolumeDown:   true,
	ActionVolumeUp:     true,
	ActionCompDown:     true,
	ActionCompUp:       true,
	ActionSongCompDown: true,
	ActionSongCompUp:   true,
	ActionMode:         true,
	ActionMute:         true,
	ActionLikeTrack:    true,
	ActionFMTrash:      true,
}

// allowRepeat reports whether holding the key should auto-repeat the action.
func (a PetAction) allowRepeat() bool {
	switch a {
	case ActionVolumeDown, ActionVolumeUp,
		ActionCompDown, ActionCompUp,
		ActionSongCompDown, ActionSongCompUp,
		ActionSeekBack1, ActionSeekBack5, ActionSeekFwd5, ActionSeekFwd10:
		return true
	default:
		return false
	}
}

// tuiDefaultKeys matches core/keymap/keymap.go Defaults verbatim so user overrides in
// ~/.config/zero-beat/keymap.toml follow identical ADR-0012 conflict precedence.
var tuiDefaultKeys = map[string][]string{
	"quit":              {"q", "Q"},
	"help_popup":        {"H"},
	"help_page":         {},
	"login":             {"L"},
	"local_search":      {"/"},
	"search":            {"?"},
	"queue_view":        {"c"},
	"lyrics_view":       {"T", "ctrl+l"},
	"comments":          {"i"},
	"related":           {"I"},
	"profiles":          {"u"},
	"comment_author":    {"O"},
	"play_pause":        {"space"},
	"next":              {"]"},
	"previous":          {"["},
	"restart":           {"home"},
	"seek_back_1":       {"x"},
	"seek_back_5":       {"X"},
	"seek_forward_5":    {"v"},
	"seek_forward_10":   {"V"},
	"volume_down":       {"-"},
	"volume_up":         {"+", "="},
	"comp_down":         {","},
	"comp_up":           {"."},
	"song_comp_down":    {";"},
	"song_comp_up":      {"'"},
	"mode":              {"p"},
	"mute":              {"m"},
	"quality":           {"y"},
	"sleep":             {"t"},
	"offset_down":       {"<"},
	"offset_up":         {">"},
	"offset_reset":      {"0"},
	"up":                {"up", "k"},
	"down":              {"down", "j"},
	"left":              {"left", "h"},
	"right":             {"right", "l"},
	"top":               {"g"},
	"bottom":            {"G"},
	"page_up":           {"ctrl+u", "pgup"},
	"page_down":         {"ctrl+d", "pgdown"},
	"play_selected":     {"n"},
	"select":            {"z", "ctrl+space"},
	"select_all":        {"ctrl+a"},
	"download":          {"w"},
	"download_selected": {"W"},
	"add_playlist":      {"a"},
	"merge_playlist":    {"S"},
	"enqueue":           {"E", "A"},
	"play_next":         {"e"},
	"remove":            {"d", `\`},
	"delete":            {"D"},
	"rename":            {"R"},
	"new":               {"N"},
	"folders":           {"f"},
	"downloads":         {"F"},
	"mix_edit":          {"M"},
	"edit_clip":         {"C"},
	"bind_lyrics":       {"B"},
	"clip_set_start":    {"{"},
	"clip_set_end":      {"}"},
	"clip_clear":        {"ctrl+r"},
	"unlock":            {"U"},
	"refresh":           {"r"},
	"queue_up":          {"K"},
	"queue_down":        {"J"},
	"source":            {"s"},
	"login_image":       {"o"},
	"logout":            {"ctrl+w"},
	"back":              {"b"},
	"sync":              {"ctrl+s"},
	"video_parts":       {"P"},
	"edit_alias":        {"f2"},
	"open_source":       {"ctrl+o"},
	"discover":          {},
	"library_view":      {},
	"manage_playlist":   {"ctrl+e", "Z"},
	"like_track":        {"*"},
	"fm_trash":          {"!"},
}

type keyChord struct {
	mods ui.Modifiers
	key  ui.Key
}

// PetKeymap compiles TUI keymap.toml (or built-in defaults) into an O(1) lookup table
// matching mygo/ui InputKeyDown events (including shifted punctuation like +, *, !).
type PetKeymap struct {
	path        string
	modTime     time.Time
	fileSize    int64
	fileExists  bool
	lastChecked time.Time
	byChord     map[keyChord]PetAction
	labels      map[PetAction][]string
}

// DefaultKeymapPath resolves ~/.config/zero-beat/keymap.toml alongside pet.json.
func DefaultKeymapPath(cfgPath string) string {
	if strings.TrimSpace(cfgPath) != "" {
		return filepath.Join(filepath.Dir(cfgPath), "keymap.toml")
	}
	return filepath.Join(filepath.Dir(ConfigPath()), "keymap.toml")
}

// DefaultPetKeymap returns compiled built-in TUI default playback shortcuts.
func DefaultPetKeymap() *PetKeymap {
	km, err := compilePetKeymap(nil)
	if err != nil {
		panic("pet keymap: default compilation failed: " + err.Error())
	}
	return km
}

// LoadPetKeymap loads keymap.toml from path, falling back to TUI defaults if the file
// is missing or invalid (matching TUI behavior).
func LoadPetKeymap(path string) *PetKeymap {
	km := &PetKeymap{
		path:        path,
		lastChecked: time.Now(),
	}
	km.reloadNow()
	return km
}

// ReloadIfChanged hot-reloads keymap.toml when its mtime or existence changes.
func (k *PetKeymap) ReloadIfChanged() {
	if k == nil || k.path == "" {
		return
	}
	now := time.Now()
	if now.Sub(k.lastChecked) < 1500*time.Millisecond {
		return
	}
	k.lastChecked = now
	fi, err := os.Stat(k.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && k.fileExists {
			k.reloadNow()
		}
		return
	}
	if !k.fileExists || !fi.ModTime().Equal(k.modTime) || fi.Size() != k.fileSize {
		k.reloadNow()
	}
}

func (k *PetKeymap) reloadNow() {
	if k.path == "" {
		def := DefaultPetKeymap()
		k.byChord = def.byChord
		k.labels = def.labels
		k.fileExists = false
		k.modTime = time.Time{}
		k.fileSize = 0
		return
	}
	fi, err := os.Stat(k.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("pet: stat keymap %s: %v (using defaults)", k.path, err)
		}
		def := DefaultPetKeymap()
		k.byChord = def.byChord
		k.labels = def.labels
		k.fileExists = false
		k.modTime = time.Time{}
		k.fileSize = 0
		return
	}
	raw, err := os.ReadFile(k.path)
	if err != nil {
		log.Printf("pet: read keymap %s: %v (using defaults)", k.path, err)
		def := DefaultPetKeymap()
		k.byChord = def.byChord
		k.labels = def.labels
		return
	}
	compiled, err := ParsePetKeymap(raw)
	if err != nil {
		log.Printf("pet: invalid keymap %s: %v (falling back to defaults)", k.path, err)
		def := DefaultPetKeymap()
		k.byChord = def.byChord
		k.labels = def.labels
		k.fileExists = true
		k.modTime = fi.ModTime()
		k.fileSize = fi.Size()
		return
	}
	k.byChord = compiled.byChord
	k.labels = compiled.labels
	k.fileExists = true
	k.modTime = fi.ModTime()
	k.fileSize = fi.Size()
}

// ParsePetKeymap parses raw keymap.toml bytes and compiles the effective pet shortcuts.
func ParsePetKeymap(raw []byte) (*PetKeymap, error) {
	overrides, err := parseKeymapTOML(string(raw))
	if err != nil {
		return nil, err
	}
	return compilePetKeymap(overrides)
}

// Match returns the bound PetAction for an ui.InputKeyDown event.
func (k *PetKeymap) Match(ev ui.InputEvent) (PetAction, bool) {
	if k == nil || ev.Kind != ui.InputKeyDown {
		return "", false
	}
	key := ev.Key
	if key == ui.KeyUnknown {
		key = ev.PhysicalKey
	}
	if key == ui.KeyUnknown {
		return "", false
	}
	mods := ev.Mods & (ui.Shift | ui.Ctrl | ui.Alt | ui.Super)
	act, ok := k.byChord[keyChord{mods: mods, key: key}]
	return act, ok
}

// Keys returns the display labels for a pet action.
func (k *PetKeymap) Keys(a PetAction) []string {
	if k == nil {
		return nil
	}
	return append([]string(nil), k.labels[a]...)
}

func compilePetKeymap(overrides map[string][]string) (*PetKeymap, error) {
	merged := make(map[string][]string, len(tuiDefaultKeys))
	for act, keys := range tuiDefaultKeys {
		merged[act] = append([]string(nil), keys...)
	}
	overridden := make(map[string]bool, len(overrides))
	for act, keys := range overrides {
		if _, known := tuiDefaultKeys[act]; !known {
			return nil, fmt.Errorf("未知动作 %q", act)
		}
		merged[act] = append([]string(nil), keys...)
		overridden[act] = true
	}

	// Process user-overridden actions first so user priority is deterministic (ADR-0012).
	ordered := make([]string, 0, len(merged))
	for act := range merged {
		ordered = append(ordered, act)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if oi, oj := overridden[ordered[i]], overridden[ordered[j]]; oi != oj {
			return oi
		}
		return ordered[i] < ordered[j]
	})

	type entry struct {
		action  string
		display string
		chord   keyChord
	}
	usedDisplay := make(map[string]string, 128)
	usedChord := make(map[keyChord]string, 128)
	resolved := make(map[string][]entry, len(merged))

	removeMatching := func(act, disp string, chord keyChord) {
		list := resolved[act]
		kept := list[:0]
		for _, e := range list {
			if e.display == disp || (chord.key != ui.KeyUnknown && e.chord == chord) {
				if usedDisplay[e.display] == act {
					delete(usedDisplay, e.display)
				}
				if e.chord.key != ui.KeyUnknown && usedChord[e.chord] == act {
					delete(usedChord, e.chord)
				}
				continue
			}
			kept = append(kept, e)
		}
		resolved[act] = kept
	}

	for _, act := range ordered {
		seenDisplay := make(map[string]bool)
		seenChord := make(map[keyChord]bool)
		for _, raw := range merged[act] {
			disp, chord, err := parseTUIKeyBinding(raw)
			if err != nil {
				return nil, fmt.Errorf("动作 %s 的按键 %q: %w", act, raw, err)
			}
			if seenDisplay[disp] || (chord.key != ui.KeyUnknown && seenChord[chord]) {
				continue
			}
			seenDisplay[disp] = true
			if chord.key != ui.KeyUnknown {
				seenChord[chord] = true
			}

			var conflicts []string
			if prev, taken := usedDisplay[disp]; taken && prev != act {
				conflicts = append(conflicts, prev)
			}
			if chord.key != ui.KeyUnknown {
				if prev, taken := usedChord[chord]; taken && prev != act {
					if len(conflicts) == 0 || conflicts[0] != prev {
						conflicts = append(conflicts, prev)
					}
				}
			}

			yielded := false
			curOver := overridden[act]
			for _, prev := range conflicts {
				prevOver := overridden[prev]
				switch {
				case curOver && !prevOver:
					removeMatching(prev, disp, chord)
				case !curOver && prevOver:
					// Default yields to user override.
					yielded = true
				default:
					return nil, fmt.Errorf("按键 %q 同时绑定到 %s 和 %s", disp, prev, act)
				}
			}
			if yielded {
				continue
			}

			usedDisplay[disp] = act
			if chord.key != ui.KeyUnknown {
				usedChord[chord] = act
			}
			resolved[act] = append(resolved[act], entry{action: act, display: disp, chord: chord})
		}
	}

	km := &PetKeymap{
		byChord: make(map[keyChord]PetAction, 32),
		labels:  make(map[PetAction][]string, len(petSupportedActions)),
	}
	for _, actName := range ordered {
		act := PetAction(actName)
		if !petSupportedActions[act] {
			continue
		}
		for _, e := range resolved[actName] {
			km.labels[act] = append(km.labels[act], e.display)
			if e.chord.key != ui.KeyUnknown {
				km.byChord[e.chord] = act
			}
		}
	}
	return km, nil
}

// parseTUIKeyBinding translates a TUI keymap.toml key spec (e.g. "space", "]", "+", "X",
// "ctrl+l", "home", "*", "!") into its canonical display string and mygo/ui keyChord.
func parseTUIKeyBinding(raw string) (string, keyChord, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", keyChord{}, errors.New("按键不能为空")
	}
	if raw == " " {
		return "space", keyChord{key: ui.KeySpace}, nil
	}
	if raw == "+" {
		return "+", keyChord{mods: ui.Shift, key: ui.KeyEqual}, nil
	}

	parts := strings.Split(raw, "+")
	base := strings.TrimSpace(parts[len(parts)-1])
	var mods ui.Modifiers
	for _, p := range parts[:len(parts)-1] {
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			mods |= ui.Ctrl
		case "alt", "meta":
			mods |= ui.Alt
		case "shift":
			mods |= ui.Shift
		case "super", "cmd":
			mods |= ui.Super
		default:
			return "", keyChord{}, fmt.Errorf("未知修饰键 %q", p)
		}
	}
	if base == "" {
		return "", keyChord{}, errors.New("缺少基础按键")
	}

	formatDisplay := func(b string) string {
		d := b
		if mods&ui.Ctrl != 0 {
			d = "ctrl+" + d
		}
		if mods&ui.Alt != 0 {
			d = "alt+" + d
		}
		if mods&ui.Shift != 0 {
			d = "shift+" + d
		}
		if mods&ui.Super != 0 {
			d = "super+" + d
		}
		return d
	}

	if nk, canon, ok := namedUIKey(base); ok {
		dispBase := canon
		if mods == 0 {
			switch nk {
			case ui.KeyUp:
				dispBase = "↑"
			case ui.KeyDown:
				dispBase = "↓"
			case ui.KeyLeft:
				dispBase = "←"
			case ui.KeyRight:
				dispBase = "→"
			case ui.KeyPageUp:
				dispBase = "PgUp"
			case ui.KeyPageDown:
				dispBase = "PgDn"
			}
		}
		return formatDisplay(dispBase), keyChord{mods: mods, key: nk}, nil
	}

	runes := []rune(base)
	if len(runes) != 1 {
		return "", keyChord{}, fmt.Errorf("只支持单键或命名键，收到 %q", base)
	}
	r := runes[0]
	k, implicitShift := runeToUIKey(r)
	if k == ui.KeyUnknown {
		return "", keyChord{}, fmt.Errorf("不支持的按键 %q", base)
	}
	disp := formatDisplay(base)
	if implicitShift {
		mods |= ui.Shift
	}
	return disp, keyChord{mods: mods, key: k}, nil
}

func namedUIKey(s string) (ui.Key, string, bool) {
	switch strings.ToLower(s) {
	case "space":
		return ui.KeySpace, "space", true
	case "enter", "return":
		return ui.KeyEnter, "enter", true
	case "tab":
		return ui.KeyTab, "tab", true
	case "esc", "escape":
		return ui.KeyEscape, "esc", true
	case "backspace":
		return ui.KeyBackspace, "backspace", true
	case "delete", "del":
		return ui.KeyDelete, "delete", true
	case "up":
		return ui.KeyUp, "up", true
	case "down":
		return ui.KeyDown, "down", true
	case "left":
		return ui.KeyLeft, "left", true
	case "right":
		return ui.KeyRight, "right", true
	case "pgup", "pageup":
		return ui.KeyPageUp, "pgup", true
	case "pgdown", "pagedown":
		return ui.KeyPageDown, "pgdown", true
	case "home":
		return ui.KeyHome, "home", true
	case "end":
		return ui.KeyEnd, "end", true
	case "f1":
		return ui.KeyF1, "f1", true
	case "f2":
		return ui.KeyF2, "f2", true
	case "f3":
		return ui.KeyF3, "f3", true
	case "f4":
		return ui.KeyF4, "f4", true
	case "f5":
		return ui.KeyF5, "f5", true
	case "f6":
		return ui.KeyF6, "f6", true
	case "f7":
		return ui.KeyF7, "f7", true
	case "f8":
		return ui.KeyF8, "f8", true
	case "f9":
		return ui.KeyF9, "f9", true
	case "f10":
		return ui.KeyF10, "f10", true
	case "f11":
		return ui.KeyF11, "f11", true
	case "f12":
		return ui.KeyF12, "f12", true
	}
	return ui.KeyUnknown, "", false
}

func runeToUIKey(r rune) (ui.Key, bool) {
	switch {
	case r >= 'a' && r <= 'z':
		return ui.KeyA + ui.Key(r-'a'), false
	case r >= 'A' && r <= 'Z':
		return ui.KeyA + ui.Key(r-'A'), true
	case r >= '0' && r <= '9':
		return ui.Key0 + ui.Key(r-'0'), false
	}
	switch r {
	case '-':
		return ui.KeyMinus, false
	case '=':
		return ui.KeyEqual, false
	case ',':
		return ui.KeyComma, false
	case '.':
		return ui.KeyPeriod, false
	case '/':
		return ui.KeySlash, false
	case ';':
		return ui.KeySemicolon, false
	case '\'':
		return ui.KeyQuote, false
	case '[':
		return ui.KeyBracketLeft, false
	case ']':
		return ui.KeyBracketRight, false
	case '\\':
		return ui.KeyBackslash, false
	case '`':
		return ui.KeyBackquote, false
	case ' ':
		return ui.KeySpace, false
	// Shifted ANSI US punctuation (arrives as KeyUnknown + PhysicalKey + Shift in mygo Linux)
	case '_':
		return ui.KeyMinus, true
	case '+':
		return ui.KeyEqual, true
	case '!':
		return ui.Key1, true
	case '@':
		return ui.Key2, true
	case '#':
		return ui.Key3, true
	case '$':
		return ui.Key4, true
	case '%':
		return ui.Key5, true
	case '^':
		return ui.Key6, true
	case '&':
		return ui.Key7, true
	case '*':
		return ui.Key8, true
	case '(':
		return ui.Key9, true
	case ')':
		return ui.Key0, true
	case '<':
		return ui.KeyComma, true
	case '>':
		return ui.KeyPeriod, true
	case '?':
		return ui.KeySlash, true
	case ':':
		return ui.KeySemicolon, true
	case '"':
		return ui.KeyQuote, true
	case '{':
		return ui.KeyBracketLeft, true
	case '}':
		return ui.KeyBracketRight, true
	case '|':
		return ui.KeyBackslash, true
	case '~':
		return ui.KeyBackquote, true
	}
	return ui.KeyUnknown, false
}

// parseKeymapTOML is a strict, zero-dependency parser for Zero Beat's keymap.toml format:
//
//	[keys]
//	play_pause = ["space"]
//	next       = ["]"]
//	previous   = []
func parseKeymapTOML(src string) (map[string][]string, error) {
	out := make(map[string][]string)
	inKeys := false
	i := 0
	n := len(src)

	skipWSAndComments := func() {
		for i < n {
			c := src[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				i++
				continue
			}
			if c == '#' {
				for i < n && src[i] != '\n' {
					i++
				}
				continue
			}
			break
		}
	}

	readString := func() (string, error) {
		if i >= n {
			return "", errors.New("意外到达文件末尾")
		}
		quote := src[i]
		if quote == '\'' {
			i++
			start := i
			for i < n && src[i] != '\'' && src[i] != '\n' {
				i++
			}
			if i >= n || src[i] != '\'' {
				return "", errors.New("未闭合的单引号字符串")
			}
			s := src[start:i]
			i++
			return s, nil
		}
		if quote == '"' {
			start := i
			i++
			for i < n {
				if src[i] == '\\' {
					i += 2
					continue
				}
				if src[i] == '"' {
					i++
					unq, err := strconv.Unquote(src[start:i])
					if err != nil {
						return "", fmt.Errorf("无效转义字符串: %w", err)
					}
					return unq, nil
				}
				if src[i] == '\n' {
					break
				}
				i++
			}
			return "", errors.New("未闭合的双引号字符串")
		}
		return "", fmt.Errorf("期望字符串，收到 %q", src[i])
	}

	for {
		skipWSAndComments()
		if i >= n {
			break
		}
		if src[i] == '[' {
			i++
			start := i
			for i < n && src[i] != ']' && src[i] != '\n' {
				i++
			}
			if i >= n || src[i] != ']' {
				return nil, errors.New("未闭合的 TOML 节头")
			}
			section := strings.TrimSpace(src[start:i])
			i++
			if section != "keys" {
				return nil, fmt.Errorf("快捷键配置包含未知节 [%s]", section)
			}
			inKeys = true
			continue
		}
		if !inKeys {
			return nil, errors.New("快捷键配置包含 [keys] 之外的未知字段")
		}
		// Read key identifier (bare or quoted)
		var keyName string
		if src[i] == '"' || src[i] == '\'' {
			var err error
			keyName, err = readString()
			if err != nil {
				return nil, err
			}
		} else {
			start := i
			for i < n && (src[i] == '_' || src[i] == '-' || (src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z') || (src[i] >= '0' && src[i] <= '9')) {
				i++
			}
			keyName = src[start:i]
			if keyName == "" {
				return nil, fmt.Errorf("无效键名字符 %q", src[i])
			}
		}
		for i < n && (src[i] == ' ' || src[i] == '\t') {
			i++
		}
		if i >= n || src[i] != '=' {
			return nil, fmt.Errorf("键 %q 后缺少 '='", keyName)
		}
		i++
		for i < n && (src[i] == ' ' || src[i] == '\t') {
			i++
		}
		if i >= n || src[i] != '[' {
			return nil, fmt.Errorf("键 %q 的值必须是字符串数组", keyName)
		}
		i++
		vals := []string{}
		for {
			skipWSAndComments()
			if i >= n {
				return nil, fmt.Errorf("键 %q 的数组未闭合", keyName)
			}
			if src[i] == ']' {
				i++
				break
			}
			s, err := readString()
			if err != nil {
				return nil, fmt.Errorf("键 %q: %w", keyName, err)
			}
			vals = append(vals, s)
			skipWSAndComments()
			if i < n && src[i] == ',' {
				i++
				continue
			}
			if i < n && src[i] == ']' {
				i++
				break
			}
			return nil, fmt.Errorf("键 %q 的数组项之间缺少逗号", keyName)
		}
		if _, exists := out[keyName]; exists {
			return nil, fmt.Errorf("快捷键配置重复定义键 %q", keyName)
		}
		out[keyName] = vals
	}
	return out, nil
}
