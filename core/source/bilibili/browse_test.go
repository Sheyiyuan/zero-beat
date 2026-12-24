package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
)

func newBrowseTestSource(t *testing.T, handler http.HandlerFunc) (*Source, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client := bili.New()
	client.SetBaseURL(srv.URL)
	client.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	return New(client), srv
}

func assertBrowseEntryInvariant(t *testing.T, entries []source.BrowseEntry) {
	t.Helper()
	for i, e := range entries {
		hasRef := e.Ref != (source.BrowseRef{})
		hasTrack := e.Track != nil
		if hasRef == hasTrack {
			t.Fatalf("entry[%d] violates BrowseEntry invariant (Ref=%+v, Track=%+v)", i, e.Ref, e.Track)
		}
		if hasRef {
			if err := source.ValidateBrowseRef(e.Ref); err != nil {
				t.Fatalf("entry[%d] invalid Ref %+v: %v", i, e.Ref, err)
			}
		}
	}
}

func TestBrowseRoots(t *testing.T) {
	s := New(bili.New())
	roots := s.BrowseRoots()
	if len(roots) != 2 {
		t.Fatalf("len(BrowseRoots) = %d, want 2", len(roots))
	}
	want := []struct {
		title string
		ref   source.BrowseRef
	}{
		{"B 站音乐排行榜", source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"}},
		{"B 站音乐分区", source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"}},
	}
	for i, w := range want {
		got := roots[i]
		if got.Title != w.title || got.Ref != w.ref || got.Subtitle == "" {
			t.Fatalf("root[%d] = %+v, want title=%q ref=%+v", i, got, w.title, w.ref)
		}
		if err := source.ValidateBrowseRef(got.Ref); err != nil {
			t.Fatalf("root[%d] invalid ref %+v: %v", i, got.Ref, err)
		}
	}
}

func TestBrowsePopular(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3","b_4":"b4"}}`))
		case "/x/web-interface/popular":
			if r.URL.Query().Get("pn") != "1" || r.URL.Query().Get("ps") != "20" {
				t.Fatalf("unexpected query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"no_more":false,"list":[
				{"bvid":"BV1pop1111111","title":"全站热歌","pic":"//i0.hdslb.com/hot1.jpg","duration":215,"owner":{"mid":11,"name":"歌手甲"},"stat":{"view":125000}},
				{"bvid":"BV1pop2222222","title":"无播放数","pic":"http://i0.hdslb.com/hot2.jpg","duration":180,"owner":{"mid":12,"name":"歌手乙"},"stat":{"view":0}}
			]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	page, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}, 1)
	if err != nil {
		t.Fatalf("BrowsePopular failed: %v", err)
	}
	if page.Title != "B 站全站热门" || page.Description != "哔哩哔哩全站综合热门视频" || !page.HasMore || page.Page != 1 {
		t.Fatalf("unexpected page meta: %+v", page)
	}
	if len(page.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(page.Entries))
	}
	e0 := page.Entries[0]
	if e0.Title != "全站热歌" || e0.Subtitle != "歌手甲 · 12.5万播放" || e0.Cover != "https://i0.hdslb.com/hot1.jpg" || e0.Track == nil {
		t.Fatalf("unexpected entry[0]: %+v", e0)
	}
	if e0.Track.ExternalID != "BV1pop1111111" || e0.Track.Cover != e0.Cover || e0.Track.Duration != 215 || e0.Track.Artist != "歌手甲" {
		t.Fatalf("unexpected track[0]: %+v", e0.Track)
	}
	e1 := page.Entries[1]
	if e1.Subtitle != "歌手乙" || e1.Cover != "https://i0.hdslb.com/hot2.jpg" {
		t.Fatalf("unexpected entry[1]: %+v", e1)
	}
}

func TestBrowseRanking(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3","b_4":"b4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/web-interface/ranking/v2":
			q := r.URL.Query()
			if q.Get("type") != "all" || q.Get("w_rid") == "" || q.Get("wts") == "" {
				t.Fatalf("missing ranking params: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[
				{"bvid":"BV1rnk1111111","title":"榜首曲目","pic":"//i0.hdslb.com/rank1.jpg","duration":240,"owner":{"mid":21,"name":"乐队A"},"stat":{"view":2500000}}
			]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	cases := []struct {
		id        string
		wantTitle string
	}{
		{"0", "全站排行榜"},
		{"3", "B 站音乐排行榜"},
		{"119", "鬼畜排行榜"},
		{"999", "B 站分区排行榜 (#999)"},
	}
	for _, tc := range cases {
		page, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: tc.id}, 1)
		if err != nil {
			t.Fatalf("BrowseRanking(%s) failed: %v", tc.id, err)
		}
		if page.Title != tc.wantTitle || page.HasMore {
			t.Fatalf("rid=%s: title=%q hasMore=%v", tc.id, page.Title, page.HasMore)
		}
		if len(page.Entries) != 1 || page.Entries[0].Cover != "https://i0.hdslb.com/rank1.jpg" || page.Entries[0].Track == nil {
			t.Fatalf("rid=%s: entries=%+v", tc.id, page.Entries)
		}
	}
}

