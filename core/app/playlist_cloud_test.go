package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeCloudSource struct {
	*baseFake
	session      map[string]string
	refreshErr   error
	refreshCalls int
	createErrs   []error
	renameErrs   []error
	deleteErrs   []error
	unsubErrs    []error
	removeErrs   []error
	createdCalls []struct {
		title   string
		private bool
	}
	renamedCalls []struct{ remoteID, title string }
	deletedCalls []string
	unsubCalls   []string
	removedCalls []struct {
		remoteID string
		ref      source.Ref
	}
	nextRemoteID string
}

func (f *fakeCloudSource) Session() map[string]string {
	out := map[string]string{}
	for k, v := range f.session {
		out[k] = v
	}
	return out
}

func (f *fakeCloudSource) RefreshSession(context.Context) error {
	f.refreshCalls++
	if f.refreshErr != nil {
		return f.refreshErr
	}
	if f.session == nil {
		f.session = map[string]string{}
	}
	f.session["token"] = fmt.Sprintf("refreshed-%d", f.refreshCalls)
	return nil
}

func popErr(list *[]error) error {
	if len(*list) == 0 {
		return nil
	}
	err := (*list)[0]
	*list = (*list)[1:]
	return err
}

func (f *fakeCloudSource) CreatePlaylist(_ context.Context, title string, private bool) (source.Playlist, error) {
	f.createdCalls = append(f.createdCalls, struct {
		title   string
		private bool
	}{title, private})
	if err := popErr(&f.createErrs); err != nil {
		return source.Playlist{}, err
	}
	rid := f.nextRemoteID
	if rid == "" {
		rid = "9001"
	}
	return source.Playlist{
		ID:       fmt.Sprintf("%s-pl-%s", f.id, rid),
		Source:   f.id,
		RemoteID: rid,
		Title:    title,
	}, nil
}

func (f *fakeCloudSource) RenamePlaylist(_ context.Context, remoteID, title string) error {
	f.renamedCalls = append(f.renamedCalls, struct{ remoteID, title string }{remoteID, title})
	return popErr(&f.renameErrs)
}

func (f *fakeCloudSource) DeletePlaylist(_ context.Context, remoteID string) error {
	f.deletedCalls = append(f.deletedCalls, remoteID)
	return popErr(&f.deleteErrs)
}

func (f *fakeCloudSource) UnsubscribePlaylist(_ context.Context, remoteID string) error {
	f.unsubCalls = append(f.unsubCalls, remoteID)
	return popErr(&f.unsubErrs)
}

func (f *fakeCloudSource) RemoveFromPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	f.removedCalls = append(f.removedCalls, struct {
		remoteID string
		ref      source.Ref
	}{remoteID, ref})
	return popErr(&f.removeErrs)
}

func TestCloudPlaylistCreateRenameDeleteUnsubscribeAndRetry(t *testing.T) {
	st := openTestStore(t)
	src := &fakeCloudSource{
		baseFake:   &baseFake{id: source.NetEase, logged: true},
		session:    map[string]string{"token": "initial"},
		createErrs: []error{source.ErrSessionExpired, nil},
		renameErrs: []error{source.ErrSessionExpired, nil},
		deleteErrs: []error{source.ErrSessionExpired, nil},
	}
	svc := New(source.NewRegistry(src), st, nil)

	// 1. Create with ErrSessionExpired retry + persistSession + mirror import.
	pl, err := svc.CreateCloudPlaylist(t.Context(), source.NetEase, "云端歌单", true)
	if err != nil {
		t.Fatalf("CreateCloudPlaylist: %v", err)
	}
	if pl.ID != "netease-pl-9001" || pl.Kind != store.PlaylistKindRemote || pl.Source != "netease" || pl.RemoteID != "9001" || pl.Title != "云端歌单" {
		t.Fatalf("unexpected created playlist: %+v", pl)
	}
	if src.refreshCalls != 1 || len(src.createdCalls) != 2 || !src.createdCalls[0].private {
		t.Fatalf("expected session retry on create: refresh=%d calls=%+v", src.refreshCalls, src.createdCalls)
	}
	if raw, err := st.LoadAccount("netease"); err != nil || string(raw) != `{"token":"refreshed-1"}` {
		t.Fatalf("expected persisted refreshed session, got %q err=%v", raw, err)
	}

	// 2. Rename with retry updates local mirror.
	renamed, err := svc.RenameCloudPlaylist(t.Context(), pl.ID, "云端新名")
	if err != nil {
		t.Fatalf("RenameCloudPlaylist: %v", err)
	}
	if renamed.Title != "云端新名" || src.refreshCalls != 2 || len(src.renamedCalls) != 2 {
		t.Fatalf("unexpected rename state: pl=%+v refresh=%d calls=%+v", renamed, src.refreshCalls, src.renamedCalls)
	}

	// 3. Delete failure MUST preserve local mirror.
	src.deleteErrs = []error{errors.New("platform failure")}
	if err := svc.DeleteCloudPlaylist(t.Context(), pl.ID, false); err == nil {
		t.Fatal("expected delete failure")
	}
	if _, err := st.Playlist(pl.ID); err != nil {
		t.Fatalf("local mirror should remain after failed cloud delete: %v", err)
	}

	// 4. Delete with retry removes local mirror.
	src.deleteErrs = []error{source.ErrSessionExpired, nil}
	if err := svc.DeleteCloudPlaylist(t.Context(), pl.ID, false); err != nil {
		t.Fatalf("DeleteCloudPlaylist: %v", err)
	}
	if _, err := st.Playlist(pl.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected local mirror deleted, got %v", err)
	}

	// 5. Unsubscribe calls UnsubscribePlaylist (NOT DeletePlaylist) and deletes local mirror.
	sub, err := st.EnsurePlaylist(store.Playlist{
		ID:       "netease-pl-777",
		Source:   "netease",
		Title:    "他人歌单",
		Kind:     store.PlaylistKindRemote,
		RemoteID: "777",
	})
	if err != nil {
		t.Fatal(err)
	}
	src.unsubErrs = []error{source.ErrSessionExpired, nil}
	if err := svc.DeleteCloudPlaylist(t.Context(), sub.ID, true); err != nil {
		t.Fatalf("DeleteCloudPlaylist(unsubscribe): %v", err)
	}
	if len(src.unsubCalls) != 2 || src.unsubCalls[0] != "777" {
		t.Fatalf("expected unsubscribe calls with retry, got %+v", src.unsubCalls)
	}
	if _, err := st.Playlist(sub.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected unsubscribed mirror deleted, got %v", err)
	}
}

