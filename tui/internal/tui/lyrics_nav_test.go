package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

// lyricFocusModel 构造 40 句歌词、正在播放第 21 句（idx=20）的歌词页模型。
func lyricFocusModel() *Model {
	m := fixtureModel()
	m.view = viewLyrics
	m.lyricLoaded = true
	m.lyricLines = make([]lyrics.Line, 0, 40)
	for i := 0; i < 40; i++ {
		m.lyricLines = append(m.lyricLines, lyrics.Line{StartMS: i * 1000, Text: fmt.Sprintf("第 %d 句", i+1)})
	}
	m.lyricIdx = 20
	m.followLyricLine()
	return m
}

func lyricStart(m *Model) int {
	_, start := m.lyricWindow(m.bodyHeight())
	return start
}

// TestLyricsFollowCentersPlayingLine 跟随态：焦点行居中，中间就是正在播放的那句。
func TestLyricsFollowCentersPlayingLine(t *testing.T) {
	m := lyricFocusModel()
	start := lyricStart(m)
	if want := 20 - m.bodyHeight()/2; start != want {
		t.Fatalf("跟随态应把播放行居中，start=%d 期望 %d", start, want)
	}
	if got := m.lyricFocusLine(); got != 20 {
		t.Fatalf("跟随态焦点应为播放行 20，实际 %d", got)
	}
}

// TestLyricsArrowMovesFocusAndKeepsCenter 浏览态：↓/↑ 移动焦点一行，视口随之居中。
func TestLyricsArrowMovesFocusAndKeepsCenter(t *testing.T) {
	m := lyricFocusModel()
	before := lyricStart(m)

	updated, _ := m.Update(keyPress("", tea.KeyDown))
	m = updated.(*Model)
	if m.lyricFocus != 21 || m.lyricFollow {
		t.Fatalf("↓ 应把焦点移到 21 并进入浏览态，实际 focus=%d follow=%v", m.lyricFocus, m.lyricFollow)
	}
	if got := lyricStart(m); got != before+1 {
		t.Fatalf("视口应随焦点下移一行：%d -> %d", before, got)
	}
	updated, _ = m.Update(keyPress("", tea.KeyUp))
	m = updated.(*Model)
	if m.lyricFocus != 20 || lyricStart(m) != before {
		t.Fatalf("↑ 应回到原焦点与原视口：focus=%d start=%d", m.lyricFocus, lyricStart(m))
	}
}

// TestLyricsEnterSeeksFocusedLine Enter 跳到焦点行并恢复跟随。
func TestLyricsEnterSeeksFocusedLine(t *testing.T) {
	m := lyricFocusModel()
	updated, _ := m.Update(keyPress("", tea.KeyDown))
	m = updated.(*Model)
	updated, _ = m.Update(keyPress("", tea.KeyDown))
	m = updated.(*Model)
	if m.lyricFocus != 22 {
		t.Fatalf("焦点应为 22，实际 %d", m.lyricFocus)
	}
	updated, _ = m.Update(keyPress("", tea.KeyEnter))
	m = updated.(*Model)
	if m.position.Milliseconds() != 22000 {
		t.Fatalf("enter 应跳到第 22 句起点 22s，实际 %v", m.position)
	}
	if !m.lyricFollow {
		t.Fatal("跳转后应恢复跟随")
	}
}

// TestLyricsEscReturnsToPlayingLine esc 第一次回播放行，再按才返回曲库。
func TestLyricsEscReturnsToPlayingLine(t *testing.T) {
	m := lyricFocusModel()
	updated, _ := m.Update(keyPress("", tea.KeyDown))
	m = updated.(*Model)
	if !m.lyricBrowsing() {
		t.Fatal("↓ 后应进入浏览态")
	}
	updated, _ = m.Update(keyPress("", tea.KeyEscape))
	m = updated.(*Model)
	if m.view != viewLyrics {
		t.Fatalf("第一次 esc 应留在歌词页，实际 %v", viewNames[m.view])
	}
	if m.lyricBrowsing() || m.lyricFocus != m.lyricIdx {
		t.Fatalf("esc 应回到播放行，实际 focus=%d idx=%d", m.lyricFocus, m.lyricIdx)
	}
	updated, _ = m.Update(keyPress("", tea.KeyEscape))
	m = updated.(*Model)
	if m.view != viewLibrary {
		t.Fatalf("第二次 esc 应返回曲库，实际 %v", viewNames[m.view])
	}
}

