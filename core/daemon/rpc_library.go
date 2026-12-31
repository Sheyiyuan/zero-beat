package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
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
	PartCount  int             `json:"part_count,omitempty"`
	CID        rpcLibraryCID   `json:"cid,omitempty"`
	Extra      map[string]any  `json:"extra,omitempty"`
	Title      string          `json:"title,omitempty"`
	Artist     string          `json:"artist,omitempty"`
	Album      string          `json:"album,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Cover      string          `json:"cover,omitempty"`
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
	Cover         string         `json:"cover,omitempty"`
	PartCount     int            `json:"part_count,omitempty"`
	Hidden        bool           `json:"hidden,omitempty"`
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
		Cover:         song.Cover,
		PartCount:     song.PartCount,
		TrackRef: rpcLibrarySong{
			Source:     source.ID(song.Source),
			ExternalID: song.ExternalID(),
			Page:       song.Page,
			CID:        rpcLibraryCID(song.CID),
			Extra:      source.CloneExtra(song.Extra),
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
	RootPath     string `json:"root_path,omitempty"`
	Count        int    `json:"count"`
	Frozen       bool   `json:"frozen"`
	SyncExcluded bool   `json:"sync_excluded"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	ScanStatus   string `json:"scan_status,omitempty"`
}

func libraryPlaylist(p store.Playlist) rpcLibraryPlaylist {
	return rpcLibraryPlaylist{
		ID:           p.ID,
		Title:        p.Title,
		Kind:         p.Kind,
		Source:       p.Source,
		RemoteID:     p.RemoteID,
		RootPath:     p.RootPath,
		Count:        p.Count,
		Frozen:       p.Frozen,
		SyncExcluded: p.SyncExcluded,
		ScanStatus:   p.ScanStatus,
	}
}

type rpcLibraryParams struct {
	rpcLibrarySelection
	ID          string             `json:"id"`
	SongID      string             `json:"song_id"`
	Title       string             `json:"title"`
	Kind        string             `json:"kind"`
	Local       bool               `json:"local_only"`
	Private     bool               `json:"private"`
	SyncCloud   bool               `json:"sync_cloud"`
	Unsubscribe bool               `json:"unsubscribe"`
	Refresh     bool               `json:"refresh"`
	Force       bool               `json:"force"`
	Refs        []string           `json:"refs"`
	Source      string             `json:"source"`
	Write       bool               `json:"write"`
	Remote      rpcLibraryPlaylist `json:"remote"`
	BrowseRef   *contentBrowseRef  `json:"browse_ref"`
	Query       string             `json:"query"`
	Keyword     string             `json:"keyword"`
	Text        string             `json:"text"`
	TrackRef    *rpcTrackRef       `json:"track_ref"`
	PositionSec int                `json:"position_sec"`
	Page        int                `json:"page"`
	Offset      int                `json:"offset"`
	Limit       int                `json:"limit"`
	Compact     bool               `json:"compact"`
	Sample      bool               `json:"sample"`
	Action      string             `json:"action"`
	Target      string             `json:"target"`
	Path        string             `json:"path"`
	TaskID      string             `json:"task_id"`
	RandomStart *bool              `json:"random_start,omitempty"`
}

func (p rpcLibraryParams) playlistID() string {
	if p.ID != "" {
		return p.ID
	}
	return p.PlaylistID
}

