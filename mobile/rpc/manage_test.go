package rpc

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type manageTestSource struct {
	pages map[string]source.BrowsePage
}

func (m *manageTestSource) ID() source.ID                                { return source.Bilibili }
func (m *manageTestSource) Name() string                                 { return "哔哩哔哩" }
func (m *manageTestSource) Mark() string                                 { return "B" }
func (m *manageTestSource) Caps() source.Capability                      { return source.CapBrowse | source.CapMultiPart }
func (m *manageTestSource) LoggedIn() bool                               { return false }
func (m *manageTestSource) User() source.User                            { return source.User{} }
func (m *manageTestSource) Account(context.Context) (source.User, error) { return source.User{}, nil }
func (m *manageTestSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (m *manageTestSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (m *manageTestSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (m *manageTestSource) Resolve(context.Context, source.Ref, source.Quality) (source.Resolved, error) {
	return source.Resolved{}, nil
}
func (m *manageTestSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (m *manageTestSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (m *manageTestSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (m *manageTestSource) Session() map[string]string   { return nil }
func (m *manageTestSource) SetSession(map[string]string) {}
func (m *manageTestSource) Logout()                      {}
func (m *manageTestSource) BrowseRoots() []source.BrowseEntry {
	return nil
}
func (m *manageTestSource) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (m *manageTestSource) Browse(_ context.Context, ref source.BrowseRef, _ int) (source.BrowsePage, error) {
	return m.pages[ref.ID], nil
}

func TestMobileRPCPlaylistManageAndPartsMode(t *testing.T) {
	bvid := "BV1mob000001"
	src := &manageTestSource{
		pages: map[string]source.BrowsePage{
			bvid: {
				Title: "宇宙冷漠",
				Entries: []source.BrowseEntry{
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 1, CID: 101, PartCount: 2, Title: "Vocal", Artist: "UP", Duration: 210}},
					{Track: &source.Track{Source: source.Bilibili, ExternalID: bvid, Page: 2, CID: 102, PartCount: 2, Title: "Off Vocal", Artist: "UP", Duration: 205}},
				},
			},
		},
	}
	sess, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	st := sess.Store()
	pl, err := st.EnsurePlaylist(store.Playlist{
		ID:       "bili-fav-mob",
		Source:   "bilibili",
		Title:    "移动管理",
		Kind:     store.PlaylistKindRemote,
		RemoteID: "1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ReplacePlaylistSongs(pl.ID, []store.Song{
		{Source: "bilibili", RemoteID: bvid, BVID: bvid, Page: 1, PartCount: 2, Title: "宇宙冷漠", Artist: "UP"},
		{Source: "bilibili", RemoteID: "BV1single001", BVID: "BV1single001", Page: 1, PartCount: 1, Title: "单曲", Artist: "UP"},
	}); err != nil {
		t.Fatal(err)
	}

	c := &clientConn{srv: &Server{sess: sess}}
	call := func(method string, params any) any {
		t.Helper()
		raw, _ := json.Marshal(params)
		res, err := c.dispatch(t.Context(), method, raw)
		if err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
		return res
	}

	// 1. library.video_parts
	vpRaw, _ := json.Marshal(call("library.video_parts", map[string]any{
		"source":      "bilibili",
		"external_id": bvid,
	}))
	var vpRes struct {
		TotalParts int             `json:"total_parts"`
		Parts      []wireVideoPart `json:"parts"`
	}
	if err := json.Unmarshal(vpRaw, &vpRes); err != nil || vpRes.TotalParts != 2 || vpRes.Parts[1].SongTitle != "宇宙冷漠 / Off Vocal" {
		t.Fatalf("unexpected video_parts: %s (%v)", vpRaw, err)
	}

	// 2. library.playlist.manage
	manageRaw, _ := json.Marshal(call("library.playlist.manage", map[string]any{"playlist_id": pl.ID}))
	var view wirePlaylistManageView
	if err := json.Unmarshal(manageRaw, &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Entries) != 2 || !view.Entries[0].IsMultiPart || !view.Entries[0].PartsLoaded || view.TotalVisible != 2 || view.TotalHidden != 1 {
		t.Fatalf("unexpected manage view: %+v", view)
	}

	// 3. library.playlist.hide (hide single track)
	call("library.playlist.hide", map[string]any{
		"playlist_id": pl.ID,
		"song_id":     store.SongID("bilibili", "BV1single001", 1),
		"hidden":      true,
	})
	// 4. library.playlist.parts_mode (all)
	call("library.playlist.parts_mode", map[string]any{
		"playlist_id": pl.ID,
		"source":      "bilibili",
		"external_id": bvid,
		"mode":        "all",
	})

	visible, err := st.PlaylistSongs(pl.ID)
	if err != nil || len(visible) != 2 || visible[1].Page != 2 || visible[1].PartCount != 2 {
		t.Fatalf("visible songs after hide + parts_mode all = %+v, %v", visible, err)
	}
}
