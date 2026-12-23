package netease

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestBrowseRoots(t *testing.T) {
	c := New()
	roots := c.BrowseRoots()
	want := []struct {
		kind     source.BrowseKind
		title    string
		subtitle string
	}{
		{source.BrowseDaily, "每日推荐", "根据你的听歌口味每日更新"},
		{source.BrowseRadar, "雷达与推荐歌单", "私人雷达、时光雷达与精选推荐"},
		{source.BrowseToplist, "网易云排行榜", "飙升榜、新歌榜、热歌榜与全部榜单"},
		{source.BrowseFM, "私人漫游 FM", "个性化流式电台，播完自动续播"},
		{source.BrowseRadios, "网易云播客 / 电台", "订阅播客、热门电台、分类与推荐节目"},
	}
	if len(roots) != len(want) {
		t.Fatalf("roots count = %d, want %d: %+v", len(roots), len(want), roots)
	}
	for i, w := range want {
		got := roots[i]
		if got.Ref.Source != source.NetEase || got.Ref.Kind != w.kind || got.Ref.ID != "" {
			t.Fatalf("root[%d] ref = %+v, want netease:%s", i, got.Ref, w.kind)
		}
		if got.Title != w.title || got.Subtitle != w.subtitle {
			t.Fatalf("root[%d] = (%q, %q), want (%q, %q)", i, got.Title, got.Subtitle, w.title, w.subtitle)
		}
		if err := source.ValidateBrowseRef(got.Ref); err != nil {
			t.Fatalf("root[%d] invalid ref: %v", i, err)
		}
	}
}

func TestBrowseValidationRejectsInvalidRefs(t *testing.T) {
	c := New()
	ctx := context.Background()
	cases := []source.BrowseRef{
		{Source: source.NetEase, Kind: source.BrowseDaily, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadar, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseToplist, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseFM, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadios, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioSub, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioRecommend, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioCategories, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioPrograms, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: ""},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: "0"},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: "abc"},
	}
	for _, ref := range cases {
		if _, err := c.Browse(ctx, ref, 1); err == nil {
			t.Fatalf("Browse(%+v) should fail validation", ref)
		}
	}
}