// TestLyricsTopBottomAndClamp g/G 到首末句，移动不会越界。
func TestLyricsTopBottomAndClamp(t *testing.T) {
	m := lyricFocusModel()
	updated, _ := m.Update(keyPress("g", 'g'))
	m = updated.(*Model)
	if m.lyricFocus != 0 {
		t.Fatalf("g 应到首句，实际 %d", m.lyricFocus)
	}
	updated, _ = m.Update(keyPress("G", 'G'))
	m = updated.(*Model)
	if m.lyricFocus != len(m.lyricLines)-1 {
		t.Fatalf("G 应到末句，实际 %d", m.lyricFocus)
	}
	updated, _ = m.Update(keyPress("", tea.KeyDown))
	m = updated.(*Model)
	if m.lyricFocus != len(m.lyricLines)-1 {
		t.Fatalf("末句再按下应夹住，实际 %d", m.lyricFocus)
	}
}

// TestLyricsFocusUsesPlayBackground 浏览态：中央焦点行用播放行底色表示焦点，
// 正在播放行保留渐变 + ▶，不再用选中底色表示焦点。
func TestLyricsFocusUsesPlayBackground(t *testing.T) {
	m := lyricFocusModel()
	m.width, m.height = 100, 30
	updated, _ := m.Update(keyPress("", tea.KeyDown)) // 焦点 21，播放 20
	m = updated.(*Model)

	lines := strings.Split(m.View().Content, "\n")
	// 歌词页最后一行留给来源/偏移，正文高度比整页少一行。
	center := 2 + (m.bodyHeight()-1)/2
	focusLine := lines[center]
	if !strings.Contains(focusLine, bgSeq(zeroDark.playBg)) {
		t.Fatalf("焦点行应使用播放行底色：%q", focusLine)
	}
	if strings.Contains(focusLine, bgSeq(zeroDark.selBg)) {
		t.Fatalf("焦点行不应使用选中底色：%q", focusLine)
	}

	playingLine := lines[center-1]
	if !strings.Contains(ansi.Strip(playingLine), "▶") {
		t.Fatalf("正在播放行应有 ▶ 标记：%q", ansi.Strip(playingLine))
	}
	if strings.Contains(playingLine, bgSeq(zeroDark.playBg)) {
		t.Fatalf("正在播放行不应套焦点底色：%q", playingLine)
	}
}

func TestLyricsTranslationToggle(t *testing.T) {
	m := lyricFocusModel()
	m.width = 40
	m.lyricLines[20].Translation = "twenty-one"
	m.lyricLines[21].Translation = "twenty-two"
	m.Update(keyPress("", tea.KeyDown))
	center := 2 + (m.bodyHeight()-1)/2
	for _, step := range []struct {
		hidden bool
		notice string
		below  string
	}{
		{false, "", "twenty-two"},
		{true, "已隐藏歌词翻译", "第 23 句"},
		{false, "已显示歌词翻译", "twenty-two"},
	} {
		if step.notice != "" {
			m.Update(ctrlPress('t', ""))
		}
		lines := assertFrame(t, m.View().Content, m.width, m.height)
		if !strings.Contains(ansi.Strip(lines[center]), "第 22 句") || m.lyricFollow {
			t.Fatalf("切换翻译不应改变浏览焦点：%q", lines[center])
		}
		if !strings.Contains(ansi.Strip(lines[center+1]), step.below) {
			t.Fatalf("焦点下方应为 %q，实际 %q", step.below, lines[center+1])
		}
		if step.hidden && strings.Contains(strings.Join(lines, "\n"), "twenty-") {
			t.Fatal("隐藏时不应留下任何译文")
		}
		if !strings.Contains(ansi.Strip(lines[len(lines)-1]), step.notice) {
			t.Fatalf("窄屏底栏应显示 %q，实际 %q", step.notice, lines[len(lines)-1])
		}
	}
}

func TestLyricsTranslationUnavailable(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[0].Translation = "  "
	m.lyricLines[1].Translation = " 第 2 句 "
	m.Update(ctrlPress('t', ""))
	if m.note.text != "当前歌词没有翻译" || m.lyricHideTranslation {
		t.Fatalf("无有效译文应提示且不改变偏好：%+v", m.note)
	}
	m.lyricLines[0].Translation = "first"
	m.Update(ctrlPress('t', ""))
	if !m.lyricHideTranslation {
		t.Fatal("应识别视口外的翻译")
	}
}

