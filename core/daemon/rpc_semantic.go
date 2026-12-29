package daemon

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcLyricsGetParams struct {
	SongID string `json:"song_id"`
	Fetch  *bool  `json:"fetch"`
	Format string `json:"format,omitempty"`
}

type rpcLyricsGetResult struct {
	SongID    string `json:"song_id"`
	Cached    bool   `json:"cached"`
	Source    string `json:"source"`
	Scope     string `json:"scope"`
	PlainText string `json:"plain_text,omitempty"`
	SyncedLRC string `json:"synced_lrc,omitempty"`
	FetchedAt string `json:"fetched_at,omitempty"`
}

type rpcTagsGetParams struct {
	SongID string `json:"song_id"`
}

type rpcTagsGetResult struct {
	SongID       string   `json:"song_id"`
	Found        bool     `json:"found"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental"`
	Energy       string   `json:"energy"`
	UpdatedAt    string   `json:"updated_at"`
}

type rpcTrackTagItem struct {
	SongID       string   `json:"song_id"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental"`
	Energy       string   `json:"energy"`
}

type rpcTagsSetParams struct {
	rpcTrackTagItem
	Items []rpcTrackTagItem `json:"items"`
}

type rpcTagsUntaggedParams struct {
	PlaylistID string `json:"playlist_id"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

type rpcTagsListParams struct {
	PlaylistID string `json:"playlist_id"`
	Limit      int    `json:"limit"`
}

type rpcSearchSemanticParams struct {
	Query        string   `json:"query"`
	Tags         []string `json:"tags"`
	MatchAnyTag  bool     `json:"match_any_tag"`
	Instrumental *bool    `json:"instrumental"`
	Energy       string   `json:"energy"`
	PlaylistID   string   `json:"playlist_id"`
	Source       string   `json:"source"`
	HasLyrics    *bool    `json:"has_lyrics"`
	Limit        int      `json:"limit"`
	Offset       int      `json:"offset"`
}

type rpcSemanticSearchHit struct {
	SongID        string          `json:"song_id"`
	Song          rpcLibraryTrack `json:"song"`
	TrackRef      rpcLibrarySong  `json:"track_ref"`
	Tags          []string        `json:"tags"`
	Summary       string          `json:"summary"`
	Instrumental  *bool           `json:"instrumental"`
	Energy        string          `json:"energy"`
	HasLyrics     bool            `json:"has_lyrics"`
	MatchedFields []string        `json:"matched_fields"`
	LyricSnippet  string          `json:"lyric_snippet"`
}

func (d *Daemon) handleSemanticRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	svc := d.session.Service()
	f := d.session.Features()
	if svc == nil || svc.Store() == nil || f == nil {
		req.Respond(nil, control.Failed(errors.New("没有可用的曲库存储")))
		return
	}

	switch req.Method {
	case "library.lyrics.get":
		d.handleLibraryLyricsGet(ctx, req, svc)
	case "library.tags.get":
		d.handleLibraryTagsGet(ctx, req, f)
	case "library.tags.set":
		d.handleLibraryTagsSet(ctx, req, f)
	case "library.tags.untagged":
		d.handleLibraryTagsUntagged(ctx, req, f)
	case "library.tags.list":
		d.handleLibraryTagsList(ctx, req, f)
	case "search.semantic":
		d.handleSearchSemantic(ctx, req, f)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleLibraryLyricsGet(ctx context.Context, req control.Invocation, svc *app.Service) {
	var p rpcLyricsGetParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	format := strings.ToLower(strings.TrimSpace(p.Format))
	if format == "" {
		format = "both"
	}
	switch format {
	case "plain", "synced", "both":
	default:
		req.Respond(nil, control.InvalidParams("format 必须是 plain、synced 或 both"))
		return
	}
	wantFetch := true
	if p.Fetch != nil {
		wantFetch = *p.Fetch
	}

	var (
		songID  = strings.TrimSpace(p.SongID)
		song    store.Song
		hasSong bool
	)
	if songID == "" {
		cur := d.session.Snapshot().Player.Current
		if cur == nil {
			req.Respond(nil, control.Conflict("当前没有播放曲目，请提供 song_id"))
			return
		}
		song = store.NormalizeSong(*cur)
		songID = song.ID
		hasSong = true
	}

	st := svc.Store()
	entry, ok, err := st.GetLyricCache(songID)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	if ok {
		req.Respond(applyLyricsFormat(lyricsResultFromCache(entry), format), nil)
		return
	}
	if !wantFetch {
		req.Respond(rpcLyricsGetResult{
			SongID: songID,
			Cached: false,
		}, nil)
		return
	}

	if !hasSong {
		found, err := st.Song(songID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				if cur := d.session.Snapshot().Player.Current; cur != nil {
					norm := store.NormalizeSong(*cur)
					if norm.ID == songID {
						found = norm
						err = nil
					}
				}
			}
			if err != nil {
				req.Respond(nil, libraryRPCError(err))
				return
			}
		}
		song = store.NormalizeSong(found)
	}

	res := svc.Lyrics(ctx, song)
	entry, ok, err = st.GetLyricCache(song.ID)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	if ok {
		req.Respond(applyLyricsFormat(lyricsResultFromCache(entry), format), nil)
		return
	}
	req.Respond(rpcLyricsGetResult{
		SongID: song.ID,
		Cached: false,
		Source: res.Source,
		Scope:  string(res.OffsetKey),
	}, nil)
}

func (d *Daemon) handleLibraryTagsGet(ctx context.Context, req control.Invocation, f *session.Features) {
	var p rpcTagsGetParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	songID := strings.TrimSpace(p.SongID)
	if songID == "" {
		cur := d.session.Snapshot().Player.Current
		if cur == nil {
			req.Respond(nil, control.Conflict("当前没有播放曲目，请提供 song_id"))
			return
		}
		songID = store.NormalizeSong(*cur).ID
	}

	entry, found, err := f.GetTrackTags(ctx, songID)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	if !found {
		req.Respond(rpcTagsGetResult{
			SongID: songID,
			Found:  false,
			Tags:   []string{},
		}, nil)
		return
	}
	tags := entry.Tags
	if tags == nil {
		tags = []string{}
	}
	req.Respond(rpcTagsGetResult{
		SongID:       entry.SongID,
		Found:        true,
		Tags:         tags,
		Summary:      entry.Summary,
		Instrumental: entry.Instrumental,
		Energy:       entry.Energy,
		UpdatedAt:    formatRPCTime(entry.UpdatedAt),
	}, nil)
}

func (d *Daemon) handleLibraryTagsSet(ctx context.Context, req control.Invocation, f *session.Features) {
	var p rpcTagsSetParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	hasSingle := strings.TrimSpace(p.SongID) != ""
	hasBatch := len(p.Items) > 0
	if hasSingle && hasBatch {
		req.Respond(nil, control.InvalidParams("请使用单条参数或 items 批量参数，不要混用"))
		return
	}
	if !hasSingle && !hasBatch {
		req.Respond(nil, control.InvalidParams("缺少 song_id 或 items"))
		return
	}

	rawItems := p.Items
	if hasSingle {
		rawItems = []rpcTrackTagItem{p.rpcTrackTagItem}
	}
	entries := make([]store.TrackTags, 0, len(rawItems))
	for _, item := range rawItems {
		songID := strings.TrimSpace(item.SongID)
		if songID == "" {
			req.Respond(nil, control.InvalidParams("items 中存在缺少 song_id 的条目"))
			return
		}
		entries = append(entries, store.TrackTags{
			SongID:       songID,
			Tags:         item.Tags,
			Summary:      item.Summary,
			Instrumental: item.Instrumental,
			Energy:       item.Energy,
		})
	}
	if err := f.BatchSetTrackTags(ctx, entries); err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	req.Respond(map[string]int{"updated": len(entries)}, nil)
}

func (d *Daemon) handleLibraryTagsUntagged(ctx context.Context, req control.Invocation, f *session.Features) {
	var p rpcTagsUntaggedParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	if p.Offset < 0 || p.Limit < 0 {
		req.Respond(nil, control.InvalidParams("offset 和 limit 必须为非负数"))
		return
	}
	limit := p.Limit
	if limit == 0 {
		limit = 50
	}
	limit = min(limit, 200)

	songs, total, err := f.ListUntaggedSongs(ctx, p.PlaylistID, limit, p.Offset)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	items := make([]rpcLibraryTrack, 0, len(songs))
	for _, song := range songs {
		items = append(items, libraryTrack(song))
	}
	req.Respond(map[string]any{
		"items":  items,
		"offset": p.Offset,
		"limit":  limit,
		"total":  total,
	}, nil)
}

func (d *Daemon) handleLibraryTagsList(ctx context.Context, req control.Invocation, f *session.Features) {
	var p rpcTagsListParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	if p.Limit < 0 {
		req.Respond(nil, control.InvalidParams("limit 必须为非负数"))
		return
	}
	limit := p.Limit
	if limit == 0 {
		limit = 100
	}
	limit = min(limit, 500)

	facets, err := f.ListTagFacets(ctx, p.PlaylistID, limit)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	req.Respond(facets, nil)
}

func (d *Daemon) handleSearchSemantic(ctx context.Context, req control.Invocation, f *session.Features) {
	var p rpcSearchSemanticParams
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	if p.Offset < 0 || p.Limit < 0 {
		req.Respond(nil, control.InvalidParams("offset 和 limit 必须为非负数"))
		return
	}
	limit := p.Limit
	if limit == 0 {
		limit = 50
	}
	limit = min(limit, 200)

	hits, total, err := f.SearchTracksSemantic(ctx, store.SemanticSearchFilter{
		Query:        p.Query,
		Tags:         p.Tags,
		MatchAnyTag:  p.MatchAnyTag,
		Instrumental: p.Instrumental,
		Energy:       p.Energy,
		PlaylistID:   p.PlaylistID,
		Source:       p.Source,
		HasLyrics:    p.HasLyrics,
		Limit:        limit,
		Offset:       p.Offset,
	})
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}

	items := make([]rpcSemanticSearchHit, 0, len(hits))
	for _, hit := range hits {
		track := libraryTrack(hit.Song)
		tags := hit.Tags
		if tags == nil {
			tags = []string{}
		}
		matchedFields := hit.MatchedFields
		if matchedFields == nil {
			matchedFields = []string{}
		}
		items = append(items, rpcSemanticSearchHit{
			SongID:        track.ID,
			Song:          track,
			TrackRef:      track.TrackRef,
			Tags:          tags,
			Summary:       hit.Summary,
			Instrumental:  hit.Instrumental,
			Energy:        hit.Energy,
			HasLyrics:     hit.HasLyrics,
			MatchedFields: matchedFields,
			LyricSnippet:  hit.LyricSnippet,
		})
	}
	req.Respond(map[string]any{
		"items":  items,
		"offset": p.Offset,
		"limit":  limit,
		"total":  total,
	}, nil)
}

func lyricsResultFromCache(entry store.LyricCacheEntry) rpcLyricsGetResult {
	return rpcLyricsGetResult{
		SongID:    entry.SongID,
		Cached:    true,
		Source:    entry.Source,
		Scope:     entry.Scope,
		PlainText: entry.PlainText,
		SyncedLRC: entry.SyncedLRC,
		FetchedAt: formatRPCTime(entry.FetchedAt),
	}
}

func applyLyricsFormat(res rpcLyricsGetResult, format string) rpcLyricsGetResult {
	switch format {
	case "plain":
		res.SyncedLRC = ""
	case "synced":
		res.PlainText = ""
	}
	return res
}

func formatRPCTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
