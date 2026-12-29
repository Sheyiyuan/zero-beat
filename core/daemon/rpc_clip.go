package daemon

import (
	"context"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func (d *Daemon) handleClipRPC(req control.Invocation) {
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
	case "clip.get":
		d.handleClipGet(ctx, req, features)
	case "clip.begin":
		d.handleClipBegin(ctx, req, features)
	case "clip.edit":
		d.handleClipEdit(ctx, req, features)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleClipGet(ctx context.Context, req control.Invocation, features *session.Features) {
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
	clip, err := features.Clip(ctx, song.ID)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"song_id":  song.ID,
		"start_ms": clip.StartMS,
		"end_ms":   clip.EndMS,
		"active":   clip.Active(),
		"clip":     clip,
	}, nil)
}

func (d *Daemon) handleClipBegin(ctx context.Context, req control.Invocation, features *session.Features) {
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
	token, clip, err := features.BeginClip(ctx, song.ID)
	if err != nil {
		req.Respond(nil, clipRPCError(err))
		return
	}
	durationMS := d.session.Snapshot().Player.Duration.Milliseconds()
	if durationMS <= 0 && song.Duration > 0 {
		durationMS = int64(song.Duration) * 1000
	}
	req.Respond(map[string]any{
		"song_id":     song.ID,
		"token":       token,
		"start_ms":    clip.StartMS,
		"end_ms":      clip.EndMS,
		"active":      clip.Active(),
		"clip":        clip,
		"duration_ms": durationMS,
	}, nil)
}

func (d *Daemon) handleClipEdit(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		SongID     string       `json:"song_id"`
		TrackRef   *rpcTrackRef `json:"track_ref"`
		Token      string       `json:"token"`
		Action     string       `json:"action"`
		StartMS    int64        `json:"start_ms"`
		EndMS      int64        `json:"end_ms"`
		PositionMS int64        `json:"position_ms"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	action := strings.TrimSpace(params.Action)
	switch action {
	case "preview", "save", "clear", "cancel":
	default:
		req.Respond(nil, control.InvalidParams("action 必须为 preview、save、clear 或 cancel"))
		return
	}
	song, rpcErr := d.resolveTrackForRPC(params.SongID, params.TrackRef)
	if rpcErr != nil {
		req.Respond(nil, rpcErr)
		return
	}
	input := store.Clip{StartMS: params.StartMS, EndMS: params.EndMS}
	if err := features.EditClip(ctx, song.ID, action, input, params.PositionMS, strings.TrimSpace(params.Token)); err != nil {
		req.Respond(nil, clipRPCError(err))
		return
	}
	d.syncSnapshot(d.session.Snapshot())
	clip, _ := features.Clip(ctx, song.ID)
	req.Respond(map[string]any{
		"song_id":  song.ID,
		"action":   action,
		"start_ms": clip.StartMS,
		"end_ms":   clip.EndMS,
		"active":   clip.Active(),
		"clip":     clip,
	}, nil)
}

func clipRPCError(err error) *control.RPCError {
	if err == nil {
		return nil
	}
	if errors.Is(err, session.ErrStalePlayback) {
		return control.Conflict("当前播放曲目或片段编辑会话已过期")
	}
	if errors.Is(err, session.ErrUnsupported) {
		return control.InvalidParams("不支持的片段操作")
	}
	return control.Failed(err)
}
