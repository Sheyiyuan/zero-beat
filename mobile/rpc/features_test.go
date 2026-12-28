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

func TestLibraryAliasAndSongFromWireDispatch(t *testing.T) {
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Sources: source.NewRegistry(commentSource{bilibili.New(bili.New())}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s}}

	// Create a playlist and add a song so library.songs reflects CustomTitle.
	createRaw, _ := json.Marshal(map[string]any{"title": "别名测试"})
	plAny, err := c.dispatch(t.Context(), "library.create", createRaw)
	if err != nil {
		t.Fatalf("library.create failed: %v", err)
	}
	pl := plAny.(wire.Playlist)

	song := wire.Song{
		ID:          "bilibili:BV1alias:1",
		Source:      wire.SourceID(source.Bilibili),
		RemoteID:    "BV1alias",
		Page:        1,
		CID:         wire.Decimal("0"),
		Title:       "原始标题",
		CustomTitle: "透传别名",
	}
	// Verify songFromWire preserves CustomTitle.
	coreSong, err := songFromWire(song)
	if err != nil || coreSong.CustomTitle != "透传别名" {
		t.Fatalf("songFromWire CustomTitle = %q, err = %v", coreSong.CustomTitle, err)
	}

	addRaw, _ := json.Marshal(map[string]any{"action": "add", "target": pl.ID, "songs": []wire.Song{song}})
	if _, err := c.dispatch(t.Context(), "library.batch", addRaw); err != nil {
		t.Fatalf("library.batch add failed: %v", err)
	}

	// Initially empty alias.
	getRaw, _ := json.Marshal(map[string]any{"id": song.ID})
	gotAny, err := c.dispatch(t.Context(), "library.alias.get", getRaw)
	if err != nil {
		t.Fatalf("library.alias.get failed: %v", err)
	}
	if got := gotAny.(map[string]any)["custom_title"]; got != "" {
		t.Fatalf("initial custom_title = %q, want empty", got)
	}

	// Set alias (with whitespace to check trimming).
	setRaw, _ := json.Marshal(map[string]any{"id": song.ID, "title": "  新歌名  "})
	if _, err := c.dispatch(t.Context(), "library.alias.set", setRaw); err != nil {
		t.Fatalf("library.alias.set failed: %v", err)
	}

	gotAny, err = c.dispatch(t.Context(), "library.alias.get", getRaw)
	if err != nil {
		t.Fatalf("library.alias.get after set failed: %v", err)
	}
	if got := gotAny.(map[string]any)["custom_title"]; got != "新歌名" {
		t.Fatalf("custom_title after set = %q, want %q", got, "新歌名")
	}

	// library.songs returns projected custom_title.
	songsRaw, _ := json.Marshal(map[string]any{"playlist_id": pl.ID, "offset": 0, "limit": 10})
	songsAny, err := c.dispatch(t.Context(), MethodSongs, songsRaw)
	if err != nil {
		t.Fatalf("library.songs failed: %v", err)
	}
	songsBytes, err := json.Marshal(songsAny)
	if err != nil {
		t.Fatal(err)
	}
	var songsResp struct {
		Songs []wire.Song `json:"songs"`
	}
	if err := json.Unmarshal(songsBytes, &songsResp); err != nil {
		t.Fatal(err)
	}
	if len(songsResp.Songs) != 1 || songsResp.Songs[0].CustomTitle != "新歌名" {
		t.Fatalf("library.songs custom_title mismatch: %+v", songsResp.Songs)
	}

	// Empty song ID fails.
	badSetRaw, _ := json.Marshal(map[string]any{"id": "  ", "title": "无效"})
	if _, err := c.dispatch(t.Context(), "library.alias.set", badSetRaw); err == nil {
		t.Fatal("library.alias.set with empty id should fail")
	}

	// Clear alias with empty title.
	clearRaw, _ := json.Marshal(map[string]any{"id": song.ID, "title": ""})
	if _, err := c.dispatch(t.Context(), "library.alias.set", clearRaw); err != nil {
		t.Fatalf("library.alias.set clear failed: %v", err)
	}
	gotAny, err = c.dispatch(t.Context(), "library.alias.get", getRaw)
	if err != nil {
		t.Fatalf("library.alias.get after clear failed: %v", err)
	}
	if got := gotAny.(map[string]any)["custom_title"]; got != "" {
		t.Fatalf("custom_title after clear = %q, want empty", got)
	}
}

func TestOpenLinkBrowseRefDispatch(t *testing.T) {
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Sources: source.NewRegistry(commentSource{bilibili.New(bili.New())}),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s}}

	decodeResp := func(text string) (resp struct {
		Matched   bool            `json:"matched"`
		Kind      string          `json:"kind"`
		Ref       *wire.TrackRef  `json:"ref"`
		Song      *wire.Song      `json:"song"`
		BrowseRef *wire.BrowseRef `json:"browse_ref"`
	}) {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"text": text})
		res, err := c.dispatch(t.Context(), MethodOpenLink, raw)
		if err != nil {
			t.Fatalf("source.open_link(%q) failed: %v", text, err)
		}
		b, err := wire.Marshal(res)
		if err != nil {
			t.Fatalf("wire.Marshal(%q) failed: %v", text, err)
		}
		if err := json.Unmarshal(b, &resp); err != nil {
			t.Fatalf("unmarshal(%q) failed: %v", text, err)
		}
		return resp
	}

	// Browse link returns kind="browse", browse_ref populated, ref/song nil.
	browse := decodeResp("https://space.bilibili.com/12345/lists/67890?type=season")
	if !browse.Matched || browse.Kind != "browse" || browse.Ref != nil || browse.Song != nil {
		t.Fatalf("browse open_link unexpected fields: %+v", browse)
	}
	if browse.BrowseRef == nil || browse.BrowseRef.Source != "bilibili" || browse.BrowseRef.Kind != "season" || browse.BrowseRef.ID != "12345:67890" {
		t.Fatalf("browse_ref mismatch: %+v", browse.BrowseRef)
	}

	// Track link returns kind="track", ref/song populated, browse_ref nil.
	track := decodeResp("https://www.bilibili.com/video/BV1GJ411x7h7?p=2")
	if !track.Matched || track.Kind != "track" || track.Ref == nil || track.Song == nil || track.BrowseRef != nil {
		t.Fatalf("track open_link unexpected fields: %+v", track)
	}
	if track.Song.ID != "bilibili:BV1GJ411x7h7:2" {
		t.Fatalf("track song id = %q", track.Song.ID)
	}

	// Unknown link returns matched=false, kind="unknown", all refs nil.
	unknown := decodeResp("not a link")
	if unknown.Matched || unknown.Kind != "unknown" || unknown.Ref != nil || unknown.Song != nil || unknown.BrowseRef != nil {
		t.Fatalf("unknown open_link unexpected fields: %+v", unknown)
	}
}