func TestBrowseRegionMusicAndSubRegions(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3","b_4":"b4"}}`))
		case "/x/web-interface/ranking/region":
			q := r.URL.Query()
			switch q.Get("rid") {
			case "3":
				_, _ = w.Write([]byte(`{"code":0,"data":[
					{"aid":"101","bvid":"BV1mus1111111","title":"音乐区动态","pic":"http://i0.hdslb.com/m1.jpg","duration":"3:15","mid":31,"author":"音乐UP","play":42000}
				]}`))
			case "28":
				_, _ = w.Write([]byte(`{"code":0,"data":[
					{"aid":"102","bvid":"BV1ori1111111","title":"原创佳作","pic":"//i0.hdslb.com/o1.jpg","duration":"3:40","mid":32,"author":"原创UP","play":9800}
				]}`))
			default:
				t.Fatalf("unexpected rid: %s", q.Get("rid"))
			}
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	// rid=3: 仅展示 7 个音乐子分区目录，不与音乐排行榜重复拉取主区视频。
	p1, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"}, 1)
	if err != nil {
		t.Fatalf("BrowseRegion(3, 1) failed: %v", err)
	}
	if p1.Title != "B 站音乐分区" || p1.HasMore {
		t.Fatalf("unexpected meta: %+v", p1)
	}
	if len(p1.Entries) != 7 {
		t.Fatalf("len(Entries) = %d, want 7 sub-regions", len(p1.Entries))
	}
	wantSubIDs := []string{"28", "31", "30", "59", "193", "29", "130"}
	for i, wantID := range wantSubIDs {
		e := p1.Entries[i]
		wantRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: wantID}
		if e.Ref != wantRef || e.Track != nil {
			t.Fatalf("sub-region[%d] = %+v, want ref %+v", i, e, wantRef)
		}
	}

	// 子分区 rid=28: 直接展示原创音乐视频。
	pSub, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "28"}, 1)
	if err != nil {
		t.Fatalf("BrowseRegion(28, 1) failed: %v", err)
	}
	if pSub.Title != "原创音乐" || pSub.HasMore || len(pSub.Entries) != 1 {
		t.Fatalf("unexpected sub-region page: %+v", pSub)
	}
	if pSub.Entries[0].Cover != "https://i0.hdslb.com/o1.jpg" || pSub.Entries[0].Subtitle != "原创UP · 9800播放" {
		t.Fatalf("unexpected sub-region entry: %+v", pSub.Entries[0])
	}
}

func TestBrowseRegionsDirectory(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("BrowseRegions should be static and make no HTTP calls, got %s", r.URL.Path)
	})

	page, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegions}, 1)
	if err != nil {
		t.Fatalf("BrowseRegions failed: %v", err)
	}
	if page.Title != "B 站更多分区" || page.Description != "选择任意分区浏览热门排行，也可将分区添加为曲库歌单" || page.HasMore {
		t.Fatalf("unexpected directory meta: %+v", page)
	}
	want := []struct {
		title string
		id    string
	}{
		{"全站总榜", "0"},
		{"动画", "1"},
		{"鬼畜", "119"},
		{"舞蹈", "129"},
		{"游戏", "4"},
		{"知识", "36"},
		{"科技", "188"},
		{"生活", "160"},
		{"影视", "181"},
		{"娱乐", "5"},
	}
	if len(page.Entries) != len(want) {
		t.Fatalf("len(Entries) = %d, want %d", len(page.Entries), len(want))
	}
	for i, w := range want {
		got := page.Entries[i]
		wantRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: w.id}
		if got.Title != w.title || got.Ref != wantRef || got.Track != nil {
			t.Fatalf("entry[%d] = %+v, want title=%q ref=%+v", i, got, w.title, wantRef)
		}
		if err := source.ValidateBrowseRef(got.Ref); err != nil {
			t.Fatalf("entry[%d] invalid ref: %v", i, err)
		}
	}
}

