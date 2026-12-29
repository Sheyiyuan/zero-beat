package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeCloudDaemonSource struct {
	fakeSource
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

func (f *fakeCloudDaemonSource) Caps() source.Capability {
	return source.CapRemotePlaylists | source.CapPlaylistWrite | source.CapAccount
}

func (f *fakeCloudDaemonSource) CreatePlaylist(_ context.Context, title string, private bool) (source.Playlist, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.created = append(f.created, struct {
		title   string
		private bool
	}{title, private})
	rid := fmt.Sprintf("%d", 200+len(f.created))
	return source.Playlist{
		ID:       fmt.Sprintf("%s-pl-%s", f.id, rid),
		Source:   f.id,
		RemoteID: rid,
		Title:    title,
	}, nil
}

func (f *fakeCloudDaemonSource) RenamePlaylist(_ context.Context, remoteID, title string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renamed = append(f.renamed, struct{ remoteID, title string }{remoteID, title})
	return nil
}

func (f *fakeCloudDaemonSource) DeletePlaylist(_ context.Context, remoteID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deleted = append(f.deleted, remoteID)
	return nil
}

func (f *fakeCloudDaemonSource) UnsubscribePlaylist(_ context.Context, remoteID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unsubscribed = append(f.unsubscribed, remoteID)
	return nil
}

func (f *fakeCloudDaemonSource) RemoveFromPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, struct{ remoteID, extID string }{remoteID, ref.ExternalID})
	if f.failRemoveID != "" && ref.ExternalID == f.failRemoveID {
		return errors.New("remove forbidden")
	}
	return nil
}