func TestBrowseDailyAndFM(t *testing.T) {
	c := New()
	ctx := context.Background()

	// 未登录时返回友好提示，不发网络请求也不报错。
	mockBrowseHTTP(t, func(r *http.Request) string {
		t.Fatalf("unexpected request when logged out: %s", r.URL.Path)
		return ""
	})
	dailyOut, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseDaily}, 1)
	if err != nil || dailyOut.Title != "每日推荐" || dailyOut.Notice == "" || len(dailyOut.Entries) != 0 {
		t.Fatalf("daily logged out: %+v %v", dailyOut, err)
	}
	fmOut, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}, 1)
	if err != nil || fmOut.Title != "私人漫游 FM" || fmOut.Notice == "" || len(fmOut.Entries) != 0 {
		t.Fatalf("fm logged out: %+v %v", fmOut, err)
	}
	if _, err := c.PersonalFM(ctx); err == nil || !strings.Contains(err.Error(), "请先登录") {
		t.Fatalf("PersonalFM logged out should return login error, got %v", err)
	}

	// 登录后可正常拉取日推与私人漫游。
	c.SetSession(map[string]string{"MUSIC_U": "token-ok"})
	mockBrowseHTTP(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/weapi/v3/discovery/recommend/songs":
			return `{"code":200,"data":{"dailySongs":[{"id":101,"name":"日推曲","dt":180000,"ar":[{"name":"歌手A"}],"al":{"name":"专辑A","picUrl":"http://p1.music.126.net/a/1.jpg"}}]}}`
		case "/weapi/v1/radio/get":
			return `{"code":200,"data":[{"id":202,"name":"漫游曲","duration":200000,"artists":[{"name":"歌手B"}],"album":{"name":"专辑B","picUrl":"//p2.music.126.net/b/2.jpg"}}]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})

	dailyIn, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseDaily}, 1)
	if err != nil || dailyIn.Notice != "" || len(dailyIn.Entries) != 1 || dailyIn.HasMore {
		t.Fatalf("daily logged in: %+v %v", dailyIn, err)
	}
	if dailyIn.Entries[0].Track == nil || dailyIn.Entries[0].Track.ExternalID != "101" ||
		dailyIn.Entries[0].Cover != "https://p1.music.126.net/a/1.jpg?param=640y640" {
		t.Fatalf("daily entry mismatch: %+v", dailyIn.Entries[0])
	}

	fmTracks, err := c.PersonalFM(ctx)
	if err != nil || len(fmTracks) != 1 || fmTracks[0].ExternalID != "202" || fmTracks[0].Artist != "歌手B" {
		t.Fatalf("PersonalFM: %+v %v", fmTracks, err)
	}
	fmIn, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}, 1)
	if err != nil || len(fmIn.Entries) != 1 || !fmIn.HasMore || fmIn.Entries[0].Cover != "https://p2.music.126.net/b/2.jpg?param=640y640" {
		t.Fatalf("fm logged in: %+v %v", fmIn, err)
	}
}

func TestBrowseRadarLoggedOutLoggedInAndFallback(t *testing.T) {
	ctx := context.Background()

	t.Run("logged out uses personalized with notice", func(t *testing.T) {
		c := New()
		mockBrowseHTTP(t, func(r *http.Request) string {
			if r.URL.Path != "/weapi/personalized/playlist" {
				t.Fatalf("unexpected path %s", r.URL.Path)
			}
			return `{"code":200,"result":[{"id":1001,"name":"华语精选","copywriter":"编辑推荐","picUrl":"http://p1.music.126.net/x/1.jpg","trackCount":30}]}`
		})
		page, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadar}, 1)
		if err != nil || page.Title != "雷达与推荐歌单" || page.Notice == "" || len(page.Entries) != 1 {
			t.Fatalf("radar logged out: %+v %v", page, err)
		}
		if page.Entries[0].Ref.String() != "netease:playlist:1001" || page.Entries[0].Subtitle != "编辑推荐" ||
			page.Entries[0].Cover != "https://p1.music.126.net/x/1.jpg?param=640y640" {
			t.Fatalf("radar entry mismatch: %+v", page.Entries[0])
		}
	})

	t.Run("logged in merges homepage radar and recommend deduplicated", func(t *testing.T) {
		c := New()
		c.SetSession(map[string]string{"MUSIC_U": "token-ok"})
		mockBrowseHTTP(t, func(r *http.Request) string {
			switch r.URL.Path {
			case "/weapi/homepage/block/page":
				return `{
					"code": 200,
					"data": {
						"blocks": [
							{
								"blockCode": "HOMEPAGE_BLOCK_MGC_PLAYLIST",
								"uiElement": {"subTitle": {"title": "雷达歌单"}},
								"creatives": [
									{
										"creativeType": "list",
										"creativeId": "3136952023",
										"resources": [
											{
												"resourceType": "LIST",
												"resourceId": "3136952023",
												"uiElement": {
													"mainTitle": {"title": "私人雷达"},
													"subTitle": {"title": "根据你的红心歌曲推荐"},
													"image": {"imageUrl": "http://p1.music.126.net/r/1.jpg"}
												}
											}
										]
									}
								]
							},
							{
								"blockCode": "HOMEPAGE_BLOCK_PLAYLIST_RCMD",
								"creatives": [
									{
										"creativeType": "list",
										"creativeId": "8888",
										"resources": [
											{
												"resourceType": "list",
												"resourceId": "8888",
												"uiElement": {
													"mainTitle": {"title": "时光雷达"},
													"image": {"imageUrl": "//img.example/time.jpg"}
												}
											},
											{
												"resourceType": "list",
												"resourceId": "9999",
												"uiElement": {
													"mainTitle": {"title": "华语热歌精选歌单"}
												}
											}
										]
									}
								]
							}
						]
					}
				}`
			case "/weapi/v1/discovery/recommend/resource":
				return `{
					"code": 200,
					"recommend": [
						{"id": 3136952023, "name": "私人雷达（重复）", "copywriter": "重复项", "picUrl": "//dup"},
						{"id": 5555, "name": "每日个性歌单", "trackCount": 42, "picUrl": "//img.example/rec.jpg"}
					]
				}`
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
				return ""
			}
		})
		page, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadar}, 1)
		if err != nil || page.Notice != "" || len(page.Entries) != 3 {
			t.Fatalf("radar logged in: %+v %v", page, err)
		}
		if page.Entries[0].Ref.ID != "3136952023" || page.Entries[0].Title != "私人雷达" ||
			page.Entries[1].Ref.ID != "8888" || page.Entries[1].Cover != "https://img.example/time.jpg" ||
			page.Entries[2].Ref.ID != "5555" || page.Entries[2].Subtitle != "42 首" {
			t.Fatalf("radar merged entries mismatch: %+v", page.Entries)
		}
	})

	t.Run("logged in falls back to personalized when empty", func(t *testing.T) {
		c := New()
		c.SetSession(map[string]string{"MUSIC_U": "token-ok"})
		mockBrowseHTTP(t, func(r *http.Request) string {
			switch r.URL.Path {
			case "/weapi/homepage/block/page":
				return `{"code":200,"data":{"blocks":[]}}`
			case "/weapi/v1/discovery/recommend/resource":
				return `{"code":200,"recommend":[]}`
			case "/weapi/personalized/playlist":
				return `{"code":200,"result":[{"id":777,"name":"兜底歌单","trackCount":18,"picUrl":"//fallback"}]}`
			default:
				t.Fatalf("unexpected path %s", r.URL.Path)
				return ""
			}
		})
		page, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadar}, 1)
		if err != nil || len(page.Entries) != 1 || page.Entries[0].Ref.ID != "777" {
			t.Fatalf("radar fallback: %+v %v", page, err)
		}
	})
}

func TestBrowseToplist(t *testing.T) {
	c := New()
	mockBrowseHTTP(t, func(r *http.Request) string {
		if r.URL.Path != "/weapi/toplist/detail" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		return `{"code":200,"list":[
			{"id":19723756,"name":"飙升榜","updateFrequency":"刚刚更新","coverImgUrl":"http://p1.music.126.net/top/1.jpg"},
			{"id":3779629,"name":"新歌榜","updateFrequency":"每天更新","coverImgUrl":"//top2"}
		]}`
	})
	page, err := c.Browse(context.Background(), source.BrowseRef{Source: source.NetEase, Kind: source.BrowseToplist}, 1)
	if err != nil || page.Title != "网易云排行榜" || len(page.Entries) != 2 || page.HasMore {
		t.Fatalf("toplist: %+v %v", page, err)
	}
	if page.Entries[0].Ref.String() != "netease:playlist:19723756" || page.Entries[0].Subtitle != "刚刚更新" ||
		page.Entries[0].Cover != "https://p1.music.126.net/top/1.jpg?param=640y640" {
		t.Fatalf("toplist[0]: %+v", page.Entries[0])
	}
	if page.Entries[1].Ref.String() != "netease:playlist:3779629" || page.Entries[1].Cover != "https://top2" {
		t.Fatalf("toplist[1]: %+v", page.Entries[1])
	}
}

func TestBrowseRadioSubRecommendCategoriesAndPrograms(t *testing.T) {
	ctx := context.Background()
	c := New()

	// 未登录订阅播客返回登录提示，不发网络请求。
	mockBrowseHTTP(t, func(r *http.Request) string {
		t.Fatalf("unexpected request: %s", r.URL.Path)
		return ""
	})
	subOut, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadioSub}, 1)
	if err != nil || subOut.Title != "我的订阅播客" || subOut.Notice == "" || len(subOut.Entries) != 0 {
		t.Fatalf("radio sub logged out: %+v %v", subOut, err)
	}

	c.SetSession(map[string]string{"MUSIC_U": "token-ok"})
	mockBrowseHTTP(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/weapi/djradio/get/subed":
			return `{"code":200,"hasMore":true,"count":25,"djRadios":[{"id":11,"name":"订阅播客A","picUrl":"//sub-a","programCount":10,"dj":{"nickname":"主播A"}}]}`
		case "/weapi/djradio/recommend/v1":
			return `{"code":200,"djRadios":[{"id":22,"name":"推荐播客B","picUrl":"//rec-b","rcmdText":"每日精选","dj":{"nickname":"主播B"}}]}`
		case "/weapi/djradio/category/get":
			return `{"code":200,"categories":[
				{"id":3,"name":"情感","pic56x56Url":"//cat-3","picIPadUrl":"//cat-3-ipad"},
				{"id":2001,"name":"创作翻唱","picIPadUrl":"//cat-2001-ipad"}
			]}`
		case "/weapi/djradio/hot":
			return `{"code":200,"hasMore":false,"count":1,"djRadios":[{"id":33,"name":"情感电台","category":"情感","picUrl":"//cat-radio","programCount":88,"dj":{"nickname":"主播C"}}]}`
		case "/weapi/program/recommend/v1":
			return `{"code":200,"more":true,"programs":[
				{"id":501,"name":"夜话第1期","coverUrl":"//prog-501","duration":305000,"mainSong":{"id":9001},"dj":{"nickname":"主播D"},"radio":{"id":44,"name":"深夜电台"}}
			]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})

	subIn, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadioSub}, 1)
	if err != nil || len(subIn.Entries) != 1 || !subIn.HasMore || subIn.Entries[0].Cover != "https://sub-a" || subIn.Entries[0].Subtitle != "主播A · 10 期" {
		t.Fatalf("radio sub: %+v %v", subIn, err)
	}

	rec, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadioRecommend}, 1)
	if err != nil || len(rec.Entries) != 1 || rec.HasMore || rec.Entries[0].Ref.String() != "netease:radio:22" || rec.Entries[0].Cover != "https://rec-b" {
		t.Fatalf("radio recommend: %+v %v", rec, err)
	}

	cats, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadioCategories}, 1)
	if err != nil || len(cats.Entries) != 2 || cats.Entries[0].Ref.String() != "netease:radio-category:3" || cats.Entries[0].Cover != "https://cat-3" || cats.Entries[1].Cover != "https://cat-2001-ipad" {
		t.Fatalf("radio categories: %+v %v", cats, err)
	}

	catPage, err := c.Browse(ctx, cats.Entries[0].Ref, 1)
	if err != nil || catPage.Title != "情感" || len(catPage.Entries) != 1 || catPage.Entries[0].Cover != "https://cat-radio" {
		t.Fatalf("radio category: %+v %v", catPage, err)
	}

	progs, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadioPrograms}, 1)
	if err != nil || len(progs.Entries) != 1 || !progs.HasMore {
		t.Fatalf("radio programs: %+v %v", progs, err)
	}
	if progs.Entries[0].Track == nil || progs.Entries[0].Track.ExternalID != "program:501" ||
		progs.Entries[0].Cover != "https://prog-501" || progs.Entries[0].Subtitle != "主播D · 深夜电台" {
		t.Fatalf("program entry: %+v", progs.Entries[0])
	}
}

