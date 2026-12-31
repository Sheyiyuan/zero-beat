package daemon

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type playerQueuePage struct {
	Items         []playerQueueItem `json:"items"`
	Offset        int               `json:"offset"`
	Limit         int               `json:"limit"`
	Total         int               `json:"total"`
	Index         int               `json:"index"`
	QueueRevision string            `json:"queue_revision"`
}

type playerQueueItem struct {
	Index int             `json:"index"`
	Track *rpcControlSong `json:"track"`
}

type rpcTrackRef struct {
	Source     source.ID      `json:"source"`
	ExternalID string         `json:"external_id"`
	Page       int            `json:"page"`
	CID        json.Number    `json:"cid"`
	Extra      map[string]any `json:"extra,omitempty"`
}

type playerQueueItemParam struct {
	SongID   string       `json:"song_id"`
	TrackRef *rpcTrackRef `json:"track_ref"`
}

type playerSongParams struct {
	SongID        string                 `json:"song_id"`
	TrackRef      *rpcTrackRef           `json:"track_ref"`
	Items         []playerQueueItemParam `json:"items"`
	QueueIndex    *int                   `json:"queue_index"`
	QueueRevision string                 `json:"queue_revision"`
	StartAtMS     int64                  `json:"start_at_ms"`
	Origin        string                 `json:"origin"`
	PlaylistID    string                 `json:"playlist_id"`
}

const playerTrackLookupTimeout = 2 * time.Second

func (d *Daemon) playerRPCQueue(offset, limit int, fromCurrent bool) playerQueuePage {
	st := d.session.Snapshot().Player
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	if fromCurrent && len(st.Queue) > 0 && st.Index >= 0 {
		offset = st.Index + max(0, offset)
	}
	offset = max(0, min(offset, len(st.Queue)))
	end := min(len(st.Queue), offset+limit)
	items := make([]playerQueueItem, 0, end-offset)
	for index := offset; index < end; index++ {
		items = append(items, playerQueueItem{Index: index, Track: rpcSongInfo(st.Queue[index])})
	}
	return playerQueuePage{
		Items:         items,
		Offset:        offset,
		Limit:         limit,
		Total:         len(st.Queue),
		Index:         queueRPCIndex(st),
		QueueRevision: d.queueRevision(),
	}
}

func (d *Daemon) checkQueueRPCIndex(queue []store.Song, index *int, revision string) *control.RPCError {
	if index == nil || revision == "" {
		return control.InvalidParams("必须提供队列索引和 queue_revision")
	}
	if revision != d.queueRevision() {
		return control.Conflict("队列已变动，请重新读取 player.queue")
	}
	if *index < 0 || *index >= len(queue) {
		return control.InvalidParams("队列索引越界")
	}
	return nil
}

func (d *Daemon) lookupRPCSong(id string, ref *rpcTrackRef) (store.Song, *control.RPCError) {
	if (id == "") == (ref == nil) {
		return store.Song{}, control.InvalidParams("请选择 song_id 或 track_ref")
	}
	svc := d.session.Service()
	var sources *source.Registry
	if svc != nil {
		sources = svc.Sources()
	}
	var track source.Track
	if ref != nil {
		var cid int64
		if ref.CID != "" {
			var err error
			cid, err = ref.CID.Int64()
			if err != nil || cid < 0 {
				return store.Song{}, control.InvalidParams("track_ref.cid 必须是非负整数")
			}
		}
		if strings.TrimSpace(ref.ExternalID) == "" || ref.Page < 0 || sources == nil || sources.Get(ref.Source) == nil {
			return store.Song{}, control.InvalidParams("track_ref 必须包含可用音源、曲目标识和有效分 P")
		}
		track = source.Track{Source: ref.Source, ExternalID: ref.ExternalID, Page: max(1, ref.Page), CID: cid, Extra: ref.Extra}
		id = track.Key()
	}
	// An explicit reference may select another variant of an existing song.
	withExtra := func(song store.Song) store.Song {
		if len(track.Extra) > 0 {
			song.Extra = source.CloneExtra(track.Extra)
		}
		return song
	}
	for _, song := range d.session.Snapshot().Player.Queue {
		if song.ID == id {
			return withExtra(song), nil
		}
	}
	if st := d.session.Store(); st != nil {
		song, err := st.Song(id)
		if err == nil {
			return withExtra(song), nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return store.Song{}, control.Failed(errors.New("无法读取曲目"))
		}
	}
	if ref != nil && ref.Source != source.Local {
		return app.SongFromTrack(track), nil
	}
	return store.Song{}, control.InvalidParams("找不到曲目")
}

