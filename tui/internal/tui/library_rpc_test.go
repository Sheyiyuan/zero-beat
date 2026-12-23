package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

func testLibraryRPCModel(t *testing.T) *Model {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, _, sources := twoFakes()
	return &Model{store: st, sources: sources, ctx: t.Context()}
}

func libraryRPCRequest(t *testing.T, ctx context.Context, method string, params any) control.Invocation {
	t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return control.Invocation{Context: ctx, Method: method, Params: raw, Reply: make(chan control.Outcome, 1)}
}

func libraryRPCReply(t *testing.T, req control.Invocation) control.Outcome {
	t.Helper()
	select {
	case reply := <-req.Reply:
		return reply
	default:
		t.Fatalf("no reply for %s", req.Method)
		return control.Outcome{}
	}
}

func runLibraryRPCTest(t *testing.T, m *Model, method string, params any) control.Outcome {
	t.Helper()
	req := libraryRPCRequest(t, t.Context(), method, params)
	if cmd := m.handleLibraryRPC(req); cmd != nil {
		if msg := cmd(); msg != nil {
			_, _ = m.Update(msg)
		}
	}
	return libraryRPCReply(t, req)
}

func TestRPCLibraryQueriesUseSavedViews(t *testing.T) {
	m := testLibraryRPCModel(t)
	remote, err := m.store.EnsurePlaylist(store.Playlist{ID: "test-remote", Source: "bilibili", RemoteID: "1", Title: "Remote", Kind: "remote"})
	if err != nil {
		t.Fatal(err)
	}
	mixin, err := m.store.CreateMixin("Mixed", []string{remote.ID})
	if err != nil {
		t.Fatal(err)
	}
	folder, err := m.store.CreateFolderPlaylist("Folder", filepath.Join(t.TempDir(), "missing"))
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := m.PlaybackEvents().Read("")
	for _, tc := range []struct {
		method string
		params map[string]any
	}{
		{"library.playlists", map[string]any{}},
		{"library.songs", map[string]any{"playlist_id": remote.ID}},
		{"library.songs", map[string]any{"playlist_id": folder.ID}},
		{"search.local", map[string]any{"playlist_id": mixin.ID, "query": "B1"}},
	} {
		out := runLibraryRPCTest(t, m, tc.method, tc.params)
		if out.Error != nil {
			t.Fatalf("%s: %v", tc.method, out.Error)
		}
		if songs, ok := out.Result.(map[string]any)["songs"].([]rpcLibraryTrack); ok && len(songs) != 0 {
			t.Fatalf("%s loaded uncached content: %+v", tc.method, songs)
		}
		wire, _ := json.Marshal(out.Result)
		if strings.Contains(string(wire), folder.RootPath) {
			t.Fatal("local path was exposed in a query response")
		}
	}
	playlists, err := m.store.ListPlaylists()
	if err != nil || len(playlists) != 3 {
		t.Fatalf("Query initialized a saved playlist: %+v, %v", playlists, err)
	}
	storedFolder, _ := m.store.Playlist(folder.ID)
	if storedFolder.ScanStatus != folder.ScanStatus || storedFolder.ScannedAt != folder.ScannedAt {
		t.Fatalf("Query rescanned the folder: %+v", storedFolder)
	}
	batch, _ := m.PlaybackEvents().Read(initial.Cursor)
	if len(batch.Events) != 0 {
		t.Fatalf("Query emitted mutation events: %+v", batch.Events)
	}
}

func TestRPCLibraryMutationEmitsOnlyCommittedChanges(t *testing.T) {
	m := testLibraryRPCModel(t)
	initial, _ := m.PlaybackEvents().Read("")
	created := runLibraryRPCTest(t, m, "library.create", map[string]any{"title": "First"})
	if created.Error != nil {
		t.Fatal(created.Error)
	}
	id := created.Result.(rpcLibraryPlaylist).ID
	request := map[string]any{"playlist_id": id, "title": "Second"}
	for range 2 {
		if out := runLibraryRPCTest(t, m, "library.rename", request); out.Error != nil {
			t.Fatal(out.Error)
		}
	}
	if out := runLibraryRPCTest(t, m, "library.delete", map[string]any{"playlist_id": id}); out.Error != nil {
		t.Fatal(out.Error)
	}
	batch, _ := m.PlaybackEvents().Read(initial.Cursor)
	if got := eventTypes(batch.Events); !slices.Equal(got, []string{"playlist_changed", "playlist_changed", "playlist_changed"}) {
		t.Fatalf("event types = %v", got)
	}
	for i, action := range []string{"created", "updated", "deleted"} {
		var data playlistEventData
		if err := json.Unmarshal(batch.Events[i].Data, &data); err != nil || data.PlaylistID != id || data.Action != action {
			t.Fatalf("event %d = %+v, %v", i, data, err)
		}
	}
}

