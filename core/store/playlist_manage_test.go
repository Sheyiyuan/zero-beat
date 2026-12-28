package store

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestHideAndUnhideAcrossPlaylistKinds(t *testing.T) {
	st := openTestStore(t)

	// Remote playlist
	remote, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-1", Source: "bilibili", Title: "B站收藏", Kind: PlaylistKindRemote, RemoteID: "1"})
	if err != nil {
		t.Fatal(err)
	}
	s1 := Song{Source: "bilibili", RemoteID: "BV1hide000001", Page: 1, PartCount: 2, Title: "曲目1"}
	s2 := Song{Source: "bilibili", RemoteID: "BV1hide000002", Page: 1, PartCount: 1, Title: "曲目2"}
	if err := st.ReplacePlaylistSongs(remote.ID, []Song{s1, s2}); err != nil {
		t.Fatal(err)
	}
	id1 := SongID("bilibili", "BV1hide000001", 1)
	id2 := SongID("bilibili", "BV1hide000002", 1)

	if err := st.HidePlaylistSong(remote.ID, id1); err != nil {
		t.Fatal(err)
	}
	// PlaylistSongs, Count, PlaylistSongsPage, Playlist.Count, ListPlaylists all filter hidden items.
	visible, err := st.PlaylistSongs(remote.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 1 || visible[0].ID != id2 {
		t.Fatalf("visible = %+v, want only %s", visible, id2)
	}
	if cnt, err := st.CountPlaylistSongs(remote.ID); err != nil || cnt != 1 {
		t.Fatalf("CountPlaylistSongs = %d, %v", cnt, err)
	}
	if page, err := st.PlaylistSongsPage(remote.ID, 0, 10); err != nil || len(page) != 1 || page[0].ID != id2 {
		t.Fatalf("PlaylistSongsPage = %+v, %v", page, err)
	}
	if p, err := st.Playlist(remote.ID); err != nil || p.Count != 1 {
		t.Fatalf("Playlist.Count = %d, %v", p.Count, err)
	}
	if sampled, total, err := st.SampleSongs(remote.ID, 10); err != nil || total != 1 || len(sampled) != 1 || sampled[0].ID != id2 {
		t.Fatalf("SampleSongs = %+v, total=%d, err=%v", sampled, total, err)
	}

	// Excluded IDs & PlaylistAllSongs
	excl, err := st.PlaylistExcludedIDs(remote.ID)
	if err != nil || !reflect.DeepEqual(excl, []string{id1}) {
		t.Fatalf("PlaylistExcludedIDs = %v, %v", excl, err)
	}
	all, err := st.PlaylistAllSongs(remote.ID)
	if err != nil || len(all) != 2 {
		t.Fatalf("PlaylistAllSongs = %+v, %v", all, err)
	}
	if all[0].Song.ID != id1 || !all[0].Hidden || all[0].Inherited {
		t.Fatalf("all[0] = %+v, want hidden non-inherited", all[0])
	}
	if all[1].Song.ID != id2 || all[1].Hidden || all[1].Inherited {
		t.Fatalf("all[1] = %+v, want visible non-inherited", all[1])
	}

	// Unhide restores visibility without re-fetching.
	if err := st.UnhidePlaylistSong(remote.ID, id1); err != nil {
		t.Fatal(err)
	}
	visible, err = st.PlaylistSongs(remote.ID)
	if err != nil || len(visible) != 2 {
		t.Fatalf("after unhide visible = %d, %v", len(visible), err)
	}

	// Local playlist
	localPl, err := st.CreatePlaylist("本地")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(localPl.ID, s1); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(localPl.ID, s2); err != nil {
		t.Fatal(err)
	}
	if err := st.HidePlaylistSong(localPl.ID, id2); err != nil {
		t.Fatal(err)
	}
	localVisible, err := st.PlaylistSongs(localPl.ID)
	if err != nil || len(localVisible) != 1 || localVisible[0].ID != id1 {
		t.Fatalf("localVisible = %+v, %v", localVisible, err)
	}

	// Mixin playlist: inherits visible songs from remote & local, plus own song, with own hide.
	mix, err := st.CreateMixin("混合", []string{remote.ID})
	if err != nil {
		t.Fatal(err)
	}
	s3 := Song{Source: "netease", RemoteID: "999", Page: 1, Title: "自有曲"}
	id3 := SongID("netease", "999", 1)
	if err := st.AddSongToPlaylist(mix.ID, s3); err != nil {
		t.Fatal(err)
	}
	if err := st.HidePlaylistSong(mix.ID, id1); err != nil {
		t.Fatal(err)
	}
	if err := st.HidePlaylistSong(mix.ID, id3); err != nil {
		t.Fatal(err)
	}
	mixVisible, err := st.PlaylistSongs(mix.ID)
	if err != nil || len(mixVisible) != 1 || mixVisible[0].ID != id2 {
		t.Fatalf("mixVisible = %+v, %v", mixVisible, err)
	}
	mixAll, err := st.PlaylistAllSongs(mix.ID)
	if err != nil || len(mixAll) != 3 {
		t.Fatalf("mixAll = %+v, %v", mixAll, err)
	}
	if !mixAll[0].Inherited || !mixAll[0].Hidden || mixAll[0].Song.ID != id1 {
		t.Fatalf("mixAll[0] = %+v", mixAll[0])
	}
	if !mixAll[1].Inherited || mixAll[1].Hidden || mixAll[1].Song.ID != id2 {
		t.Fatalf("mixAll[1] = %+v", mixAll[1])
	}
	if mixAll[2].Inherited || !mixAll[2].Hidden || mixAll[2].Song.ID != id3 {
		t.Fatalf("mixAll[2] = %+v", mixAll[2])
	}
}

func TestReplacePlaylistSongsPreservesExcludesAndUnlockedParts(t *testing.T) {
	st := openTestStore(t)
	remote, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-2", Source: "bilibili", Title: "多P收藏", Kind: PlaylistKindRemote, RemoteID: "2"})
	if err != nil {
		t.Fatal(err)
	}
	v1p1 := Song{Source: "bilibili", RemoteID: "BV1multi00001", Page: 1, PartCount: 3, Title: "多P视频A"}
	v1p2 := Song{Source: "bilibili", RemoteID: "BV1multi00001", Page: 2, PartCount: 3, Title: "多P视频A / Off Vocal"}
	v1p3 := Song{Source: "bilibili", RemoteID: "BV1multi00001", Page: 3, PartCount: 3, Title: "多P视频A / Live"}
	v2p1 := Song{Source: "bilibili", RemoteID: "BV1multi00002", Page: 1, PartCount: 2, Title: "多P视频B"}
	v2p2 := Song{Source: "bilibili", RemoteID: "BV1multi00002", Page: 2, PartCount: 2, Title: "多P视频B / P2"}
	v3p1 := Song{Source: "bilibili", RemoteID: "BV1single0003", Page: 1, PartCount: 1, Title: "单P视频C"}

	if err := st.ReplacePlaylistSongs(remote.ID, []Song{v1p1, v2p1, v3p1}); err != nil {
		t.Fatal(err)
	}
	// Unlock P3 then P2 via InsertSongNearParent -> should order P1, P2, P3 right before v2p1.
	if err := st.InsertSongNearParent(remote.ID, v1p3); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSongNearParent(remote.ID, v1p2); err != nil {
		t.Fatal(err)
	}
	// Calling InsertSongNearParent again for existing P2 must not duplicate.
	if err := st.InsertSongNearParent(remote.ID, v1p2); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSongNearParent(remote.ID, v2p2); err != nil {
		t.Fatal(err)
	}
	// Hide v1p1 and v3p1.
	idV1P1 := SongID("bilibili", "BV1multi00001", 1)
	idV1P2 := SongID("bilibili", "BV1multi00001", 2)
	idV1P3 := SongID("bilibili", "BV1multi00001", 3)
	idV3P1 := SongID("bilibili", "BV1single0003", 1)
	if err := st.HidePlaylistSong(remote.ID, idV1P1); err != nil {
		t.Fatal(err)
	}
	if err := st.HidePlaylistSong(remote.ID, idV3P1); err != nil {
		t.Fatal(err)
	}

	// Simulate remote refresh: remote only sends P1s, and v2 was removed on remote.
	if err := st.ReplacePlaylistSongs(remote.ID, []Song{v1p1, v3p1}); err != nil {
		t.Fatal(err)
	}

	// Check playlist_excludes survived!
	excl, err := st.PlaylistExcludedIDs(remote.ID)
	if err != nil || !reflect.DeepEqual(excl, []string{idV1P1, idV3P1}) {
		t.Fatalf("excludes after replace = %v, want [%s %s]", excl, idV1P1, idV3P1)
	}
	// Check all items order: v1p1, v1p2, v1p3, v3p1 (v2p2 dropped since v2 removed).
	all, err := st.PlaylistAllSongs(remote.ID)
	if err != nil {
		t.Fatal(err)
	}
	var gotIDs []string
	for _, item := range all {
		gotIDs = append(gotIDs, item.Song.ID)
	}
	wantIDs := []string{idV1P1, idV1P2, idV1P3, idV3P1}
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("all IDs after replace = %v, want %v", gotIDs, wantIDs)
	}
	// Visible items should only be v1p2 and v1p3.
	vis, err := st.PlaylistSongs(remote.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(vis) != 2 || vis[0].ID != idV1P2 || vis[1].ID != idV1P3 {
		t.Fatalf("visible after replace = %+v", vis)
	}
}

func TestPlaylistSnapshotExcludesForAllKinds(t *testing.T) {
	st := openTestStore(t)
	remote, err := st.EnsurePlaylist(Playlist{ID: "bili-fav-99", Source: "bilibili", Title: "远端", Kind: PlaylistKindRemote, RemoteID: "99"})
	if err != nil {
		t.Fatal(err)
	}
	localPl, err := st.CreatePlaylist("本地")
	if err != nil {
		t.Fatal(err)
	}
	s := Song{Source: "bilibili", RemoteID: "BV1snap000001", Page: 1, Title: "快照曲"}
	id := SongID("bilibili", "BV1snap000001", 1)
	_ = st.ReplacePlaylistSongs(remote.ID, []Song{s})
	_ = st.AddSongToPlaylist(localPl.ID, s)
	_ = st.HidePlaylistSong(remote.ID, id)
	_ = st.HidePlaylistSong(localPl.ID, id)

	rSnap, err := st.PlaylistSnapshot(remote.ID)
	if err != nil || !reflect.DeepEqual(rSnap.Excludes, []string{id}) {
		t.Fatalf("remote snapshot excludes = %v, %v", rSnap.Excludes, err)
	}
	lSnap, err := st.PlaylistSnapshot(localPl.ID)
	if err != nil || !reflect.DeepEqual(lSnap.Excludes, []string{id}) {
		t.Fatalf("local snapshot excludes = %v, %v", lSnap.Excludes, err)
	}

	// Import into a fresh store and confirm Excludes round-trip.
	st2 := openTestStore(t)
	if err := st2.ImportPlaylistSnapshot(rSnap); err != nil {
		t.Fatal(err)
	}
	if err := st2.ImportPlaylistSnapshot(lSnap); err != nil {
		t.Fatal(err)
	}
	if got, err := st2.PlaylistExcludedIDs(remote.ID); err != nil || !reflect.DeepEqual(got, []string{id}) {
		t.Fatalf("imported remote excludes = %v, %v", got, err)
	}
	if got, err := st2.PlaylistExcludedIDs(localPl.ID); err != nil || !reflect.DeepEqual(got, []string{id}) {
		t.Fatalf("imported local excludes = %v, %v", got, err)
	}
}

func TestVideoPartsCacheAndBackfillPartCount(t *testing.T) {
	// Test migration from legacy DB without video_parts table.
	path := filepath.Join(t.TempDir(), "legacy_no_parts.db")
	rawDB, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rawDB.Exec(`
CREATE TABLE songs (
	id TEXT PRIMARY KEY,
	source TEXT NOT NULL,
	remote_id TEXT NOT NULL DEFAULT '',
	bvid TEXT NOT NULL DEFAULT '',
	page INTEGER NOT NULL DEFAULT 1,
	part_count INTEGER NOT NULL DEFAULT 0,
	cid INTEGER NOT NULL DEFAULT 0,
	title TEXT NOT NULL,
	artist TEXT NOT NULL DEFAULT '',
	album TEXT NOT NULL DEFAULT '',
	duration INTEGER NOT NULL DEFAULT 0,
	cover TEXT NOT NULL DEFAULT '',
	added_at INTEGER NOT NULL,
	UNIQUE(source, remote_id, page)
);`); err != nil {
		t.Fatal(err)
	}
	rawDB.Close()

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open legacy DB failed: %v", err)
	}
	defer st.Close()

	song, err := st.UpsertSong(Song{
		Source:   "bilibili",
		RemoteID: "BV1part000001",
		BVID:     "BV1part000001",
		Page:     1,
		Title:    "宇宙冷漠",
		Artist:   "UP",
	})
	if err != nil {
		t.Fatal(err)
	}
	if song.PartCount != 0 {
		t.Fatalf("initial part_count = %d, want 0", song.PartCount)
	}

	now := time.Now().Unix()
	parts := []VideoPart{
		{Source: "bilibili", ExternalID: "BV1part000001", Page: 1, CID: 101, Title: "宇宙冷漠", PartTitle: "Vocal", Duration: 200, Artist: "UP", Cover: "c1", TotalParts: 2, FetchedAt: now},
		{Source: "bilibili", ExternalID: "BV1part000001", Page: 2, CID: 102, Title: "宇宙冷漠", PartTitle: "Off Vocal", Duration: 199, Artist: "UP", Cover: "c1", TotalParts: 2, FetchedAt: now},
	}
	if err := st.SaveVideoParts("bilibili", "BV1part000001", parts); err != nil {
		t.Fatal(err)
	}

	gotParts, fetchedAt, err := st.VideoParts("bilibili", "BV1part000001")
	if err != nil {
		t.Fatal(err)
	}
	if len(gotParts) != 2 || gotParts[0].PartTitle != "Vocal" || gotParts[1].PartTitle != "Off Vocal" {
		t.Fatalf("VideoParts = %+v", gotParts)
	}
	if fetchedAt.Unix() != now {
		t.Fatalf("fetchedAt = %v, want %d", fetchedAt, now)
	}

	// Verify songs.part_count was backfilled to 2.
	updated, err := st.Song(song.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.PartCount != 2 {
		t.Fatalf("updated part_count = %d, want 2", updated.PartCount)
	}

	// Batch read.
	batch, err := st.VideoPartsBatch("bilibili", []string{"BV1part000001", "BV1missing000", "BV1part000001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(batch) != 1 || len(batch["BV1part000001"]) != 2 {
		t.Fatalf("VideoPartsBatch = %+v", batch)
	}
}
