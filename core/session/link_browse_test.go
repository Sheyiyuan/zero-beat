package session

import (
	"context"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
)

func TestOpenLinkSupportsBrowseRef(t *testing.T) {
	biliSrc := bilibili.New(bili.New())
	s := openTestSession(t, newFakeEngine(), newFakeSource(), func(opt *OpenOptions) {
		opt.Sources = source.NewRegistry(biliSrc)
	})
	ctx := context.Background()

	browseCases := []struct {
		name string
		raw  string
		want source.BrowseRef
	}{
		{
			name: "B站合集(channel/collectiondetail)",
			raw:  "https://space.bilibili.com/12345/channel/collectiondetail?sid=67890",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "12345:67890"},
		},
		{
			name: "B站合集(lists?type=season)",
			raw:  "https://space.bilibili.com/12345/lists/67890?type=season",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "12345:67890"},
		},
		{
			name: "B站系列(channel/seriesdetail)",
			raw:  "https://space.bilibili.com/12345/channel/seriesdetail?sid=24680",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeries, ID: "12345:24680"},
		},
		{
			name: "B站系列(lists?type=series)",
			raw:  "https://space.bilibili.com/12345/lists/24680?type=series",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeries, ID: "12345:24680"},
		},
		{
			name: "B站收藏夹(favlist)",
			raw:  "https://space.bilibili.com/12345/favlist?fid=987654",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseFavorite, ID: "987654"},
		},
		{
			name: "B站收藏夹(medialist)",
			raw:  "https://www.bilibili.com/medialist/detail/ml987654",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseFavorite, ID: "987654"},
		},
		{
			name: "B站稍后再看",
			raw:  "https://www.bilibili.com/list/watchlater",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseWatchLater},
		},
		{
			name: "B站UP主主页",
			raw:  "https://space.bilibili.com/12345",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "12345"},
		},
		{
			name: "B站多P视频内部浏览引用",
			raw:  "bilibili:video-parts:BV1GJ411x7h7",
			want: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV1GJ411x7h7"},
		},
	}

	for _, tc := range browseCases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := s.OpenLink(ctx, tc.raw)
			if err != nil {
				t.Fatalf("OpenLink(%q) 返回意外错误: %v", tc.raw, err)
			}
			if !res.Matched || res.Kind != LinkBrowse || res.BrowseRef == nil {
				t.Fatalf("OpenLink(%q) 应识别为 browse: %+v", tc.raw, res)
			}
			if *res.BrowseRef != tc.want {
				t.Fatalf("OpenLink(%q) BrowseRef = %+v, want %+v", tc.raw, *res.BrowseRef, tc.want)
			}
		})
	}

	// 普通 BV/av 单曲链接仍识别为 LinkTrack，BrowseRef 为 nil。
	trackCases := []struct {
		raw    string
		wantID string
	}{
		{"https://www.bilibili.com/video/BV1GJ411x7h7?p=2", "bilibili:BV1GJ411x7h7:2"},
		{"BV1GJ411x7h7", "bilibili:BV1GJ411x7h7:1"},
		{"av170001", "bilibili:BV17x411w7KC:1"},
	}
	for _, tc := range trackCases {
		res, err := s.OpenLink(ctx, tc.raw)
		if err != nil {
			t.Fatalf("OpenLink(%q) 返回错误: %v", tc.raw, err)
		}
		if !res.Matched || res.Kind != LinkTrack || res.BrowseRef != nil || res.Song.ID != tc.wantID {
			t.Fatalf("单曲链接解析不符: raw=%q res=%+v", tc.raw, res)
		}
	}

	// 无效链接返回 LinkUnknown 且不报错。
	for _, invalid := range []string{"not a link", "https://example.com/unknown", "bilibili:season:invalid"} {
		res, err := s.OpenLink(ctx, invalid)
		if err != nil {
			t.Fatalf("无效链接 %q 不应返回错误: %v", invalid, err)
		}
		if res.Matched || res.Kind != LinkUnknown || res.BrowseRef != nil {
			t.Fatalf("无效链接 %q 应返回 unknown: %+v", invalid, res)
		}
	}
}
