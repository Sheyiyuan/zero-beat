package rpc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

func (c *clientConn) handleFeedback(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	owner, ok := c.srv.sess.(featureSession)
	if !ok {
		return nil, errMethod
	}
	f := owner.Features()

	var p struct {
		Song   *wire.Song `json:"song"`
		ID     string     `json:"id"`
		SongID string     `json:"song_id"`
		Like   *bool      `json:"like"`
		Skip   *bool      `json:"skip"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, errParams
	}

	var target *store.Song
	if p.Song != nil {
		song, err := songFromWire(*p.Song)
		if err != nil {
			return nil, err
		}
		target = &song
	} else if id := strings.TrimSpace(cmp.Or(p.SongID, p.ID)); id != "" {
		target = &store.Song{ID: id}
	}

	var (
		res any
		err error
	)
	switch method {
	case MethodPlayerLike:
		like := true
		if p.Like != nil {
			like = *p.Like
		}
		var song store.Song
		song, err = f.LikeTrack(ctx, target, like)
		if err == nil {
			res = map[string]any{
				"song_id": song.ID,
				"liked":   like,
				"song":    wire.FromSong(song),
			}
		}
	case MethodPlayerLikeStatus:
		var (
			song      store.Song
			liked     bool
			supported bool
		)
		song, liked, supported, err = f.IsTrackLiked(ctx, target)
		if err == nil {
			res = map[string]any{
				"song_id":   song.ID,
				"liked":     liked,
				"supported": supported,
			}
		}
	case MethodPlayerFMTrash:
		skip := true
		if p.Skip != nil {
			skip = *p.Skip
		}
		var trashRes session.FMTrashResult
		trashRes, err = f.TrashFMTrack(ctx, target, skip)
		if err == nil {
			res = map[string]any{
				"song_id":    trashRes.Song.ID,
				"trashed":    true,
				"skipped":    trashRes.Skipped,
				"started":    trashRes.Started,
				"request_id": trashRes.RequestID,
				"fm_source":  string(trashRes.FMSource),
			}
		}
	default:
		return nil, errMethod
	}
	if err != nil {
		if errors.Is(err, context.Canceled) ||
			errors.Is(err, context.DeadlineExceeded) ||
			errors.Is(err, session.ErrClosed) ||
			errors.Is(err, session.ErrNotFound) ||
			errors.Is(err, session.ErrUnsupported) ||
			errors.Is(err, errParams) ||
			errors.Is(err, errMethod) {
			return nil, err
		}
		return nil, featureError{err}
	}
	return res, nil
}
