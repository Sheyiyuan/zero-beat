package store

import "testing"

func TestEnsurePlaylistRejectsConflictingOwner(t *testing.T) {
	st := openTestStore(t)
	original, err := st.EnsurePlaylist(Playlist{ID: "jazz-pl-live-pl-1", Title: "keep", Kind: PlaylistKindRemote, Source: "jazz", RemoteID: "live-pl-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"jazz-pl-live", "1"}, {"jazz", "1"}, {"jazz-pl-live", "live-pl-1"}} {
		p := original
		p.Source, p.RemoteID, p.Title = pair[0], pair[1], "wrong"
		if _, err := st.EnsurePlaylist(p); err == nil {
			t.Fatal("accepted", p)
		}
		if got, err := st.Playlist(p.ID); err != nil || got != original {
			t.Fatal(got, err)
		}
	}
	original.Title = "updated"
	if got, err := st.EnsurePlaylist(original); err != nil || got.Title != original.Title {
		t.Fatal(got, err)
	}
}