func (d *Daemon) enrichSongDetails(ctx context.Context, song store.Song) store.Song {
	svc := d.session.Service()
	if svc == nil || svc.Sources() == nil {
		return song
	}
	ref := app.RefFromSong(store.NormalizeSong(song))
	if ref.ExternalID == "" || (song.Title != "" && song.Artist != "" && song.Duration > 0) {
		return song
	}
	reader, ok := source.AsTrackReader(svc.Sources().Get(ref.Source))
	if !ok {
		return song
	}
	lookupCtx, cancel := context.WithTimeout(ctx, playerTrackLookupTimeout)
	defer cancel()
	done := make(chan source.Track, 1)
	go func() {
		t, err := reader.Track(lookupCtx, ref)
		if err != nil {
			t = source.Track{}
		}
		done <- t
	}()
	var details source.Track
	select {
	case details = <-done:
		if lookupCtx.Err() != nil {
			return song
		}
	case <-lookupCtx.Done():
		return song
	}
	if details.Key() != ref.Key() || (ref.CID > 0 && details.CID > 0 && ref.CID != details.CID) {
		return song
	}
	if len(song.Extra) == 0 {
		song.Extra = source.CloneExtra(details.Extra)
	}
	if song.Duration > 0 {
		details.Duration = song.Duration
	}
	return app.MergeResolved(song, source.Track{
		CID:       cmp.Or(song.CID, details.CID),
		PartCount: cmp.Or(song.PartCount, details.PartCount),
		Title:     cmp.Or(song.Title, details.Title),
		Artist:    cmp.Or(song.Artist, details.Artist),
		Album:     cmp.Or(song.Album, details.Album),
		Duration:  details.Duration,
		Cover:     cmp.Or(song.Cover, details.Cover),
	})
}

func (d *Daemon) handlePlayerPlay(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params playerSongParams
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	if params.StartAtMS < 0 || params.StartAtMS > math.MaxInt64/int64(time.Millisecond) {
		return nil, control.InvalidParams("start_at_ms 超出范围")
	}

	input := session.PlayInput{
		QueueIndex: -1,
		StartAt:    time.Duration(params.StartAtMS) * time.Millisecond,
		Origin:     strings.TrimSpace(params.Origin),
		PlaylistID: strings.TrimSpace(params.PlaylistID),
	}

	if params.QueueIndex != nil {
		if params.SongID != "" || params.TrackRef != nil {
			return nil, control.InvalidParams("只允许一种曲目定位方式")
		}
		snap := d.session.Snapshot()
		if err := d.checkQueueRPCIndex(snap.Player.Queue, params.QueueIndex, params.QueueRevision); err != nil {
			return nil, err
		}
		input.QueueIndex = *params.QueueIndex
	} else {
		song, rpcErr := d.lookupRPCSong(params.SongID, params.TrackRef)
		if rpcErr != nil {
			return nil, rpcErr
		}
		song = d.enrichSongDetails(ctx, song)
		input.Song = &song
	}

	acc, err := d.session.Play(ctx, input)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) {
			return nil, control.InvalidParams("找不到曲目")
		}
		return nil, control.Failed(err)
	}
	after := d.session.Snapshot()
	d.syncSnapshot(after)
	res := playerAccepted{
		Started: acc.Started,
		State:   publicPlaybackState(after.Player.PlaybackState),
		Track:   rpcSongInfoPtr(after.Player.Current),
	}
	if res.Track == nil && input.Song != nil {
		res.Track = rpcSongInfo(*input.Song)
	}
	if acc.Started {
		res.RequestID = acc.RequestID
	}
	return res, nil
}

