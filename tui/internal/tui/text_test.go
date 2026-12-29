package tui

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
)

func TestGradientTextKeepsContentAndWidth(t *testing.T) {
	base := color.RGBA{R: 20, G: 30, B: 40, A: 255}
	highlight := color.RGBA{R: 102, G: 204, B: 255, A: 255}
	for _, progress := range []float64{-1, 0, 0.2, 0.5, 1, 2} {
		for _, text := range []string{"夜航星 Night Voyager", "a", ""} {
			got := gradientText(text, progress, base, highlight)
			if ansi.Strip(got) != text {
				t.Fatalf("progress=%.1f 文本被改动: %q -> %q", progress, text, ansi.Strip(got))
			}
			if visWidth(got) != visWidth(text) {
				t.Fatalf("progress=%.1f 宽度不符: %d/%d", progress, visWidth(got), visWidth(text))
			}
		}
	}
}

func TestGradientTextColorsDependOnProgress(t *testing.T) {
	base := color.RGBA{R: 1, G: 2, B: 3, A: 255}
	highlight := color.RGBA{R: 250, G: 251, B: 252, A: 255}
	start := gradientText("abc", 0, base, highlight)
	mid := gradientText("abc", 0.5, base, highlight)
	end := gradientText("abc", 1, base, highlight)
	if !strings.Contains(start, "\x1b[") {
		t.Skip("当前终端未启用颜色，跳过颜色断言")
	}
	if !strings.Contains(start, "38;2;1;2;3") {
		t.Fatalf("进度 0 应为未高亮色：%q", start)
	}
	if !strings.Contains(end, "38;2;250;251;252") {
		t.Fatalf("进度 1 应为高亮色：%q", end)
	}
	if !strings.Contains(mid, "38;2;125;126;127") {
		t.Fatalf("进度 0.5 应为中间色：%q", mid)
	}
	if strings.Count(mid, "38;2;") != 1 {
		t.Fatalf("整行应只有一个颜色：%q", mid)
	}
	if start == end {
		t.Fatal("不同进度应产生不同颜色")
	}
}

func TestWrapText(t *testing.T) {
	text := "r 重新获取 · s 切换音源 · o 二维码图片 · W 退出当前源"
	lines := wrapText(text, 24)
	if len(lines) < 2 {
		t.Fatalf("长提示应换行，实际 %d 行: %+v", len(lines), lines)
	}
	for _, line := range lines {
		if visWidth(line) > 24 {
			t.Fatalf("换行后仍超宽: %q (%d)", line, visWidth(line))
		}
	}
	joined := strings.Join(lines, " ")
	for _, want := range []string{"重新获取", "切换音源", "二维码图片", "退出当前源"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("换行后丢了 %q: %+v", want, lines)
		}
	}

	cjk := "这是一个没有空格的超长中文句子"
	lines = wrapText(cjk, 10)
	for _, line := range lines {
		if visWidth(line) > 10 {
			t.Fatalf("中文换行超宽: %q (%d)", line, visWidth(line))
		}
	}
	if got := strings.Join(lines, ""); got != cjk {
		t.Fatalf("中文换行改动了内容: %q", got)
	}
	if wrapText("", 10) != nil {
		t.Fatal("空字符串不应产生行")
	}

	// 早出现的分隔符不能把首行挤成几个字，断行应尽量填满宽度。
	early := "短 / 这是一段没有更多分隔符的很长的中文说明文字"
	lines = wrapText(early, 20)
	if len(lines) == 0 || visWidth(lines[0]) < 13 {
		t.Fatalf("首行不应被过早的分隔符挤短: %+v", lines)
	}
	for _, line := range lines {
		if visWidth(line) > 20 {
			t.Fatalf("断行后超宽: %q (%d)", line, visWidth(line))
		}
	}

	// 避头尾：收尾标点不单独落在行首。
	lines = wrapText("一二三四五六七八九）", 18)
	for _, line := range lines {
		if strings.HasPrefix(line, "）") {
			t.Fatalf("收尾标点不应落在行首: %+v", lines)
		}
	}
}

