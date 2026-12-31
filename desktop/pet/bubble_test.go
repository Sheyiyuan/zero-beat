package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestBubbleRendererSubTextNeverWrapsOrClips(t *testing.T) {
	var br BubbleRenderer
	area := ui.Rect{X: 10, Y: 10, W: 268, H: float32(bubbleAreaH)}

	// Exact regression case: short lyric + long Bilibili track title & artist in subText.
	mainText := "开花沼泽"
	subText := "【洛天依AI】让我坠落在这《凄美地》【原创PV付】 · 鬼面P"

	var rect ui.Rect
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(s.Transparent))
		ui.Box().Style(s.Width(320), s.Height(120), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
			rect = br.Draw(p, area, mainText, subText, false, false, 1.0)
		})
	}, 320, 120)
	tt.Frame()

	if rect.W <= 0 || rect.H <= 0 {
		t.Fatalf("expected visible bubble rect, got %+v", rect)
	}
	if br.subLayout == nil {
		t.Fatal("expected subLayout to be shaped")
	}
	subRawH := br.subLayout.Height
	// Single-line 10px font (lineHeight 1.22) must stay strictly 1 line (~12-15px), never 2 lines (~24px+).
	if subRawH > 18 {
		t.Fatalf("subLayout wrapped onto multiple lines: height = %.2f (want <= 18)", subRawH)
	}
	if br.subH != subRawH {
		t.Fatalf("subH = %.2f should match true shaped height %.2f (no artificial clamping)", br.subH, subRawH)
	}
	if br.subW > br.cachedMaxW+0.5 {
		t.Fatalf("subW = %.2f exceeds maxTextW = %.2f", br.subW, br.cachedMaxW)
	}
	if rect.Y < area.Y-2 || rect.Y+rect.H > area.Y+area.H+4 {
		t.Fatalf("bubble rect %+v overflowed area %+v", rect, area)
	}
}

func TestBubbleRendererLongLyricsBoundedAndBalanced(t *testing.T) {
	area := ui.Rect{X: 10, Y: 10, W: 268, H: float32(bubbleAreaH)}

	t.Run("long_two_line_lyric_balances_width", func(t *testing.T) {
		var br BubbleRenderer
		lyric := "让我坠落在这凄美地穿过长夜与星河直到黎明"
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(s.Transparent))
			ui.Box().Style(s.Width(320), s.Height(120), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
				br.Draw(p, area, lyric, "凄美地 · 鬼面P", false, false, 1.0)
			})
		}, 320, 120)
		tt.Frame()

		if br.mainLayout == nil {
			t.Fatal("expected mainLayout")
		}
		rawH := br.mainLayout.Height
		if br.mainH != rawH {
			t.Fatalf("mainH = %.2f must match true shaped height %.2f", br.mainH, rawH)
		}
		if rawH > 40 {
			t.Fatalf("expected 2-line lyric height <= 40, got %.2f", rawH)
		}
		if br.mainWrapW <= 0 || br.mainWrapW > br.cachedMaxW+0.5 {
			t.Fatalf("unexpected balanced wrapW = %.2f (maxW = %.2f)", br.mainWrapW, br.cachedMaxW)
		}
	})

	t.Run("ultra_long_lyric_with_newlines_ellipsizes_within_budget", func(t *testing.T) {
		var br BubbleRenderer
		lyric := "第一段非常非常长的歌词内容\n第二段继续延伸而且包含很多中英文 Mixed Lyrics Words\n第三段早就超出两行限制绝对不能把文字腰斩掉"
		var rect ui.Rect
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(s.Transparent))
			ui.Box().Style(s.Width(320), s.Height(120), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
				rect = br.Draw(p, area, lyric, "超长副标题测试 · 超长歌手名称 · 超长专辑名称", false, false, 1.0)
			})
		}, 320, 120)
		tt.Frame()

		if br.mainLayout == nil || br.subLayout == nil {
			t.Fatal("expected both mainLayout and subLayout")
		}
		mainRawH := br.mainLayout.Height
		subRawH := br.subLayout.Height
		if mainRawH > 40 {
			t.Fatalf("ultra-long lyric exceeded 2-line budget with subText: height = %.2f", mainRawH)
		}
		if subRawH > 18 {
			t.Fatalf("subText exceeded 1-line budget: height = %.2f", subRawH)
		}
		if rect.Y < area.Y-2 || rect.Y+rect.H > area.Y+area.H+4 {
			t.Fatalf("bubble rect %+v overflowed area %+v", rect, area)
		}
	})

	t.Run("short_lyric_hugs_tightly", func(t *testing.T) {
		var br BubbleRenderer
		var rect ui.Rect
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(s.Transparent))
			ui.Box().Style(s.Width(320), s.Height(120), s.Background(s.Transparent)).Draw(func(p *ui.Painter, _ ui.Rect) {
				rect = br.Draw(p, area, "开花沼泽", "", false, false, 1.0)
			})
		}, 320, 120)
		tt.Frame()

		if br.mainWrapW != 0 {
			t.Fatalf("expected short single-line lyric wrapW=0, got %.2f", br.mainWrapW)
		}
		if rect.W > 130 {
			t.Fatalf("expected tight bubble width <= 130 for 4 chars, got %.2f", rect.W)
		}
	})
}
