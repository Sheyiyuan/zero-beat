package keymap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func key(text string, code rune) Key {
	return Key{Text: text, Code: code}
}

func TestParseKey(t *testing.T) {
	cases := []struct {
		raw  string
		text string
		code rune
		mod  KeyMod
	}{
		{"space", " ", KeySpace, 0},
		{"enter", "", KeyEnter, 0},
		{"down", "", KeyDown, 0},
		{"pgdown", "", KeyPgDown, 0},
		{"ctrl+a", "", 'a', ModCtrl},
		{"ctrl+space", "", KeySpace, ModCtrl},
		{"+", "+", '+', 0},
		{"D", "D", 'D', 0},
		{"f2", "", KeyF2, 0},
		{"F2", "", KeyF2, 0},
		{"ctrl+o", "", 'o', ModCtrl},
		{"*", "*", '*', 0},
		{"!", "!", '!', 0},
	}
	for _, c := range cases {
		got, err := ParseKey(c.raw)
		if err != nil {
			t.Fatalf("%q 应能解析: %v", c.raw, err)
		}
		if got.Text != c.text || got.Code != c.code || got.Mod != c.mod {
			t.Fatalf("%q 解析结果不符: %+v", c.raw, got)
		}
	}
	if _, err := ParseKey("ctrl+"); err == nil {
		t.Fatal("缺少基础按键时应报错")
	}
}

func TestDefaultBindings(t *testing.T) {
	km := Default()
	if !km.Match(Profiles, key("u", 'u')) || km.Match(Profiles, key("U", 'U')) || km.Match(Profiles, Key{Code: 'u', Mod: ModCtrl}) {
		t.Fatal("主页应使用小写 u，不抢占 U 或 ctrl+u")
	}
	if !km.Match(Next, key("]", ']')) || km.Match(Next, key("n", 'n')) {
		t.Fatal("默认 next 应为 ]")
	}
	if !km.Match(Restart, Key{Code: KeyHome}) || km.Label(Restart) != "home" {
		t.Fatal("默认 restart 应为 home")
	}
	if !km.Match(OffsetReset, key("0", '0')) || km.Match(Restart, key("0", '0')) {
		t.Fatal("0 应保留给歌词偏移归零")
	}
	if !km.Match(PageUp, Key{Code: 'u', Mod: ModCtrl}) {
		t.Fatal("默认 page_up 应包含 ctrl+u")
	}
	if got := km.Label(Quit); got != "q / Q" {
		t.Fatalf("quit 标签不符: %q", got)
	}
	// 歌词：单键 T 为主，ctrl+l 备选。
	if !km.Match(LyricsView, key("T", 'T')) {
		t.Fatal("歌词应支持单键 T")
	}
	shiftT := Key{Code: 't', Text: "T"} // 真实终端里的 Shift+T
	if !km.Match(LyricsView, shiftT) {
		t.Fatal("真实 Shift+T 事件应命中歌词")
	}
	if !km.Match(LyricsView, Key{Code: 'l', Mod: ModCtrl}) {
		t.Fatal("歌词应保留 ctrl+l 备选")
	}
	if !km.Match(VideoParts, key("P", 'P')) || !km.Match(VideoParts, Key{Code: 'p', Text: "P"}) || km.Match(VideoParts, key("p", 'p')) {
		t.Fatal("video_parts 默认应为大写 P 且不抢占小写 p")
	}
	if !km.Match(EditAlias, Key{Code: KeyF2}) || km.Label(EditAlias) != "f2" {
		t.Fatalf("edit_alias 默认应为 f2，实际 label=%q", km.Label(EditAlias))
	}
	if !km.Match(OpenSource, Key{Code: 'o', Mod: ModCtrl}) || km.Match(OpenSource, key("o", 'o')) || km.Match(OpenSource, key("O", 'O')) {
		t.Fatal("open_source 默认应为 ctrl+o 且不抢占 o / O")
	}
	if len(km.Keys(Discover)) != 0 || len(km.Keys(LibraryView)) != 0 {
		t.Fatalf("discover 与 library_view 默认应无裸键: discover=%v library_view=%v", km.Keys(Discover), km.Keys(LibraryView))
	}
	if !km.Match(ManagePlaylist, Key{Code: 'e', Mod: ModCtrl}) ||
		!km.Match(ManagePlaylist, key("Z", 'Z')) ||
		!km.Match(ManagePlaylist, Key{Code: 'z', Text: "Z"}) ||
		km.Match(ManagePlaylist, key("z", 'z')) ||
		km.Match(ManagePlaylist, key("e", 'e')) {
		t.Fatal("manage_playlist 默认应为 ctrl+e / Z 且不抢占 z / e")
	}
	if !km.Match(LikeTrack, key("*", '*')) || !km.Match(LikeTrack, Key{Code: '8', Text: "*"}) || km.Label(LikeTrack) != "*" {
		t.Fatalf("like_track 默认应为 *，实际 label=%q", km.Label(LikeTrack))
	}
	if !km.Match(FMTrash, key("!", '!')) || !km.Match(FMTrash, Key{Code: '1', Text: "!"}) || km.Label(FMTrash) != "!" {
		t.Fatalf("fm_trash 默认应为 !，实际 label=%q", km.Label(FMTrash))
	}
}

