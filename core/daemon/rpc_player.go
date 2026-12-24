package daemon

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcControlSong struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	CustomTitle string `json:"custom_title,omitempty"`
	Artist      string `json:"artist"`
	Source      string `json:"source"`
}

func rpcSongInfo(song store.Song) *rpcControlSong {
	return &rpcControlSong{
		ID:          song.ID,
		Title:       song.DisplayTitle(),
		CustomTitle: strings.TrimSpace(song.CustomTitle),
		Artist:      song.Artist,
		Source:      song.Source,
	}
}

func rpcSongInfoPtr(song *store.Song) *rpcControlSong {
	if song == nil {
		return nil
	}
	return rpcSongInfo(*song)
}

func publicPlaybackState(state media.State) string {
	switch state {
	case media.StateBuffering:
		return "buffering"
	case media.StatePlaying:
		return "playing"
	case media.StatePaused:
		return "paused"
	case media.StateEnded:
		return "ended"
	case media.StateFailed:
		return "failed"
	default:
		return "idle"
	}
}

func eventPlayMode(mode player.Mode) string {
	switch mode {
	case player.ModeListLoop:
		return "list_loop"
	case player.ModeLoopOne:
		return "loop_one"
	case player.ModeShuffle:
		return "shuffle"
	case player.ModeOrdered:
		return "ordered"
	default:
		return "unknown"
	}
}

func qualityName(quality source.Quality) string {
	switch quality {
	case source.QualityHigh:
		return "high"
	case source.QualityLossless:
		return "lossless"
	default:
		return "auto"
	}
}

func queueRPCIndex(st player.State) int {
	if len(st.Queue) == 0 {
		return -1
	}
	return st.Index
}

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
	Source     source.ID   `json:"source"`
	ExternalID string      `json:"external_id"`
	Page       int         `json:"page"`
	CID        json.Number `json:"cid"`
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
}

type playerAccepted struct {
	RequestID int             `json:"request_id,omitempty"`
	Started   bool            `json:"started"`
	State     string          `json:"state,omitempty"`
	Track     *rpcControlSong `json:"track,omitempty"`
}

type playerTrackReader interface {
	Track(context.Context, source.Ref) (source.Track, error)
}

const playerTrackLookupTimeout = 2 * time.Second

