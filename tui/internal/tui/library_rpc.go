package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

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
	return rpcLibraryTrack{ID: song.ID, Source: song.Source, Title: song.DisplayTitle(),
		CustomTitle: custom, OriginalTitle: orig,
		Artist: song.Artist, Album: song.Album, DurationMS: int64(song.Duration) * 1000,
		TrackRef: rpcLibrarySong{Source: source.ID(song.Source), ExternalID: song.ExternalID(), Page: song.Page, CID: rpcLibraryCID(song.CID)}}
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
	return rpcLibraryPlaylist{ID: p.ID, Title: p.Title, Kind: p.Kind, Source: p.Source,
		RemoteID: p.RemoteID, Count: p.Count, Frozen: p.Frozen, SyncExcluded: p.SyncExcluded, ScanStatus: p.ScanStatus}
}

type rpcLibraryParams struct {
	rpcLibrarySelection
	ID      string             `json:"id"`
	Title   string             `json:"title"`
	Kind    string             `json:"kind"`
	Local   bool               `json:"local_only"`
	Refs    []string           `json:"refs"`
	Source  string             `json:"source"`
	Write   bool               `json:"write"`
	Remote  rpcLibraryPlaylist `json:"remote"`
	Query   string             `json:"query"`
	Keyword string             `json:"keyword"`
	Text    string             `json:"text"`
	Page    int                `json:"page"`
	Offset  int                `json:"offset"`
	Limit   int                `json:"limit"`
	Action  string             `json:"action"`
	Target  string             `json:"target"`
	Path    string             `json:"path"`
	TaskID  string             `json:"task_id"`
}

func (p rpcLibraryParams) playlistID() string {
	if p.ID != "" {
		return p.ID
	}
	return p.PlaylistID
}

type libraryRPCMsg struct {
	req     control.Invocation
	result  any
	err     error
	action  string
	listID  string
	songs   []store.Song
	changes []rpcLibraryChange
}

func (m *Model) handleLibraryRPC(req control.Invocation) tea.Cmd {
	var p rpcLibraryParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return nil
	}
	if req.Context == nil {
		req.Context = context.Background()
	}
	if err := req.Context.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return nil
	}
	switch req.Method {
	case "tasks.list", "tasks.batch_result", "tasks.folder_result", "tasks.cancel":
		return m.handleLibraryTaskQuery(req, p)
	}
	svc := m.service()
	if svc.Store() == nil && req.Method != "source.open_link" && req.Method != "search.query" && req.Method != "library.remote" {
		req.Respond(nil, control.Failed(errors.New("没有可用的曲库存储")))
		return nil
	}
	if err := validateLibraryRPC(req.Method, p); err != nil {
		req.Respond(nil, err)
		return nil
	}
	switch req.Method {
	case "library.batch.start", "library.folder.start":
		return m.startLibraryTask(req, p, svc)
	case "library.batch":
		return func() tea.Msg {
			songs, err := resolveLibrarySelection(req.Context, svc, p.rpcLibrarySelection)
			return libraryRPCMsg{req: req, action: p.Action, listID: p.PlaylistID, songs: songs, err: err}
		}
	case "library.create", "library.rename", "library.delete", "library.refresh", "library.refs.set", "library.import_remote", "library.unlock":
		return func() tea.Msg { return runLibraryMutation(req, p, svc) }
	default:
		return func() tea.Msg {
			result, err := queryLibrary(req.Context, req.Method, p, svc)
			req.Respond(result, libraryRPCError(err))
			return nil
		}
	}
}

func validateLibraryRPC(method string, p rpcLibraryParams) *control.RPCError {
	id := p.playlistID()
	switch method {
	case "library.songs", "library.refs", "library.rename", "library.delete", "library.refresh", "library.refs.set", "library.unlock":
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
	if errors.Is(err, store.ErrNotFound) {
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
			out = append(out, rpcLibraryPlaylist{ID: playlist.ID, Title: playlist.Title, Source: string(playlist.Source), RemoteID: playlist.RemoteID, Count: playlist.Count, Kind: "remote"})
		}
		return map[string]any{"playlists": out}, nil
	case "search.query":
		query := p.Query
		if query == "" {
			query = p.Keyword
		}
		result, err := svc.Search(ctx, strings.TrimSpace(query), max(1, p.Page), source.ID(p.Source))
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
		response := map[string]any{"candidates": out, "page": max(1, p.Page), "pages": result.Pages}
		if result.Warn != nil {
			response["warning"] = "部分音源搜索失败"
		}
		return response, nil
	case "source.open_link":
		ref, ok, err := svc.Sources().ParseTarget(p.Text, 0)
		if err != nil {
			return map[string]any{"matched": false, "kind": "unknown"}, err
		}
		if ok {
			track := libraryTrack(store.Song{Source: string(ref.Source), RemoteID: ref.ExternalID, Page: ref.Page, CID: ref.CID})
			return map[string]any{"matched": true, "kind": "track", "ref": track.TrackRef, "song": track}, nil
		}
		if browseRef, berr := source.ParseBrowseTarget(p.Text); berr == nil {
			return map[string]any{"matched": true, "kind": "browse", "browse_ref": publicBrowseRef(browseRef)}, nil
		}
		return map[string]any{"matched": false, "kind": "unknown"}, nil
	default:
		return nil, fmt.Errorf("未知曲库方法 %q", method)
	}
}

func queryLibrarySongs(st *store.Store, method string, p rpcLibraryParams) (any, error) {
	id := p.playlistID()
	limit := p.Limit
	if limit == 0 {
		limit = 50
	}
	limit = min(limit, 200)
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
			return librarySongPage(songs, total, min(p.Offset, total), limit), err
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
	return librarySongPage(songs[offset:min(offset+limit, total)], total, offset, limit), nil
}

func librarySongPage(songs []store.Song, total, offset, limit int) map[string]any {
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
	song := store.NormalizeSong(store.Song{Source: string(item.Source), RemoteID: id, Page: item.Page, CID: int64(item.CID),
		Title: item.Title, Artist: item.Artist, Album: item.Album, Duration: duration})
	if item.Source == "local" {
		return st.Song(song.ID)
	}
	return song, nil
}

func (m *Model) finishLibraryRPC(msg libraryRPCMsg) tea.Cmd {
	refresh := m.applyRPCLibraryChanges(msg.changes)
	if msg.err != nil {
		msg.req.Respond(nil, libraryRPCError(msg.err))
		return refresh
	}
	if msg.action == "" {
		msg.req.Respond(msg.result, nil)
		return refresh
	}
	if err := msg.req.Context.Err(); err != nil {
		msg.req.Respond(nil, control.Failed(err))
		return refresh
	}
	result, err, cmd := m.playRPCBatch(msg.action, msg.listID, msg.songs)
	msg.req.Respond(result, err)
	return tea.Batch(refresh, cmd)
}