func (d *Daemon) handleLibraryRPC(req control.Invocation) {
	switch req.Method {
	case "library.lyrics.get", "library.tags.get", "library.tags.set", "library.tags.untagged", "library.tags.list", "search.semantic":
		d.handleSemanticRPC(req)
		return
	case "library.alias.get", "library.alias.set":
		d.handleLibraryAliasRPC(req)
		return
	case "library.playlist.manage", "library.playlist.hide", "library.video_parts", "library.playlist.parts_mode":
		d.handlePlaylistManageRPC(req)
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
	if err := validateLibraryRPC(req.Method, p, svc.Sources()); err != nil {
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
		res, rpcErr := d.playRPCBatch(ctx, p.Action, p.PlaylistID, songs, p.RandomStart)
		req.Respond(res, rpcErr)
	case "source.open_link":
		if p.TrackRef != nil {
			song, rpcErr := d.lookupRPCSong("", p.TrackRef)
			if rpcErr != nil {
				req.Respond(nil, rpcErr)
				return
			}
			link, err := d.session.Features().OpenTrackLink(ctx, app.RefFromSong(song), p.PositionSec)
			if errors.Is(err, session.ErrUnsupported) {
				req.Respond(nil, contentRPCUnsupported("该曲目没有可打开的来源链接"))
				return
			}
			req.Respond(link, control.Failed(err))
			return
		}
		res, err := d.handleSourceOpenLink(ctx, p.Text)
		req.Respond(res, libraryRPCError(err))
	case "library.create", "library.rename", "library.delete", "library.refresh", "library.remove_song", "library.refs.set", "library.import_remote", "library.import_browse", "library.unlock":
		res, changes, err := runLibraryMutation(ctx, req.Method, p, svc)
		d.emitLibraryChanges(changes)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(res, nil)
	case "library.song.get":
		res, err := d.queryLibrarySongGet(p, svc)
		req.Respond(res, libraryRPCError(err))
	default:
		res, err := queryLibrary(ctx, req.Method, p, svc)
		req.Respond(res, libraryRPCError(err))
	}
}

func validateLibraryRPC(method string, p rpcLibraryParams, reg *source.Registry) *control.RPCError {
	id := p.playlistID()
	switch method {
	case "library.songs":
		if !p.Sample && strings.TrimSpace(id) == "" && strings.TrimSpace(p.Source) != "local" {
			return control.InvalidParams("缺少 playlist_id（或传 sample=true 从全库抽样）")
		}
	case "library.refs", "library.rename", "library.delete", "library.refresh", "library.refs.set", "library.unlock":
		if strings.TrimSpace(id) == "" {
			return control.InvalidParams("缺少 playlist_id")
		}
	case "library.remove_song":
		if strings.TrimSpace(id) == "" || strings.TrimSpace(p.SongID) == "" {
			return control.InvalidParams("缺少 playlist_id 或 song_id")
		}
	case "library.song.get":
		if strings.TrimSpace(p.SongID) == "" {
			return control.InvalidParams("缺少 song_id")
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
		if (strings.TrimSpace(p.Text) == "") == (p.TrackRef == nil) {
			return control.InvalidParams("请选择 text 或 track_ref")
		}
	case "library.create":
		if strings.TrimSpace(p.Title) == "" || (p.Kind != "" && p.Kind != "local" && p.Kind != "mixin" && p.Kind != "cloud") {
			return control.InvalidParams("需要歌单标题及有效 kind")
		}
		if p.Kind == "cloud" && strings.TrimSpace(p.Source) == "" {
			return control.InvalidParams("创建云端歌单需要指定 source")
		}
	case "library.rename":
		if strings.TrimSpace(p.Title) == "" {
			return control.InvalidParams("需要歌单标题")
		}
	case "library.import_remote":
		if p.Remote.ID == "" || p.Remote.Source == "" || p.Remote.RemoteID == "" || p.Remote.Title == "" {
			return control.InvalidParams("缺少远端歌单信息")
		}
	case "library.import_browse":
		ref, err := p.BrowseRef.checked(reg)
		if err != nil {
			return err
		}
		if !reg.CanImportBrowseRef(ref) {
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
		var warn error
		var err error
		if method == "library.refs" {
			id := p.playlistID()
			if _, err = st.Playlist(id); err == nil {
				playlists, err = st.MixinRefs(id)
			}
		} else if p.Refresh {
			playlists, warn, err = svc.Playlists(ctx)
		} else {
			playlists, err = st.ListPlaylists()
		}
		out := make([]rpcLibraryPlaylist, 0, len(playlists))
		for _, playlist := range playlists {
			out = append(out, libraryPlaylist(playlist))
		}
		resp := map[string]any{"playlists": out}
		if warn != nil {
			resp["warning"] = warn.Error()
		}
		return resp, err
	case "library.songs", "search.local":
		return queryLibrarySongs(ctx, svc, method, p)
	case "library.remote":
		var playlists []source.Playlist
		var err error
		id := source.ID(p.Source)
		if p.Write {
			src := svc.Sources().Get(id)
			if _, ok := source.AsPlaylistWriter(src); !ok || !src.Caps().Has(source.CapPlaylistWrite) {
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
				ReadOnly: playlist.ReadOnly,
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

func (d *Daemon) queryLibrarySongGet(p rpcLibraryParams, svc *app.Service) (any, error) {
	songID := strings.TrimSpace(p.SongID)
	st := svc.Store()
	song, err := st.Song(songID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			snap := d.session.Snapshot().Player
			if snap.Current != nil && store.NormalizeSong(*snap.Current).ID == songID {
				song = *snap.Current
				err = nil
			} else {
				for _, q := range snap.Queue {
					if store.NormalizeSong(q).ID == songID {
						song = q
						err = nil
						break
					}
				}
			}
		}
		if err != nil {
			return nil, err
		}
	}
	song = store.NormalizeSong(song)
	downloadPath, downloaded := svc.DownloadedPath(song.ID)
	localPath := resolveSongLocalPath(st, song, downloadPath)
	customTitle := strings.TrimSpace(song.CustomTitle)
	if customTitle == "" {
		customTitle = svc.CustomTitle(song.ID)
	}
	return map[string]any{
		"song":          rpcSongInfo(song),
		"track":         libraryTrack(song),
		"custom_title":  customTitle,
		"local_path":    localPath,
		"downloaded":    downloaded,
		"download_path": downloadPath,
	}, nil
}

func resolveSongLocalPath(st *store.Store, song store.Song, downloadPath string) string {
	if st != nil && song.ID != "" {
		if files, err := st.LibraryFilesBySong(song.ID); err == nil {
			for _, f := range files {
				if p := strings.TrimSpace(f.Path); p != "" {
					return p
				}
			}
		}
		if files, err := st.LibraryFilesBySongAll(song.ID); err == nil {
			for _, f := range files {
				if p := strings.TrimSpace(f.Path); p != "" {
					return p
				}
			}
		}
	}
	if p := strings.TrimSpace(downloadPath); p != "" {
		return p
	}
	if st != nil && song.ID != "" {
		if dl, err := st.Download(song.ID); err == nil {
			if p := strings.TrimSpace(dl.Path); p != "" {
				return p
			}
		}
	}
	if song.Source == "local" {
		if ext := strings.TrimSpace(song.ExternalID()); ext != "" && filepath.IsAbs(ext) {
			return ext
		}
	}
	return ""
}

func queryLibrarySongs(ctx context.Context, svc *app.Service, method string, p rpcLibraryParams) (any, error) {
	st := svc.Store()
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
	if method == "library.songs" && id == "" && strings.TrimSpace(p.Source) == "local" {
		songs, err := svc.LocalSongs()
		if err != nil {
			return nil, err
		}
		total := len(songs)
		offset := min(p.Offset, total)
		return librarySongPage(songs[offset:min(offset+limit, total)], total, offset, limit, p.Compact), nil
	}
	var songs []store.Song
	var total int
	var err error
	if id != "" {
		playlist, readErr := st.Playlist(id)
		if readErr != nil {
			return nil, readErr
		}
		if method == "library.songs" && p.Force {
			if _, prepErr := svc.PreparePlaylist(ctx, playlist, true); prepErr != nil {
				return nil, prepErr
			}
			if refreshed, rerr := st.Playlist(id); rerr == nil {
				playlist = refreshed
			}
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
