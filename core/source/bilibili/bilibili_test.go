package bilibili

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestMetadataAndQualityMapping(t *testing.T) {
	s := New(bili.New())
	if s.ID() != source.Bilibili || s.Name() != "Bilibili" {
		t.Fatalf("音源标识不符: %s %s", s.ID(), s.Name())
	}
	if !s.Caps().Has(source.CapMultiPart) || !s.Caps().Has(source.CapRemotePlaylists) || !s.Caps().Has(source.CapPlaylistWrite) {
		t.Fatal("B 站能力位不完整")
	}
	cases := map[source.Quality]bili.Quality{
		source.QualityAuto:     bili.QualityAuto,
		source.QualityHigh:     bili.QualityHigh,
		source.QualityLossless: bili.QualityLossless,
	}
	for in, want := range cases {
		if got := mapQuality(in); got != want {
			t.Fatalf("mapQuality(%v) = %v，期望 %v", in, got, want)
		}
	}
	if timeMS(1500) != 1500*time.Millisecond {
		t.Fatal("timeMS 换算错误")
	}
}

// 新能力是可选接口；原有 Source 契约不要求本地音源提供评论。
func TestContentCapabilitiesAndMapping(t *testing.T) {
	s := New(bili.New())
	if !s.Caps().Has(source.CapComments) || !s.Caps().Has(source.CapRelated) {
		t.Fatal("missing content capabilities")
	}
	created := time.Unix(1700000000, 0)
	got := convertComments([]bili.Comment{{
		ID: "1", Author: "读者", AuthorID: "11", Avatar: "https://avatar", Content: "正文", Likes: 3, CreatedAt: created, ReplyCount: 4,
		AuthorLevel: 6, AuthorBadges: []string{"UP主"}, Location: "山东", Hot: true, Pinned: true, UpLiked: true,
		Replies: []bili.Comment{{
			ID: "3", ParentID: "2", RootID: "1", Content: "回复",
			Quoted:  &bili.CommentQuote{ID: "2", Author: "甲", AuthorID: "22", Content: "原文"},
			Replies: []bili.Comment{{ID: "4"}},
		}},
	}})
	want := []source.Comment{{
		ID: "1", Author: "读者", AuthorRef: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "11"},
		Avatar: "https://avatar", Content: "正文", Likes: 3, CreatedAt: created, ReplyCount: 4,
		AuthorLevel: 6, AuthorBadges: []string{"UP主"}, Location: "山东", Hot: true, Pinned: true, UpLiked: true,
		Replies: []source.Comment{{
			ID: "3", ParentID: "2", RootID: "1", Content: "回复",
			Quoted: &source.CommentQuote{ID: "2", Author: "甲", AuthorRef: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "22"}, Content: "原文"},
		}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mapping: %+v", got)
	}
}

type commentTransport func(*http.Request) (*http.Response, error)

