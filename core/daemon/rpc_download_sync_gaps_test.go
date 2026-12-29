package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

type fakeFailingDownloadSource struct {
	fakeSource
}

func (f *fakeFailingDownloadSource) Resolve(_ context.Context, _ source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{}, errors.New("simulated stream error")
}

type fakeRefreshableSource struct {
	fakeSource
	remotePlaylists []source.Playlist
	remoteTracks    map[string][]source.Track
}

func (f *fakeRefreshableSource) Caps() source.Capability {
	return source.CapSearch | source.CapRemotePlaylists | source.CapComments | source.CapAccount
}
func (f *fakeRefreshableSource) LoggedIn() bool { return true }
func (f *fakeRefreshableSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return f.remotePlaylists, nil
}
func (f *fakeRefreshableSource) PlaylistTracks(_ context.Context, remoteID string) ([]source.Track, error) {
	return f.remoteTracks[remoteID], nil
}
func (f *fakeRefreshableSource) Comments(_ context.Context, _ source.Ref, page int) (source.CommentPage, error) {
	return source.CommentPage{
		Page: page,
		Comments: []source.Comment{
			{ID: "c-root", Author: "楼主", Content: "主评"},
		},
	}, nil
}
func (f *fakeRefreshableSource) CommentReplies(_ context.Context, _ source.Ref, rootID string, page int) (source.CommentPage, error) {
	return source.CommentPage{
		Page: page,
		Root: &source.Comment{ID: rootID, Author: "楼主", Content: "主评"},
		Comments: []source.Comment{
			{ID: "c-reply-1", RootID: rootID, Author: "回复者", Content: "楼中楼回复"},
		},
	}, nil
}

