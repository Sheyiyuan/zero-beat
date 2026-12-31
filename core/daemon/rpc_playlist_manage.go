package daemon

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcPlaylistManageParams struct {
	ID           string          `json:"id"`
	PlaylistID   string          `json:"playlist_id"`
	SongID       string          `json:"song_id"`
	Song         *rpcLibrarySong `json:"song"`
	TrackRef     *rpcLibrarySong `json:"track_ref"`
	Hidden       bool            `json:"hidden"`
	Source       string          `json:"source"`
	ExternalID   string          `json:"external_id"`
	ForceRefresh bool            `json:"force_refresh"`
	Mode         string          `json:"mode"`
}

func (p rpcPlaylistManageParams) playlistID() string {
	if id := strings.TrimSpace(p.PlaylistID); id != "" {
		return id
	}
	return strings.TrimSpace(p.ID)
}

// 旧客户端可能只传 external_id。优先让音源识别，再要求唯一可用的分 P 来源。
func (p rpcPlaylistManageParams) videoRef(svc *app.Service) (string, string) {
	id, extID := strings.TrimSpace(p.Source), strings.TrimSpace(p.ExternalID)
	if id != "" || extID == "" {
		return id, extID
	}
	reg := svc.Sources()
	var parsed source.Ref
	var ambiguous bool
	for _, src := range reg.All() {
		if _, ok := source.AsBrowser(src); !ok {
			continue
		}
		if !src.Caps().Has(source.CapMultiPart) {
			// 兼容未声明能力位、但旧库已有多分 P 记录的音源。
			song, err := svc.Store().Song(store.SongID(string(src.ID()), extID, 1))
			if err != nil || song.PartCount <= 1 {
				continue
			}
		}
		if parser, ok := source.AsTargetParser(src); ok {
			ref, matched, err := parser.ParseTarget(extID, 0)
			if matched {
				if err != nil || ref.Source != src.ID() || ref.ExternalID == "" ||
					reg.ValidateBrowseRef(source.BrowseRef{Source: src.ID(), Kind: source.BrowseVideoParts, ID: ref.ExternalID}) != nil {
					continue
				}
				if parsed.Source != "" {
					return "", extID
				}
				parsed = ref
				continue
			}
		}
		if reg.ValidateBrowseRef(source.BrowseRef{Source: src.ID(), Kind: source.BrowseVideoParts, ID: extID}) != nil {
			continue
		}
		ambiguous = id != ""
		id = string(src.ID())
	}
	if parsed.Source != "" {
		return string(parsed.Source), parsed.ExternalID
	}
	if ambiguous {
		return "", extID
	}
	return id, extID
}

type rpcManagedPartItem struct {
	Song      rpcLibraryTrack `json:"song"`
	PartTitle string          `json:"part_title"`
	Page      int             `json:"page"`
	Hidden    bool            `json:"hidden"`
	Unlocked  bool            `json:"unlocked"`
}

type rpcManagedEntry struct {
	Song         rpcLibraryTrack      `json:"song"`
	Hidden       bool                 `json:"hidden"`
	Inherited    bool                 `json:"inherited"`
	IsMultiPart  bool                 `json:"is_multi_part"`
	GroupTitle   string               `json:"group_title,omitempty"`
	PartCount    int                  `json:"part_count,omitempty"`
	VisibleCount int                  `json:"visible_count,omitempty"`
	PartsLoaded  bool                 `json:"parts_loaded,omitempty"`
	Parts        []rpcManagedPartItem `json:"parts,omitempty"`
}

type rpcPlaylistManageResult struct {
	Playlist     rpcLibraryPlaylist `json:"playlist"`
	Entries      []rpcManagedEntry  `json:"entries"`
	TotalVisible int                `json:"total_visible"`
	TotalHidden  int                `json:"total_hidden"`
}

type rpcVideoPart struct {
	Source     string        `json:"source"`
	ExternalID string        `json:"external_id"`
	Page       int           `json:"page"`
	CID        rpcLibraryCID `json:"cid"`
	Title      string        `json:"title"`
	PartTitle  string        `json:"part_title"`
	SongTitle  string        `json:"song_title"`
	DurationMS int64         `json:"duration_ms"`
	Artist     string        `json:"artist"`
	Cover      string        `json:"cover"`
	TotalParts int           `json:"total_parts"`
	FetchedAt  int64         `json:"fetched_at"`
}

