package daemon

import (
	"context"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcLyricWord struct {
	StartMS    int64  `json:"start_ms"`
	DurationMS int64  `json:"duration_ms"`
	Text       string `json:"text"`
}

type rpcLyricLine struct {
	StartMS     int            `json:"start_ms"`
	EndMS       int64          `json:"end_ms,omitempty"`
	Text        string         `json:"text"`
	Translation string         `json:"translation,omitempty"`
	Words       []rpcLyricWord `json:"words,omitempty"`
}

type rpcLyricCandidate struct {
	Kind       string    `json:"kind"`
	Source     source.ID `json:"source,omitempty"`
	ExternalID string    `json:"external_id,omitempty"`
	Page       int       `json:"page,omitempty"`
	CID        int64     `json:"cid,omitempty"`
	LRCLIBID   int64     `json:"lrclib_id,omitempty"`
	Path       string    `json:"path,omitempty"`
	SongID     string    `json:"song_id,omitempty"`
	Title      string    `json:"title,omitempty"`
	Artist     string    `json:"artist,omitempty"`
	Duration   int       `json:"duration,omitempty"`
	HasSynced  bool      `json:"has_synced"`
	Known      bool      `json:"known"`
	Mark       string    `json:"mark,omitempty"`
}

type rpcLyricProviderInfo struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Mark             string `json:"mark"`
	Kind             string `json:"kind"`
	SupportsSearch   bool   `json:"supports_search"`
	SupportsWordSync bool   `json:"supports_word_sync"`
}

type rpcLyricsResult struct {
	SongID      string              `json:"song_id"`
	Lines       []rpcLyricLine      `json:"lines"`
	Plain       string              `json:"plain"`
	Synced      bool                `json:"synced"`
	OffsetMS    int                 `json:"offset_ms"`
	OffsetKey   string              `json:"offset_key"`
	Source      string              `json:"source"`
	Bound       bool                `json:"bound"`
	BindingKind string              `json:"binding_kind,omitempty"`
	BoundInfo   *store.LyricBinding `json:"bound_info,omitempty"`
	Degraded    bool                `json:"degraded"`
	Warning     string              `json:"warning,omitempty"`
}

func (d *Daemon) resolveTrackForRPC(songID string, ref *rpcTrackRef) (store.Song, *control.RPCError) {
	songID = strings.TrimSpace(songID)
	if songID == "" && ref == nil {
		cur := d.session.Snapshot().Player.Current
		if cur == nil {
			return store.Song{}, control.Conflict("当前没有播放曲目，请提供 song_id 或 track_ref")
		}
		return store.NormalizeSong(*cur), nil
	}
	if songID != "" && ref == nil {
		if cur := d.session.Snapshot().Player.Current; cur != nil {
			norm := store.NormalizeSong(*cur)
			if norm.ID == songID {
				return norm, nil
			}
		}
	}
	song, err := d.lookupRPCSong(songID, ref)
	if err != nil {
		return store.Song{}, err
	}
	return store.NormalizeSong(song), nil
}