func TestBlendColor(t *testing.T) {
	black := color.RGBA{A: 255}
	orange := color.RGBA{R: 200, G: 100, B: 50, A: 255}
	got, ok := blendColor(black, orange, 0.5).(color.RGBA)
	if !ok {
		t.Fatalf("混色应返回 color.RGBA，实际 %T", blendColor(black, orange, 0.5))
	}
	if got.R != 100 || got.G != 50 || got.B != 25 || got.A != 255 {
		t.Fatalf("中点混色不符: %+v", got)
	}
	if blendColor(black, orange, 0) != color.Color(black) {
		t.Fatal("t=0 应返回起始色")
	}
	if blendColor(black, orange, 1) != color.Color(orange) {
		t.Fatal("t=1 应返回目标色")
	}
}

func TestLyricProgress(t *testing.T) {
	lines := []lyrics.Line{
		{StartMS: 1000, Text: "a"},
		{StartMS: 3000, Text: "b"},
		{StartMS: 5000, Text: "c"},
	}
	cases := []struct {
		name       string
		idx, posMS int
		durationMS int
		want       float64
	}{
		{"未开始", -1, 0, 9000, 0},
		{"第一行开头", 0, 1000, 9000, 0},
		{"第一行中点", 0, 2000, 9000, 0.5},
		{"第一行结束", 0, 3000, 9000, 1},
		{"第二行中点", 1, 4000, 9000, 0.5},
		{"最后一行用时长", 2, 7000, 9000, 0.5},
		{"最后一行超过时长", 2, 10000, 9000, 1},
		{"时长未知", 2, 7000, 0, 1},
		{"越界", 99, 7000, 9000, 0},
	}
	for _, c := range cases {
		got := lyricProgress(lines, c.idx, c.posMS, c.durationMS)
		if got != c.want {
			t.Fatalf("%s: got %v，期望 %v", c.name, got, c.want)
		}
	}
}

func TestRenderYRCLineStatesAndTrimming(t *testing.T) {
	base := color.RGBA{R: 10, G: 20, B: 30, A: 255}
	highlight := color.RGBA{R: 210, G: 220, B: 230, A: 255}
	words := []lyrics.Word{
		{StartMS: 1000, DurationMS: 400, Text: "  夜"},
		{StartMS: 1400, DurationMS: 600, Text: "航"},
		{StartMS: 2000, DurationMS: 0, Text: "星  "},
	}

	// Pre-word: 全部未唱，且首尾空白被裁掉，文本等于 Line.Text。
	pre := renderYRCLine(words, 500, base, highlight)
	if ansi.Strip(pre) != "夜航星" {
		t.Fatalf("裁剪后文本不符: %q", ansi.Strip(pre))
	}
	if visWidth(pre) != visWidth("夜航星") {
		t.Fatalf("宽度不符: %d != %d", visWidth(pre), visWidth("夜航星"))
	}

	// Mid-word: 第一字已唱(highlight)，第二字 50% 混色，第三字未唱(base)。
	mid := renderYRCLine(words, 1700, base, highlight)
	if ansi.Strip(mid) != "夜航星" {
		t.Fatalf("中段文本不符: %q", ansi.Strip(mid))
	}
	if strings.Contains(mid, "\x1b[") {
		if !strings.Contains(mid, "38;2;210;220;230") {
			t.Fatalf("已唱字应使用高亮色: %q", mid)
		}
		if !strings.Contains(mid, "38;2;110;120;130") {
			t.Fatalf("正在唱的字应使用中点混色: %q", mid)
		}
		if !strings.Contains(mid, "38;2;10;20;30") {
			t.Fatalf("未唱字应使用底色: %q", mid)
		}
	}

	// Post-word + zero-duration word: posMS == 2000 时 DurationMS==0 的字也立刻高亮。
	post := renderYRCLine(words, 2000, base, highlight)
	if strings.Contains(post, "\x1b[") {
		if !strings.Contains(post, "38;2;210;220;230") || strings.Contains(post, "38;2;10;20;30") {
			t.Fatalf("全部唱完后应全为高亮色: %q", post)
		}
	}

	// Offset-shifted YRC: Clone(+500ms) 后在 1500ms 才开始第一字。
	shifted := lyrics.Clone([]lyrics.Line{{StartMS: 1000, Text: "夜航星", Words: words}}, 500)
	at1200 := renderYRCLine(shifted[0].Words, 1200, base, highlight)
	at1900 := renderYRCLine(shifted[0].Words, 1900, base, highlight)
	if strings.Contains(at1200, "\x1b[") {
		if strings.Contains(at1200, "38;2;210;220;230") {
			t.Fatalf("偏移 +500ms 后 1200ms 不应已高亮: %q", at1200)
		}
		if !strings.Contains(at1900, "38;2;210;220;230") {
			t.Fatalf("偏移 +500ms 后 1900ms 首字应已高亮: %q", at1900)
		}
	}

	// CJK ANSI truncation: 截断后宽度不超过限制且保留有效文本。
	longWords := []lyrics.Word{
		{StartMS: 0, DurationMS: 200, Text: "沿着"},
		{StartMS: 200, DurationMS: 200, Text: "星河"},
		{StartMS: 400, DurationMS: 200, Text: "慢慢"},
		{StartMS: 600, DurationMS: 200, Text: "航行"},
	}
	styled := renderYRCLine(longWords, 300, base, highlight)
	cut := truncate(styled, 7)
	if visWidth(cut) > 7 {
		t.Fatalf("CJK ANSI 截断后超宽: %d > 7 (%q)", visWidth(cut), ansi.Strip(cut))
	}
	if !strings.HasSuffix(ansi.Strip(cut), "…") {
		t.Fatalf("截断后应以省略号结尾: %q", ansi.Strip(cut))
	}
}