func (d *Daemon) handlePlaylistManageRPC(req control.Invocation) {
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
	var p rpcPlaylistManageParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}

	switch req.Method {
	case "library.playlist.manage":
		id := p.playlistID()
		if id == "" {
			req.Respond(nil, control.InvalidParams("缺少 playlist_id"))
			return
		}
		view, err := svc.PlaylistManage(id)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(projectPlaylistManageView(view), nil)

	case "library.playlist.hide":
		id := p.playlistID()
		if id == "" {
			req.Respond(nil, control.InvalidParams("缺少 playlist_id"))
			return
		}
		song, rpcErr := resolveManageSong(svc, p)
		if rpcErr != nil {
			req.Respond(nil, rpcErr)
			return
		}
		if err := d.runPlaylistManageMutation(ctx, id, func() error {
			return svc.SetPlaylistSongHidden(ctx, id, song, p.Hidden)
		}); err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		pl, err := svc.Store().Playlist(id)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(map[string]any{
			"playlist_id": id,
			"song_id":     song.ID,
			"hidden":      p.Hidden,
			"playlist":    libraryPlaylist(pl),
		}, nil)

	case "library.video_parts":
		src, extID := p.videoRef(svc)
		if src == "" || extID == "" {
			req.Respond(nil, control.InvalidParams("缺少 source 或 external_id"))
			return
		}
		parts, err := svc.EnsureVideoParts(ctx, source.ID(src), extID, p.ForceRefresh, true)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(projectVideoParts(src, extID, parts), nil)

	case "library.playlist.parts_mode":
		id := p.playlistID()
		src, extID := p.videoRef(svc)
		mode := strings.TrimSpace(p.Mode)
		if id == "" || src == "" || extID == "" {
			req.Respond(nil, control.InvalidParams("缺少 playlist_id、source 或 external_id"))
			return
		}
		if mode != "all" && mode != "first_only" && mode != "none" {
			req.Respond(nil, control.InvalidParams("mode 必须为 all、first_only 或 none"))
			return
		}
		if err := d.runPlaylistManageMutation(ctx, id, func() error {
			return svc.SetVideoPartsMode(ctx, id, src, extID, mode)
		}); err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		pl, err := svc.Store().Playlist(id)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		req.Respond(map[string]any{
			"playlist_id": id,
			"source":      src,
			"external_id": extID,
			"mode":        mode,
			"playlist":    libraryPlaylist(pl),
		}, nil)
	}
}

func (d *Daemon) runPlaylistManageMutation(_ context.Context, playlistID string, fn func() error) error {
	st := d.session.Store()
	beforeRefs := readReferencingMixinSnapshots(st, playlistID)
	if err := fn(); err != nil {
		return err
	}
	changes := make([]rpcLibraryChange, 0, len(beforeRefs)+1)
	if updated, err := st.Playlist(playlistID); err == nil {
		changes = append(changes, rpcLibraryChange{action: "tracks_changed", playlist: updated})
	}
	for _, before := range beforeRefs {
		if after, err := readRPCLibrarySnapshot(st, before.playlist.ID, true); err == nil {
			changes = appendRPCLibraryChange(changes, before, after)
		}
	}
	d.emitLibraryChanges(changes)
	return nil
}

func readReferencingMixinSnapshots(st *store.Store, targetID string) []rpcLibrarySnapshot {
	playlists, err := st.ListPlaylists()
	if err != nil {
		return nil
	}
	var out []rpcLibrarySnapshot
	for _, p := range playlists {
		if p.Kind != store.PlaylistKindMixin {
			continue
		}
		refs, err := st.MixinRefs(p.ID)
		if err != nil {
			continue
		}
		for _, ref := range refs {
			if ref.ID == targetID {
				if snap, serr := readRPCLibrarySnapshot(st, p.ID, true); serr == nil {
					out = append(out, snap)
				}
				break
			}
		}
	}
	return out
}