func TestCustomDiscoverAndLibraryView(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keymap.toml")
	if err := os.WriteFile(path, []byte(`[keys]
discover = ["3"]
library_view = ["1"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	km, warnings, err := LoadWithWarnings(path)
	if err != nil {
		t.Fatalf("自定义 discover/library_view 失败: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("不应产生冲突告警: %v", warnings)
	}
	if !km.Match(Discover, key("3", '3')) || !km.Match(LibraryView, key("1", '1')) {
		t.Fatal("自定义 discover / library_view 未生效")
	}
}

func TestLoadOverrideAndDisable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keymap.toml")
	if err := os.WriteFile(path, []byte(`[keys]
next = ["z"]
previous = []
`), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := Load(path)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if !km.Match(Next, key("z", 'z')) || km.Match(Next, key("]", ']')) {
		t.Fatal("next 覆盖未生效")
	}
	if len(km.Keys(Previous)) != 0 {
		t.Fatalf("空数组应禁用动作: %v", km.Keys(Previous))
	}
}

func TestLoadRejectsConflictAndUnknown(t *testing.T) {
	dir := t.TempDir()
	// 两份用户自定义动作抢同一个键：整份拒绝（方案 B）。
	conflict := filepath.Join(dir, "conflict.toml")
	_ = os.WriteFile(conflict, []byte(`[keys]
next = ["p"]
mode = ["p"]
`), 0o600)
	if _, err := Load(conflict); err == nil {
		t.Fatal("两个自定义动作抢同一个键应报错")
	}
	unknown := filepath.Join(dir, "unknown.toml")
	_ = os.WriteFile(unknown, []byte(`[keys]
not_an_action = ["x"]
`), 0o600)
	if _, err := Load(unknown); err == nil {
		t.Fatal("未知动作应报错")
	}
}

func TestExampleTOMLRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keymap.toml")
	if err := os.WriteFile(path, []byte(ExampleTOML()), 0o600); err != nil {
		t.Fatal(err)
	}
	km, err := Load(path)
	if err != nil {
		t.Fatalf("示例配置应可加载: %v", err)
	}
	if !km.Match(Next, key("]", ']')) || !km.Match(LoginImage, key("o", 'o')) {
		t.Fatal("示例配置键位不符")
	}
}

func TestUpperCaseDoesNotMatchLowerCaseAction(t *testing.T) {
	km := Default()
	// 真实终端里的 Shift+C：Code 是小写 c，Text 是大写 C。
	upperC := Key{Code: 'c', Text: "C"}
	if km.Match(QueueView, upperC) {
		t.Fatal("大写 C 不应触发小写 c 的队列动作")
	}
	if !km.Match(EditClip, upperC) {
		t.Fatal("大写 C 应触发片段编辑")
	}
	lowerC := Key{Code: 'c', Text: "c"}
	if !km.Match(QueueView, lowerC) || km.Match(EditClip, lowerC) {
		t.Fatal("小写 c 应触发队列，不应触发片段编辑")
	}
	if km.Match(Previous, Key{Code: '[', Text: "{"}) || !km.Match(ClipSetStart, Key{Code: '[', Text: "{"}) {
		t.Fatal("Shift+[ 应触发设起点，不应触发上一首")
	}
}

// TestUserOverrideWinsOverDefault 验证方案 B：用户绑定优先，
// 被抢走按键的默认绑定禁用并产生一条 warning，而不是整份回退。
func TestUserOverrideWinsOverDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "keymap.toml")
	if err := os.WriteFile(path, []byte(`[keys]
next = ["p"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	km, warnings, err := LoadWithWarnings(path)
	if err != nil {
		t.Fatalf("用户覆盖与默认冲突不应整份失败: %v", err)
	}
	if !km.Match(Next, key("p", 'p')) {
		t.Fatal("用户绑定 next=p 应生效")
	}
	if km.Match(Mode, key("p", 'p')) {
		t.Fatal("被抢走按键的默认 mode=p 应被禁用")
	}
	if len(km.Keys(Mode)) != 0 {
		t.Fatalf("mode 的 p 应被移除，剩余 %v", km.Keys(Mode))
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "mode") || !strings.Contains(warnings[0], "next") {
		t.Fatalf("应产生一条指向 mode 与 next 的降级提示，实际 %v", warnings)
	}
}

// TestOldInitConfigStillLoads 验证 v0.4.1 用 keymap --init 生成的旧配置
// 在新默认键位（恢复 j/k/h/l、歌词改 ctrl+l）下仍能整份加载。
func TestOldInitConfigStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.toml")
	old := `[keys]
up = ["up", "k"]
down = ["down", "j"]
left = ["left", "h"]
right = ["right", "l"]
logout = ["ctrl+w"]
play_pause = ["space"]
`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	km, warnings, err := LoadWithWarnings(path)
	if err != nil {
		t.Fatalf("旧配置应可加载: %v", err)
	}
	if !km.Match(Right, key("l", 'l')) {
		t.Fatal("旧配置 right=l 应保留")
	}
	if !km.Match(LyricsView, Key{Code: 'l', Mod: ModCtrl}) {
		t.Fatal("歌词应使用新的默认 ctrl+l")
	}
	if len(warnings) != 0 {
		t.Fatalf("本用例不应有降级提示: %v", warnings)
	}
}

// TestOldConfigLogoutConflictsWithNewDownloadKey 验证旧配置把 logout 绑在 W、
// 且没写 download_selected 时，用户绑定优先、默认 W 下载被禁用并提示。
func TestOldConfigLogoutConflictsWithNewDownloadKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old-logout.toml")
	if err := os.WriteFile(path, []byte(`[keys]
logout = ["W"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	km, warnings, err := LoadWithWarnings(path)
	if err != nil {
		t.Fatalf("旧 logout=W 不应让整份配置失败: %v", err)
	}
	if !km.Match(Logout, key("W", 'W')) {
		t.Fatal("用户 logout=W 应生效")
	}
	if km.Match(DownloadSelected, key("W", 'W')) {
		t.Fatal("被占用的默认 download_selected=W 应禁用")
	}
	if len(warnings) == 0 {
		t.Fatal("应提示 download_selected 的默认键被占用")
	}
}