func (d *Daemon) handlePlayerQueueInsert(ctx context.Context, method string, raw json.RawMessage) (any, *control.RPCError) {
	var params playerSongParams
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	if params.QueueIndex != nil || params.QueueRevision != "" || params.StartAtMS != 0 {
		return nil, control.InvalidParams("入队使用 song_id、track_ref 或 items")
	}

	hasSingle := params.SongID != "" || params.TrackRef != nil
	hasBatch := len(params.Items) > 0
	if hasSingle && hasBatch {
		return nil, control.InvalidParams("单曲参数与 items 批量参数只能二选一")
	}
	if !hasSingle && !hasBatch {
		return nil, control.InvalidParams("请选择 song_id、track_ref 或非空 items")
	}

	rawItems := params.Items
	if !hasBatch {
		rawItems = []playerQueueItemParam{{SongID: params.SongID, TrackRef: params.TrackRef}}
	}
	songs := make([]store.Song, 0, len(rawItems))
	seen := make(map[string]struct{}, len(rawItems))
	for _, item := range rawItems {
		song, rpcErr := d.lookupRPCSong(item.SongID, item.TrackRef)
		if rpcErr != nil {
			return nil, rpcErr
		}
		song = d.enrichSongDetails(ctx, song)
		if _, dup := seen[song.ID]; dup {
			continue
		}
		seen[song.ID] = struct{}{}
		songs = append(songs, song)
	}

	snap := d.session.Snapshot()
	if !hasBatch && method == "player.insert_next" && snap.Player.Current != nil && snap.Player.Current.ID == songs[0].ID {
		return queueInsertResponse(snap.Player, queueRPCIndex(snap.Player), false, songs, false), nil
	}

	d.mu.Lock()
	beforeVer := d.queueVersion
	d.mu.Unlock()

	var (
		firstIdx = -1
		inserted = make([]store.Song, 0, len(songs))
	)
	if method == "player.enqueue" {
		for _, song := range songs {
			idx, err := d.session.Enqueue(ctx, song)
			if err != nil {
				return nil, control.Failed(err)
			}
			if firstIdx < 0 {
				firstIdx = idx
			}
			inserted = append(inserted, song)
		}
	} else {
		// 过滤正在播放的曲目，按传入正序排列在 current+1, current+2, ...（内部倒序调用 InsertNext）。
		curID := ""
		if snap.Player.Current != nil {
			curID = snap.Player.Current.ID
		}
		toInsert := make([]store.Song, 0, len(songs))
		for _, song := range songs {
			if curID != "" && song.ID == curID {
				continue
			}
			toInsert = append(toInsert, song)
		}
		for i := len(toInsert) - 1; i >= 0; i-- {
			idx, err := d.session.InsertNext(ctx, toInsert[i])
			if err != nil {
				return nil, control.Failed(err)
			}
			firstIdx = idx
		}
		inserted = toInsert
	}
	after := d.session.Snapshot()
	d.syncSnapshot(after)

	d.mu.Lock()
	changed := d.queueVersion != beforeVer
	d.mu.Unlock()
	if firstIdx < 0 {
		firstIdx = queueRPCIndex(after.Player)
	}
	return queueInsertResponse(after.Player, firstIdx, changed, inserted, hasBatch), nil
}

func queueInsertResponse(st player.State, idx int, changed bool, songs []store.Song, isBatch bool) map[string]any {
	effectiveNext := false
	if len(st.Queue) > 0 && st.Mode != player.ModeLoopOne && len(songs) > 0 {
		if st.Mode == player.ModeOrdered {
			effectiveNext = st.Index+1 < len(st.Queue) && idx == st.Index+1
		} else {
			effectiveNext = idx == player.NextIndex(st.Index, len(st.Queue))
		}
	}
	res := map[string]any{
		"index":          idx,
		"changed":        changed,
		"play_mode":      eventPlayMode(st.Mode),
		"effective_next": effectiveNext,
	}
	if len(songs) > 0 {
		res["track"] = rpcSongInfo(songs[0])
	}
	if isBatch {
		tracks := make([]*rpcControlSong, 0, len(songs))
		for _, s := range songs {
			tracks = append(tracks, rpcSongInfo(s))
		}
		res["tracks"] = tracks
		res["inserted_count"] = len(songs)
		res["consecutive_next"] = effectiveNext && st.Mode != player.ModeLoopOne
	}
	if st.Current != nil && st.Duration > 0 {
		rem := st.Duration - st.Position
		if rem < 0 {
			rem = 0
		}
		res["current_remaining_ms"] = rem.Milliseconds()
	}
	return res
}