func resolveManageSong(svc *app.Service, p rpcPlaylistManageParams) (store.Song, *control.RPCError) {
	st := svc.Store()
	if p.Song != nil {
		song, err := resolveLibraryTrack(st, svc.Sources(), *p.Song)
		if err != nil {
			return store.Song{}, control.InvalidParams(err.Error())
		}
		return song, nil
	}
	if p.TrackRef != nil {
		song, err := resolveLibraryTrack(st, svc.Sources(), *p.TrackRef)
		if err != nil {
			return store.Song{}, control.InvalidParams(err.Error())
		}
		return song, nil
	}
	songID := strings.TrimSpace(p.SongID)
	if songID == "" {
		return store.Song{}, control.InvalidParams("缺少 song_id、song 或 track_ref")
	}
	if song, err := st.Song(songID); err == nil {
		return song, nil
	}
	// 允许尚未写入 songs 表的多 P 子项通过规范 song_id（<source>:<external_id>:<page>）解锁。
	if parsed, ok := parseCanonicalSongID(songID); ok {
		return parsed, nil
	}
	return store.Song{ID: songID}, nil
}

func parseCanonicalSongID(songID string) (store.Song, bool) {
	first := strings.IndexByte(songID, ':')
	last := strings.LastIndexByte(songID, ':')
	if first <= 0 || last <= first+1 || last >= len(songID)-1 {
		return store.Song{}, false
	}
	src := songID[:first]
	ext := songID[first+1 : last]
	page, err := strconv.Atoi(songID[last+1:])
	if err != nil || page <= 0 {
		return store.Song{}, false
	}
	return store.NormalizeSong(store.Song{
		ID:       songID,
		Source:   src,
		RemoteID: ext,
		BVID:     source.LegacyBVID(source.ID(src), ext),
		Page:     page,
	}), true
}

func projectPlaylistManageView(view app.PlaylistManageView) rpcPlaylistManageResult {
	entries := make([]rpcManagedEntry, 0, len(view.Entries))
	for _, entry := range view.Entries {
		out := rpcManagedEntry{
			Song:         libraryTrack(entry.Song),
			Hidden:       entry.Hidden,
			Inherited:    entry.Inherited,
			IsMultiPart:  entry.IsMultiPart,
			GroupTitle:   entry.GroupTitle,
			PartCount:    entry.PartCount,
			VisibleCount: entry.VisibleCount,
			PartsLoaded:  entry.PartsLoaded,
		}
		if len(entry.Parts) > 0 {
			out.Parts = make([]rpcManagedPartItem, 0, len(entry.Parts))
			for _, part := range entry.Parts {
				out.Parts = append(out.Parts, rpcManagedPartItem{
					Song:      libraryTrack(part.Song),
					PartTitle: part.PartTitle,
					Page:      part.Page,
					Hidden:    part.Hidden,
					Unlocked:  part.Unlocked,
				})
			}
		}
		entries = append(entries, out)
	}
	return rpcPlaylistManageResult{
		Playlist:     libraryPlaylist(view.Playlist),
		Entries:      entries,
		TotalVisible: view.TotalVisible,
		TotalHidden:  view.TotalHidden,
	}
}

func projectVideoParts(src, externalID string, parts []store.VideoPart) map[string]any {
	total := len(parts)
	title := ""
	out := make([]rpcVideoPart, 0, total)
	for _, vp := range parts {
		if title == "" && strings.TrimSpace(vp.Title) != "" {
			title = strings.TrimSpace(vp.Title)
		}
		tp := vp.TotalParts
		if tp < total {
			tp = total
		}
		out = append(out, rpcVideoPart{
			Source:     vp.Source,
			ExternalID: vp.ExternalID,
			Page:       vp.Page,
			CID:        rpcLibraryCID(vp.CID),
			Title:      vp.Title,
			PartTitle:  vp.PartTitle,
			SongTitle:  app.FormatPartSongTitle(vp.Title, vp.PartTitle, vp.Page, tp),
			DurationMS: int64(vp.Duration) * 1000,
			Artist:     vp.Artist,
			Cover:      vp.Cover,
			TotalParts: tp,
			FetchedAt:  vp.FetchedAt,
		})
	}
	return map[string]any{
		"source":      src,
		"external_id": externalID,
		"title":       title,
		"total_parts": total,
		"parts":       out,
	}
}
