package daemon

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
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

type playlistMetadata struct {
	title, kind, source, remoteID, rootPath string
	frozen, syncExcluded                    bool
}

type rpcAliasParams struct {
	SongID      string `json:"song_id"`
	CustomTitle string `json:"custom_title"`
}

type rpcAliasResult struct {
	SongID        string `json:"song_id"`
	CustomTitle   string `json:"custom_title"`
	OriginalTitle string `json:"original_title,omitempty"`
	DisplayTitle  string `json:"display_title,omitempty"`
}

func resolveLibrarySelection(ctx context.Context, svc *app.Service, selection rpcLibrarySelection) ([]store.Song, error) {
	st := svc.Store()
	if selection.PlaylistID != "" {
		return st.PlaylistSongs(selection.PlaylistID)
	}
	items := slices.Concat(selection.Songs, selection.TrackRefs)
	for _, id := range selection.SongIDs {
		items = append(items, rpcLibrarySong{ID: id})
	}
	songs := make([]store.Song, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		song, err := resolveLibraryTrack(st, svc.Sources(), item)
		if err != nil {
			return nil, err
		}
		if !seen[song.ID] {
			seen[song.ID] = true
			songs = append(songs, song)
		}
	}
	return songs, nil
}

func resolveLibraryTrack(st *store.Store, sources *source.Registry, item rpcLibrarySong) (store.Song, error) {
	if item.TrackRef != nil {
		ref := *item.TrackRef
		ref.ID = item.ID
		if len(ref.Extra) == 0 {
			ref.Extra = item.Extra
		}
		ref.Title, ref.Artist, ref.Album, ref.DurationMS = item.Title, item.Artist, item.Album, item.DurationMS
		if item.PartCount > 0 {
			ref.PartCount = item.PartCount
		}
		if item.Cover != "" {
			ref.Cover = item.Cover
		}
		item = ref
	}
	if item.ID != "" {
		song, err := st.Song(item.ID)
		if err == nil && len(item.Extra) > 0 {
			song.Extra = source.CloneExtra(item.Extra)
		}
		if err == nil || !errors.Is(err, store.ErrNotFound) || item.Source == "" {
			return song, err
		}
	}
	id := item.ExternalID
	if id == "" {
		id = item.RemoteID
	}
	if item.Source == "" || id == "" || sources.Get(item.Source) == nil {
		return store.Song{}, errors.New("曲目引用无效")
	}
	duration := max(0, int(item.DurationMS/1000))
	song := store.NormalizeSong(store.Song{
		Source:    string(item.Source),
		RemoteID:  id,
		Page:      item.Page,
		PartCount: item.PartCount,
		CID:       int64(item.CID),
		Extra:     source.CloneExtra(item.Extra),
		Title:     item.Title,
		Artist:    item.Artist,
		Album:     item.Album,
		Duration:  duration,
		Cover:     item.Cover,
	})
	if item.Source == "local" {
		return st.Song(song.ID)
	}
	return song, nil
}