func TestSearchTyped(t *testing.T) {
	c := New()
	ctx := context.Background()

	if res, err := c.SearchTyped(ctx, "   ", source.SearchRadios, 1); err != nil || len(res.Entries) != 0 {
		t.Fatalf("blank keyword should return empty result: %+v %v", res, err)
	}
	if _, err := c.SearchTyped(ctx, "abc", source.SearchKind("unknown"), 1); err == nil {
		t.Fatal("unknown search kind should fail")
	}

	mockBrowseHTTP(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/weapi/cloudsearch/pc":
			return `{"code":200,"result":{"djRadiosCount":25,"djRadios":[
				{"id":88,"name":"科技播客","picUrl":"http://p2.music.126.net/pod/1.jpg","programCount":120,"dj":{"nickname":"站长"}}
			]}}`
		case "/weapi/search/voice/get":
			return `{"code":200,"data":{"totalCount":40,"more":true,"resources":[
				{
					"resourceId":"901",
					"baseInfo":{
						"id":901,
						"name":"第 1 期：聊聊架构",
						"coverUrl":"//voice-cover",
						"duration":600000,
						"mainSong":{"id":7701},
						"dj":{"nickname":"站长"},
						"radio":{"id":88,"name":"科技播客"}
					}
				},
				{
					"resourceId":"902",
					"baseInfo":{
						"name":"第 2 期：resourceId 兜底",
						"duration":120000,
						"radio":{"id":88,"name":"科技播客","picUrl":"//radio-fallback"}
					}
				}
			]}}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})

	radios, err := c.SearchTyped(ctx, "科技", source.SearchRadios, 1)
	if err != nil || len(radios.Entries) != 1 || !radios.HasMore {
		t.Fatalf("search radios: %+v %v", radios, err)
	}
	if radios.Entries[0].Ref.String() != "netease:radio:88" || radios.Entries[0].Subtitle != "站长 · 120 期" ||
		radios.Entries[0].Cover != "https://p2.music.126.net/pod/1.jpg?param=640y640" {
		t.Fatalf("radio search entry: %+v", radios.Entries[0])
	}

	programs, err := c.SearchTyped(ctx, "架构", source.SearchPrograms, 1)
	if err != nil || len(programs.Entries) != 2 || !programs.HasMore {
		t.Fatalf("search programs: %+v %v", programs, err)
	}
	if programs.Entries[0].Track == nil || programs.Entries[0].Track.ExternalID != "program:901" ||
		programs.Entries[0].Cover != "https://voice-cover" || programs.Entries[0].Subtitle != "站长 · 科技播客" {
		t.Fatalf("program search entry[0]: %+v", programs.Entries[0])
	}
	if programs.Entries[1].Track == nil || programs.Entries[1].Track.ExternalID != "program:902" ||
		programs.Entries[1].Cover != "https://radio-fallback" || programs.Entries[1].Track.Duration != 120 {
		t.Fatalf("program search entry[1]: %+v", programs.Entries[1])
	}
}

func TestParseSearchProgramsResultContainer(t *testing.T) {
	body := []byte(`{"code":200,"result":{"totalCount":1,"more":false,"resources":[
		{"resourceId":555,"baseInfo":{"id":555,"name":"声音单集","mainSong":{"id":10,"duration":95000,"ar":[{"name":"作者"}]}}}
	]}}`)
	res, err := parseSearchPrograms(body, 1, 20)
	if err != nil || len(res.Entries) != 1 || res.HasMore {
		t.Fatalf("parseSearchPrograms result shape: %+v %v", res, err)
	}
	tr := res.Entries[0].Track
	if tr == nil || tr.ExternalID != "program:555" || tr.Artist != "作者" || tr.Duration != 95 {
		t.Fatalf("parsed program track: %+v", tr)
	}
}

func TestParsePersonalFMAndToplistErrors(t *testing.T) {
	if _, err := parsePersonalFM([]byte(`{"code":301}`)); err == nil {
		t.Fatal("expected error for code 301")
	}
	if _, err := parseToplist([]byte(`{"code":500}`)); err == nil {
		t.Fatal("expected error for code 500")
	}
	if _, err := parseRadioCategories([]byte(`{`)); err == nil {
		t.Fatal("expected error for invalid json")
	}
}
