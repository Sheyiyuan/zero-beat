package netease

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type browseTransport func(*http.Request) (*http.Response, error)

func (f browseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func mockBrowseHTTP(t *testing.T, f func(*http.Request) string) {
	t.Helper()
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = browseTransport(func(r *http.Request) (*http.Response, error) {
		body := f(r)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
}

const programFixture = `{"code":200,"program":{"id":77,"name":"节目标题","duration":123000,"coverUrl":"//cover","mainSong":{"id":999},"dj":{"userId":12,"nickname":"主播"},"radio":{"id":8,"name":"电台"}}}`

func TestProgramIdentityPlaybackCommentsAndStore(t *testing.T) {
	c := New()
	calls := 0
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		switch r.URL.Path {
		case "/weapi/dj/program/detail":
			return programFixture
		case "/weapi/song/enhance/player/url":
			if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
				t.Fatalf("invalid weapi request: %v", r.Form)
			}
			return `{"code":200,"data":[{"id":77,"url":"https://audio.example/wrong.mp3"},{"id":999,"url":"https://audio.example/a.mp3","type":"mp3","br":128000,"code":200}]}`
		case "/weapi/v1/resource/comments/A_DJ_1_77":
			return `{"code":200,"more":false,"comments":[{"commentId":1,"content":"节目评论","user":{"userId":12,"nickname":"主播"}}]}`
		default:
			t.Fatalf("unexpected request %s", r.URL)
			return ""
		}
	})
	ref := source.Ref{Source: source.NetEase, ExternalID: "program:77", Page: 1}
	resolved, err := c.Resolve(context.Background(), ref, source.QualityLossless)
	if err != nil || resolved.Track.ExternalID != "program:77" || resolved.Track.Title != "节目标题" || resolved.Stream.URL != "https://audio.example/a.mp3" {
		t.Fatalf("%+v %v", resolved, err)
	}
	song := app.SongFromTrack(resolved.Track)
	if app.RefFromSong(song) != ref || song.ID != "netease:program:77:1" {
		t.Fatalf("identity lost in persistence: %+v", song)
	}
	comments, err := c.Comments(context.Background(), ref, 1)
	if err != nil || len(comments.Comments) != 1 || comments.Comments[0].AuthorRef.ID != "12" {
		t.Fatalf("%+v %v", comments, err)
	}
	links, err := c.TrackProfiles(context.Background(), ref)
	if err != nil || len(links) != 2 || links[0].Ref.Kind != source.BrowseRadio || links[1].Ref.Kind != source.BrowseUser {
		t.Fatalf("%+v %v", links, err)
	}
	before := calls
	if _, _, err := c.Lyrics(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if err := c.AddToPlaylist(context.Background(), "1", ref); err == nil {
		t.Fatal("program accepted into cloud song playlist")
	}
	if calls != before {
		t.Fatal("unnecessary request")
	}
}
func TestBrowseProfilesAndCollections(t *testing.T) {
	c := New()
	mockBrowseHTTP(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/weapi/v3/song/detail":
			return `{"code":200,"songs":[{"id":1,"name":"作品","ar":[{"id":3,"name":"甲"},{"id":4,"name":"乙"},{"id":3,"name":"甲"}]}]}`
		case "/weapi/v1/artist/3":
			return `{"code":200,"artist":{"id":3,"name":"甲","briefDesc":"简介","picUrl":"//avatar"}}`
		case "/weapi/v1/artist/songs":
			return `{"code":200,"more":true,"songs":[{"id":2,"name":"第二页作品","ar":[{"name":"甲"}]}]}`
		case "/weapi/v1/user/detail/12":
			return `{"code":200,"profile":{"userId":12,"nickname":"用户","signature":"介绍"}}`
		case "/weapi/user/playlist":
			return `{"code":200,"more":true,"playlist":[{"id":9,"name":"公开歌单","coverImgUrl":"//pl-cover","trackCount":21}]}`
		case "/weapi/djradio/hot/v1":
			return `{"code":200,"hasMore":true,"djRadios":[{"id":8,"name":"电台","picUrl":"//radio-cover","programCount":21,"dj":{"nickname":"主播"}}]}`
		case "/weapi/djradio/get":
			return `{"code":200,"djRadio":{"id":8,"name":"电台","desc":"电台简介","picUrl":"//radio-cover","dj":{"userId":12,"nickname":"主播","avatarUrl":"//dj-avatar"}}}`
		case "/weapi/dj/program/byradio":
			return `{"code":200,"more":true,"count":21,"programs":[{"id":77,"name":"节目","coverUrl":"//prog-cover","mainSong":{"id":999}},{"id":78,"mainSong":{"id":0}}]}`
		case "/weapi/dj/program/12":
			return `{"code":200,"more":false,"programs":[]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})
	ctx := context.Background()
	links, err := c.TrackProfiles(ctx, source.Ref{Source: source.NetEase, ExternalID: "1"})
	if err != nil || len(links) != 2 {
		t.Fatalf("%+v %v", links, err)
	}
	p, err := c.Browse(ctx, links[0].Ref, 2)
	if err != nil || p.Title != "甲" || p.Page != 2 || !p.HasMore || p.Entries[0].Track.ExternalID != "2" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: "12"}, 1)
	if err != nil || len(p.Entries) != 2 || p.Entries[1].Ref.Kind != source.BrowsePlaylist || p.Entries[1].Cover != "https://pl-cover" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadios}, 1)
	if err != nil || len(p.Entries) != 5 || !p.HasMore {
		t.Fatalf("%+v %v", p, err)
	}
	if p.Entries[0].Ref.Kind != source.BrowseRadioSub || p.Entries[1].Ref.Kind != source.BrowseRadioRecommend ||
		p.Entries[2].Ref.Kind != source.BrowseRadioCategories || p.Entries[3].Ref.Kind != source.BrowseRadioPrograms {
		t.Fatalf("radios quick links mismatch: %+v", p.Entries[:4])
	}
	if p.Entries[4].Ref.Kind != source.BrowseRadio || p.Entries[4].Cover != "https://radio-cover" {
		t.Fatalf("radio entry mismatch: %+v", p.Entries[4])
	}
	p2, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadios}, 2)
	if err != nil || len(p2.Entries) != 1 || p2.Entries[0].Ref.Kind != source.BrowseRadio {
		t.Fatalf("page 2 should not repeat quick links: %+v %v", p2, err)
	}
	p, err = c.Browse(ctx, p.Entries[4].Ref, 1)
	if err != nil || len(p.Entries) != 2 || p.Entries[0].Cover != "https://dj-avatar" || p.Entries[1].Track.ExternalID != "program:77" || p.Entries[1].Cover != "https://prog-cover" {
		t.Fatalf("%+v %v", p, err)
	}
	p, err = c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUserPrograms, ID: "12"}, 1)
	if err != nil || p.HasMore || len(p.Entries) > 0 {
		t.Fatalf("empty programs: %+v %v", p, err)
	}
}

func TestPlaylistDetailsUseWeapiV6(t *testing.T) {
	c := New()
	var playlistRequests, songRequests int
	mockBrowseHTTP(t, func(r *http.Request) string {
		if r.Method != http.MethodPost {
			t.Fatalf("unexpected method %s for %s", r.Method, r.URL.Path)
		}
		switch r.URL.Path {
		case "/weapi/v6/playlist/detail":
			playlistRequests++
			return `{"code":200,"playlist":{"name":"公开歌单","tracks":[{"id":2,"name":"第二首"}],"trackIds":[{"id":1},{"id":2}]}}`
		case "/weapi/v3/song/detail":
			songRequests++
			if songRequests == 1 {
				return `{"code":200,"songs":[{"id":1,"name":"第一首"}]}`
			}
			return `{"code":200,"songs":[{"id":1,"name":"第一首"},{"id":2,"name":"第二首"}]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})
	ctx := context.Background()
	ref, err := source.ParseBrowseTarget("https://music.163.com/#/playlist?id=9")
	if err != nil {
		t.Fatal(err)
	}
	tracks, err := c.PlaylistTracks(ctx, ref.ID)
	if err != nil || len(tracks) != 2 || tracks[0].ExternalID != "1" || tracks[1].ExternalID != "2" {
		t.Fatalf("load playlist in track ID order: %+v %v", tracks, err)
	}
	page, err := c.Browse(ctx, ref, 1)
	if err != nil || page.Title != "公开歌单" || len(page.Entries) != 2 {
		t.Fatalf("browse playlist: %+v %v", page, err)
	}
	if playlistRequests != 2 || songRequests != 2 {
		t.Fatalf("unexpected request counts: playlist=%d songs=%d", playlistRequests, songRequests)
	}
}

func TestBrowseCancellationAndProtocolErrors(t *testing.T) {
	c := New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	mockBrowseHTTP(t, func(*http.Request) string { t.Fatal("canceled request reached transport"); return "" })
	if _, err := c.Browse(ctx, source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadios}, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, body := range []string{`{`, `{"code":301}`, `{"code":404}`} {
		var out browseResponse
		if err := callBrowse(context.Background(), "test", func() (float64, []byte) { return 200, []byte(body) }, &out); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}
func TestProgramAndProfileLinksAreDistinct(t *testing.T) {
	c := New()
	for _, raw := range []string{
		"program:77",
		"https://music.163.com/program?id=77",
		"https://music.163.com/#/program?id=77",
		"https://music.163.com/dj?id=77",
		"https://music.163.com/#/dj?id=77",
		"https://music.163.com/voice?id=77",
		"https://music.163.com/#/voice?id=77",
		"https://y.music.163.com/dj?id=77",
		"https://y.music.163.com/voice?id=77",
	} {
		r, ok, err := c.ParseTarget(raw, 0)
		if err != nil || !ok || r.ExternalID != "program:77" {
			t.Fatalf("%s: %+v %v", raw, r, err)
		}
	}
	for _, raw := range []string{"https://music.163.com/dj?id=abc", "https://music.163.com/#/voice?id=0"} {
		if _, ok, err := c.ParseTarget(raw, 0); !ok || err == nil {
			t.Fatalf("invalid dj/voice id should report error: %s -> ok=%v err=%v", raw, ok, err)
		}
	}
	for _, raw := range []string{"https://music.163.com/artist?id=3", "https://music.163.com/#/djradio?id=8", "https://evil-music.163.com/song?id=1"} {
		if _, ok, _ := c.ParseTarget(raw, 0); ok {
			t.Fatalf("non-song link accepted: %s", raw)
		}
	}
}