func (f commentTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCommentReplies(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	calls := 0
	http.DefaultTransport = commentTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		q := r.URL.Query()
		var body string
		switch {
		case calls == 1 && r.URL.Path == "/x/web-interface/view" && q.Get("bvid") == "BVtest":
			body = `{"code":0,"data":{"aid":123,"pages":[{"cid":456}]}}`
		case calls == 2 && r.URL.Path == "/x/v2/reply/reply" && q.Get("oid") == "123" && q.Get("root") == "42" && q.Get("pn") == "2":
			body = `{"code":0,"data":{"root":{"rpid":42,"member":{"mid":"11"}},"page":{"count":60},"replies":[{"rpid":43,"parent":42,"root":42}]}}`
		default:
			t.Fatalf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	s := New(bili.New())
	if _, err := s.CommentReplies(context.Background(), source.Ref{Source: source.NetEase}, "42", 1); err == nil || calls != 0 {
		t.Fatalf("invalid ref: %v calls=%d", err, calls)
	}
	p, err := s.CommentReplies(context.Background(), source.Ref{Source: source.Bilibili, ExternalID: "BVtest"}, "42", 2)
	if err != nil || calls != 2 || p.Page != 2 || p.HasMore || p.Notice == "" || p.Root == nil || p.Root.ID != "42" || p.Root.AuthorRef.ID != "11" || len(p.Comments) != 1 || p.Comments[0].ParentID != "42" {
		t.Fatalf("floor: %+v %v calls=%d", p, err, calls)
	}
}

func TestFormatPartTitle(t *testing.T) {
	cases := []struct {
		video, part        string
		page, total        int
		wantTitle, wantAlb string
	}{
		{"单P歌曲", "单P歌曲", 1, 1, "单P歌曲", ""},
		{"演唱会全集", "晴天", 1, 3, "晴天", "演唱会全集"},
		{"演唱会全集", "七里香", 2, 3, "七里香", "演唱会全集"},
		{"白噪音", "P1", 1, 3, "白噪音", ""},
		{"白噪音", "p2", 2, 3, "白噪音 · P2", "白噪音"},
		{"白噪音", "03", 3, 3, "白噪音 · P3", "白噪音"},
		{"白噪音", "白噪音", 2, 3, "白噪音 · P2", "白噪音"},
		{"白噪音", "  ", 2, 3, "白噪音 · P2", "白噪音"},
		{"合集", "P1 序曲", 1, 2, "P1 序曲", "合集"},
	}
	for _, tc := range cases {
		gotTitle, gotAlb := formatPartTitle(tc.video, tc.part, tc.page, tc.total)
		if gotTitle != tc.wantTitle || gotAlb != tc.wantAlb {
			t.Fatalf("formatPartTitle(%q, %q, %d, %d) = (%q, %q), want (%q, %q)",
				tc.video, tc.part, tc.page, tc.total, gotTitle, gotAlb, tc.wantTitle, tc.wantAlb)
		}
	}
}

func TestResolveMultiPartMatchesBrowseVideoParts(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/view":
			_, _ = w.Write([]byte(`{"code":0,"data":{
				"aid":100,"bvid":"BV17x411w7KC","videos":2,"title":"周董现场合集","pic":"//i0.hdslb.com/live.jpg","duration":500,
				"owner":{"mid":42,"name":"乐队"},
				"pages":[
					{"cid":101,"page":1,"part":"晴天","duration":240},
					{"cid":102,"page":2,"part":"P2","duration":260}
				]
			}}`))
		case "/x/player/playurl":
			_, _ = w.Write([]byte(`{"code":0,"data":{"dash":{"duration":240,"audio":[{"id":30280,"baseUrl":"https://cdn/a.m4s","bandwidth":200000,"codecs":"mp4a.40.2"}]}}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	s := New(c)

	res1, err := s.Resolve(context.Background(), source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC", Page: 1}, source.QualityAuto)
	if err != nil {
		t.Fatalf("Resolve P1 failed: %v", err)
	}
	if res1.Track.Title != "晴天" || res1.Track.Album != "周董现场合集" || res1.Track.PartCount != 2 {
		t.Fatalf("unexpected P1 track: %+v", res1.Track)
	}
	res2, err := s.Resolve(context.Background(), source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC", Page: 2}, source.QualityAuto)
	if err != nil {
		t.Fatalf("Resolve P2 failed: %v", err)
	}
	if res2.Track.Title != "周董现场合集 · P2" || res2.Track.Album != "周董现场合集" || res2.Track.PartCount != 2 {
		t.Fatalf("unexpected P2 track: %+v", res2.Track)
	}

	page, err := s.Browse(context.Background(), source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: "BV17x411w7KC"}, 1)
	if err != nil {
		t.Fatalf("BrowseVideoParts failed: %v", err)
	}
	if len(page.Entries) != 2 {
		t.Fatalf("len(Entries) = %d, want 2", len(page.Entries))
	}
	if page.Entries[0].Track.Title != res1.Track.Title || page.Entries[0].Track.Album != res1.Track.Album {
		t.Fatalf("P1 mismatch between Resolve and BrowseVideoParts: %+v vs %+v", res1.Track, page.Entries[0].Track)
	}
	if page.Entries[1].Track.Title != res2.Track.Title || page.Entries[1].Track.Album != res2.Track.Album {
		t.Fatalf("P2 mismatch between Resolve and BrowseVideoParts: %+v vs %+v", res2.Track, page.Entries[1].Track)
	}
}

func TestRemotePlaylistsCollectedAndDegradation(t *testing.T) {
	failCollected := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":true,"mid":99,"uname":"测试号"}}`))
		case "/x/v3/fav/folder/created/list-all":
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"id":1001,"title":"默认收藏夹","media_count":10}]}}`))
		case "/x/v3/fav/folder/collected/list":
			if failCollected {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"has_more":false,"list":[
				{"id":1001,"mid":99,"title":"重复收藏夹","media_count":10,"type":11},
				{"id":2002,"mid":50,"title":"订阅收藏夹","media_count":20,"type":11},
				{"id":3003,"mid":60,"title":"订阅合集","media_count":15,"type":21}
			]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	c.SetCookies(map[string]string{"SESSDATA": "ok"})
	s := New(c)

	pls, err := s.RemotePlaylists(context.Background())
	if err != nil {
		t.Fatalf("RemotePlaylists failed: %v", err)
	}
	if len(pls) != 4 {
		t.Fatalf("len(pls) = %d, want 4: %+v", len(pls), pls)
	}
	if pls[0].ID != "bili-fav-1001" || pls[0].ReadOnly ||
		pls[1].ID != "bili-fav-2002" || !pls[1].ReadOnly ||
		pls[2].ID != "bili-season-60-3003" || pls[2].RemoteID != "season:60:3003" || !pls[2].ReadOnly ||
		pls[3].ID != "bili-watchlater" || pls[3].RemoteID != "watchlater" || !pls[3].ReadOnly {
		t.Fatalf("unexpected playlists: %+v", pls)
	}

	// 订阅接口失败时应温和降级，仍返回自建收藏夹和稍后再看。
	failCollected = true
	pls2, err := s.RemotePlaylists(context.Background())
	if err != nil {
		t.Fatalf("RemotePlaylists should degrade gracefully, got %v", err)
	}
	if len(pls2) != 2 || pls2[0].ID != "bili-fav-1001" || pls2[0].ReadOnly || pls2[1].ID != "bili-watchlater" || !pls2[1].ReadOnly {
		t.Fatalf("unexpected degraded playlists: %+v", pls2)
	}
}

func TestPagedPlaylistReaderAndNo300Cap(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/v3/fav/resource/list":
			pn, _ := strconv.Atoi(r.URL.Query().Get("pn"))
			// 共 18 页，每页 20 首 = 360 首，验证突破原 300 硬上限。
			hasMore := pn < 18
			var medias []string
			for i := 0; i < 20; i++ {
				idx := (pn-1)*20 + i + 1
				medias = append(medias, fmt.Sprintf(`{"bvid":"BV1%09d","title":"Track %d","duration":180,"page":2,"upper":{"name":"UP"}}`, idx, idx))
			}
			_, _ = fmt.Fprintf(w, `{"code":0,"data":{"info":{"title":"大收藏夹","media_count":360},"has_more":%t,"medias":[%s]}}`, hasMore, strings.Join(medias, ","))
		case "/x/polymer/web-space/seasons_archives_list":
			_, _ = w.Write([]byte(`{"code":0,"data":{"meta":{"name":"合集","total":1},"page":{"page_num":1,"page_size":30,"total":1},"archives":[{"bvid":"BV17x411w7KC","title":"合集曲1","duration":200,"videos":3}]}}`))
		case "/x/series/archives":
			_, _ = w.Write([]byte(`{"code":0,"data":{"page":{"num":1,"size":30,"total":1},"archives":[{"bvid":"BV1xx411c7mD","title":"系列曲1","duration":150}]}}`))
		case "/x/v2/history/toview":
			_, _ = w.Write([]byte(`{"code":0,"data":{"count":1,"list":[{"bvid":"BV1Q541167Qg","title":"稍后再看1","duration":210,"videos":2,"owner":{"mid":1,"name":"作者"}}]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	s := New(c)

	if got := s.PlaylistTrackOrder("12345"); got != source.PlaylistOrderNewest {
		t.Fatalf("fav order = %q, want newest_first", got)
	}
	for _, rid := range []string{"season:1:2", "series:1:2", "watchlater", "invalid"} {
		if got := s.PlaylistTrackOrder(rid); got != source.PlaylistOrderUnknown {
			t.Fatalf("%s order = %q, want unknown", rid, got)
		}
	}

	tracks, err := s.PlaylistTracks(context.Background(), "12345")
	if err != nil {
		t.Fatalf("PlaylistTracks fav failed: %v", err)
	}
	if len(tracks) != 360 || tracks[0].PartCount != 2 {
		t.Fatalf("len=%d partCount=%d, want 360 and 2", len(tracks), tracks[0].PartCount)
	}

	page1, err := s.PlaylistTracksPage(context.Background(), "12345", 1)
	if err != nil || !page1.HasMore || page1.Total != 360 || len(page1.Tracks) != 20 {
		t.Fatalf("fav page1: %+v err=%v", page1, err)
	}

	seasonPage, err := s.PlaylistTracksPage(context.Background(), "season:10:20", 1)
	if err != nil || seasonPage.HasMore || len(seasonPage.Tracks) != 1 || seasonPage.Tracks[0].PartCount != 3 {
		t.Fatalf("season page: %+v err=%v", seasonPage, err)
	}
	seriesTracks, err := s.PlaylistTracks(context.Background(), "series:10:30")
	if err != nil || len(seriesTracks) != 1 || seriesTracks[0].ExternalID != "BV1xx411c7mD" {
		t.Fatalf("series tracks: %+v err=%v", seriesTracks, err)
	}
	wlPage, err := s.PlaylistTracksPage(context.Background(), "watchlater", 1)
	if err != nil || wlPage.HasMore || len(wlPage.Tracks) != 1 || wlPage.Tracks[0].PartCount != 2 {
		t.Fatalf("watchlater page: %+v err=%v", wlPage, err)
	}
	wlPage2, err := s.PlaylistTracksPage(context.Background(), "watchlater", 2)
	if err != nil || wlPage2.HasMore || len(wlPage2.Tracks) != 0 {
		t.Fatalf("watchlater page2 should be empty: %+v err=%v", wlPage2, err)
	}

	// 只读歌单写入应返回清晰错误。
	for _, roID := range []string{"season:10:20", "series:10:30", "watchlater"} {
		err := s.AddToPlaylist(context.Background(), roID, source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC"})
		if err == nil || !strings.Contains(err.Error(), "只读") {
			t.Fatalf("AddToPlaylist(%q) err = %v, want read-only error", roID, err)
		}
	}
}

func TestRelatedMapsPartCount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/archive/related" || r.URL.Query().Get("bvid") != "BV17x411w7KC" {
			t.Fatalf("unexpected request: %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":[
			{"bvid":"BV1multi","title":"多P推荐","videos":5,"owner":{"name":"UP"},"pic":"//cover","duration":240,"stat":{"view":1000}},
			{"bvid":"BV1single","title":"单P推荐","videos":1,"owner":{"name":"UP2"},"duration":120,"play":200}
		]}`))
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	s := New(c)

	got, err := s.Related(context.Background(), source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC"})
	if err != nil || len(got) != 2 {
		t.Fatalf("Related failed: %+v err=%v", got, err)
	}
	if got[0].Track.ExternalID != "BV1multi" || got[0].Track.PartCount != 5 || got[0].Play != 1000 {
		t.Fatalf("unexpected first candidate: %+v", got[0])
	}
	if got[1].Track.ExternalID != "BV1single" || got[1].Track.PartCount != 1 || got[1].Play != 200 {
		t.Fatalf("unexpected second candidate: %+v", got[1])
	}
}
