package rpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type commentSource struct{ *bilibili.Source }

func (commentSource) Comments(_ context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	return source.CommentPage{Page: page, Comments: []source.Comment{{ID: "7", Content: ref.ExternalID, Pinned: true}}}, nil
}

func (commentSource) CommentReplies(_ context.Context, ref source.Ref, id string, page int) (source.CommentPage, error) {
	return source.CommentPage{
		Page: page, Root: &source.Comment{ID: id, Content: ref.ExternalID},
		Comments: []source.Comment{{ID: "9", RootID: id, UpLiked: true}},
	}, nil
}

func TestCommentsDispatch(t *testing.T) {
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Sources: source.NewRegistry(commentSource{bilibili.New(bili.New())}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s}}
	call := func(id any) (any, error) {
		t.Helper()
		params := map[string]any{
			"ref":  wire.FromRef(source.Ref{Source: source.Bilibili, ExternalID: "BV1"}),
			"page": 2,
		}
		if id != nil {
			params["comment_id"] = id
		}
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		return c.dispatch(t.Context(), "content.comments", raw)
	}
	for _, id := range []any{nil, "", "7"} {
		result, err := call(id)
		if err != nil {
			t.Fatal(err)
		}
		page := result.(wire.CommentPage)
		if page.Page != 2 || len(page.Comments) != 1 {
			t.Fatalf("page: %+v", page)
		}
		item := page.Comments[0]
		if id == "7" {
			if page.Root == nil || page.Root.ID != "7" || page.Root.Content != "BV1" || item.RootID != "7" || !item.UpLiked {
				t.Fatalf("thread: %+v", page)
			}
		} else if page.Root != nil || item.ID != "7" || item.Content != "BV1" || !item.Pinned {
			t.Fatalf("comments: %+v", page)
		}
	}
	if _, err := call(7); err != errParams {
		t.Fatalf("numeric comment ID: %v", err)
	}
}

func TestLyricsBindNoneDispatch(t *testing.T) {
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Sources: source.NewRegistry(commentSource{bilibili.New(bili.New())}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s}}
	song := wire.Song{
		ID:       "bilibili:BV1none:1",
		Source:   wire.SourceID(source.Bilibili),
		RemoteID: "BV1none",
		Page:     1,
		CID:      wire.Decimal("0"),
		Title:    "无歌词曲目",
	}

	for _, cand := range []map[string]any{
		{"kind": "none"},
		{"kind": "none", "source": "", "cid": "0", "lrclib_id": "0", "page": 1},
	} {
		raw, err := json.Marshal(map[string]any{"song": song, "candidate": cand})
		if err != nil {
			t.Fatal(err)
		}
		previewAny, err := c.dispatch(t.Context(), "lyrics.preview", raw)
		if err != nil {
			t.Fatalf("lyrics.preview(none) failed for %+v: %v", cand, err)
		}
		preview := previewAny.(wire.LyricPreview)
		if preview.Label != "已关闭歌词" || preview.Binding.Kind != wire.BindingKind("none") {
			t.Fatalf("unexpected preview: %+v", preview)
		}
		if _, err := c.dispatch(t.Context(), "lyrics.bind", raw); err != nil {
			t.Fatalf("lyrics.bind(none) failed for %+v: %v", cand, err)
		}
	}

	getRaw, _ := json.Marshal(map[string]any{"song": song})
	gotAny, err := c.dispatch(t.Context(), "lyrics.get", getRaw)
	if err != nil {
		t.Fatalf("lyrics.get failed: %v", err)
	}
	got := gotAny.(wire.LyricsResult)
	if !got.Bound || got.Binding == nil || got.Binding.Kind != wire.BindingKind("none") || len(got.Lines) != 0 || got.Source != "已关闭歌词" {
		t.Fatalf("unexpected lyrics.get result: %+v", got)
	}

	unbindRaw, _ := json.Marshal(map[string]any{"id": song.ID})
	if _, err := c.dispatch(t.Context(), "lyrics.unbind", unbindRaw); err != nil {
		t.Fatalf("lyrics.unbind failed: %v", err)
	}
}
