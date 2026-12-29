package store

import (
	"errors"
	"testing"
)

func TestRenameRemotePlaylistTitle(t *testing.T) {
	st := openTestStore(t)

	remote, err := st.EnsurePlaylist(Playlist{
		ID:       "netease-pl-100",
		Source:   "netease",
		Title:    "旧标题",
		Kind:     PlaylistKindRemote,
		RemoteID: "100",
	})
	if err != nil {
		t.Fatalf("EnsurePlaylist: %v", err)
	}

	// 现有 RenamePlaylist 依然拒绝远端歌单。
	if err := st.RenamePlaylist(remote.ID, "非法本地改名"); err == nil {
		t.Fatal("RenamePlaylist should still reject remote playlist")
	}

	if err := st.RenameRemotePlaylistTitle(remote.ID, "  新云端标题  "); err != nil {
		t.Fatalf("RenameRemotePlaylistTitle: %v", err)
	}
	got, err := st.Playlist(remote.ID)
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if got.Title != "新云端标题" {
		t.Fatalf("Title = %q, want %q", got.Title, "新云端标题")
	}

	// 非远端歌单应被拒绝。
	local, err := st.CreatePlaylist("本地歌单")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := st.RenameRemotePlaylistTitle(local.ID, "改名"); err == nil {
		t.Fatal("RenameRemotePlaylistTitle should reject local playlist")
	}
	if err := st.RenameRemotePlaylistTitle("missing-id", "改名"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := st.RenameRemotePlaylistTitle(remote.ID, "   "); err == nil {
		t.Fatal("expected error for blank title")
	}
}

func TestRemoveRemoteMirrorSongCleansItemsAndExcludes(t *testing.T) {
	st := openTestStore(t)

	remote, err := st.EnsurePlaylist(Playlist{
		ID:       "bili-fav-42",
		Source:   "bilibili",
		Title:    "我的收藏夹",
		Kind:     PlaylistKindRemote,
		RemoteID: "42",
	})
	if err != nil {
		t.Fatalf("EnsurePlaylist: %v", err)
	}
	s1 := NormalizeSong(Song{Source: "bilibili", RemoteID: "BV1cloud0001", Page: 1, Title: "曲目一"})
	s2 := NormalizeSong(Song{Source: "bilibili", RemoteID: "BV1cloud0002", Page: 1, Title: "曲目二"})
	if err := st.ReplacePlaylistSongs(remote.ID, []Song{s1, s2}); err != nil {
		t.Fatalf("ReplacePlaylistSongs: %v", err)
	}
	if err := st.HidePlaylistSong(remote.ID, s1.ID); err != nil {
		t.Fatalf("HidePlaylistSong: %v", err)
	}

	if err := st.RemoveRemoteMirrorSong(remote.ID, s1.ID); err != nil {
		t.Fatalf("RemoveRemoteMirrorSong: %v", err)
	}
	all, err := st.PlaylistAllSongs(remote.ID)
	if err != nil {
		t.Fatalf("PlaylistAllSongs: %v", err)
	}
	if len(all) != 1 || all[0].Song.ID != s2.ID {
		t.Fatalf("unexpected remaining songs: %+v", all)
	}
	excluded, err := st.PlaylistExcludedIDs(remote.ID)
	if err != nil {
		t.Fatalf("PlaylistExcludedIDs: %v", err)
	}
	if len(excluded) != 0 {
		t.Fatalf("expected playlist_excludes to be cleaned, got %+v", excluded)
	}

	ids, err := st.RemotePlaylistIDs("bilibili", "42")
	if err != nil || len(ids) != 1 || ids[0] != remote.ID {
		t.Fatalf("RemotePlaylistIDs = %+v, %v", ids, err)
	}

	local, err := st.CreatePlaylist("本地")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := st.RemoveRemoteMirrorSong(local.ID, s2.ID); err == nil {
		t.Fatal("RemoveRemoteMirrorSong should reject non-remote playlist")
	}
}
