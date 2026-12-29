package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type cloudMobileSource struct {
	*bilibili.Source
	mu      sync.Mutex
	created []struct {
		title   string
		private bool
	}
	renamed      []struct{ remoteID, title string }
	deleted      []string
	unsubscribed []string
	removed      []struct{ remoteID, extID string }
	failRemoveID string
}

func (s *cloudMobileSource) CreatePlaylist(_ context.Context, title string, private bool) (source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = append(s.created, struct {
		title   string
		private bool
	}{title, private})
	rid := fmt.Sprintf("%d", 300+len(s.created))
	return source.Playlist{
		ID:       "bili-fav-" + rid,
		Source:   source.Bilibili,
		RemoteID: rid,
		Title:    title,
	}, nil
}

func (s *cloudMobileSource) RenamePlaylist(_ context.Context, remoteID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renamed = append(s.renamed, struct{ remoteID, title string }{remoteID, title})
	return nil
}

func (s *cloudMobileSource) DeletePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, remoteID)
	return nil
}

func (s *cloudMobileSource) UnsubscribePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsubscribed = append(s.unsubscribed, remoteID)
	return nil
}

func (s *cloudMobileSource) RemoveFromPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, struct{ remoteID, extID string }{remoteID, ref.ExternalID})
	if s.failRemoveID != "" && ref.ExternalID == s.failRemoveID {
		return errors.New("remove failed")
	}
	return nil
}

func TestMobileCloudPlaylistRPCDispatchAndSafety(t *testing.T) {
	src := &cloudMobileSource{Source: bilibili.New(bili.New())}
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s}}

	call := func(method string, payload map[string]any) (any, error) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return c.dispatch(t.Context(), method, raw)
	}

	// 1. library.create kind=cloud
	createdAny, err := call("library.create", map[string]any{
		"title":   "手机端云收藏夹",
		"kind":    "cloud",
		"source":  "bilibili",
		"private": true,
	})
	if err != nil {
		t.Fatalf("library.create cloud failed: %v", err)
	}
	pl := createdAny.(wire.Playlist)
	if pl.Kind != "remote" || pl.Source != "bilibili" || pl.RemoteID != "301" || len(src.created) != 1 || !src.created[0].private {
		t.Fatalf("unexpected created playlist: %+v calls=%+v", pl, src.created)
	}

	// 2. Default library.rename (sync_cloud=false) MUST NOT touch cloud.
	if _, err := call("library.rename", map[string]any{"id": pl.ID, "title": "本地改名"}); err == nil {
		t.Fatal("expected local rename of remote playlist to fail")
	}
	if len(src.renamed) != 0 {
		t.Fatalf("cloud rename should not be called by default: %+v", src.renamed)
	}

	// 3. library.rename with sync_cloud=true
	if _, err := call("library.rename", map[string]any{"id": pl.ID, "title": "新云收藏夹", "sync_cloud": true}); err != nil {
		t.Fatalf("cloud rename failed: %v", err)
	}
	if len(src.renamed) != 1 || src.renamed[0].title != "新云收藏夹" {
		t.Fatalf("unexpected cloud rename calls: %+v", src.renamed)
	}

	// Seed songs into local mirror.
	s1 := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1mob00001", BVID: "BV1mob00001", Page: 1, Title: "M1"})
	s2 := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1mob00002", BVID: "BV1mob00002", Page: 1, Title: "M2"})
	s3 := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1mob00003", BVID: "BV1mob00003", Page: 1, Title: "M3"})
	if err := s.Store().ReplacePlaylistSongs(pl.ID, []store.Song{s1, s2, s3}); err != nil {
		t.Fatal(err)
	}

	// 4. library.remove_song with sync_cloud=false (default) MUST NOT touch cloud.
	if _, err := call(MethodRemoveSong, map[string]any{"playlist_id": pl.ID, "song_id": s1.ID}); err != nil {
		t.Fatalf("local library.remove_song failed: %v", err)
	}
	if len(src.removed) != 0 {
		t.Fatalf("cloud remove should not be called by default: %+v", src.removed)
	}

	// 5. library.remove_song with sync_cloud=true
	if _, err := call(MethodRemoveSong, map[string]any{"playlist_id": pl.ID, "song": wire.FromSong(s2), "sync_cloud": true}); err != nil {
		t.Fatalf("cloud library.remove_song failed: %v", err)
	}
	if len(src.removed) != 1 || src.removed[0].extID != "BV1mob00002" {
		t.Fatalf("unexpected cloud remove calls: %+v", src.removed)
	}

	// 6. library.batch.start remove on cloud:bilibili:301 with partial failure
	src.failRemoveID = "BV1mob00003"
	if err := s.Store().ReplacePlaylistSongs(pl.ID, []store.Song{s1, s3}); err != nil {
		t.Fatal(err)
	}
	workAny, err := call("library.batch.start", map[string]any{
		"action": "remove",
		"target": "cloud:bilibili:301",
		"songs":  []wire.Song{wire.FromSong(s1), wire.FromSong(s3)},
	})
	if err != nil {
		t.Fatalf("library.batch.start cloud remove failed: %v", err)
	}
	work := workAny.(wire.Work)
	deadline := time.Now().Add(3 * time.Second)
	var batchRes wire.BatchResult
	for time.Now().Before(deadline) {
		resAny, err := call("tasks.batch_result", map[string]any{"id": work.ID})
		if err != nil {
			t.Fatal(err)
		}
		m := resAny.(map[string]any)
		if m["task"].(wire.Work).State != "running" {
			batchRes = m["result"].(wire.BatchResult)
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(batchRes.Succeeded) != 1 || batchRes.Succeeded[0] != s1.ID || len(batchRes.Failed) != 1 || batchRes.Failed[0].SongID != s3.ID {
		t.Fatalf("unexpected batch result: %+v", batchRes)
	}

	// 7. Default library.delete (sync_cloud=false, unsubscribe=false) MUST NOT touch cloud.
	if _, err := call("library.delete", map[string]any{"id": pl.ID}); err != nil {
		t.Fatalf("local library.delete failed: %v", err)
	}
	if len(src.deleted) != 0 || len(src.unsubscribed) != 0 {
		t.Fatalf("default delete must not call cloud: del=%+v unsub=%+v", src.deleted, src.unsubscribed)
	}

	// 8. Cloud delete & unsubscribe
	c2Any, err := call("library.create", map[string]any{"title": "待删", "kind": "cloud", "source": "bilibili"})
	if err != nil {
		t.Fatal(err)
	}
	c2 := c2Any.(wire.Playlist)
	if _, err := call("library.delete", map[string]any{"id": c2.ID, "sync_cloud": true}); err != nil {
		t.Fatalf("cloud delete failed: %v", err)
	}
	if len(src.deleted) != 1 || src.deleted[0] != c2.RemoteID {
		t.Fatalf("expected cloud delete %s, got %+v", c2.RemoteID, src.deleted)
	}

	c3Any, err := call("library.create", map[string]any{"title": "待取关", "kind": "cloud", "source": "bilibili"})
	if err != nil {
		t.Fatal(err)
	}
	c3 := c3Any.(wire.Playlist)
	if _, err := call("library.delete", map[string]any{"id": c3.ID, "unsubscribe": true}); err != nil {
		t.Fatalf("cloud unsubscribe failed: %v", err)
	}
	if len(src.unsubscribed) != 1 || src.unsubscribed[0] != c3.RemoteID {
		t.Fatalf("expected cloud unsubscribe %s, got %+v", c3.RemoteID, src.unsubscribed)
	}
}
