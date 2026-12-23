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
	return New(client), srv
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