func TestDaemonDownloadRPCAndEvents(t *testing.T) {
	src := &fakeFailingDownloadSource{fakeSource: fakeSource{id: source.NetEase}}
	d, dir, _ := startTestDaemon(t, Options{Sources: source.NewRegistry(src)})
	st := d.Session().Store()

	// Seed two downloaded records: one present on disk, one missing
	validFile := filepath.Join(t.TempDir(), "ok.flac")
	if err := os.WriteFile(validFile, []byte("audio-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	missingFile := filepath.Join(t.TempDir(), "gone.flac")

	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "dl-1", Title: "已存在文件", Artist: "歌手A", Duration: 120})
	s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "dl-2", Title: "缺失文件", Artist: "歌手B", Duration: 130})
	s3 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "dl-3", Title: "失败下载", Artist: "歌手C", Duration: 140})
	for _, s := range []store.Song{s1, s2, s3} {
		if _, err := st.UpsertSong(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertDownload(store.Download{SongID: s1.ID, Path: validFile, Size: 11, Codec: "flac"}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDownload(store.Download{SongID: s2.ID, Path: missingFile, Size: 22, Codec: "flac"}); err != nil {
		t.Fatal(err)
	}

	// 1. download.list
	rawList := callJSONRPC(t, dir, "download.list", nil)
	var listResp struct {
		Items             []rpcDownloadRecord `json:"items"`
		Total             int                 `json:"total"`
		DownloadedSongIDs []string            `json:"downloaded_song_ids"`
	}
	if err := json.Unmarshal(rawList, &listResp); err != nil {
		t.Fatal(err)
	}
	if listResp.Total != 2 || len(listResp.DownloadedSongIDs) != 1 || listResp.DownloadedSongIDs[0] != s1.ID {
		t.Fatalf("unexpected download.list: %+v", listResp)
	}
	missingFound := false
	for _, item := range listResp.Items {
		if item.SongID == s2.ID && item.Missing {
			missingFound = true
		}
	}
	if !missingFound {
		t.Fatalf("expected s2 to be marked missing: %+v", listResp.Items)
	}

	// 2. download.start -> triggers download.changed event and creates failed task
	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	rawStart := callJSONRPC(t, dir, "download.start", map[string]any{
		"song_ids": []string{s1.ID, s3.ID},
		"quality":  "lossless",
	})
	var startResp rpcLibraryBatchResult
	if err := json.Unmarshal(rawStart, &startResp); err != nil {
		t.Fatal(err)
	}
	if len(startResp.Skipped) != 1 || startResp.Skipped[0] != s1.ID || len(startResp.Succeeded) != 1 || startResp.Succeeded[0] != s3.ID {
		t.Fatalf("unexpected download.start result: %+v", startResp)
	}
	waitForEventType(t, d.Events(), cursor, control.EventDownloadChanged)

	// Wait until s3 task finishes as failed
	deadline := time.Now().Add(3 * time.Second)
	var failedTaskID int
	for time.Now().Before(deadline) {
		rawTasks := callJSONRPC(t, dir, "download.tasks", nil)
		var tasksResp struct {
			Tasks []rpcDownloadTask `json:"tasks"`
		}
		if err := json.Unmarshal(rawTasks, &tasksResp); err == nil {
			for _, task := range tasksResp.Tasks {
				if task.SongID == s3.ID && task.State == "failed" {
					failedTaskID = task.ID
				}
			}
		}
		if failedTaskID > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if failedTaskID == 0 {
		t.Fatal("expected s3 download task to reach failed state")
	}

	// 3. download.action retry_all & clear_finished & delete_file & remove_record
	callJSONRPC(t, dir, "download.action", map[string]any{"action": "retry", "task_id": failedTaskID})
	// Wait for retry task to fail again
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rawTasks := callJSONRPC(t, dir, "download.tasks", nil)
		var tasksResp struct {
			Tasks []rpcDownloadTask `json:"tasks"`
		}
		if err := json.Unmarshal(rawTasks, &tasksResp); err == nil && len(tasksResp.Tasks) == 1 && tasksResp.Tasks[0].State == "failed" && tasksResp.Tasks[0].ID != failedTaskID {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	callJSONRPC(t, dir, "download.action", map[string]any{"action": "retry_all"})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rawTasks := callJSONRPC(t, dir, "download.tasks", nil)
		var tasksResp struct {
			Tasks []rpcDownloadTask `json:"tasks"`
		}
		if err := json.Unmarshal(rawTasks, &tasksResp); err == nil && len(tasksResp.Tasks) == 1 && tasksResp.Tasks[0].State == "failed" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	callJSONRPC(t, dir, "download.action", map[string]any{"action": "clear_finished"})
	rawTasksEmpty := callJSONRPC(t, dir, "download.tasks", nil)
	var emptyTasks struct {
		Tasks []rpcDownloadTask `json:"tasks"`
	}
	if err := json.Unmarshal(rawTasksEmpty, &emptyTasks); err != nil || len(emptyTasks.Tasks) != 0 {
		t.Fatalf("expected 0 tasks after clear_finished, got %s", rawTasksEmpty)
	}

	// delete_file removes both disk file and DB record
	callJSONRPC(t, dir, "download.action", map[string]any{"action": "delete_file", "song_id": s1.ID})
	if _, err := os.Stat(validFile); !os.IsNotExist(err) {
		t.Fatalf("expected validFile to be deleted, stat err = %v", err)
	}
	callJSONRPC(t, dir, "download.action", map[string]any{"action": "remove_record", "song_id": s2.ID})
	rawListAfter := callJSONRPC(t, dir, "download.list", nil)
	if err := json.Unmarshal(rawListAfter, &listResp); err != nil || listResp.Total != 0 {
		t.Fatalf("expected empty download list after removals, got %s", rawListAfter)
	}
}

func TestDaemonSyncRPCAndEvents(t *testing.T) {
	d, dir, _ := startTestDaemon(t, Options{})
	if _, err := d.Session().Service().CreateLocalOnlyPlaylist("仅本机歌单"); err != nil {
		t.Fatal(err)
	}

	// 1. sync.status
	rawStatus := callJSONRPC(t, dir, "sync.status", nil)
	var status rpcSyncStatus
	if err := json.Unmarshal(rawStatus, &status); err != nil {
		t.Fatal(err)
	}
	if status.Configured || status.LocalOnlyPlaylists != 1 || status.ArchiveDir == "" {
		t.Fatalf("unexpected initial sync.status: %+v", status)
	}

	// 2. sync.action configure -> emits sync.changed
	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	rawWork := callJSONRPC(t, dir, "sync.action", map[string]any{
		"action": "configure",
		"remote": "https://github.com/example/zero-sync.git",
		"branch": "main",
		"auto":   false,
	})
	var work rpcSyncWork
	if err := json.Unmarshal(rawWork, &work); err != nil || work.TaskID == "" {
		t.Fatalf("unexpected sync.action result: %s (%v)", rawWork, err)
	}
	waitForEventType(t, d.Events(), cursor, control.EventSyncChanged)

	// Wait until configure completes
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rawStatus = callJSONRPC(t, dir, "sync.status", nil)
		if err := json.Unmarshal(rawStatus, &status); err == nil && status.Configured && !status.Busy {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !status.Configured || status.Remote != "https://github.com/example/zero-sync.git" || status.Branch != "main" {
		t.Fatalf("sync configure did not persist: %+v", status)
	}

	// 3. sync.action mode toggles HTTPS -> SSH
	batch, _ = d.Events().Read("")
	cursor = batch.Cursor
	callJSONRPC(t, dir, "sync.action", map[string]any{"action": "mode"})
	waitForEventType(t, d.Events(), cursor, control.EventSyncChanged)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		rawStatus = callJSONRPC(t, dir, "sync.status", nil)
		if err := json.Unmarshal(rawStatus, &status); err == nil && !status.Busy && status.Remote == "git@github.com:example/zero-sync.git" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if status.Remote != "git@github.com:example/zero-sync.git" {
		t.Fatalf("expected SSH remote after mode toggle, got %q", status.Remote)
	}

	// 4. sync.conflicts (empty)
	rawConflicts := callJSONRPC(t, dir, "sync.conflicts", nil)
	var conflictsResp struct {
		HasConflicts bool `json:"has_conflicts"`
	}
	if err := json.Unmarshal(rawConflicts, &conflictsResp); err != nil || conflictsResp.HasConflicts {
		t.Fatalf("expected no conflicts, got %s", rawConflicts)
	}

	// 5. Seed a conflict transaction and verify sync.conflicts + sync.conflict_version
	syncDir := filepath.Join(dir, "sync")
	txID := "20260101-120000-dev1"
	txDir := coresync.ConflictDir(syncDir, txID)
	if err := os.MkdirAll(txDir, 0o700); err != nil {
		t.Fatal(err)
	}
	idx := coresync.ConflictIndex{
		Version: 1,
		TxID:    txID,
		Entities: []coresync.ConflictEntity{
			{Index: 0, Entity: "playlist:p1", Kind: coresync.KindPlaylist, ID: "p1", Path: "playlists/p1.json", Local: true, Remote: true, Title: "冲突歌单"},
		},
	}
	idxBytes, _ := json.Marshal(idx)
	if err := os.WriteFile(filepath.Join(txDir, "index.json"), idxBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(txDir, "0.local"), []byte(`{"title":"本地版"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := coresync.SaveState(filepath.Join(syncDir, "state.json"), coresync.State{ConflictTx: txID}); err != nil {
		t.Fatal(err)
	}

	rawConflicts = callJSONRPC(t, dir, "sync.conflicts", nil)
	var populatedConflicts struct {
		HasConflicts bool                    `json:"has_conflicts"`
		TxID         string                  `json:"txid"`
		Entities     []rpcSyncConflictEntity `json:"entities"`
	}
	if err := json.Unmarshal(rawConflicts, &populatedConflicts); err != nil || !populatedConflicts.HasConflicts || len(populatedConflicts.Entities) != 1 || !populatedConflicts.Entities[0].SupportsBoth {
		t.Fatalf("unexpected populated conflicts: %s", rawConflicts)
	}

	rawVer := callJSONRPC(t, dir, "sync.conflict_version", map[string]any{
		"txid":  txID,
		"index": 0,
		"side":  "local",
	})
	var verResp struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rawVer, &verResp); err != nil || verResp.Content != `{"title":"本地版"}` {
		t.Fatalf("unexpected conflict_version: %s", rawVer)
	}

	// 6. Seed an archive file and verify sync.archives + sync.archive_text
	archiveSubdir := filepath.Join(status.ArchiveDir, "20260101-120000", "deleted-playlists")
	if err := os.MkdirAll(archiveSubdir, 0o700); err != nil {
		t.Fatal(err)
	}
	archiveBody := `{"id":"old1","title":"旧歌单","kind":"local","items":[]}`
	if err := os.WriteFile(filepath.Join(archiveSubdir, "old1.json"), []byte(archiveBody), 0o600); err != nil {
		t.Fatal(err)
	}
	rawArchives := callJSONRPC(t, dir, "sync.archives", nil)
	var archivesResp struct {
		Archives []rpcSyncArchive `json:"archives"`
	}
	if err := json.Unmarshal(rawArchives, &archivesResp); err != nil || len(archivesResp.Archives) != 1 || archivesResp.Archives[0].Title != "旧歌单" {
		t.Fatalf("unexpected sync.archives: %s", rawArchives)
	}
	rawArchiveText := callJSONRPC(t, dir, "sync.archive_text", map[string]any{"name": archivesResp.Archives[0].Name})
	var archiveTextResp struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(rawArchiveText, &archiveTextResp); err != nil || archiveTextResp.Content != archiveBody {
		t.Fatalf("unexpected sync.archive_text: %s", rawArchiveText)
	}
}

func TestDaemonLibraryContentSettingsGaps(t *testing.T) {
	src := &fakeRefreshableSource{
		fakeSource: fakeSource{id: source.NetEase},
		remotePlaylists: []source.Playlist{
			{ID: "remote:netease:r1", Source: source.NetEase, RemoteID: "r1", Title: "远端歌单", Count: 1},
		},
		remoteTracks: map[string][]source.Track{
			"r1": {{Source: source.NetEase, ExternalID: "rt1", Title: "远端新歌", Artist: "歌手", PartCount: 3, Duration: 180}},
		},
	}
	d, dir, _ := startTestDaemon(t, Options{Sources: source.NewRegistry(src)})
	st := d.Session().Store()

	// Seed a song + download for library.song.get & library.create with initial songs
	dlPath := filepath.Join(t.TempDir(), "s1.m4a")
	if err := os.WriteFile(dlPath, []byte("m4a-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "g1", Title: "原名", Artist: "歌手1", Duration: 150, PartCount: 2})
	if _, err := st.UpsertSong(s1); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDownload(store.Download{SongID: s1.ID, Path: dlPath, Size: 8, Codec: "aac"}); err != nil {
		t.Fatal(err)
	}
	if err := d.Session().Features().SetCustomTitle(s1.ID, "我的别名"); err != nil {
		t.Fatal(err)
	}

	// 1. library.song.get
	rawSong := callJSONRPC(t, dir, "library.song.get", map[string]any{"song_id": s1.ID})
	var songResp struct {
		Song        *rpcControlSong `json:"song"`
		CustomTitle string          `json:"custom_title"`
		LocalPath   string          `json:"local_path"`
		Downloaded  bool            `json:"downloaded"`
	}
	if err := json.Unmarshal(rawSong, &songResp); err != nil {
		t.Fatal(err)
	}
	if songResp.Song == nil || songResp.CustomTitle != "我的别名" || songResp.LocalPath != dlPath || !songResp.Downloaded || songResp.Song.PartCount != 2 {
		t.Fatalf("unexpected library.song.get: %+v", songResp)
	}

	// 2. library.create with initial songs & local_only
	rawCreated := callJSONRPC(t, dir, "library.create", map[string]any{
		"title":      "带初始歌曲的仅本机歌单",
		"local_only": true,
		"song_ids":   []string{s1.ID},
	})
	var created rpcLibraryPlaylist
	if err := json.Unmarshal(rawCreated, &created); err != nil {
		t.Fatal(err)
	}
	if !created.SyncExcluded || created.Count != 1 {
		t.Fatalf("expected local_only playlist with count=1, got %+v", created)
	}

	// 3. library.remove_song
	callJSONRPC(t, dir, "library.remove_song", map[string]any{
		"playlist_id": created.ID,
		"song_id":     s1.ID,
	})
	rawSongsAfter := callJSONRPC(t, dir, "library.songs", map[string]any{"playlist_id": created.ID})
	var songsPage struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal(rawSongsAfter, &songsPage); err != nil || songsPage.Total != 0 {
		t.Fatalf("expected 0 songs after remove_song, got %s", rawSongsAfter)
	}

	// 4. library.playlists with refresh=true & library.songs with force=true
	imported, err := d.Session().Service().ImportRemotePlaylist(src.remotePlaylists[0])
	if err != nil {
		t.Fatal(err)
	}
	rawPlaylists := callJSONRPC(t, dir, "library.playlists", map[string]any{"refresh": true})
	var playlistsResp struct {
		Playlists []rpcLibraryPlaylist `json:"playlists"`
	}
	if err := json.Unmarshal(rawPlaylists, &playlistsResp); err != nil || len(playlistsResp.Playlists) == 0 {
		t.Fatalf("unexpected refreshed playlists: %s", rawPlaylists)
	}
	rawForcedSongs := callJSONRPC(t, dir, "library.songs", map[string]any{"playlist_id": imported.ID, "force": true})
	var forcedPage struct {
		Total int               `json:"total"`
		Songs []rpcLibraryTrack `json:"songs"`
	}
	if err := json.Unmarshal(rawForcedSongs, &forcedPage); err != nil || forcedPage.Total != 1 || forcedPage.Songs[0].PartCount != 3 {
		t.Fatalf("expected 1 synced song with part_count=3, got %s", rawForcedSongs)
	}

	// 5. content.comments with root_id (CommentReplies)
	rawReplies := callJSONRPC(t, dir, "content.comments", map[string]any{
		"song_id": s1.ID,
		"root_id": "c-root",
	})
	var repliesResp struct {
		RootComment *contentRPCComment  `json:"root_comment"`
		Comments    []contentRPCComment `json:"comments"`
	}
	if err := json.Unmarshal(rawReplies, &repliesResp); err != nil || repliesResp.RootComment == nil || len(repliesResp.Comments) != 1 || repliesResp.Comments[0].ID != "c-reply-1" {
		t.Fatalf("unexpected root_id comment replies: %s", rawReplies)
	}

	// 6. settings.get / settings.set extensions (theme, theme_palette, last_add_playlist, playing_playlist)
	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "theme", "value": "dark"})
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "theme_palette", "value": "hanpai-blue"})
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "last_add_playlist", "value": created.ID})
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "playing_playlist", "value": created.ID})
	waitForEventType(t, d.Events(), cursor, control.EventSettingsChanged)

	rawSettings := callJSONRPC(t, dir, "settings.get", nil)
	var settings map[string]any
	if err := json.Unmarshal(rawSettings, &settings); err != nil {
		t.Fatal(err)
	}
	if settings["theme"] != "dark" || settings["theme_palette"] != "hanpai-blue" || settings["last_add_playlist"] != created.ID || settings["playing_playlist"] != created.ID {
		t.Fatalf("unexpected extended settings.get: %+v", settings)
	}
}
