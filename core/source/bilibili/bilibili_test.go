package bilibili

import (
	"context"
	"io"
	"net/http"
	"reflect"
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
