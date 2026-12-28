package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

type rpcLibrarySnapshot struct {
	playlist store.Playlist
	songIDs  []string
	refIDs   []string
}

type rpcLibraryChange struct {
	action   string
	playlist store.Playlist
}

func readRPCLibrarySnapshot(st *store.Store, id string, includeSongs bool) (rpcLibrarySnapshot, error) {
	p, err := st.Playlist(id)
	if err != nil {
		return rpcLibrarySnapshot{}, err
	}
	snap := rpcLibrarySnapshot{playlist: p}
	if !includeSongs {
		return snap, nil
	}
	songs, err := st.PlaylistSongs(id)
	if err != nil {
		return snap, err
	}
	snap.playlist.Count = len(songs)
	for _, song := range songs {
		snap.songIDs = append(snap.songIDs, song.ID)
	}
	if p.Kind == "mixin" {
		refs, err := st.MixinRefs(id)
		if err != nil {
			return snap, err
		}
		for _, ref := range refs {
			snap.refIDs = append(snap.refIDs, ref.ID)
		}
	}
	return snap, nil
}

func appendRPCLibraryChange(changes []rpcLibraryChange, before, after rpcLibrarySnapshot) []rpcLibraryChange {
	old, current := before.playlist, after.playlist
	switch {
	case old.ID == "" && current.ID != "":
		return append(changes, rpcLibraryChange{"created", current})
	case old.ID != "" && current.ID == "":
		return append(changes, rpcLibraryChange{"deleted", old})
	case playlistEventMetadata(old) != playlistEventMetadata(current) || old.ScanStatus != current.ScanStatus || !slices.Equal(before.refIDs, after.refIDs):
		return append(changes, rpcLibraryChange{"updated", current})
	case old.Count != current.Count || !slices.Equal(before.songIDs, after.songIDs):
		return append(changes, rpcLibraryChange{"tracks_changed", current})
	default:
		return changes
	}
}

func runLibraryMutation(req control.Invocation, p rpcLibraryParams, svc *app.Service) libraryRPCMsg {
	result := libraryRPCMsg{req: req}
	if result.err = req.Context.Err(); result.err != nil {
		return result
	}
	st := svc.Store()
	method, id := req.Method, p.playlistID()
	var old rpcLibrarySnapshot
	var refs []rpcLibrarySnapshot
	inspectTracks := method == "library.refs.set" || method == "library.refresh" || method == "library.import_remote"
	switch method {
	case "library.create":
	case "library.import_remote":
		id = p.Remote.ID
		old, result.err = readRPCLibrarySnapshot(st, id, inspectTracks)
		if errors.Is(result.err, store.ErrNotFound) {
			result.err = nil
		} else if result.err == nil && (old.playlist.Kind != "remote" || old.playlist.Source != p.Remote.Source || old.playlist.RemoteID != p.Remote.RemoteID) {
			result.err = errors.New("远端歌单与已有歌单标识冲突")
		}
	default:
		old, result.err = readRPCLibrarySnapshot(st, id, inspectTracks)
	}
	if result.err != nil {
		return result
	}
	if result.err = req.Context.Err(); result.err != nil {
		return result
	}
	requestedTitle := strings.TrimSpace(p.Title)
	switch method {
	case "library.create":
		var created store.Playlist
		switch {
		case p.Kind == "mixin":
			created, result.err = svc.CreateMixin(requestedTitle, p.Refs)
		case p.Local:
			created, result.err = svc.CreateLocalOnlyPlaylist(requestedTitle)
		default:
			created, result.err = svc.CreatePlaylist(requestedTitle)
		}
		id = created.ID
	case "library.rename":
		if old.playlist.Title != requestedTitle {
			result.err = svc.RenamePlaylist(id, requestedTitle)
		}
	case "library.delete":
		result.err = svc.DeletePlaylistCompletely(id)
	case "library.unlock":
		_, result.err = svc.UnlockPlaylist(id)
	case "library.refs.set":
		if old.playlist.Kind != "mixin" || !slices.Equal(old.refIDs, p.Refs) {
			result.err = svc.SetMixinRefs(id, p.Refs)
		}
	case "library.refresh":
		if old.playlist.Kind == "folder" {
			result.err = errors.New("请通过 library.folder.start 重扫文件夹")
			return result
		}
		for _, ref := range old.refIDs {
			snapshot, err := readRPCLibrarySnapshot(st, ref, true)
			if err != nil {
				result.err = err
				return result
			}
			refs = append(refs, snapshot)
		}
		if _, err := svc.PreparePlaylist(req.Context, old.playlist, true); err != nil {
			result.err = errors.New("歌单内容刷新失败")
		}
	case "library.import_remote":
		remote := p.Remote
		src := svc.Sources().GetString(remote.Source)
		if src == nil || !src.Caps().Has(source.CapRemotePlaylists) || app.IsReadOnlyRemoteID(remote.RemoteID) {
			result.err = errors.New("音源不支持导入该歌单")
			return result
		}
		imported, err := svc.ImportRemotePlaylist(source.Playlist{
			ID: remote.ID, Source: source.ID(remote.Source), RemoteID: remote.RemoteID, Title: remote.Title,
		})
		if err == nil {
			if _, syncErr := svc.PreparePlaylist(req.Context, imported, true); syncErr != nil {
				err = errors.New("已导入歌单，远端曲目刷新失败")
			}
		}
		result.err = err
	}
	if id == "" {
		return result
	}
	for _, before := range refs {
		after, err := readRPCLibrarySnapshot(st, before.playlist.ID, true)
		if err == nil {
			result.changes = appendRPCLibraryChange(result.changes, before, after)
		}
	}
	newSnapshot, snapshotErr := readRPCLibrarySnapshot(st, id, inspectTracks)
	if snapshotErr == nil || errors.Is(snapshotErr, store.ErrNotFound) {
		result.changes = appendRPCLibraryChange(result.changes, old, newSnapshot)
	} else if result.err == nil {
		result.err = snapshotErr
	}
	if method == "library.delete" {
		result.result = map[string]any{"playlist_id": id, "deleted": result.err == nil}
	} else {
		result.result = libraryPlaylist(newSnapshot.playlist)
	}
	return result
}