// 只检查 Bubble Tea 发出的命令消息，不访问桌面或终端剪贴板。
func assertLyricCopy(t *testing.T, m *Model, want, notice string) {
	t.Helper()
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("DISPLAY", "")
	_, cmd := m.Update(keyPress("Y", 'y')) // 终端的 Shift+Y，不能被音质键 y 抢走。
	if cmd == nil {
		t.Fatal("复制没有返回剪贴板命令")
	}
	if got := cmd(); got != tea.SetClipboard(want)() {
		t.Fatalf("复制内容应为 %q，实际 %q", want, got)
	}
	if m.note.text != notice || len(m.lyricSelection) != 0 {
		t.Fatalf("复制后应提示 %q 并清空标记，实际 %q，%v", notice, m.note.text, m.lyricSelection)
	}
}

func TestLyricsCopyCurrentLine(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[20].Translation = "  twenty-one  "
	m.lyricLines[21].Translation = "twenty-two"
	assertLyricCopy(t, m, "第 21 句\ntwenty-one", "已复制当前句歌词")
	m.Update(keyPress("", tea.KeyDown))
	assertLyricCopy(t, m, "第 22 句\ntwenty-two", "已复制当前句歌词")
	m.Update(ctrlPress('t', ""))
	assertLyricCopy(t, m, "第 22 句", "已复制当前句歌词")
	if m.lyricFocus != 21 || m.lyricFollow {
		t.Fatal("复制后应保留手动浏览焦点")
	}
	m.Update(ctrlPress('t', ""))
	m.Update(keyPress("", tea.KeyDown))
	assertLyricCopy(t, m, "第 23 句", "已复制当前句歌词")
}

func TestLyricsSelectAndCopyInOrder(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[19].Translation = "twenty"
	m.lyricLines[20].Translation = "twenty-one"
	m.Update(keyPress("z", 'z'))
	if !strings.Contains(ansi.Strip(m.View().Content), "✓▶") {
		t.Fatal("正在播放的句子应同时显示勾选与播放标记")
	}
	m.Update(ctrlPress(tea.KeySpace, ""))
	if len(m.lyricSelection) != 0 {
		t.Fatal("ctrl+space 应取消 z 所做的标记")
	}
	m.Update(keyPress("", tea.KeyDown))
	m.Update(ctrlPress(tea.KeySpace, ""))
	m.Update(keyPress("", tea.KeyUp))
	m.Update(keyPress("", tea.KeyUp))
	m.Update(keyPress("z", 'z'))
	body := ansi.Strip(m.View().Content)
	if strings.Count(body, "✓") != 2 || !strings.Contains(body, "已选 2 句") {
		t.Fatalf("每句只应标记一次，并提示已选数量：\n%s", body)
	}
	m.Update(keyPress("", tea.KeyUp)) // 未选的焦点句不能被一起复制。
	assertLyricCopy(t, m, "第 20 句\ntwenty\n第 22 句", "已复制 2 句歌词")
	assertLyricCopy(t, m, "第 19 句", "已复制当前句歌词")

	m.Update(keyPress("", tea.KeyDown))
	m.Update(keyPress("z", 'z'))
	m.Update(keyPress("", tea.KeyDown))
	m.Update(keyPress("z", 'z'))
	m.Update(ctrlPress('t', ""))
	assertLyricCopy(t, m, "第 20 句\n第 21 句", "已复制 2 句歌词")
}

func TestLyricsEscClearsSelectionBeforeFocus(t *testing.T) {
	m := lyricFocusModel()
	m.Update(keyPress("", tea.KeyDown))
	m.Update(keyPress("z", 'z'))
	esc := keyPress("", tea.KeyEscape)
	m.Update(esc)
	if m.view != viewLyrics || len(m.lyricSelection) != 0 || m.lyricFocus != 21 || m.lyricFollow {
		t.Fatal("第一次 esc 只应清空标记")
	}
	m.Update(esc)
	if m.view != viewLyrics || !m.lyricFollow || m.lyricFocus != m.lyricIdx {
		t.Fatal("第二次 esc 应回到播放行")
	}
	m.Update(keyPress("z", 'z'))
	m.Update(esc)
	if m.view != viewLyrics || len(m.lyricSelection) != 0 {
		t.Fatal("跟随播放时 esc 也应优先清空标记")
	}
	m.Update(esc)
	if m.view != viewLibrary {
		t.Fatal("无标记且已在播放行时 esc 应返回曲库")
	}
}