func TestBrowseUserPropagatesCover(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3","b_4":"b4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/space/wbi/acc/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"name":"音乐UP","face":"https://i0.hdslb.com/face.jpg","sign":"简介"}}`))
		case "/x/polymer/web-space/seasons_series_list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items_lists":{"page":{"total":0},"seasons_list":[],"series_list":[]}}}`))
		case "/x/space/wbi/arc/search":
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":{"vlist":[{"bvid":"BV1up11111111","title":"投稿一","author":"音乐UP","pic":"//i0.hdslb.com/up1.jpg","length":"03:20","play":15000}]},"page":{"count":1}}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	page, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"}, 1)
	if err != nil {
		t.Fatalf("BrowseUser failed: %v", err)
	}
	if page.Title != "音乐UP" || page.Cover != "https://i0.hdslb.com/face.jpg" || len(page.Entries) != 1 {
		t.Fatalf("unexpected user page: %+v", page)
	}
	e := page.Entries[0]
	if e.Cover != "https://i0.hdslb.com/up1.jpg" || e.Track == nil || e.Track.Cover != e.Cover || e.Subtitle != "音乐UP · 1.5万播放" {
		t.Fatalf("cover not propagated on BrowseUser entry: %+v", e)
	}
}

func TestBrowseValidationErrors(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("invalid ref should fail before HTTP request: %s", r.URL.Path)
	})

	badRefs := []source.BrowseRef{
		{Source: source.NetEase, Kind: source.BrowseDaily},
		{Source: source.Bilibili, Kind: source.BrowsePopular, ID: "1"},
		{Source: source.Bilibili, Kind: source.BrowseRegions, ID: "1"},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "-1"},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "abc"},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "0"},
		{Source: source.Bilibili, Kind: source.BrowseUser, ID: ""},
		{Source: source.Bilibili, Kind: source.BrowseDaily},
	}
	for _, ref := range badRefs {
		if _, err := s.Browse(context.Background(), ref, 1); err == nil {
			t.Fatalf("expected error for invalid ref %+v", ref)
		}
	}
}