func (d *Daemon) handleLyricsRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	features := d.session.Features()
	if features == nil {
		req.Respond(nil, control.Failed(session.ErrClosed))
		return
	}

	switch req.Method {
	case "lyrics.get":
		d.handleLyricsGet(ctx, req, features)
	case "lyrics.candidates":
		d.handleLyricsCandidates(ctx, req, features)
	case "lyrics.preview":
		d.handleLyricsPreview(ctx, req, features)
	case "lyrics.bind":
		d.handleLyricsBind(ctx, req, features)
	case "lyrics.unbind":
		d.handleLyricsUnbind(ctx, req, features)
	case "lyrics.offset":
		d.handleLyricsOffset(ctx, req, features)
	case "lyrics.providers":
		d.handleLyricsProviders(ctx, req, features)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleLyricsProviders(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	providers, err := features.LyricProviders(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	out := make([]rpcLyricProviderInfo, 0, len(providers))
	for _, p := range providers {
		out = append(out, rpcLyricProviderInfo{
			ID:               p.ID,
			Name:             p.Name,
			Mark:             p.Mark,
			Kind:             p.Kind,
			SupportsSearch:   p.SupportsSearch,
			SupportsWordSync: p.SupportsWordSync,
		})
	}
	req.Respond(map[string]any{"providers": out}, nil)
}

func (d *Daemon) handleLyricsGet(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
		Force    bool         `json:"force"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	if params.Force {
		if st := d.session.Store(); st != nil {
			_ = st.DeleteLyricCache(song.ID)
		}
	}
	res, err := features.Lyrics(ctx, song)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	lines, plain := projectLyricLines(res.Lines)
	req.Respond(rpcLyricsResult{
		SongID:      song.ID,
		Lines:       lines,
		Plain:       plain,
		Synced:      len(lines) > 0,
		OffsetMS:    res.OffsetMS,
		OffsetKey:   string(res.OffsetKey),
		Source:      res.Source,
		Bound:       res.Bound,
		BindingKind: string(res.BindingKind),
		BoundInfo:   res.Binding,
		Degraded:    res.Degraded,
		Warning:     res.Warning,
	}, nil)
}

func (d *Daemon) handleLyricsCandidates(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
		Query    string       `json:"query"`
		Source   string       `json:"source"`
		Filter   string       `json:"filter"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	filter := strings.TrimSpace(params.Source)
	if filter == "" {
		filter = strings.TrimSpace(params.Filter)
	}
	cands, err := features.LyricCandidates(ctx, song, params.Query, filter)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	out := make([]rpcLyricCandidate, 0, len(cands))
	for _, c := range cands {
		out = append(out, fromAppLyricCandidate(c))
	}
	req.Respond(map[string]any{
		"song_id":    song.ID,
		"candidates": out,
	}, nil)
}

func (d *Daemon) handleLyricsPreview(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID    string             `json:"song_id"`
		TrackRef  *rpcTrackRef       `json:"track_ref"`
		Candidate *rpcLyricCandidate `json:"candidate"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	if params.Candidate == nil || strings.TrimSpace(params.Candidate.Kind) == "" {
		req.Respond(nil, control.InvalidParams("缺少 candidate"))
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	preview, err := features.PreviewLyrics(ctx, song, toAppLyricCandidate(*params.Candidate))
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	lines, plain := projectLyricLines(preview.Lines)
	req.Respond(map[string]any{
		"song_id": song.ID,
		"label":   preview.Label,
		"count":   preview.Count,
		"lines":   lines,
		"plain":   plain,
		"binding": preview.Binding,
	}, nil)
}

func (d *Daemon) handleLyricsBind(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID    string             `json:"song_id"`
		TrackRef  *rpcTrackRef       `json:"track_ref"`
		Candidate *rpcLyricCandidate `json:"candidate"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	if params.Candidate == nil || strings.TrimSpace(params.Candidate.Kind) == "" {
		req.Respond(nil, control.InvalidParams("缺少 candidate"))
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	if err := features.BindLyrics(ctx, song, toAppLyricCandidate(*params.Candidate)); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	res := map[string]any{
		"song_id": song.ID,
		"bound":   false,
	}
	if st := d.session.Store(); st != nil {
		if b, scope, err := st.LyricBinding(song.ID); err == nil && !b.Empty() {
			res["bound"] = true
			res["binding_kind"] = string(scope)
			res["bound_info"] = b
		}
	}
	req.Respond(res, nil)
}

func (d *Daemon) handleLyricsUnbind(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	if err := features.UnbindLyrics(ctx, song.ID); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"song_id": song.ID,
		"unbound": true,
	}, nil)
}

func (d *Daemon) handleLyricsOffset(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID    string       `json:"song_id"`
		TrackRef  *rpcTrackRef `json:"track_ref"`
		OffsetMS  *int         `json:"offset_ms"`
		OffsetKey string       `json:"offset_key"`
		Scope     string       `json:"scope"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	if params.OffsetMS == nil {
		req.Respond(nil, control.InvalidParams("缺少 offset_ms"))
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	rawScope := strings.TrimSpace(params.OffsetKey)
	if rawScope == "" {
		rawScope = strings.TrimSpace(params.Scope)
	}
	scope := store.BindingScope(rawScope)
	if scope == "" {
		scope = store.BindingAuto
		if st := d.session.Store(); st != nil {
			if b, sc, err := st.LyricBinding(song.ID); err == nil && !b.Empty() {
				scope = sc
			}
		}
	}
	if scope != store.BindingAuto && scope != store.BindingLocal && scope != store.BindingPortable {
		req.Respond(nil, control.InvalidParams("offset_key 必须为 auto、local 或 portable"))
		return
	}
	if err := features.LyricOffset(ctx, song.ID, scope, *params.OffsetMS); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"song_id":    song.ID,
		"offset_key": string(scope),
		"offset_ms":  *params.OffsetMS,
	}, nil)
}

func projectLyricLines(src []lyrics.Line) ([]rpcLyricLine, string) {
	lines := make([]rpcLyricLine, 0, len(src))
	plainParts := make([]string, 0, len(src))
	for _, line := range src {
		out := rpcLyricLine{
			StartMS:     line.StartMS,
			EndMS:       line.EndMS,
			Text:        line.Text,
			Translation: line.Translation,
		}
		if len(line.Words) > 0 {
			out.Words = make([]rpcLyricWord, 0, len(line.Words))
			for _, w := range line.Words {
				out.Words = append(out.Words, rpcLyricWord{
					StartMS:    w.StartMS,
					DurationMS: w.DurationMS,
					Text:       w.Text,
				})
			}
		}
		lines = append(lines, out)
		if t := strings.TrimSpace(line.Text); t != "" {
			plainParts = append(plainParts, t)
		}
	}
	return lines, strings.Join(plainParts, "\n")
}

func fromAppLyricCandidate(c app.LyricCandidate) rpcLyricCandidate {
	return rpcLyricCandidate{
		Kind:       c.Kind,
		Source:     c.Source,
		ExternalID: c.ExternalID,
		Page:       c.Page,
		CID:        c.CID,
		LRCLIBID:   c.LRCLIBID,
		Path:       c.Path,
		SongID:     c.SongID,
		Title:      c.Title,
		Artist:     c.Artist,
		Duration:   c.Duration,
		HasSynced:  c.HasSynced,
		Known:      c.Known,
		Mark:       c.Mark,
	}
}

func toAppLyricCandidate(c rpcLyricCandidate) app.LyricCandidate {
	return app.LyricCandidate{
		Kind:       strings.TrimSpace(c.Kind),
		Source:     c.Source,
		ExternalID: strings.TrimSpace(c.ExternalID),
		Page:       c.Page,
		CID:        c.CID,
		LRCLIBID:   c.LRCLIBID,
		Path:       strings.TrimSpace(c.Path),
		SongID:     strings.TrimSpace(c.SongID),
		Title:      c.Title,
		Artist:     c.Artist,
		Duration:   c.Duration,
		HasSynced:  c.HasSynced,
		Known:      c.Known,
		Mark:       c.Mark,
	}
}