func TestLyricsSelectionReset(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[20].Translation = "twenty-one"
	m.Update(ctrlPress('t', ""))
	m.Update(keyPress("z", 'z'))
	m.lyricGen = 1
	m.Update(lyricBindDoneMsg{songID: m.current.ID, cleared: true})
	if len(m.lyricSelection) != 0 {
		t.Fatal("切换歌词来源时应立即清空原标记")
	}
	m.Update(keyPress("z", 'z'))
	m.Update(lyricMsg{gen: 1, songID: m.current.ID})
	if !m.lyricSelection[20] {
		t.Fatal("过期的歌词响应不应影响当前标记")
	}
	m.Update(lyricMsg{gen: 2, songID: m.current.ID, lines: m.lyricLines})
	if len(m.lyricSelection) != 0 || !m.lyricHideTranslation {
		t.Fatal("重载歌词应清空标记并保留翻译偏好")
	}
	m.Update(keyPress("z", 'z'))
	m.Update(keyPress("]", ']'))
	if m.current == nil || m.current.ID != m.songs[1].ID || len(m.lyricSelection) != 0 || !m.lyricHideTranslation {
		t.Fatal("切歌时应立即清空标记并保留翻译偏好")
	}
}

func TestLyricsSelectionOnLocalAndDaemonTrackChanges(t *testing.T) {
	m := lyricFocusModel()
	m.Update(keyPress("z", 'z'))
	m.playLocalSongCmdAt(m.songs[1], 0, 0)
	if len(m.lyricSelection) != 0 || len(m.lyricLines) != 0 {
		t.Fatal("从下载页切歌后，缓冲期间不应保留旧歌词或标记")
	}

	m = lyricFocusModel()
	m.Update(keyPress("z", 'z'))
	m.onDaemonTrackChanged(&m.songs[0])
	if !m.lyricSelection[20] {
		t.Fatal("同曲目的状态同步不应清空标记")
	}
	m.onDaemonTrackChanged(&m.songs[1])
	if len(m.lyricSelection) != 0 || len(m.lyricLines) != 0 {
		t.Fatal("后台切歌后不应保留旧歌词或标记")
	}
}

func TestLyricsEmptyCannotSelectOrCopy(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines = nil
	m.Update(keyPress("z", 'z'))
	_, cmd := m.Update(keyPress("Y", 'Y'))
	if cmd != nil || len(m.lyricSelection) != 0 || m.note.text != "暂无可复制的歌词" {
		t.Fatal("无歌词时不能标记或覆盖剪贴板")
	}
}

func TestLyricsClickAndCopyAfterTranslationToggle(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[20].Translation = "twenty-one"
	m.Update(ctrlPress('t', ""))
	center := 2 + (m.bodyHeight()-1)/2
	m.Update(tea.MouseClickMsg{X: 50, Y: center + 1, Button: tea.MouseLeft})
	m.Update(keyPress("z", 'z'))
	assertLyricCopy(t, m, "第 22 句", "已复制 1 句歌词")
}

func TestLyricsShortcutsAndHelp(t *testing.T) {
	m := lyricFocusModel()
	m.lyricLines[20].Translation = "twenty-one"
	for _, hint := range []string{"z 标记", "Y 复制", "ctrl+t 翻译"} {
		if !strings.Contains(m.hintLine(), hint) {
			t.Fatalf("歌词页底栏缺少 %q", hint)
		}
	}
	m.Update(keyPress("H", 'H'))
	help := ansi.Strip(strings.Join(m.helpContentLines(), "\n"))
	for _, hint := range []string{"ctrl+t", "隐藏 / 显示歌词翻译", "z / ctrl+space", "按顺序复制标记的歌词"} {
		if !strings.Contains(help, hint) {
			t.Fatalf("帮助弹窗缺少 %q", hint)
		}
	}
	m.Update(keyPress("", tea.KeyEscape))
	m.Update(keyPress("t", 't'))
	if m.sleepUntil.IsZero() || m.lyricHideTranslation {
		t.Fatal("小写 t 应保留睡眠定时功能")
	}
	m.Update(keyPress("y", 'y'))
	if !strings.Contains(m.note.text, "音质偏好") {
		t.Fatal("小写 y 应保留音质切换功能")
	}
	m.Update(keyPress("c", 'c'))
	m.Update(ctrlPress('t', ""))
	_, cmd := m.Update(keyPress("Y", 'Y'))
	if m.view != viewQueue || m.lyricHideTranslation || cmd != nil {
		t.Fatal("c 应打开队列，歌词页专用快捷键不应在队列中生效")
	}
}
