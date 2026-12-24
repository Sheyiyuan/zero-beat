package daemon

import (
	"encoding/json"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
)

func TestDaemonSourceOpenLinkBrowseAndTrack(t *testing.T) {
	biliSrc := bilibili.New(bili.New())
	d := newTestDaemon(t, biliSrc)
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	callOpenLink := func(text string) map[string]any {
		t.Helper()
		reqBytes, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "source.open_link",
			"params":  map[string]any{"text": text},
		})
		if err != nil {
			t.Fatal(err)
		}
		resp, _ := rpc.Handle(t.Context(), reqBytes, control.AccessQuery)
		if resp.Error != nil {
			t.Fatalf("source.open_link(%q) 返回错误: %+v", text, resp.Error)
		}
		raw, err := json.Marshal(resp.Result)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	browseCases := []struct {
		name       string
		text       string
		wantSource string
		wantKind   string
		wantID     string
	}{
		{
			name:       "B站合集链接",
			text:       "https://space.bilibili.com/12345/channel/collectiondetail?sid=67890",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseSeason),
			wantID:     "12345:67890",
		},
		{
			name:       "B站系列链接",
			text:       "https://space.bilibili.com/12345/channel/seriesdetail?sid=24680",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseSeries),
			wantID:     "12345:24680",
		},
		{
			name:       "B站收藏夹链接",
			text:       "https://www.bilibili.com/list/ml987654",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseFavorite),
			wantID:     "987654",
		},
		{
			name:       "B站稍后再看链接",
			text:       "https://www.bilibili.com/list/watchlater",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseWatchLater),
			wantID:     "",
		},
		{
			name:       "B站UP主链接",
			text:       "https://space.bilibili.com/12345",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseUser),
			wantID:     "12345",
		},
		{
			name:       "B站多P视频内部浏览引用",
			text:       "bilibili:video-parts:BV1GJ411x7h7",
			wantSource: string(source.Bilibili),
			wantKind:   string(source.BrowseVideoParts),
			wantID:     "BV1GJ411x7h7",
		},
	}

	for _, tc := range browseCases {
		t.Run(tc.name, func(t *testing.T) {
			out := callOpenLink(tc.text)
			if out["matched"] != true || out["kind"] != "browse" {
				t.Fatalf("应返回 matched=true, kind=browse: %+v", out)
			}
			ref, ok := out["browse_ref"].(map[string]any)
			if !ok {
				t.Fatalf("缺少 browse_ref 字段: %+v", out)
			}
			if ref["source"] != tc.wantSource || ref["kind"] != tc.wantKind {
				t.Fatalf("browse_ref source/kind 不符: got=%+v want=(%s,%s)", ref, tc.wantSource, tc.wantKind)
			}
			gotID, _ := ref["id"].(string)
			if gotID != tc.wantID {
				t.Fatalf("browse_ref id = %q, want %q", gotID, tc.wantID)
			}
		})
	}

	// 普通 BV 单曲链接保持原有 track JSON 结构（含 matched/kind/ref/song，不含 browse_ref）。
	trackOut := callOpenLink("https://www.bilibili.com/video/BV1GJ411x7h7?p=2")
	if trackOut["matched"] != true || trackOut["kind"] != "track" {
		t.Fatalf("单曲链接应返回 kind=track: %+v", trackOut)
	}
	if _, hasBrowse := trackOut["browse_ref"]; hasBrowse {
		t.Fatalf("单曲链接不应返回 browse_ref: %+v", trackOut)
	}
	songObj, ok := trackOut["song"].(map[string]any)
	if !ok || songObj["id"] != "bilibili:BV1GJ411x7h7:2" {
		t.Fatalf("song 字段异常: %+v", trackOut)
	}
	refObj, ok := trackOut["ref"].(map[string]any)
	if !ok || refObj["source"] != "bilibili" || refObj["external_id"] != "BV1GJ411x7h7" || refObj["page"] != float64(2) {
		t.Fatalf("ref 字段异常: %+v", trackOut)
	}
	for _, tc := range []struct {
		text   string
		wantID string
	}{
		{"BV1GJ411x7h7", "bilibili:BV1GJ411x7h7:1"},
		{"av170001", "bilibili:BV17x411w7KC:1"},
	} {
		out := callOpenLink(tc.text)
		song, ok := out["song"].(map[string]any)
		if out["matched"] != true || out["kind"] != "track" || !ok || song["id"] != tc.wantID {
			t.Fatalf("单曲输入 %q 解析异常: %+v", tc.text, out)
		}
		if _, hasBrowse := out["browse_ref"]; hasBrowse {
			t.Fatalf("单曲输入 %q 不应返回 browse_ref: %+v", tc.text, out)
		}
	}

	// 无效链接返回 matched=false, kind=unknown。
	unknownOut := callOpenLink("https://example.com/not-supported")
	if unknownOut["matched"] != false || unknownOut["kind"] != "unknown" {
		t.Fatalf("无效链接应返回 unknown: %+v", unknownOut)
	}
	if _, hasBrowse := unknownOut["browse_ref"]; hasBrowse {
		t.Fatalf("无效链接不应包含 browse_ref: %+v", unknownOut)
	}
}
