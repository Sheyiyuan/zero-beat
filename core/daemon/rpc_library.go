package daemon

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const rpcLibraryTaskLimit = 100

type rpcLibrarySelection struct {
	PlaylistID string           `json:"playlist_id"`
	SongIDs    []string         `json:"song_ids"`
	TrackRefs  []rpcLibrarySong `json:"track_refs"`
	Songs      []rpcLibrarySong `json:"songs"`
}

type rpcLibrarySong struct {
	ID         string          `json:"id,omitempty"`
	Source     source.ID       `json:"source"`
	ExternalID string          `json:"external_id,omitempty"`
	RemoteID   string          `json:"remote_id,omitempty"`
	Page       int             `json:"page"`
	CID        rpcLibraryCID   `json:"cid,omitempty"`
	Title      string          `json:"title,omitempty"`
	Artist     string          `json:"artist,omitempty"`
	Album      string          `json:"album,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	TrackRef   *rpcLibrarySong `json:"track_ref,omitempty"`
}

type rpcLibraryCID int64

func (cid rpcLibraryCID) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatInt(int64(cid), 10))
}

func (cid *rpcLibraryCID) UnmarshalJSON(data []byte) error {
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	if number == "" {
		return nil
	}
	value, err := number.Int64()
	if err == nil {
		*cid = rpcLibraryCID(value)
	}
	return err
}

type rpcLibraryTrack struct {
	ID            string         `json:"id"`
	Source        string         `json:"source"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album"`
	DurationMS    int64          `json:"duration_ms"`
	TrackRef      rpcLibrarySong `json:"track_ref"`
}

func libraryTrack(song store.Song) rpcLibraryTrack {
	song = store.NormalizeSong(song)
	custom := strings.TrimSpace(song.CustomTitle)
	orig := ""
	if custom != "" {
		orig = song.Title
	}
	return rpcLibraryTrack{
		ID:            song.ID,
		Source:        song.Source,
		Title:         song.DisplayTitle(),
		CustomTitle:   custom,
		OriginalTitle: orig,
		Artist:        song.Artist,
		Album:         song.Album,
		DurationMS:    int64(song.Duration) * 1000,
		TrackRef: rpcLibrarySong{
			Source:     source.ID(song.Source),
			ExternalID: song.ExternalID(),
			Page:       song.Page,
			CID:        rpcLibraryCID(song.CID),
		},
	}
}

type rpcCompactLibraryTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMS int64  `json:"duration_ms"`
}

func compactLibraryTrack(song store.Song) rpcCompactLibraryTrack {
	song = store.NormalizeSong(song)
	return rpcCompactLibraryTrack{
		ID:         song.ID,
		Title:      song.DisplayTitle(),
		Artist:     song.Artist,
		DurationMS: int64(song.Duration) * 1000,
	}
}

type rpcLibraryPlaylist struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Source       string `json:"source,omitempty"`
	RemoteID     string `json:"remote_id,omitempty"`
	Count        int    `json:"count"`
	Frozen       bool   `json:"frozen"`
	SyncExcluded bool   `json:"sync_excluded"`
	ScanStatus   string `json:"scan_status,omitempty"`
}

func libraryPlaylist(p store.Playlist) rpcLibraryPlaylist {
	return rpcLibraryPlaylist{
		ID:           p.ID,
		Title:        p.Title,
		Kind:         p.Kind,
		Source:       p.Source,
		RemoteID:     p.RemoteID,
		Count:        p.Count,
		Frozen:       p.Frozen,
		SyncExcluded: p.SyncExcluded,
		ScanStatus:   p.ScanStatus,
	}
}

type rpcLibraryParams struct {
	rpcLibrarySelection
	ID        string             `json:"id"`
	Title     string             `json:"title"`
	Kind      string             `json:"kind"`
	Local     bool               `json:"local_only"`
	Refs      []string           `json:"refs"`
	Source    string             `json:"source"`
	Write     bool               `json:"write"`
	Remote    rpcLibraryPlaylist `json:"remote"`
	BrowseRef *contentBrowseRef  `json:"browse_ref"`
	Query     string             `json:"query"`
	Keyword   string             `json:"keyword"`
	Text      string             `json:"text"`
	Page      int                `json:"page"`
	Offset    int                `json:"offset"`
	Limit     int                `json:"limit"`
	Compact   bool               `json:"compact"`
	Sample    bool               `json:"sample"`
	Action    string             `json:"action"`
	Target    string             `json:"target"`
	Path      string             `json:"path"`
	TaskID    string             `json:"task_id"`
}