func TestRPCLibraryTaskOutlivesRequestAndRetainsPartialResults(t *testing.T) {
	m := testLibraryRPCModel(t)
	pl, err := m.service().CreatePlaylist("Target")
	if err != nil {
		t.Fatal(err)
	}
	local, err := m.store.UpsertSong(store.Song{Source: "local", RemoteID: "fixture", Title: "Local"})
	if err != nil {
		t.Fatal(err)
	}
	remote, err := m.store.UpsertSong(store.Song{Source: "bilibili", RemoteID: "BVtest", Title: "Remote"})
	if err != nil {
		t.Fatal(err)
	}
	initial, _ := m.PlaybackEvents().Read("")
	ctx, cancel := context.WithCancel(t.Context())
	params := map[string]any{"target": pl.ID, "action": "add", "song_ids": []string{local.ID, remote.ID}}
	req := libraryRPCRequest(t, ctx, "library.batch.start", params)
	worker := m.handleLibraryRPC(req)
	started := libraryRPCReply(t, req)
	cancel()
	if started.Error != nil || worker == nil {
		t.Fatalf("could not start batch: %+v", started)
	}
	id := started.Result.(rpcLibraryTaskState).ID
	if out := runLibraryRPCTest(t, m, "library.batch.start", params); out.Error == nil || out.Error.Code != -32009 {
		t.Fatalf("second batch should be rejected while first runs: %+v", out)
	}
	_, _ = m.Update(worker())
	result := runLibraryRPCTest(t, m, "tasks.batch_result", map[string]any{"task_id": id})
	if result.Error != nil {
		t.Fatal(result.Error)
	}
	body := result.Result.(map[string]any)
	data := body["result"].(rpcLibraryBatchResult)
	if body["task"].(rpcLibraryTaskState).State != "completed" || !slices.Equal(data.Succeeded, []string{remote.ID}) || len(data.Failed) != 1 || data.Failed[0].SongID != local.ID {
		t.Fatalf("wrong partial result: %+v", body)
	}
	batch, _ := m.PlaybackEvents().Read(initial.Cursor)
	if got := eventTypes(batch.Events); !slices.Equal(got, []string{"task_changed", "playlist_changed", "task_changed"}) {
		t.Fatalf("event types = %v", got)
	}
}

func TestRPCLibraryFolderTaskCancellationBeforeWorker(t *testing.T) {
	m := testLibraryRPCModel(t)
	initial, _ := m.PlaybackEvents().Read("")
	req := libraryRPCRequest(t, t.Context(), "library.folder.start", map[string]any{"action": "add", "path": t.TempDir()})
	worker := m.handleLibraryRPC(req)
	start := libraryRPCReply(t, req)
	if start.Error != nil || worker == nil {
		t.Fatalf("could not start folder scan: %+v", start)
	}
	id := start.Result.(rpcLibraryTaskState).ID
	if out := runLibraryRPCTest(t, m, "tasks.cancel", map[string]any{"task_id": id}); out.Error != nil {
		t.Fatal(out.Error)
	}
	_, _ = m.Update(worker())
	if m.rpcTasks[id].view.State != "cancelled" {
		t.Fatalf("unexpected terminal task: %+v", m.rpcTasks[id].view)
	}
	playlists, err := m.store.ListPlaylists()
	if err != nil || len(playlists) != 0 {
		t.Fatalf("cancelled add mutated library: %+v, %v", playlists, err)
	}
	batch, _ := m.PlaybackEvents().Read(initial.Cursor)
	if got := eventTypes(batch.Events); !slices.Equal(got, []string{"task_changed", "task_changed"}) {
		t.Fatalf("event types = %v", got)
	}
}

func TestRPCLibraryTrackReferenceUsesDecimalCID(t *testing.T) {
	m := testLibraryRPCModel(t)
	want := store.Song{Source: "bilibili", RemoteID: "BVtest", Page: 2, CID: 9007199254740993}
	track := libraryTrack(want)
	encoded, err := json.Marshal(track)
	if err != nil || !strings.Contains(string(encoded), `"cid":"9007199254740993"`) {
		t.Fatalf("track JSON: %s, %v", encoded, err)
	}
	var input rpcLibrarySong
	if err := json.Unmarshal(encoded, &input); err != nil {
		t.Fatal(err)
	}
	got, err := resolveLibraryTrack(m.store, m.sources, input)
	if err != nil || app.RefFromSong(got) != app.RefFromSong(want) {
		t.Fatalf("unexpected reference: %+v, %v", got, err)
	}
}