func TestTrackProfilesWithPartsAndSeason(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"aid":1,"bvid":"BV17x411w7KC","videos":3,"title":"多P合集视频","pic":"//i0.hdslb.com/v.jpg","duration":600,
			"owner":{"mid":42,"name":"音乐UP"},
			"pages":[
				{"cid":11,"page":1,"part":"曲1","duration":200},
				{"cid":12,"page":2,"part":"曲2","duration":200},
				{"cid":13,"page":3,"part":"曲3","duration":200}
			],
			"ugc_season":{"id":777,"title":"专辑合集","cover":"//i0.hdslb.com/s.jpg","mid":42,"ep_count":8}
		}}`))
	})

	entries, err := s.TrackProfiles(context.Background(), source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC"})
	if err != nil {
		t.Fatalf("TrackProfiles failed: %v", err)
	}
	assertBrowseEntryInvariant(t, entries)
	if len(entries) != 3 {
		t.Fatalf("len(entries) = %d, want 3: %+v", len(entries), entries)
	}
	if entries[0].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"}) {
		t.Fatalf("entries[0] = %+v", entries[0])
	}
	if entries[1].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV17x411w7KC"}) || entries[1].Subtitle != "共 3 个分 P" {
		t.Fatalf("entries[1] = %+v", entries[1])
	}
	if entries[2].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "42:777"}) || entries[2].Title != "专辑合集" || entries[2].Subtitle != "合集 · 共 8 集" {
		t.Fatalf("entries[2] = %+v", entries[2])
	}
}

func TestBrowseNewBilibiliPages(t *testing.T) {
	s, _ := newBrowseTestSource(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":99,"uname":"本人","wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3","b_4":"b4"}}`))
		case "/x/space/wbi/acc/info":
			_, _ = w.Write([]byte(`{"code":0,"data":{"name":"音乐UP","face":"https://i0.hdslb.com/face.jpg","sign":"简介"}}`))
		case "/x/space/wbi/arc/search":
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":{"vlist":[{"bvid":"BV17x411w7KC","title":"投稿","author":"音乐UP","pic":"//i0.hdslb.com/up1.jpg","length":"03:20","play":100}]},"page":{"count":1}}}`))
		case "/x/polymer/web-space/seasons_series_list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"items_lists":{
				"page":{"page_num":1,"page_size":20,"total":2},
				"seasons_list":[{"meta":{"season_id":101,"mid":42,"name":"精选合集","cover":"//i0.hdslb.com/s1.jpg","total":5}}],
				"series_list":[{"meta":{"series_id":202,"mid":42,"name":"翻唱系列","total":3},"archives":[{"pic":"//i0.hdslb.com/s2.jpg"}]}]
			}}}`))
		case "/x/polymer/web-space/seasons_archives_list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"meta":{"name":"精选合集","cover":"//i0.hdslb.com/s1.jpg","total":1},"page":{"page_num":1,"page_size":30,"total":1},"archives":[{"bvid":"BV17x411w7KC","title":"合集曲","pic":"//i0.hdslb.com/a1.jpg","duration":200,"videos":2}]}}`))
		case "/x/series/archives":
			_, _ = w.Write([]byte(`{"code":0,"data":{"page":{"num":1,"size":30,"total":1},"archives":[{"bvid":"BV1xx411c7mD","title":"系列曲","pic":"//i0.hdslb.com/a2.jpg","duration":180}]}}`))
		case "/x/v3/fav/resource/list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"title":"华语歌单","cover":"//i0.hdslb.com/fav.jpg","media_count":1},"has_more":false,"medias":[{"bvid":"BV17x411w7KC","title":"收藏曲","cover":"//i0.hdslb.com/f1.jpg","duration":210,"page":4,"upper":{"name":"歌手"}}]}}`))
		case "/x/v2/history/toview":
			_, _ = w.Write([]byte(`{"code":0,"data":{"count":1,"list":[{"bvid":"BV1Q541167Qg","title":"稍后听","pic":"//i0.hdslb.com/w1.jpg","duration":190,"videos":2,"owner":{"mid":7,"name":"作者"}}]}}`))
		case "/x/v3/fav/folder/collected/list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"has_more":false,"list":[
				{"id":101,"mid":42,"title":"订阅合集","cover":"//i0.hdslb.com/c1.jpg","media_count":5,"type":21,"upper":{"mid":42,"name":"UP1"}},
				{"id":888,"mid":43,"title":"订阅收藏夹","cover":"//i0.hdslb.com/c2.jpg","media_count":12,"type":11,"upper":{"mid":43,"name":"UP2"}}
			]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	// BrowseUser with collections prepends BrowseUserCollections entry.
	userPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"}, 1)
	if err != nil {
		t.Fatalf("BrowseUser failed: %v", err)
	}
	assertBrowseEntryInvariant(t, userPage.Entries)
	if len(userPage.Entries) != 2 || userPage.Entries[0].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUserCollections, ID: "42"}) || userPage.Entries[1].Track == nil {
		t.Fatalf("unexpected user page with collections: %+v", userPage.Entries)
	}

	// BrowseUserCollections
	ucPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUserCollections, ID: "42"}, 1)
	if err != nil || len(ucPage.Entries) != 2 {
		t.Fatalf("BrowseUserCollections: %+v err=%v", ucPage, err)
	}
	assertBrowseEntryInvariant(t, ucPage.Entries)
	if ucPage.Entries[0].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "42:101"}) ||
		ucPage.Entries[1].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeries, ID: "42:202"}) {
		t.Fatalf("unexpected user-collections entries: %+v", ucPage.Entries)
	}

	// BrowseSeason
	seasonPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "42:101"}, 1)
	if err != nil || seasonPage.Title != "精选合集" || len(seasonPage.Entries) != 1 || seasonPage.Entries[0].Track.PartCount != 2 {
		t.Fatalf("BrowseSeason: %+v err=%v", seasonPage, err)
	}
	assertBrowseEntryInvariant(t, seasonPage.Entries)

	// BrowseSeries
	seriesPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeries, ID: "42:202"}, 1)
	if err != nil || len(seriesPage.Entries) != 1 || seriesPage.Entries[0].Track.ExternalID != "BV1xx411c7mD" {
		t.Fatalf("BrowseSeries: %+v err=%v", seriesPage, err)
	}
	assertBrowseEntryInvariant(t, seriesPage.Entries)

	// BrowseFavorite
	favPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseFavorite, ID: "888"}, 1)
	if err != nil || favPage.Title != "华语歌单" || len(favPage.Entries) != 1 || favPage.Entries[0].Track.PartCount != 4 {
		t.Fatalf("BrowseFavorite: %+v err=%v", favPage, err)
	}
	assertBrowseEntryInvariant(t, favPage.Entries)

	// BrowseWatchLater
	wlPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseWatchLater}, 1)
	if err != nil || wlPage.Title != "稍后再看" || len(wlPage.Entries) != 1 || wlPage.Entries[0].Track.PartCount != 2 {
		t.Fatalf("BrowseWatchLater: %+v err=%v", wlPage, err)
	}
	assertBrowseEntryInvariant(t, wlPage.Entries)

	// BrowseCollected
	colPage, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseCollected}, 1)
	if err != nil || len(colPage.Entries) != 2 {
		t.Fatalf("BrowseCollected: %+v err=%v", colPage, err)
	}
	assertBrowseEntryInvariant(t, colPage.Entries)
	if colPage.Entries[0].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseSeason, ID: "42:101"}) ||
		colPage.Entries[1].Ref != (source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseFavorite, ID: "888"}) {
		t.Fatalf("unexpected collected entries: %+v", colPage.Entries)
	}
}