func (p rpcLibraryParams) playlistID() string {
	if p.ID != "" {
		return p.ID
	}
	return p.PlaylistID
}

type rpcLibraryTaskState struct {
	ID      string `json:"task_id"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type rpcLibraryTask struct {
	view    rpcLibraryTaskState
	created time.Time
	cancel  context.CancelFunc
	batch   rpcLibraryBatchResult
	folder  rpcFolderResult
}

type rpcLibraryBatchFailure struct {
	SongID string `json:"song_id"`
	Error  string `json:"error"`
}

type rpcLibraryBatchResult struct {
	Succeeded []string                 `json:"succeeded"`
	Skipped   []string                 `json:"skipped"`
	Failed    []rpcLibraryBatchFailure `json:"failed"`
}

func newLibraryBatchResult() rpcLibraryBatchResult {
	return rpcLibraryBatchResult{
		Succeeded: []string{},
		Skipped:   []string{},
		Failed:    []rpcLibraryBatchFailure{},
	}
}

type rpcFolderResult struct {
	Playlist     rpcLibraryPlaylist `json:"playlist"`
	Subdirs      int                `json:"subdirs"`
	Scanned      int                `json:"scanned"`
	Added        int                `json:"added"`
	Reused       int                `json:"reused"`
	Missing      int                `json:"missing"`
	WarningCount int                `json:"warning_count"`
}

type rpcLibrarySnapshot struct {
	playlist store.Playlist
	songIDs  []string
	refIDs   []string
}

type rpcLibraryChange struct {
	action   string
	playlist store.Playlist
}

func (d *Daemon) handleLibraryRPC(req control.Invocation) {
	switch req.Method {
	case "library.lyrics.get", "library.tags.get", "library.tags.set", "library.tags.untagged", "search.semantic":
		d.handleSemanticRPC(req)
		return
	case "library.alias.get", "library.alias.set":
		d.handleLibraryAliasRPC(req)
		return
	}
	var p rpcLibraryParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}

	switch req.Method {
	case "tasks.list", "tasks.batch_result", "tasks.folder_result", "tasks.cancel":
		d.handleLibraryTaskQuery(req, p)
		return
	}

	svc := d.session.Service()
	if svc == nil || (svc.Store() == nil && req.Method != "source.open_link" && req.Method != "search.query" && req.Method != "library.remote") {
		req.Respond(nil, control.Failed(errors.New("没有可用的曲库存储")))
		return
	}
	if err := validateLibraryRPC(req.Method, p); err != nil {
		req.Respond(nil, err)
		return
	}

	switch req.Method {
	case "library.batch.start", "library.folder.start":
		d.startLibraryTask(req, p, svc)
	case "library.batch":
		songs, err := resolveLibrarySelection(ctx, svc, p.rpcLibrarySelection)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		res, rpcErr := d.playRPCBatch(ctx, p.Action, p.PlaylistID, songs)
		req.Respond(res, rpcErr)
	case "source.open_link":
		res, err := d.handleSourceOpenLink(ctx, p.Text)
		req.Respond(res, libraryRPCError(err))
	case "library.create", "library.rename", "library.delete", "library.refresh", "library.refs.set", "library.import_remote", "library.import_browse", "library.unlock":
		res, changes, err := runLibraryMutation(ctx, req.Method, p, svc)
		d.emitLibraryChanges(changes)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(res, nil)
	default:
		res, err := queryLibrary(ctx, req.Method, p, svc)
		req.Respond(res, libraryRPCError(err))
	}
}

func validateLibraryRPC(method string, p rpcLibraryParams) *control.RPCError {
	id := p.playlistID()
	switch method {
	case "library.songs":
		if !p.Sample && strings.TrimSpace(id) == "" {
			return control.InvalidParams("缺少 playlist_id（或传 sample=true 从全库抽样）")
		}
	case "library.refs", "library.rename", "library.delete", "library.refresh", "library.refs.set", "library.unlock":
		if strings.TrimSpace(id) == "" {
			return control.InvalidParams("缺少 playlist_id")
		}
	}
	switch method {
	case "library.songs", "search.local":
		if p.Offset < 0 || p.Limit < 0 {
			return control.InvalidParams("offset 和 limit 必须为非负数")
		}
	case "search.query":
		if strings.TrimSpace(p.Query+p.Keyword) == "" || p.Page < 0 {
			return control.InvalidParams("需要搜索词和有效页码")
		}
	case "library.remote":
		if strings.TrimSpace(p.Source) == "" {
			return control.InvalidParams("缺少 source")
		}
	case "source.open_link":
		if strings.TrimSpace(p.Text) == "" {
			return control.InvalidParams("缺少 text")
		}
	case "library.create", "library.rename":
		if strings.TrimSpace(p.Title) == "" || (p.Kind != "" && p.Kind != "local" && p.Kind != "mixin") {
			return control.InvalidParams("需要歌单标题及有效 kind")
		}
	case "library.import_remote":
		if p.Remote.ID == "" || p.Remote.Source == "" || p.Remote.RemoteID == "" || p.Remote.Title == "" {
			return control.InvalidParams("缺少远端歌单信息")
		}
	case "library.import_browse":
		ref, err := checkedBrowseRef(p.BrowseRef)
		if err != nil {
			return err
		}
		if !source.CanImportBrowseRef(ref) {
			return control.InvalidParams("该浏览页面不能作为歌单加入曲库")
		}
	case "library.batch", "library.batch.start":
		explicit := len(p.Songs) + len(p.SongIDs) + len(p.TrackRefs)
		if (p.PlaylistID != "") == (explicit != 0) {
			return control.InvalidParams("请指定一张歌单或一组曲目")
		}
		if method == "library.batch" && !slices.Contains([]string{"play", "enqueue", "next"}, p.Action) {
			return control.InvalidParams("action 必须为 play、enqueue 或 next")
		}
		if method == "library.batch.start" && (p.Target == "" || !slices.Contains([]string{"add", "remove"}, p.Action)) {
			return control.InvalidParams("需要 target 及 add 或 remove 操作")
		}
	case "library.folder.start":
		switch p.Action {
		case "add":
			if p.Path != "" {
				return nil
			}
		case "rescan":
			if id != "" {
				return nil
			}
		case "replace":
			if id != "" && p.Path != "" {
				return nil
			}
		}
		return control.InvalidParams("需要有效的文件夹操作、playlist_id 或 path")
	}
	return nil
}

func libraryRPCError(err error) *control.RPCError {
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, session.ErrNotFound) {
		return &control.RPCError{Code: -32004, Message: "曲目、歌单或任务不存在"}
	}
	return control.Failed(err)
}

func queryLibrary(ctx context.Context, method string, p rpcLibraryParams, svc *app.Service) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	st := svc.Store()
	switch method {
	case "library.playlists", "library.refs":
		var playlists []store.Playlist
		var err error
		if method == "library.refs" {
			id := p.playlistID()
			if _, err = st.Playlist(id); err == nil {
				playlists, err = st.MixinRefs(id)
			}
		} else {
			playlists, err = st.ListPlaylists()
		}
		out := make([]rpcLibraryPlaylist, 0, len(playlists))
		for _, playlist := range playlists {
			out = append(out, libraryPlaylist(playlist))
		}
		return map[string]any{"playlists": out}, err
	case "library.songs", "search.local":
		return queryLibrarySongs(st, method, p)
	case "library.remote":
		var playlists []source.Playlist
		var err error
		id := source.ID(p.Source)
		if p.Write {
			src := svc.Sources().Get(id)
			if _, ok := src.(source.PlaylistWriter); !ok || !src.Caps().Has(source.CapPlaylistWrite) {
				return map[string]any{"playlists": []rpcLibraryPlaylist{}}, nil
			}
			playlists, err = svc.CloudPlaylists(ctx, id)
		} else {
			playlists, err = svc.RemoteFolders(ctx, id)
		}
		if err != nil {
			return nil, errors.New("远端歌单查询失败")
		}
		out := make([]rpcLibraryPlaylist, 0, len(playlists))
		for _, playlist := range playlists {
			out = append(out, rpcLibraryPlaylist{
				ID:       playlist.ID,
				Title:    playlist.Title,
				Source:   string(playlist.Source),
				RemoteID: playlist.RemoteID,
				Count:    playlist.Count,
				Kind:     "remote",
			})
		}
		return map[string]any{"playlists": out}, nil
	case "search.query":
		query := p.Query
		if query == "" {
			query = p.Keyword
		}
		trimmedQuery := strings.TrimSpace(query)
		page := max(1, p.Page)
		if kind := source.ParseSearchKind(p.Kind); kind != source.SearchTracks {
			res, err := svc.SearchTyped(ctx, trimmedQuery, kind, page, source.ID(p.Source))
			if err != nil {
				return nil, errors.New("在线搜索失败")
			}
			response := map[string]any{
				"kind":     string(kind),
				"entries":  publicBrowseEntries(res.Entries),
				"has_more": res.HasMore,
			}
			if res.Warn != nil {
				response["warning"] = "部分音源搜索失败"
			}
			return response, nil
		}
		result, err := svc.Search(ctx, trimmedQuery, page, source.ID(p.Source))
		if err != nil {
			return nil, errors.New("在线搜索失败")
		}
		type candidate struct {
			Track rpcLibraryTrack `json:"track"`
			VIP   bool            `json:"vip"`
		}
		out := make([]candidate, 0, len(result.Candidates))
		for _, hit := range result.Candidates {
			out = append(out, candidate{Track: libraryTrack(app.SongFromTrack(hit.Track)), VIP: hit.VIP})
		}
		response := map[string]any{"candidates": out, "page": page, "pages": result.Pages}
		if result.Warn != nil {
			response["warning"] = "部分音源搜索失败"
		}
		return response, nil
	default:
		return nil, fmt.Errorf("未知曲库方法 %q", method)
	}
}

func (d *Daemon) handleSourceOpenLink(ctx context.Context, text string) (any, error) {
	res, err := d.session.OpenLink(ctx, text)
	if err != nil {
		return map[string]any{"matched": false, "kind": "unknown"}, err
	}
	if !res.Matched {
		return map[string]any{"matched": false, "kind": "unknown"}, nil
	}
	switch res.Kind {
	case session.LinkTrack:
		track := libraryTrack(res.Song)
		return map[string]any{
			"matched": true,
			"kind":    "track",
			"ref":     track.TrackRef,
			"song":    track,
		}, nil
	case session.LinkBrowse:
		if res.BrowseRef != nil {
			return map[string]any{
				"matched":    true,
				"kind":       "browse",
				"browse_ref": publicBrowseRef(*res.BrowseRef),
			}, nil
		}
	}
	return map[string]any{"matched": false, "kind": "unknown"}, nil
}

func queryLibrarySongs(st *store.Store, method string, p rpcLibraryParams) (any, error) {
	id := p.playlistID()
	limit := p.Limit
	if limit == 0 {
		if p.Sample {
			limit = 30
		} else {
			limit = 50
		}
	}
	limit = min(limit, 200)
	if method == "library.songs" && p.Sample {
		songs, total, err := st.SampleSongs(id, limit)
		if err != nil {
			return nil, err
		}
		res := librarySongPage(songs, total, 0, limit, p.Compact)
		res["sampled"] = true
		return res, nil
	}
	var songs []store.Song
	var total int
	var err error
	if id != "" {
		playlist, readErr := st.Playlist(id)
		if readErr != nil {
			return nil, readErr
		}
		if method == "library.songs" && playlist.Kind != "mixin" {
			total, err = st.CountPlaylistSongs(playlist.ID)
			if err == nil {
				songs, err = st.PlaylistSongsPage(playlist.ID, min(p.Offset, total), limit)
			}
			return librarySongPage(songs, total, min(p.Offset, total), limit, p.Compact), err
		}
		songs, err = st.PlaylistSongs(id)
	} else {
		songs, err = st.SearchSongs(p.Query, 500)
	}
	if err != nil {
		return nil, err
	}
	if method == "search.local" && id != "" {
		query := strings.ToLower(strings.TrimSpace(p.Query))
		songs = slices.DeleteFunc(songs, func(song store.Song) bool {
			return !strings.Contains(strings.ToLower(song.Title+" "+song.CustomTitle+" "+song.Artist+" "+song.Album), query)
		})
	}
	total = len(songs)
	offset := min(p.Offset, total)
	return librarySongPage(songs[offset:min(offset+limit, total)], total, offset, limit, p.Compact), nil
}

func librarySongPage(songs []store.Song, total, offset, limit int, compact bool) map[string]any {
	if compact {
		out := make([]rpcCompactLibraryTrack, 0, len(songs))
		for _, song := range songs {
			out = append(out, compactLibraryTrack(song))
		}
		return map[string]any{"songs": out, "total": total, "offset": offset, "limit": limit, "compact": true}
	}
	out := make([]rpcLibraryTrack, 0, len(songs))
	for _, song := range songs {
		out = append(out, libraryTrack(song))
	}
	return map[string]any{"songs": out, "total": total, "offset": offset, "limit": limit}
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
		ref.Title, ref.Artist, ref.Album, ref.DurationMS = item.Title, item.Artist, item.Album, item.DurationMS
		item = ref
	}
	if item.ID != "" {
		song, err := st.Song(item.ID)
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
		Source:   string(item.Source),
		RemoteID: id,
		Page:     item.Page,
		CID:      int64(item.CID),
		Title:    item.Title,
		Artist:   item.Artist,
		Album:    item.Album,
		Duration: duration,
	})
	if item.Source == "local" {
		return st.Song(song.ID)
	}
	return song, nil
}

func (d *Daemon) playRPCBatch(ctx context.Context, action, playlistID string, songs []store.Song) (any, *control.RPCError) {
	if len(songs) == 0 {
		return nil, control.InvalidParams("没有可处理的曲目")
	}
	switch action {
	case "play":
		d.setPlayingPlaylist(playlistID)
		acc, err := d.session.Play(ctx, session.PlayInput{
			Queue:       songs,
			QueueIndex:  0,
			RandomStart: playlistID != "",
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

type playlistMetadata struct {
	title, kind, source, remoteID, rootPath string
	frozen, syncExcluded                    bool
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
	inspectTracks := method == "library.refs.set" || method == "library.refresh" || method == "library.import_remote" || method == "library.import_browse"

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
		ref, rpcErr := checkedBrowseRef(p.BrowseRef)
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
		case p.Kind == "mixin":
			created, err = svc.CreateMixin(requestedTitle, p.Refs)
		case p.Local:
			created, err = svc.CreateLocalOnlyPlaylist(requestedTitle)
		default:
			created, err = svc.CreatePlaylist(requestedTitle)
		}
		id = created.ID
	case "library.rename":
		if old.playlist.Title != requestedTitle {
			err = svc.RenamePlaylist(id, requestedTitle)
		}
	case "library.delete":
		err = svc.DeletePlaylistCompletely(id)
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
		ref, rpcErr := checkedBrowseRef(p.BrowseRef)
		if rpcErr != nil {
			return nil, nil, errors.New(rpcErr.Message)
		}
		if !source.CanImportBrowseRef(ref) {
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

func (d *Daemon) handleLibraryTaskQuery(req control.Invocation, p rpcLibraryParams) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if req.Method == "tasks.list" {
		tasks := make([]*rpcLibraryTask, 0, len(d.tasks))
		for _, task := range d.tasks {
			tasks = append(tasks, task)
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].created.Before(tasks[j].created) })
		items := make([]rpcLibraryTaskState, 0, len(tasks))
		for _, task := range tasks {
			items = append(items, task.view)
		}
		req.Respond(map[string]any{"tasks": items}, nil)
		return
	}

	id := p.TaskID
	if id == "" {
		id = p.ID
	}
	if id == "" {
		req.Respond(nil, control.InvalidParams("缺少 task_id"))
		return
	}
	task := d.tasks[id]
	if task == nil {
		req.Respond(nil, libraryRPCError(store.ErrNotFound))
		return
	}
	switch req.Method {
	case "tasks.batch_result":
		if !strings.HasPrefix(task.view.Kind, "batch.") {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return
		}
		req.Respond(map[string]any{"task": task.view, "result": task.batch}, nil)
	case "tasks.folder_result":
		if !strings.HasPrefix(task.view.Kind, "folder.") || task.view.State != "completed" {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return
		}
		req.Respond(task.folder, nil)
	case "tasks.cancel":
		running := task.view.State == "running"
		if running && task.cancel != nil {
			task.cancel()
		}
		req.Respond(map[string]any{"task_id": id, "cancellation_requested": running}, nil)
	}
}

func (d *Daemon) startLibraryTask(req control.Invocation, p rpcLibraryParams, svc *app.Service) {
	family := "batch."
	if req.Method == "library.folder.start" {
		family = "folder."
	}

	d.mu.Lock()
	var oldest *rpcLibraryTask
	for _, task := range d.tasks {
		if task.view.State == "running" {
			if strings.HasPrefix(task.view.Kind, family) {
				d.mu.Unlock()
				req.Respond(nil, control.Conflict("同类后台任务正在进行"))
				return
			}
			continue
		}
		if oldest == nil || task.created.Before(oldest.created) {
			oldest = task
		}
	}
	if len(d.tasks) >= rpcLibraryTaskLimit && oldest != nil {
		delete(d.tasks, oldest.view.ID)
	}

	ctx, cancel := context.WithCancel(d.ctx)
	id := rand.Text()
	task := &rpcLibraryTask{
		view:    rpcLibraryTaskState{ID: id, Kind: family + p.Action, State: "running"},
		created: time.Now(),
		cancel:  cancel,
		batch:   newLibraryBatchResult(),
	}
	d.tasks[id] = task
	view := task.view
	d.mu.Unlock()

	if d.events != nil {
		d.events.Append(control.EventTaskChanged, view)
	}
	req.Respond(view, nil)

	go func() {
		defer cancel()
		var batchRes rpcLibraryBatchResult
		var folderRes rpcFolderResult
		var changes []rpcLibraryChange
		var taskErr error

		if family == "folder." {
			folderRes, changes, taskErr = runLibraryFolderTask(ctx, p, svc)
		} else {
			batchRes, changes, taskErr = runLibraryBatchTask(ctx, p, svc)
		}

		d.mu.Lock()
		t := d.tasks[id]
		if t != nil && t.view.State == "running" {
			t.view.State = "completed"
			switch {
			case errors.Is(taskErr, context.Canceled):
				t.view.State = "cancelled"
			case taskErr != nil:
				t.view.State = "failed"
				if strings.HasPrefix(t.view.Kind, "folder.") {
					t.view.Message = "文件夹操作失败"
				} else {
					t.view.Message = "歌单批量操作失败"
				}
			}
			t.batch = batchRes
			t.folder = folderRes
			view = t.view
		}
		d.mu.Unlock()

		d.emitLibraryChanges(changes)
		if d.events != nil {
			d.events.Append("task.changed", view)
		}
	}()
}

func runLibraryFolderTask(ctx context.Context, p rpcLibraryParams, svc *app.Service) (rpcFolderResult, []rpcLibraryChange, error) {
	if err := ctx.Err(); err != nil {
		return rpcFolderResult{}, nil, err
	}
	st, id := svc.Store(), p.playlistID()
	var old rpcLibrarySnapshot
	var scan app.LibraryScan
	var err error
	if p.Action != "add" {
		old, err = readRPCLibrarySnapshot(st, id, true)
		if err != nil {
			return rpcFolderResult{}, nil, err
		}
	}
	switch p.Action {
	case "add":
		var playlist store.Playlist
		playlist, scan, err = svc.AddLocalFolderContext(ctx, p.Path)
		id = playlist.ID
	case "rescan":
		scan, err = svc.RescanLibraryContext(ctx, id)
	case "replace":
		scan, err = svc.SetLibraryRootContext(ctx, id, p.Path)
	}
	var changes []rpcLibraryChange
	if id != "" {
		current, snapErr := readRPCLibrarySnapshot(st, id, true)
		if snapErr == nil {
			changes = appendRPCLibraryChange(changes, old, current)
			scan.Playlist = current.playlist
		} else if err == nil {
			err = snapErr
		}
	}
	folder := rpcFolderResult{
		Playlist:     libraryPlaylist(scan.Playlist),
		Subdirs:      scan.Subdirs,
		Scanned:      scan.Scanned,
		Added:        scan.Added,
		Reused:       scan.Reused,
		Missing:      scan.Missing,
		WarningCount: len(scan.Warnings),
	}
	return folder, changes, err
}

func runLibraryBatchTask(ctx context.Context, p rpcLibraryParams, svc *app.Service) (rpcLibraryBatchResult, []rpcLibraryChange, error) {
	batch := newLibraryBatchResult()
	songs, err := resolveLibrarySelection(ctx, svc, p.rpcLibrarySelection)
	if err != nil {
		return batch, nil, err
	}
	st := svc.Store()
	var before []rpcLibrarySnapshot
	var target store.Playlist
	if !strings.HasPrefix(p.Target, "cloud:") {
		snap, snapErr := readRPCLibrarySnapshot(st, p.Target, true)
		if snapErr != nil {
			return batch, nil, snapErr
		}
		target = snap.playlist
		before = append(before, snap)
	}
	cloudSource, remoteID, cloud := batchCloudTarget(p.Target, target)
	cloud = cloud && p.Action == "add"
	if strings.HasPrefix(p.Target, "cloud:") {
		if !cloud {
			return batch, nil, errors.New("云端歌单仅支持添加同源歌曲")
		}
		playlists, listErr := st.ListPlaylists()
		if listErr != nil {
			return batch, nil, listErr
		}
		for _, playlist := range playlists {
			if playlist.Kind == "remote" && !playlist.Frozen && playlist.Source == string(cloudSource) && playlist.RemoteID == remoteID {
				snap, snapErr := readRPCLibrarySnapshot(st, playlist.ID, true)
				if snapErr != nil {
					return batch, nil, snapErr
				}
				before = append(before, snap)
			}
		}
	}
	var taskErr error
	for index, song := range songs {
		if taskErr = ctx.Err(); taskErr != nil {
			for _, pending := range songs[index:] {
				batch.Failed = append(batch.Failed, rpcLibraryBatchFailure{SongID: pending.ID, Error: "未处理"})
			}
			break
		}
		var opErr error
		switch {
		case cloud:
			opErr = batchRemoteWrite(ctx, svc, cloudSource, remoteID, song)
			if opErr == nil {
				for _, saved := range before {
					if !saved.playlist.Frozen {
						_ = svc.AddSongToPlaylist(saved.playlist.ID, song)
					}
				}
			}
		case p.Action == "add":
			opErr = svc.AddSongToPlaylist(target.ID, song)
		default:
			opErr = svc.RemoveSongFromPlaylist(target.ID, song.ID)
		}
		if opErr != nil {
			batch.Failed = append(batch.Failed, rpcLibraryBatchFailure{SongID: song.ID, Error: "曲目操作失败"})
			if errors.Is(opErr, context.Canceled) {
				taskErr = opErr
			}
		} else {
			batch.Succeeded = append(batch.Succeeded, song.ID)
		}
	}
	var changes []rpcLibraryChange
	if cloud && len(batch.Succeeded) > 0 {
		if target.ID == "" {
			target.ID = p.Target
		}
		target.Count = len(batch.Succeeded)
		changes = append(changes, rpcLibraryChange{"cloud_tracks_added", target})
	}
	for _, snapshot := range before {
		current, snapErr := readRPCLibrarySnapshot(st, snapshot.playlist.ID, true)
		if snapErr == nil {
			changes = appendRPCLibraryChange(changes, snapshot, current)
		}
	}
	return batch, changes, taskErr
}

func batchCloudTarget(target string, p store.Playlist) (source.ID, string, bool) {
	if raw, cloud := strings.CutPrefix(target, "cloud:"); cloud {
		src, remoteID, ok := strings.Cut(raw, ":")
		return source.ID(src), remoteID, ok && src != "" && remoteID != ""
	}
	return source.ID(p.Source), p.RemoteID, p.Kind == "remote" && p.RemoteID != ""
}

func batchRemoteWrite(ctx context.Context, svc *app.Service, src source.ID, remoteID string, song store.Song) error {
	if source.ID(song.Source) != src || app.IsReadOnlyRemoteID(remoteID) || strings.HasPrefix(song.ExternalID(), "program:") {
		return fmt.Errorf("只能向可写云端歌单添加同源歌曲")
	}
	return svc.AddToCloudPlaylist(ctx, song, remoteID)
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