func (d *Daemon) playRPCBatch(ctx context.Context, action, playlistID string, songs []store.Song, optRandomStart *bool) (any, *control.RPCError) {
	if len(songs) == 0 {
		return nil, control.InvalidParams("没有可处理的曲目")
	}
	switch action {
	case "play":
		d.setPlayingPlaylist(playlistID)
		randomStart := playlistID != ""
		if optRandomStart != nil {
			randomStart = *optRandomStart
		}
		origin := "playlist"
		if playlistID == "" {
			origin = "batch"
		}
		acc, err := d.session.Play(ctx, session.PlayInput{
			Queue:       songs,
			QueueIndex:  0,
			RandomStart: randomStart,
			Origin:      origin,
			PlaylistID:  playlistID,
		})
		if err != nil {
			return nil, control.Failed(err)
		}
		d.syncSnapshot(d.session.Snapshot())
		res := playerAccepted{Started: acc.Started}
		if acc.Started {
			res.RequestID = acc.RequestID
		}
		return res, nil
	case "enqueue":
		count := 0
		for _, song := range songs {
			if _, err := d.session.Enqueue(ctx, song); err != nil {
				return nil, control.Failed(err)
			}
			count++
		}
		d.syncSnapshot(d.session.Snapshot())
		return map[string]int{"count": count}, nil
	case "next":
		snap := d.session.Snapshot()
		currentID := songIDOf(snap.Player.Current)
		prepared := make([]store.Song, 0, len(songs))
		for _, song := range songs {
			song = store.NormalizeSong(song)
			if currentID == "" || song.ID != currentID {
				prepared = append(prepared, song)
			}
		}
		for i := len(prepared) - 1; i >= 0; i-- {
			if _, err := d.session.InsertNext(ctx, prepared[i]); err != nil {
				return nil, control.Failed(err)
			}
		}
		d.syncSnapshot(d.session.Snapshot())
		return map[string]int{"count": len(prepared)}, nil
	default:
		return nil, control.InvalidParams("不支持此批量播放动作")
	}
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

func playlistEventMetadata(p store.Playlist) playlistMetadata {
	return playlistMetadata{
		title:        p.Title,
		kind:         p.Kind,
		source:       p.Source,
		remoteID:     p.RemoteID,
		rootPath:     p.RootPath,
		frozen:       p.Frozen,
		syncExcluded: p.SyncExcluded,
	}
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

func runLibraryMutation(ctx context.Context, method string, p rpcLibraryParams, svc *app.Service) (any, []rpcLibraryChange, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	st := svc.Store()
	id := p.playlistID()
	var old rpcLibrarySnapshot
	var refs []rpcLibrarySnapshot
	var err error
	inspectTracks := method == "library.refs.set" || method == "library.refresh" || method == "library.import_remote" || method == "library.import_browse" || method == "library.remove_song"

	var initialSongs []store.Song
	if method == "library.create" && (len(p.Songs) > 0 || len(p.SongIDs) > 0 || len(p.TrackRefs) > 0) {
		sel := p.rpcLibrarySelection
		sel.PlaylistID = ""
		initialSongs, err = resolveLibrarySelection(ctx, svc, sel)
		if err != nil {
			return nil, nil, err
		}
		inspectTracks = true
	}

	switch method {
	case "library.create":
	case "library.import_remote":
		id = p.Remote.ID
		old, err = readRPCLibrarySnapshot(st, id, inspectTracks)
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		} else if err == nil && (old.playlist.Kind != "remote" || old.playlist.Source != p.Remote.Source || old.playlist.RemoteID != p.Remote.RemoteID) {
			err = errors.New("远端歌单与已有歌单标识冲突")
		}
	case "library.import_browse":
		ref, rpcErr := p.BrowseRef.checked(svc.Sources())
		if rpcErr != nil {
			return nil, nil, errors.New(rpcErr.Message)
		}
		id = app.BrowsePlaylistID(ref)
		old, err = readRPCLibrarySnapshot(st, id, inspectTracks)
		if errors.Is(err, store.ErrNotFound) {
			err = nil
		} else if err == nil && (old.playlist.Kind != "remote" || old.playlist.Source != string(ref.Source) || old.playlist.RemoteID != app.BrowseRemoteID(ref)) {
			err = errors.New("浏览页面与已有歌单标识冲突")
		}
	default:
		old, err = readRPCLibrarySnapshot(st, id, inspectTracks)
	}
	if err != nil {
		return nil, nil, err
	}

	requestedTitle := strings.TrimSpace(p.Title)
	switch method {
	case "library.create":
		var created store.Playlist
		switch {
		case p.Kind == "cloud":
			created, err = svc.CreateCloudPlaylist(ctx, source.ID(strings.TrimSpace(p.Source)), requestedTitle, p.Private)
		case p.Kind == "mixin":
			created, err = svc.CreateMixin(requestedTitle, p.Refs)
		case p.Local:
			created, err = svc.CreateLocalOnlyPlaylist(requestedTitle)
		default:
			created, err = svc.CreatePlaylist(requestedTitle)
		}
		id = created.ID
		if err == nil && len(initialSongs) > 0 {
			if p.Kind == "cloud" {
				for _, song := range initialSongs {
					if addErr := svc.AddToCloudPlaylist(ctx, song, created.RemoteID); addErr != nil {
						err = addErr
						break
					}
					_ = svc.AddSongToPlaylist(created.ID, song)
				}
			} else {
				_, err = svc.AddSongsToPlaylist(created.ID, initialSongs)
			}
		}
	case "library.remove_song":
		songID := strings.TrimSpace(p.SongID)
		if p.SyncCloud && old.playlist.Kind == store.PlaylistKindRemote {
			song, serr := st.Song(songID)
			if serr != nil {
				if errors.Is(serr, store.ErrNotFound) {
					song = store.Song{ID: songID}
				} else {
					err = serr
				}
			}
			if err == nil {
				err = svc.RemoveSongFromCloudMirror(ctx, id, song)
			}
		} else {
			err = svc.RemoveSongFromPlaylist(id, songID)
		}
	case "library.rename":
		if old.playlist.Title != requestedTitle {
			if p.SyncCloud && old.playlist.Kind == store.PlaylistKindRemote {
				_, err = svc.RenameCloudPlaylist(ctx, id, requestedTitle)
			} else {
				err = svc.RenamePlaylist(id, requestedTitle)
			}
		}
	case "library.delete":
		if (p.SyncCloud || p.Unsubscribe) && old.playlist.Kind == store.PlaylistKindRemote {
			err = svc.DeleteCloudPlaylist(ctx, id, p.Unsubscribe)
		} else if p.Unsubscribe && old.playlist.Kind != store.PlaylistKindRemote {
			err = errors.New("只有远端歌单支持取消收藏")
		} else {
			err = svc.DeletePlaylistCompletely(id)
		}
	case "library.unlock":
		_, err = svc.UnlockPlaylist(id)
	case "library.refs.set":
		if old.playlist.Kind != "mixin" || !slices.Equal(old.refIDs, p.Refs) {
			err = svc.SetMixinRefs(id, p.Refs)
		}
	case "library.refresh":
		if old.playlist.Kind == "folder" {
			return nil, nil, errors.New("请通过 library.folder.start 重扫文件夹")
		}
		for _, ref := range old.refIDs {
			snapshot, snapErr := readRPCLibrarySnapshot(st, ref, true)
			if snapErr != nil {
				return nil, nil, snapErr
			}
			refs = append(refs, snapshot)
		}
		if _, prepErr := svc.PreparePlaylist(ctx, old.playlist, true); prepErr != nil {
			err = errors.New("歌单内容刷新失败")
		}
	case "library.import_remote":
		remote := p.Remote
		src := svc.Sources().GetString(remote.Source)
		if src == nil || !src.Caps().Has(source.CapRemotePlaylists) || app.IsReadOnlyRemoteID(remote.RemoteID) {
			return nil, nil, errors.New("音源不支持导入该歌单")
		}
		imported, impErr := svc.ImportRemotePlaylist(source.Playlist{
			ID:       remote.ID,
			Source:   source.ID(remote.Source),
			RemoteID: remote.RemoteID,
			Title:    remote.Title,
		})
		if impErr == nil {
			if _, syncErr := svc.PreparePlaylist(ctx, imported, true); syncErr != nil {
				impErr = errors.New("已导入歌单，远端曲目刷新失败")
			}
		}
		err = impErr
	case "library.import_browse":
		ref, rpcErr := p.BrowseRef.checked(svc.Sources())
		if rpcErr != nil {
			return nil, nil, errors.New(rpcErr.Message)
		}
		if !svc.Sources().CanImportBrowseRef(ref) {
			return nil, nil, errors.New("该浏览页面不能作为歌单加入曲库")
		}
		imported, impErr := svc.ImportBrowsePlaylist(ctx, ref, requestedTitle)
		if impErr == nil {
			id = imported.ID
			if _, syncErr := svc.PreparePlaylist(ctx, imported, true); syncErr != nil {
				impErr = errors.New("已导入歌单，远端曲目刷新失败")
			}
		}
		err = impErr
	}

	if id == "" {
		return nil, nil, err
	}

	var changes []rpcLibraryChange
	for _, before := range refs {
		after, snapErr := readRPCLibrarySnapshot(st, before.playlist.ID, true)
		if snapErr == nil {
			changes = appendRPCLibraryChange(changes, before, after)
		}
	}
	newSnapshot, snapshotErr := readRPCLibrarySnapshot(st, id, inspectTracks)
	if snapshotErr == nil || errors.Is(snapshotErr, store.ErrNotFound) {
		changes = appendRPCLibraryChange(changes, old, newSnapshot)
	} else if err == nil {
		err = snapshotErr
	}

	if method == "library.delete" {
		return map[string]any{"playlist_id": id, "deleted": err == nil}, changes, err
	}
	if method == "library.remove_song" {
		return map[string]any{
			"playlist_id": id,
			"song_id":     strings.TrimSpace(p.SongID),
			"removed":     err == nil,
			"playlist":    libraryPlaylist(newSnapshot.playlist),
		}, changes, err
	}
	return libraryPlaylist(newSnapshot.playlist), changes, err
}

func (d *Daemon) emitLibraryChanges(changes []rpcLibraryChange) {
	if d.events == nil || len(changes) == 0 {
		return
	}
	for _, change := range changes {
		d.events.Append(control.EventLibraryChanged, map[string]any{
			"action":      change.action,
			"playlist_id": change.playlist.ID,
			"title":       change.playlist.Title,
			"count":       change.playlist.Count,
		})
	}
}

func (d *Daemon) handleLibraryAliasRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	svc := d.session.Service()
	if svc == nil || svc.Store() == nil {
		req.Respond(nil, control.Failed(errors.New("没有可用的曲库存储")))
		return
	}
	var p rpcAliasParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	songID := strings.TrimSpace(p.SongID)
	if songID == "" && req.Method == "library.alias.get" {
		if cur := d.session.Snapshot().Player.Current; cur != nil {
			songID = store.NormalizeSong(*cur).ID
		}
	}
	if songID == "" {
		req.Respond(nil, control.InvalidParams("缺少 song_id"))
		return
	}

	if req.Method == "library.alias.set" {
		var err error
		if f := d.session.Features(); f != nil {
			err = f.SetCustomTitle(songID, p.CustomTitle)
		} else {
			err = svc.SaveCustomTitle(songID, p.CustomTitle)
		}
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
	}

	custom := svc.CustomTitle(songID)
	res := rpcAliasResult{
		SongID:       songID,
		CustomTitle:  custom,
		DisplayTitle: custom,
	}
	if song, err := svc.Store().Song(songID); err == nil {
		res.OriginalTitle = song.Title
		res.DisplayTitle = song.DisplayTitle()
	}
	req.Respond(res, nil)
}
