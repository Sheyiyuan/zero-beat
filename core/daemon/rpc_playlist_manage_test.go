package daemon

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeManageBiliSource struct {
	fakeSource
	pages map[string]source.BrowsePage
}

func (f *fakeManageBiliSource) BrowseRoots() []source.BrowseEntry { return nil }
func (f *fakeManageBiliSource) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (f *fakeManageBiliSource) Browse(_ context.Context, ref source.BrowseRef, _ int) (source.BrowsePage, error) {
	return f.pages[ref.ID], nil
}

func TestDaemonPlaylistManageRPCsAndEvents(t *testing.T) {
	bvid := "BV1dmn000001"
	src := &fakeManageBiliSource{
		fakeSource: fakeSource{id: source.Bilibili},
		pages: map[string]source.BrowsePage{
			bvid: {
				Title: "宇宙冷漠",
				Entries: []source.BrowseEntry{
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 1, CID: 101, PartCount: 2, Title: "Vocal", Artist: "UP", Duration: 210}},
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 2, CID: 102, PartCount: 2, Title: "Off Vocal", Artist: "UP", Duration: 208}},
				},
			},
		},
	}
	d := newTestDaemon(t, src)
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	st := d.Session().Store()
	pl, err := st.EnsurePlaylist(store.Playlist{
		ID:       "bili-fav-manage",
		Source:   "bilibili",
		Title:    "管理测试",
		Kind:     store.PlaylistKindRemote,
		RemoteID: "42",
	})
	if err != nil {
		t.Fatal(err)
	}
	s1 := store.Song{Source: "bilibili", RemoteID: bvid, BVID: bvid, Page: 1, PartCount: 2, Title: "宇宙冷漠", Artist: "UP"}
	s2 := store.Song{Source: "bilibili", RemoteID: "BV1single001", BVID: "BV1single001", Page: 1, PartCount: 1, Title: "单曲", Artist: "UP"}
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{s1, s2}); err != nil {
		t.Fatal(err)
	}

	// 1. Access control: Query allows manage & video_parts, rejects hide & parts_mode.
	hideReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "library.playlist.hide",
		"params": map[string]any{"playlist_id": pl.ID, "song_id": store.SongID("bilibili", "BV1single001", 1), "hidden": true},
	})
	if denied, _ := rpc.Handle(t.Context(), hideReq, control.AccessQuery); denied.Error == nil || denied.Error.Code != -32001 {
		t.Fatalf("read-only connection must reject library.playlist.hide: %+v", denied)
	}
	modeReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "library.playlist.parts_mode",
		"params": map[string]any{"playlist_id": pl.ID, "source": "bilibili", "external_id": bvid, "mode": "all"},
	})
	if denied, _ := rpc.Handle(t.Context(), modeReq, control.AccessQuery); denied.Error == nil || denied.Error.Code != -32001 {
		t.Fatalf("read-only connection must reject library.playlist.parts_mode: %+v", denied)
	}

	// 2. Query library.video_parts fetches & caches parts.
	vpOut := invokeDirect(t, d, "library.video_parts", map[string]any{"external_id": bvid})
	if vpOut.Error != nil {
		t.Fatalf("library.video_parts failed: %+v", vpOut.Error)
	}
	vpBytes, _ := json.Marshal(vpOut.Result)
	var vpRes struct {
		TotalParts int            `json:"total_parts"`
		Parts      []rpcVideoPart `json:"parts"`
	}
	if err := json.Unmarshal(vpBytes, &vpRes); err != nil || vpRes.TotalParts != 2 || len(vpRes.Parts) != 2 {
		t.Fatalf("unexpected video_parts result: %s (%v)", vpBytes, err)
	}
	if vpRes.Parts[1].SongTitle != "宇宙冷漠 / Off Vocal" {
		t.Fatalf("part[1].SongTitle = %q", vpRes.Parts[1].SongTitle)
	}

	// 3. Query library.playlist.manage returns expanded multi-P & normal song.
	manageOut := invokeDirect(t, d, "library.playlist.manage", map[string]any{"playlist_id": pl.ID})
	if manageOut.Error != nil {
		t.Fatalf("library.playlist.manage failed: %+v", manageOut.Error)
	}
	manageBytes, _ := json.Marshal(manageOut.Result)
	var view rpcPlaylistManageResult
	if err := json.Unmarshal(manageBytes, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Entries) != 2 || !view.Entries[0].IsMultiPart || !view.Entries[0].PartsLoaded || len(view.Entries[0].Parts) != 2 {
		t.Fatalf("unexpected manage view: %+v", view)
	}

	// 4. library.playlist.hide hides single track and broadcasts library.changed.
	beforeBatch, _ := d.Events().Read("")
	hideOut := invokeDirect(t, d, "library.playlist.hide", map[string]any{
		"playlist_id": pl.ID,
		"song_id":     store.SongID("bilibili", "BV1single001", 1),
		"hidden":      true,
	})
	if hideOut.Error != nil {
		t.Fatalf("library.playlist.hide failed: %+v", hideOut.Error)
	}
	afterHide, _ := d.Events().Read(beforeBatch.Cursor)
	if len(afterHide.Events) == 0 || afterHide.Events[0].Type != control.EventLibraryChanged {
		t.Fatalf("expected library.changed after hide, got %+v", afterHide.Events)
	}

	// 5. library.playlist.parts_mode unlocks all parts and broadcasts library.changed.
	modeOut := invokeDirect(t, d, "library.playlist.parts_mode", map[string]any{
		"playlist_id": pl.ID,
		"source":      "bilibili",
		"external_id": bvid,
		"mode":        "all",
	})
	if modeOut.Error != nil {
		t.Fatalf("library.playlist.parts_mode failed: %+v", modeOut.Error)
	}
	afterMode, _ := d.Events().Read(afterHide.Cursor)
	if len(afterMode.Events) == 0 || afterMode.Events[0].Type != control.EventLibraryChanged {
		t.Fatalf("expected library.changed after parts_mode, got %+v", afterMode.Events)
	}
	visible, err := st.PlaylistSongs(pl.ID)
	if err != nil || len(visible) != 2 {
		t.Fatalf("visible songs after hide single + parts_mode all = %+v, %v", visible, err)
	}
}