func (d *Daemon) handlePlayerRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	switch req.Method {
	case "player.state":
		req.Respond(d.playerRPCSnapshot(), nil)
	case "player.queue":
		var params struct {
			Offset      int  `json:"offset"`
			Limit       int  `json:"limit"`
			FromCurrent bool `json:"from_current"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		req.Respond(d.playerRPCQueue(params.Offset, params.Limit, params.FromCurrent), nil)
	case "settings.get":
		req.Respond(d.playbackSettingsFields(), nil)
	case "settings.set":
		res, err := d.handleSettingsSet(ctx, req.Params)
		req.Respond(res, err)
	case "player.play":
		res, err := d.handlePlayerPlay(ctx, req.Params)
		req.Respond(res, err)
	case "player.fm":
		res, err := d.handlePlayerFM(ctx, req.Params)
		req.Respond(res, err)
	case "player.enqueue", "player.insert_next":
		res, err := d.handlePlayerQueueInsert(ctx, req.Method, req.Params)
		req.Respond(res, err)
	case "player.pause":
		snap := d.session.Snapshot()
		if snap.Player.Awaiting {
			req.Respond(nil, control.Conflict("当前播放状态暂不能暂停或继续"))
			return
		}
		if snap.Player.PlaybackState != media.StatePlaying {
			req.Respond(playerAccepted{}, nil)
			return
		}
		if err := d.session.Pause(ctx); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(playerAccepted{}, nil)
	case "player.resume":
		snap := d.session.Snapshot()
		if snap.Player.Awaiting {
			req.Respond(nil, control.Conflict("当前播放状态暂不能暂停或继续"))
			return
		}
		if snap.Player.PlaybackState == media.StatePlaying {
			req.Respond(playerAccepted{}, nil)
			return
		}
		prevReq := snap.Player.Request
		if err := d.session.Resume(ctx); err != nil {
			if errors.Is(err, session.ErrNotFound) {
				req.Respond(playerAccepted{}, nil)
				return
			}
			req.Respond(nil, control.Failed(err))
			return
		}
		after := d.session.Snapshot()
		d.syncSnapshot(after)
		accepted := playerAccepted{Started: after.Player.Request != 0 && after.Player.Request != prevReq}
		if accepted.Started {
			accepted.RequestID = after.Player.Request
		}
		req.Respond(accepted, nil)
	case "player.toggle":
		snap := d.session.Snapshot()
		if snap.Player.Awaiting {
			req.Respond(nil, control.Conflict("当前播放状态暂不能暂停或继续"))
			return
		}
		acc, err := d.session.Toggle(ctx)
		if err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		res := playerAccepted{Started: acc.Started}
		if acc.Started {
			res.RequestID = acc.RequestID
		}
		req.Respond(res, nil)
	case "player.stop":
		if err := d.session.Stop(ctx); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(struct{}{}, nil)
	case "player.next":
		acc, err := d.session.Next(ctx)
		if err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		res := playerAccepted{Started: acc.Started}
		if acc.Started {
			res.RequestID = acc.RequestID
		}
		req.Respond(res, nil)
	case "player.prev":
		acc, err := d.session.Prev(ctx)
		if err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		res := playerAccepted{Started: acc.Started}
		if acc.Started {
			res.RequestID = acc.RequestID
		}
		req.Respond(res, nil)
	case "player.seek":
		var params struct {
			Position *int64 `json:"position_ms"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		if params.Position == nil || *params.Position < 0 || *params.Position > math.MaxInt64/int64(time.Millisecond) {
			req.Respond(nil, control.InvalidParams("position_ms 超出范围或未提供"))
			return
		}
		snap := d.session.Snapshot()
		if snap.Player.Current == nil || snap.Player.Awaiting {
			req.Respond(nil, control.Conflict("当前播放状态暂不能跳转"))
			return
		}
		prevReq := snap.Player.Request
		if err := d.seekAndBroadcast(ctx, *params.Position); err != nil {
			if errors.Is(err, session.ErrNotFound) {
				req.Respond(nil, control.Conflict("当前播放状态暂不能跳转"))
				return
			}
			req.Respond(nil, control.Failed(err))
			return
		}
		after := d.session.Snapshot()
		d.syncSnapshot(after)
		res := playerAccepted{Started: after.Player.Request != 0 && after.Player.Request != prevReq}
		if res.Started {
			res.RequestID = after.Player.Request
		}
		req.Respond(res, nil)
	case "player.volume":
		var params struct {
			Volume *float64 `json:"volume"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		if params.Volume == nil || *params.Volume < 0 || *params.Volume > 1 {
			req.Respond(nil, control.InvalidParams("volume 必须在 0 到 1 之间"))
			return
		}
		if err := d.session.SetVolume(ctx, *params.Volume); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(struct{}{}, nil)
	case "player.mode":
		var params struct {
			Mode string `json:"mode"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		var targetMode player.Mode
		matched := false
		for _, mode := range []player.Mode{player.ModeListLoop, player.ModeLoopOne, player.ModeShuffle, player.ModeOrdered} {
			if params.Mode == eventPlayMode(mode) {
				targetMode = mode
				matched = true
				break
			}
		}
		if !matched {
			req.Respond(nil, control.InvalidParams("未知的播放模式"))
			return
		}
		if err := d.session.SetMode(ctx, targetMode); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(struct{}{}, nil)
	case "player.queue_remove", "player.queue_move":
		var params struct {
			Index         *int   `json:"index"`
			Delta         *int   `json:"delta"`
			QueueRevision string `json:"queue_revision"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		snap := d.session.Snapshot()
		if err := d.checkQueueRPCIndex(snap.Player.Queue, params.Index, params.QueueRevision); err != nil {
			req.Respond(nil, err)
			return
		}
		if req.Method == "player.queue_remove" {
			if err := d.session.RemoveAt(ctx, *params.Index); err != nil {
				req.Respond(nil, control.Failed(err))
				return
			}
			d.syncSnapshot(d.session.Snapshot())
			req.Respond(playerAccepted{}, nil)
			return
		}
		if params.Delta == nil {
			req.Respond(nil, control.InvalidParams("缺少 delta"))
			return
		}
		if *params.Delta < -*params.Index || *params.Delta >= len(snap.Player.Queue)-*params.Index {
			req.Respond(nil, control.InvalidParams("目标队列索引越界"))
			return
		}
		if err := d.session.MoveAt(ctx, *params.Index, *params.Delta); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(struct{}{}, nil)
	case "player.queue_clear":
		if err := d.session.ClearUpcoming(ctx); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		d.syncSnapshot(d.session.Snapshot())
		req.Respond(struct{}{}, nil)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) playerRPCSnapshot() map[string]any {
	snap := d.session.Snapshot()
	st := snap.Player
	batch, _ := d.events.Read("")
	return map[string]any{
		"current":     rpcSongInfoPtr(st.Current),
		"state":       publicPlaybackState(st.PlaybackState),
		"position_ms": st.Position.Milliseconds(),
		"duration_ms": st.Duration.Milliseconds(),
		"mode":        eventPlayMode(st.Mode),
		"volume":      st.Volume,
		"muted":       st.Muted,
		"playlist_id": d.playingPlaylist(),
		"cursor":      batch.Cursor,
		"queue": map[string]any{
			"length":         len(st.Queue),
			"index":          queueRPCIndex(st),
			"queue_revision": d.queueRevision(),
		},
	}
}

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

func (d *Daemon) playbackSettingsFields() map[string]any {
	st := d.session.Snapshot().Player
	localFirst := false
	if svc := d.session.Service(); svc != nil {
		localFirst = svc.Preferences().LocalFirst
	}
	var sleepUntil any
	if !st.SleepUntil.IsZero() {
		sleepUntil = st.SleepUntil.UTC().Format(time.RFC3339Nano)
	}
	return map[string]any{
		"volume":       st.Volume,
		"muted":        st.Muted,
		"quality":      qualityName(st.Quality),
		"auto_gain":    st.AutoGain,
		"local_first":  localFirst,
		"comp_db":      st.CompDB,
		"song_comp_db": st.SongCompDB,
		"sleep_until":  sleepUntil,
	}
}

func (d *Daemon) handleSettingsSet(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	if len(params.Value) == 0 || bytes.Equal(bytes.TrimSpace(params.Value), []byte("null")) {
		return nil, control.InvalidParams("缺少设置值")
	}

	features := d.session.Features()
	switch params.Key {
	case "muted", "mute", "auto_gain", "local_first":
		var value bool
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("设置值必须是布尔值")
		}
		num := 0.0
		if value {
			num = 1.0
		}
		key := params.Key
		if key == "muted" {
			key = "mute"
		}
		if err := features.PlaybackSetting(ctx, key, num); err != nil {
			if key == "auto_gain" {
				return nil, control.Conflict(err.Error())
			}
			return nil, control.Failed(err)
		}
	case "quality":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("音质必须为 auto、high 或 lossless")
		}
		var q source.Quality
		switch value {
		case "auto":
			q = source.QualityAuto
		case "high":
			q = source.QualityHigh
		case "lossless":
			q = source.QualityLossless
		default:
			return nil, control.InvalidParams("音质必须为 auto、high 或 lossless")
		}
		if err := features.PlaybackSetting(ctx, "quality", float64(q)); err != nil {
			return nil, control.Failed(err)
		}
	case "comp_db", "song_comp_db", "sleep_minutes", "sleep":
		var value float64
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("设置值必须是数字")
		}
		switch params.Key {
		case "comp_db":
			if value < -20 || value > 12 {
				return nil, control.InvalidParams("全局音量补偿必须在 -20 到 12 dB 之间")
			}
			if err := features.PlaybackSetting(ctx, "comp", value); err != nil {
				return nil, control.Failed(err)
			}
		case "song_comp_db":
			if value < -12 || value > 12 {
				return nil, control.InvalidParams("单曲音量补偿必须在 -12 到 12 dB 之间")
			}
			if err := features.PlaybackSetting(ctx, "song_comp", value); err != nil {
				if errors.Is(err, session.ErrNotFound) {
					return nil, control.Conflict("当前没有曲目")
				}
				return nil, control.Failed(err)
			}
		case "sleep_minutes", "sleep":
			if value < 0 || value > 1440 {
				return nil, control.InvalidParams("定时范围为 0 到 1440 分钟")
			}
			if err := features.PlaybackSetting(ctx, "sleep", value); err != nil {
				return nil, control.Failed(err)
			}
		}
	default:
		return nil, control.InvalidParams("未知播放设置")
	}

	d.syncSnapshot(d.session.Snapshot())
	return d.playbackSettingsFields(), nil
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
		track = source.Track{Source: ref.Source, ExternalID: ref.ExternalID, Page: max(1, ref.Page), CID: cid}
		id = track.Ref().Key()
	}
	for _, song := range d.session.Snapshot().Player.Queue {
		if song.ID == id {
			return song, nil
		}
	}
	if st := d.session.Store(); st != nil {
		song, err := st.Song(id)
		if err == nil {
			return song, nil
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
	reader, ok := svc.Sources().Get(ref.Source).(playerTrackReader)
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
	if song.Duration > 0 {
		details.Duration = song.Duration
	}
	return app.MergeResolved(song, source.Track{
		CID:      cmp.Or(song.CID, details.CID),
		Title:    cmp.Or(song.Title, details.Title),
		Artist:   cmp.Or(song.Artist, details.Artist),
		Album:    cmp.Or(song.Album, details.Album),
		Duration: details.Duration,
		Cover:    cmp.Or(song.Cover, details.Cover),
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

func (d *Daemon) handlePlayerFM(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		Source string `json:"source"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	acc, err := d.session.StartFM(ctx, source.ID(strings.TrimSpace(params.Source)))
	if err != nil {
		return nil, control.Failed(err)
	}
	d.setPlayingPlaylist("")
	after := d.session.Snapshot()
	d.syncSnapshot(after)
	res := playerAccepted{
		Started: acc.Started,
		State:   publicPlaybackState(after.Player.PlaybackState),
		Track:   rpcSongInfoPtr(after.Player.Current),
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
