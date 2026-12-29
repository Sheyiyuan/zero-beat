package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func (d *Daemon) resolveOptionalRPCSong(songID string, trackRef *rpcTrackRef) (*store.Song, *control.RPCError) {
	songID = strings.TrimSpace(songID)
	if songID == "" && trackRef == nil {
		return nil, nil
	}
	song, rpcErr := d.lookupRPCSong(songID, trackRef)
	if rpcErr != nil {
		return nil, rpcErr
	}
	return &song, nil
}

func (d *Daemon) handlePlayerLike(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
		Like     *bool        `json:"like"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	like := true
	if params.Like != nil {
		like = *params.Like
	}
	target, rpcErr := d.resolveOptionalRPCSong(params.SongID, params.TrackRef)
	if rpcErr != nil {
		return nil, rpcErr
	}
	song, err := d.session.LikeTrack(ctx, target, like)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, control.Conflict("当前没有曲目")
		}
		return nil, control.Failed(err)
	}
	return map[string]any{
		"song_id": song.ID,
		"liked":   like,
		"track":   rpcSongInfo(song),
	}, nil
}

func (d *Daemon) handlePlayerLikeStatus(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	target, rpcErr := d.resolveOptionalRPCSong(params.SongID, params.TrackRef)
	if rpcErr != nil {
		return nil, rpcErr
	}
	song, liked, supported, err := d.session.IsTrackLiked(ctx, target)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, control.Conflict("当前没有曲目")
		}
		return nil, control.Failed(err)
	}
	return map[string]any{
		"song_id":   song.ID,
		"liked":     liked,
		"supported": supported,
	}, nil
}

func (d *Daemon) handlePlayerFMTrash(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		SongID   string       `json:"song_id"`
		TrackRef *rpcTrackRef `json:"track_ref"`
		Skip     *bool        `json:"skip"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	skip := true
	if params.Skip != nil {
		skip = *params.Skip
	}
	target, rpcErr := d.resolveOptionalRPCSong(params.SongID, params.TrackRef)
	if rpcErr != nil {
		return nil, rpcErr
	}
	res, err := d.session.TrashFMTrack(ctx, target, skip)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, control.Conflict("当前没有曲目")
		}
		return nil, control.Failed(err)
	}
	after := d.session.Snapshot()
	d.syncSnapshot(after)
	out := map[string]any{
		"song_id": res.Song.ID,
		"trashed": true,
		"skipped": res.Skipped,
		"started": res.Started,
	}
	if res.Started && res.RequestID != 0 {
		out["request_id"] = res.RequestID
	}
	if after.Player.Current != nil {
		out["track"] = rpcSongInfo(*after.Player.Current)
	}
	return out, nil
}