func TestYRCViewStripAndAdaptiveTick(t *testing.T) {
	m := fixtureModel()
	m.width, m.height = 80, 20
	m.state = media.StatePlaying
	m.position = 1500 * time.Millisecond
	m.duration = 10 * time.Second
	m.lyricLoaded = true
	m.lyricIdx = 0
	m.lyricLines = []lyrics.Line{
		{
			StartMS: 1000,
			EndMS:   3000,
			Text:    "夜航星",
			Words: []lyrics.Word{
				{StartMS: 1000, DurationMS: 300, Text: "夜"},
				{StartMS: 1300, DurationMS: 400, Text: "航"},
				{StartMS: 1700, DurationMS: 500, Text: "星"},
			},
		},
	}

	if got := m.tickInterval(); got != yrcTickInterval {
		t.Fatalf("播放 YRC 时应切到 75ms tick，实际 %v", got)
	}
	m.state = media.StatePaused
	if got := m.tickInterval(); got != defaultTickInterval {
		t.Fatalf("暂停时应回到 250ms tick，实际 %v", got)
	}
	m.state = media.StatePlaying

	// 歌词页与底部歌词条都渲染逐字内容。
	m.view = viewLyrics
	lyricsOut := strings.Join(m.renderLyricsView(10), "\n")
	if !strings.Contains(ansi.Strip(lyricsOut), "夜航星") {
		t.Fatalf("歌词页应包含 YRC 文本:\n%s", ansi.Strip(lyricsOut))
	}

	m.view = viewLibrary
	strip, ok := m.lyricStripLine()
	if !ok || !strings.Contains(ansi.Strip(strip), "夜航星") {
		t.Fatalf("底部歌词条应包含 YRC 文本: ok=%v strip=%q", ok, ansi.Strip(strip))
	}

	// 普通 LRC（无 Words）回退 250ms tick 与整行渐变渲染。
	m.lyricLines = []lyrics.Line{{StartMS: 1000, Text: "普通LRC"}}
	if got := m.tickInterval(); got != defaultTickInterval {
		t.Fatalf("普通 LRC 应保持 250ms tick，实际 %v", got)
	}
	stripLRC, ok := m.lyricStripLine()
	if !ok || !strings.Contains(ansi.Strip(stripLRC), "普通LRC") {
		t.Fatalf("LRC 回退应正常显示: ok=%v strip=%q", ok, ansi.Strip(stripLRC))
	}
}
