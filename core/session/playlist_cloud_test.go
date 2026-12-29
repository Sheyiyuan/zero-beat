package session

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type cloudSessionSource struct {
	*fakeSource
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

func (s *cloudSessionSource) CreatePlaylist(_ context.Context, title string, private bool) (source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = append(s.created, struct {
		title   string
		private bool
	}{title, private})
	rid := fmt.Sprintf("%d", 100+len(s.created))
	return source.Playlist{
		ID:       fmt.Sprintf("%s-pl-%s", s.ID(), rid),
		Source:   s.ID(),
		RemoteID: rid,
		Title:    title,
	}, nil
}

func (s *cloudSessionSource) RenamePlaylist(_ context.Context, remoteID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renamed = append(s.renamed, struct{ remoteID, title string }{remoteID, title})
	return nil
}

func (s *cloudSessionSource) DeletePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, remoteID)
	return nil
}

func (s *cloudSessionSource) UnsubscribePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsubscribed = append(s.unsubscribed, remoteID)
	return nil
}

func (s *cloudSessionSource) RemoveFromPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, struct{ remoteID, extID string }{remoteID, ref.ExternalID})
	if s.failRemoveID != "" && ref.ExternalID == s.failRemoveID {
		return errors.New("remove denied")
	}
	return nil
}

func TestSessionCloudPlaylistOperationsAndDefaultSafety(t *testing.T) {
	src := &cloudSessionSource{fakeSource: newFakeSource()}
	s := openTestSession(t, newFakeEngine(), src)
	f := s.Features()
	ctx := t.Context()

	// 1. Create cloud playlist.
	pl, err := f.CreatePlaylist(ctx, PlaylistEdit{
		Title:   "我的云歌单",
		Kind:    "cloud",
		Source:  string(src.ID()),
		Private: true,
	})
	if err != nil {
		t.Fatalf("CreatePlaylist(cloud): %v", err)
	}
	if pl.Kind != store.PlaylistKindRemote || pl.RemoteID != "101" || len(src.created) != 1 || !src.created[0].private {
		t.Fatalf("unexpected cloud create: pl=%+v created=%+v", pl, src.created)
	}

	// 2. Default rename (SyncCloud=false) MUST NOT call cloud API.
	if _, err := f.EditPlaylist(ctx, "rename", PlaylistEdit{ID: pl.ID, Title: "本地非法改名"}); err == nil {
		t.Fatal("expected local rename of remote playlist to fail")
	}
	if len(src.renamed) != 0 {
		t.Fatalf("cloud rename must not run when SyncCloud=false: %+v", src.renamed)
	}

	// 3. Cloud rename (SyncCloud=true) calls cloud API and updates local mirror.
	renamed, err := f.EditPlaylist(ctx, "rename", PlaylistEdit{ID: pl.ID, Title: "已同步新名", SyncCloud: true})
	if err != nil || renamed.Title != "已同步新名" || len(src.renamed) != 1 {
		t.Fatalf("cloud rename failed: pl=%+v err=%v calls=%+v", renamed, err, src.renamed)
	}

	// 4. Add songs locally to mirror, verify default remove_song (syncCloud=false) NEVER calls cloud.
	s1 := store.NormalizeSong(store.Song{Source: string(src.ID()), RemoteID: "t1", Page: 1, Title: "S1"})
	s2 := store.NormalizeSong(store.Song{Source: string(src.ID()), RemoteID: "t2", Page: 1, Title: "S2"})
	s3 := store.NormalizeSong(store.Song{Source: string(src.ID()), RemoteID: "t3", Page: 1, Title: "S3"})
	if err := s.store.ReplacePlaylistSongs(pl.ID, []store.Song{s1, s2, s3}); err != nil {
		t.Fatal(err)
	}
	if err := f.RemoveSongFromPlaylist(ctx, pl.ID, s1, false); err != nil {
		t.Fatalf("local RemoveSongFromPlaylist: %v", err)
	}
	if len(src.removed) != 0 {
		t.Fatalf("cloud remove must not run when syncCloud=false: %+v", src.removed)
	}

	// 5. RemoveSongFromPlaylist with syncCloud=true removes from cloud and cleans local mirror.
	if err := f.RemoveSongFromPlaylist(ctx, pl.ID, s2, true); err != nil {
		t.Fatalf("cloud RemoveSongFromPlaylist: %v", err)
	}
	if len(src.removed) != 1 || src.removed[0].extID != "t2" {
		t.Fatalf("expected 1 cloud remove for t2, got %+v", src.removed)
	}

	// 6. Batch StartBatch remove on cloud:<source>:<remoteID> reports partial failure.
	src.failRemoveID = "t3"
	if err := s.store.ReplacePlaylistSongs(pl.ID, []store.Song{s1, s3}); err != nil {
		t.Fatal(err)
	}
	task, err := f.StartBatch(ctx, "remove", fmt.Sprintf("cloud:%s:%s", src.ID(), pl.RemoteID), Selection{Songs: []store.Song{s1, s3}}, false)
	if err != nil {
		t.Fatalf("StartBatch cloud remove: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		res, e := f.BatchWork(ctx, task.ID)
		return e == nil && res.Task.State != "running"
	})
	bw, err := f.BatchWork(ctx, task.ID)
	if err != nil || bw.Task.State != "completed" || len(bw.Result.Succeeded) != 1 || len(bw.Result.Failed) != 1 {
		t.Fatalf("unexpected batch result: %+v err=%v", bw, err)
	}

	// 7. Default delete (SyncCloud=false, Unsubscribe=false) ONLY deletes local mirror.
	if _, err := f.EditPlaylist(ctx, "delete", PlaylistEdit{ID: pl.ID}); err != nil {
		t.Fatalf("local delete remote mirror: %v", err)
	}
	if len(src.deleted) != 0 || len(src.unsubscribed) != 0 {
		t.Fatalf("cloud delete/unsub must not run by default: del=%+v unsub=%+v", src.deleted, src.unsubscribed)
	}

	// 8. Cloud delete & unsubscribe.
	pl2, err := f.CreatePlaylist(ctx, PlaylistEdit{Title: "待删歌单", Kind: "cloud", Source: string(src.ID())})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.EditPlaylist(ctx, "delete", PlaylistEdit{ID: pl2.ID, SyncCloud: true}); err != nil {
		t.Fatalf("cloud delete: %v", err)
	}
	if len(src.deleted) != 1 || src.deleted[0] != pl2.RemoteID {
		t.Fatalf("expected cloud delete for %s, got %+v", pl2.RemoteID, src.deleted)
	}

	pl3, err := f.CreatePlaylist(ctx, PlaylistEdit{Title: "待取关歌单", Kind: "cloud", Source: string(src.ID())})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.EditPlaylist(ctx, "delete", PlaylistEdit{ID: pl3.ID, Unsubscribe: true}); err != nil {
		t.Fatalf("cloud unsubscribe: %v", err)
	}
	if len(src.unsubscribed) != 1 || src.unsubscribed[0] != pl3.RemoteID {
		t.Fatalf("expected cloud unsubscribe for %s, got %+v", pl3.RemoteID, src.unsubscribed)
	}
}