func waitDaemonBatchTask(t *testing.T, d *Daemon, taskID string) rpcLibraryBatchResult {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		out := invokeDirect(t, d, "tasks.batch_result", map[string]any{"task_id": taskID})
		if out.Error != nil {
			t.Fatalf("tasks.batch_result failed: %+v", out.Error)
		}
		raw, _ := json.Marshal(out.Result)
		var resp struct {
			Task   rpcLibraryTaskState   `json:"task"`
			Result rpcLibraryBatchResult `json:"result"`
		}
		if err := json.Unmarshal(raw, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Task.State != "running" {
			return resp.Result
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("batch task %s timed out", taskID)
	return rpcLibraryBatchResult{}
}

func TestDaemonCloudPlaylistRPCsAndDefaultSafety(t *testing.T) {
	src := &fakeCloudDaemonSource{fakeSource: fakeSource{id: source.NetEase}}
	d := newTestDaemon(t, src)
	st := d.Session().Store()

	// 1. library.create kind=cloud requires source.
	if out := invokeDirect(t, d, "library.create", map[string]any{"title": "无音源", "kind": "cloud"}); out.Error == nil {
		t.Fatal("expected InvalidParams when source missing for kind=cloud")
	}

	// 2. library.create kind=cloud creates on platform and imports local mirror.
	createOut := invokeDirect(t, d, "library.create", map[string]any{
		"title":   "网易云私密单",
		"kind":    "cloud",
		"source":  "netease",
		"private": true,
	})
	if createOut.Error != nil {
		t.Fatalf("library.create cloud failed: %+v", createOut.Error)
	}
	createdRaw, _ := json.Marshal(createOut.Result)
	var created rpcLibraryPlaylist
	if err := json.Unmarshal(createdRaw, &created); err != nil {
		t.Fatal(err)
	}
	if created.Kind != "remote" || created.Source != "netease" || created.RemoteID != "201" || len(src.created) != 1 || !src.created[0].private {
		t.Fatalf("unexpected created playlist: %+v calls=%+v", created, src.created)
	}

	// 3. Default library.rename (sync_cloud=false) MUST NOT call cloud API.
	if out := invokeDirect(t, d, "library.rename", map[string]any{"playlist_id": created.ID, "title": "本地改名"}); out.Error == nil {
		t.Fatal("expected local rename of remote playlist to fail")
	}
	if len(src.renamed) != 0 {
		t.Fatalf("cloud rename must not be called when sync_cloud=false: %+v", src.renamed)
	}

	// 4. library.rename with sync_cloud=true updates cloud and local mirror.
	renameOut := invokeDirect(t, d, "library.rename", map[string]any{
		"playlist_id": created.ID,
		"title":       "云端改名成功",
		"sync_cloud":  true,
	})
	if renameOut.Error != nil {
		t.Fatalf("library.rename sync_cloud failed: %+v", renameOut.Error)
	}
	if len(src.renamed) != 1 || src.renamed[0].title != "云端改名成功" {
		t.Fatalf("unexpected cloud rename calls: %+v", src.renamed)
	}
	if pl, err := st.Playlist(created.ID); err != nil || pl.Title != "云端改名成功" {
		t.Fatalf("local mirror title not updated: %+v err=%v", pl, err)
	}

	// Seed songs into local mirror.
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "11", Page: 1, Title: "曲1"})
	s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "22", Page: 1, Title: "曲2"})
	s3 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "33", Page: 1, Title: "曲3"})
	s4 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "44", Page: 1, Title: "曲4"})
	if err := st.ReplacePlaylistSongs(created.ID, []store.Song{s1, s2, s3, s4}); err != nil {
		t.Fatal(err)
	}

	// 5. Default library.remove_song (sync_cloud=false) MUST NOT call cloud API.
	remLocalOut := invokeDirect(t, d, "library.remove_song", map[string]any{
		"playlist_id": created.ID,
		"song_id":     s1.ID,
	})
	if remLocalOut.Error != nil {
		t.Fatalf("local library.remove_song failed: %+v", remLocalOut.Error)
	}
	if len(src.removed) != 0 {
		t.Fatalf("cloud remove must not be called when sync_cloud=false: %+v", src.removed)
	}

	// 6. library.remove_song with sync_cloud=true removes from cloud and cleans local mirror.
	remCloudOut := invokeDirect(t, d, "library.remove_song", map[string]any{
		"playlist_id": created.ID,
		"song_id":     s2.ID,
		"sync_cloud":  true,
	})
	if remCloudOut.Error != nil {
		t.Fatalf("cloud library.remove_song failed: %+v", remCloudOut.Error)
	}
	if len(src.removed) != 1 || src.removed[0].extID != "22" {
		t.Fatalf("expected cloud remove for 22, got %+v", src.removed)
	}

	// 7. Default library.batch.start remove on local remote playlist ID (sync_cloud=false) MUST NOT call cloud API.
	batchLocalOut := invokeDirect(t, d, "library.batch.start", map[string]any{
		"action":   "remove",
		"target":   created.ID,
		"song_ids": []string{s3.ID},
	})
	if batchLocalOut.Error != nil {
		t.Fatalf("local batch remove start failed: %+v", batchLocalOut.Error)
	}
	var taskState rpcLibraryTaskState
	rawTask, _ := json.Marshal(batchLocalOut.Result)
	_ = json.Unmarshal(rawTask, &taskState)
	resLocal := waitDaemonBatchTask(t, d, taskState.ID)
	if len(resLocal.Succeeded) != 1 || len(src.removed) != 1 {
		t.Fatalf("default batch remove must stay local: res=%+v removed=%+v", resLocal, src.removed)
	}

	// 8. library.batch.start remove on cloud:<source>:<remoteID> supports partial failure reporting.
	src.failRemoveID = "44"
	if err := st.ReplacePlaylistSongs(created.ID, []store.Song{s3, s4}); err != nil {
		t.Fatal(err)
	}
	batchCloudOut := invokeDirect(t, d, "library.batch.start", map[string]any{
		"action":   "remove",
		"target":   "cloud:netease:201",
		"song_ids": []string{s3.ID, s4.ID},
	})
	if batchCloudOut.Error != nil {
		t.Fatalf("cloud batch remove start failed: %+v", batchCloudOut.Error)
	}
	rawTask, _ = json.Marshal(batchCloudOut.Result)
	_ = json.Unmarshal(rawTask, &taskState)
	resCloud := waitDaemonBatchTask(t, d, taskState.ID)
	if len(resCloud.Succeeded) != 1 || resCloud.Succeeded[0] != s3.ID || len(resCloud.Failed) != 1 || resCloud.Failed[0].SongID != s4.ID {
		t.Fatalf("unexpected cloud batch remove result: %+v", resCloud)
	}
	// s3 cleaned from local mirror, s4 remains because cloud failed.
	remSongs, err := st.PlaylistSongs(created.ID)
	if err != nil || len(remSongs) != 1 || remSongs[0].ID != s4.ID {
		t.Fatalf("expected only s4 left in mirror, got %+v err=%v", remSongs, err)
	}

	// 9. library.batch.start remove on local remote playlist ID with sync_cloud=true calls cloud.
	src.failRemoveID = ""
	batchSyncOut := invokeDirect(t, d, "library.batch.start", map[string]any{
		"action":     "remove",
		"target":     created.ID,
		"song_ids":   []string{s4.ID},
		"sync_cloud": true,
	})
	if batchSyncOut.Error != nil {
		t.Fatalf("sync_cloud batch remove start failed: %+v", batchSyncOut.Error)
	}
	rawTask, _ = json.Marshal(batchSyncOut.Result)
	_ = json.Unmarshal(rawTask, &taskState)
	resSync := waitDaemonBatchTask(t, d, taskState.ID)
	if len(resSync.Succeeded) != 1 || len(resSync.Failed) != 0 {
		t.Fatalf("unexpected sync_cloud batch remove result: %+v", resSync)
	}

	// 10. Default library.delete (sync_cloud=false, unsubscribe=false) ONLY deletes local mirror.
	delLocalOut := invokeDirect(t, d, "library.delete", map[string]any{"playlist_id": created.ID})
	if delLocalOut.Error != nil {
		t.Fatalf("local library.delete failed: %+v", delLocalOut.Error)
	}
	if len(src.deleted) != 0 || len(src.unsubscribed) != 0 {
		t.Fatalf("default library.delete must NEVER call cloud: del=%+v unsub=%+v", src.deleted, src.unsubscribed)
	}

	// 11. library.delete with sync_cloud=true calls cloud DeletePlaylist.
	c2Out := invokeDirect(t, d, "library.create", map[string]any{"title": "待删除云单", "kind": "cloud", "source": "netease"})
	if c2Out.Error != nil {
		t.Fatal(c2Out.Error)
	}
	var c2 rpcLibraryPlaylist
	b2, _ := json.Marshal(c2Out.Result)
	_ = json.Unmarshal(b2, &c2)
	if out := invokeDirect(t, d, "library.delete", map[string]any{"playlist_id": c2.ID, "sync_cloud": true}); out.Error != nil {
		t.Fatalf("cloud library.delete failed: %+v", out.Error)
	}
	if len(src.deleted) != 1 || src.deleted[0] != c2.RemoteID {
		t.Fatalf("expected cloud delete %s, got %+v", c2.RemoteID, src.deleted)
	}

	// 12. library.delete with unsubscribe=true calls cloud UnsubscribePlaylist.
	c3Out := invokeDirect(t, d, "library.create", map[string]any{"title": "待取关云单", "kind": "cloud", "source": "netease"})
	if c3Out.Error != nil {
		t.Fatal(c3Out.Error)
	}
	var c3 rpcLibraryPlaylist
	b3, _ := json.Marshal(c3Out.Result)
	_ = json.Unmarshal(b3, &c3)
	if out := invokeDirect(t, d, "library.delete", map[string]any{"playlist_id": c3.ID, "unsubscribe": true}); out.Error != nil {
		t.Fatalf("unsubscribe library.delete failed: %+v", out.Error)
	}
	if len(src.unsubscribed) != 1 || src.unsubscribed[0] != c3.RemoteID {
		t.Fatalf("expected cloud unsubscribe %s, got %+v", c3.RemoteID, src.unsubscribed)
	}
}