func TestCloudPlaylistDeleteBlockedWhenMixinReferenced(t *testing.T) {
	st := openTestStore(t)
	src := &fakeCloudSource{baseFake: &baseFake{id: source.NetEase, logged: true}}
	svc := New(source.NewRegistry(src), st, nil)

	remote, err := st.EnsurePlaylist(store.Playlist{
		ID: "netease-pl-500", Source: "netease", Title: "被引用的歌单", Kind: store.PlaylistKindRemote, RemoteID: "500",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateMixin("混合", []string{remote.ID}); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteCloudPlaylist(t.Context(), remote.ID, false); err == nil {
		t.Fatal("expected error when playlist is referenced by mixin")
	}
	if len(src.deletedCalls) != 0 {
		t.Fatalf("cloud delete MUST NOT be called when mixin reference check fails: %+v", src.deletedCalls)
	}
}

func TestRemoveFromCloudPlaylistAndMirrorSync(t *testing.T) {
	st := openTestStore(t)
	src := &fakeCloudSource{
		baseFake:   &baseFake{id: source.NetEase, logged: true},
		session:    map[string]string{"token": "init"},
		removeErrs: []error{source.ErrSessionExpired, nil},
	}
	svc := New(source.NewRegistry(src), st, nil)

	remote, err := st.EnsurePlaylist(store.Playlist{
		ID: "netease-pl-88", Source: "netease", Title: "歌单88", Kind: store.PlaylistKindRemote, RemoteID: "88",
	})
	if err != nil {
		t.Fatal(err)
	}
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "1001", Page: 1, Title: "曲1"})
	s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "1002", Page: 1, Title: "曲2"})
	if err := st.ReplacePlaylistSongs(remote.ID, []store.Song{s1, s2}); err != nil {
		t.Fatal(err)
	}
	if err := st.HidePlaylistSong(remote.ID, s1.ID); err != nil {
		t.Fatal(err)
	}

	// Remove by song ID only via RemoveSongFromCloudMirror -> resolves song, retries on session expired, cleans mirror & excludes.
	if err := svc.RemoveSongFromCloudMirror(t.Context(), remote.ID, store.Song{ID: s1.ID}); err != nil {
		t.Fatalf("RemoveSongFromCloudMirror: %v", err)
	}
	if src.refreshCalls != 1 || len(src.removedCalls) != 2 || src.removedCalls[0].ref.ExternalID != "1001" {
		t.Fatalf("unexpected remove calls: refresh=%d calls=%+v", src.refreshCalls, src.removedCalls)
	}
	all, err := st.PlaylistAllSongs(remote.ID)
	if err != nil || len(all) != 1 || all[0].Song.ID != s2.ID {
		t.Fatalf("mirror songs after cloud remove = %+v, %v", all, err)
	}
	excluded, err := st.PlaylistExcludedIDs(remote.ID)
	if err != nil || len(excluded) != 0 {
		t.Fatalf("expected excludes cleared, got %+v, %v", excluded, err)
	}

	// Cloud failure keeps mirror intact.
	src.removeErrs = []error{errors.New("denied")}
	if err := svc.RemoveFromCloudPlaylist(t.Context(), source.NetEase, "88", s2); err == nil {
		t.Fatal("expected cloud remove error")
	}
	songs, err := st.PlaylistSongs(remote.ID)
	if err != nil || len(songs) != 1 || songs[0].ID != s2.ID {
		t.Fatalf("mirror should remain intact on cloud error: %+v, %v", songs, err)
	}

	// Source mismatch rejected without calling platform.
	otherSong := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1x", Page: 1})
	prevCalls := len(src.removedCalls)
	if err := svc.RemoveFromCloudPlaylist(t.Context(), source.NetEase, "88", otherSong); err == nil {
		t.Fatal("expected source mismatch error")
	}
	if len(src.removedCalls) != prevCalls {
		t.Fatal("platform should not be called on source mismatch")
	}

	// Unsupported source returns clear error.
	plain := &baseFake{id: source.Bilibili, logged: true}
	svc2 := New(source.NewRegistry(plain), st, nil)
	if _, err := svc2.CreateCloudPlaylist(t.Context(), source.Bilibili, "不支持", false); err == nil {
		t.Fatal("expected unsupported error for source without CloudPlaylistManager")
	}
	if err := svc2.RemoveFromCloudPlaylist(t.Context(), source.Bilibili, "12", otherSong); err == nil {
		t.Fatal("expected unsupported error for source without PlaylistRemover")
	}
}