func (m *Model) applyRPCLibraryChanges(changes []rpcLibraryChange) tea.Cmd {
	if len(changes) == 0 {
		return nil
	}
	if m.playlistTracks == nil {
		m.playlistTracks = make(map[string]playlistTrackHash)
	}
	selected := m.currentPlaylistID()
	refreshSelected := false
	for _, change := range changes {
		p := change.playlist
		m.appendPlaylistEvent(change.action, p)
		if change.action == "cloud_tracks_added" {
			continue
		}
		delete(m.playlistTracks, p.ID)
		index := slices.IndexFunc(m.playlists, func(item store.Playlist) bool { return item.ID == p.ID })
		switch {
		case change.action == "deleted":
			if index >= 0 {
				m.playlists = slices.Delete(m.playlists, index, index+1)
			}
		case index >= 0:
			m.playlists[index] = p
		default:
			m.playlists = append(m.playlists, p)
		}
		refreshSelected = refreshSelected || p.ID == selected
	}
	sort.SliceStable(m.playlists, func(i, j int) bool {
		a, b := m.playlists[i], m.playlists[j]
		if rankA, rankB := rpcPlaylistRank(a.Kind), rpcPlaylistRank(b.Kind); rankA != rankB {
			return rankA < rankB
		}
		return a.CreatedAt < b.CreatedAt
	})
	index := slices.IndexFunc(m.playlists, func(item store.Playlist) bool { return item.ID == selected })
	if index >= 0 {
		m.playlistIdx = index
	} else {
		m.playlistIdx = max(0, min(m.playlistIdx, len(m.playlists)-1))
		m.songIdx = 0
		m.songs = nil
		m.clearSelection()
		refreshSelected = true
	}
	if current, ok := m.currentPlaylist(); ok && (refreshSelected || current.Kind == "mixin") {
		st := m.store
		playlistID := current.ID
		return func() tea.Msg {
			items, err := st.PlaylistSongs(playlistID)
			return songsMsg{playlistID: playlistID, items: items, err: err}
		}
	}
	return nil
}

func rpcPlaylistRank(kind string) int {
	switch kind {
	case "remote":
		return 0
	case "mixin":
		return 1
	default:
		return 2
	}
}

// batchCloudTarget follows the GUI contract for imported and unsaved remote playlists.
func batchCloudTarget(target string, p store.Playlist) (source.ID, string, bool) {
	if raw, cloud := strings.CutPrefix(target, "cloud:"); cloud {
		src, remoteID, ok := strings.Cut(raw, ":")
		return source.ID(src), remoteID, ok && src != "" && remoteID != ""
	}
	return source.ID(p.Source), p.RemoteID, p.Kind == "remote" && p.RemoteID != ""
}

func batchRemoteWrite(ctx context.Context, svc *app.Service, src source.ID, remoteID string, song store.Song) error {
	if source.ID(song.Source) != src || app.IsNonWritableRemoteID(remoteID) || strings.HasPrefix(song.ExternalID(), "program:") {
		return fmt.Errorf("只能向可写云端歌单添加同源歌曲")
	}
	return svc.AddToCloudPlaylist(ctx, song, remoteID)
}
