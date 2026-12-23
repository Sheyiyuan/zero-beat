package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

func (m *Model) dispatchRPC(req control.Invocation) tea.Cmd {
	if req.Context != nil && req.Context.Err() != nil {
		req.Respond(nil, control.Failed(req.Context.Err()))
		return nil
	}
	switch req.Method {
	case "player.play", "player.enqueue", "player.insert_next":
		return m.handlePlayerTrackRPC(req)
	}
	prefix, _, _ := strings.Cut(req.Method, ".")
	switch prefix {
	case "library", "search", "source", "tasks":
		return m.handleLibraryRPC(req)
	case "content", "browse":
		return m.handleContentRPC(req)
	default:
		result, err, cmd := m.handlePlayerRPC(req.Method, req.Params)
		req.Respond(result, err)
		return cmd
	}
}

func (m *Model) queueRevision() string {
	if m.queueEpoch == "" {
		batch, _ := m.PlaybackEvents().Read("")
		m.queueEpoch, _, _ = strings.Cut(batch.Cursor, ":")
	}
	return m.queueEpoch + ":" + strconv.FormatUint(m.queueVersion, 10)
}

func (m *Model) queueRPCIndex() int {
	if len(m.queue) == 0 {
		return -1
	}
	return m.queueIdx
}

func (m *Model) playerRPCSnapshot() any {
	var current *controlSong
	if m.current != nil {
		current = songInfo(*m.current)
	}
	batch, _ := m.PlaybackEvents().Read("")
	return map[string]any{
		"current": current, "state": publicPlaybackState(m.state),
		"position_ms": m.position.Milliseconds(), "duration_ms": m.duration.Milliseconds(),
		"mode": eventPlayMode(m.mode), "volume": m.volume, "muted": m.muted,
		"playlist_id": m.playingPlaylistID, "cursor": batch.Cursor,
		"queue": map[string]any{"length": len(m.queue), "index": m.queueRPCIndex(), "queue_revision": m.queueRevision()},
	}
}

func publicPlaybackState(state audio.State) string {
	switch state {
	case audio.StateBuffering:
		return "buffering"
	case audio.StatePlaying:
		return "playing"
	case audio.StatePaused:
		return "paused"
	case audio.StateEnded:
		return "ended"
	case audio.StateFailed:
		return "failed"
	default:
		return "idle"
	}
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
	Index int          `json:"index"`
	Track *controlSong `json:"track"`
}

func (m *Model) playerRPCQueue(offset, limit int) playerQueuePage {
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	offset = max(0, min(offset, len(m.queue)))
	end := min(len(m.queue), offset+limit)
	items := make([]playerQueueItem, 0, end-offset)
	for index := offset; index < end; index++ {
		items = append(items, playerQueueItem{Index: index, Track: songInfo(m.queue[index])})
	}
	return playerQueuePage{Items: items, Offset: offset, Limit: limit, Total: len(m.queue), Index: m.queueRPCIndex(), QueueRevision: m.queueRevision()}
}

type rpcTrackRef struct {
	Source     source.ID   `json:"source"`
	ExternalID string      `json:"external_id"`
	Page       int         `json:"page"`
	CID        json.Number `json:"cid"`
}

type playerSongParams struct {
	SongID        string       `json:"song_id"`
	TrackRef      *rpcTrackRef `json:"track_ref"`
	QueueIndex    *int         `json:"queue_index"`
	QueueRevision string       `json:"queue_revision"`
	StartAtMS     int64        `json:"start_at_ms"`
}

func (m *Model) lookupRPCSong(id string, ref *rpcTrackRef) (store.Song, *control.RPCError) {
	if (id == "") == (ref == nil) {
		return store.Song{}, control.InvalidParams("请选择 song_id 或 track_ref")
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
		if strings.TrimSpace(ref.ExternalID) == "" || ref.Page < 0 || m.sources == nil || m.sources.Get(ref.Source) == nil {
			return store.Song{}, control.InvalidParams("track_ref 必须包含可用音源、曲目标识和有效分 P")
		}
		track = source.Track{Source: ref.Source, ExternalID: ref.ExternalID, Page: max(1, ref.Page), CID: cid}
		id = track.Ref().Key()
	}
	for _, song := range m.queue {
		if song.ID == id {
			return song, nil
		}
	}
	if m.store != nil {
		song, err := m.store.Song(id)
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

func (m *Model) checkQueueRPCIndex(index *int, revision string) *control.RPCError {
	if index == nil || revision == "" {
		return control.InvalidParams("必须提供队列索引和 queue_revision")
	}
	if revision != m.queueRevision() {
		return control.Conflict("队列已变动，请重新读取 player.queue")
	}
	if *index < 0 || *index >= len(m.queue) {
		return control.InvalidParams("队列索引越界")
	}
	return nil
}

type playerAccepted struct {
	RequestID int  `json:"request_id,omitempty"`
	Started   bool `json:"started"`
}

func (m *Model) acceptPlayerAction(action func() tea.Cmd) (any, *control.RPCError, tea.Cmd) {
	previous := m.playbackRequest.id
	cmd := action()
	accepted := playerAccepted{Started: m.playbackRequest.id != 0 && previous != m.playbackRequest.id}
	if accepted.Started {
		accepted.RequestID = m.playbackRequest.id
	}
	return accepted, nil, cmd
}

func (m *Model) playSongRPC(params playerSongParams, song store.Song) (any, *control.RPCError, tea.Cmd) {
	index := -1
	if params.QueueIndex != nil {
		index = *params.QueueIndex
	} else {
		for i, item := range m.queue {
			if item.ID == song.ID {
				index = i
				break
			}
		}
	}
	if index < 0 {
		m.setPlayingPlaylist("")
		song = m.ensureStored(song)
		m.withQueueChange("enqueue", func(c *player.Controller) { c.SetIndex(c.Enqueue(song)) })
	} else {
		m.withController(func(c *player.Controller) { c.SetIndex(index) })
	}
	m.queueCursor = m.queueIdx
	return m.acceptPlayerAction(func() tea.Cmd { return m.playSongAt(song, time.Duration(params.StartAtMS)*time.Millisecond) })
}

type playerTrackReader interface {
	Track(context.Context, source.Ref) (source.Track, error)
}

// Keep optional metadata lookup shorter than the shared command deadline.
const playerTrackLookupTimeout = 2 * time.Second

func playerTrackDetailsReader(sources *source.Registry, song store.Song) (playerTrackReader, source.Ref) {
	ref := app.RefFromSong(store.NormalizeSong(song))
	if ref.ExternalID == "" || (song.Title != "" && song.Artist != "" && song.Duration > 0) {
		return nil, ref
	}
	reader, _ := sources.Get(ref.Source).(playerTrackReader)
	return reader, ref
}

func readPlayerTrackDetails(parent context.Context, reader playerTrackReader, ref source.Ref) source.Track {
	ctx, cancel := context.WithTimeout(parent, playerTrackLookupTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return source.Track{}
	}
	// The provider may be waiting on an HTTP call which does not use ctx.
	// Allow the caller to proceed without details when that lasts too long.
	done := make(chan source.Track, 1)
	go func() {
		track, err := reader.Track(ctx, ref)
		if err != nil {
			track = source.Track{}
		}
		done <- track
	}()
	select {
	case track := <-done:
		if ctx.Err() == nil {
			return track
		}
	case <-ctx.Done():
	}
	return source.Track{}
}

type playerRPCPlayLookup struct {
	cancel context.CancelFunc
}

type playerTrackRPCMsg struct {
	req         control.Invocation
	params      playerSongParams
	details     source.Track
	play        *playerRPCPlayLookup
	currentID   string
	playAttempt int
}

func (m *Model) cancelPendingPlayerRPCPlay() {
	if m.pendingPlayerRPCPlay != nil {
		m.pendingPlayerRPCPlay.cancel()
		m.pendingPlayerRPCPlay = nil
	}
}

func (m *Model) playerRPCCurrentID() string {
	if m.current == nil {
		return ""
	}
	return m.current.ID
}

func (m *Model) playerTrackRPCSong(method string, params playerSongParams) (store.Song, *control.RPCError) {
	if method != "player.play" {
		if params.QueueIndex != nil || params.QueueRevision != "" || params.StartAtMS != 0 {
			return store.Song{}, control.InvalidParams("入队使用 song_id 或 track_ref")
		}
		return m.lookupRPCSong(params.SongID, params.TrackRef)
	}
	if params.StartAtMS < 0 || params.StartAtMS > math.MaxInt64/int64(time.Millisecond) {
		return store.Song{}, control.InvalidParams("start_at_ms 超出范围")
	}
	if params.QueueIndex == nil {
		return m.lookupRPCSong(params.SongID, params.TrackRef)
	}
	if params.SongID != "" || params.TrackRef != nil {
		return store.Song{}, control.InvalidParams("只允许一种曲目定位方式")
	}
	if err := m.checkQueueRPCIndex(params.QueueIndex, params.QueueRevision); err != nil {
		return store.Song{}, err
	}
	return m.queue[*params.QueueIndex], nil
}

func (m *Model) handlePlayerTrackRPC(req control.Invocation) tea.Cmd {
	var params playerSongParams
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return nil
	}
	song, err := m.playerTrackRPCSong(req.Method, params)
	if err != nil {
		req.Respond(nil, err)
		return nil
	}
	if req.Method == "player.play" {
		m.cancelPendingPlayerRPCPlay()
	}
	reader, ref := playerTrackDetailsReader(m.sources, song)
	if reader == nil {
		return m.applyPlayerTrackRPC(req, params, song)
	}
	if req.Context == nil {
		req.Context = context.Background()
	}
	lookupParent := req.Context
	msg := playerTrackRPCMsg{
		req: req, params: params, currentID: m.playerRPCCurrentID(), playAttempt: m.playRequest,
	}
	if req.Method == "player.play" {
		var cancel context.CancelFunc
		lookupParent, cancel = context.WithCancel(lookupParent)
		msg.play = &playerRPCPlayLookup{cancel: cancel}
		m.pendingPlayerRPCPlay = msg.play
	}
	lifetime := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithCancel(lookupParent)
		defer cancel()
		if lifetime != nil {
			if lifetime.Err() != nil {
				return msg
			}
			stop := context.AfterFunc(lifetime, cancel)
			defer stop()
		}
		msg.details = readPlayerTrackDetails(ctx, reader, ref)
		return msg
	}
}

func (m *Model) finishPlayerTrackRPC(msg playerTrackRPCMsg) tea.Cmd {
	if msg.play != nil {
		if m.pendingPlayerRPCPlay != msg.play {
			msg.req.Respond(nil, control.Conflict("获取曲目信息期间播放已变更"))
			return nil
		}
		m.cancelPendingPlayerRPCPlay()
	}
	if err := msg.req.Context.Err(); err != nil {
		msg.req.Respond(nil, control.Failed(err))
		return nil
	}
	if m.ctx != nil && m.ctx.Err() != nil {
		msg.req.Respond(nil, control.Failed(m.ctx.Err()))
		return nil
	}
	if msg.req.Method == "player.insert_next" &&
		(msg.currentID != m.playerRPCCurrentID() || msg.playAttempt != m.playRequest) {
		msg.req.Respond(nil, control.Conflict("获取曲目信息期间当前曲目已变更，请重新读取播放状态"))
		return nil
	}
	song, err := m.playerTrackRPCSong(msg.req.Method, msg.params)
	if err != nil {
		msg.req.Respond(nil, err)
		return nil
	}
	song = m.fillPlayerTrackDetails(song, msg.details)
	return m.applyPlayerTrackRPC(msg.req, msg.params, song)
}

func mergeMissingTrackDetails(song store.Song, track source.Track) store.Song {
	ref := app.RefFromSong(song)
	if track.Key() != ref.Key() || (ref.CID > 0 && track.CID > 0 && ref.CID != track.CID) {
		return song
	}
	if song.Duration > 0 {
		track.Duration = song.Duration
	}
	return app.MergeResolved(song, source.Track{
		CID: cmp.Or(song.CID, track.CID), Title: cmp.Or(song.Title, track.Title),
		Artist: cmp.Or(song.Artist, track.Artist), Album: cmp.Or(song.Album, track.Album),
		Duration: track.Duration, Cover: cmp.Or(song.Cover, track.Cover),
	})
}

func playerTrackFromSong(song store.Song) source.Track {
	return source.Track{
		Source: source.ID(song.Source), ExternalID: song.ExternalID(), Page: song.Page,
		CID: song.CID, Title: song.Title, Artist: song.Artist, Album: song.Album,
		Duration: song.Duration, Cover: song.Cover,
	}
}

func (m *Model) fillPlayerTrackDetails(song store.Song, track source.Track) store.Song {
	persisted := song
	if m.store != nil {
		if stored, err := m.store.Song(song.ID); err == nil {
			persisted = stored
		}
	}
	base := mergeMissingTrackDetails(persisted, playerTrackFromSong(song))
	updated := mergeMissingTrackDetails(base, track)
	if updated != persisted {
		updated = m.ensureStored(updated)
	}
	if updated == song {
		return song
	}
	track = playerTrackFromSong(updated)
	for i := range m.queue {
		if m.queue[i].ID == updated.ID {
			m.queue[i] = mergeMissingTrackDetails(m.queue[i], track)
		}
	}
	for i := range m.shuffleBase {
		if m.shuffleBase[i].ID == updated.ID {
			m.shuffleBase[i] = mergeMissingTrackDetails(m.shuffleBase[i], track)
		}
	}
	if m.current != nil && m.current.ID == updated.ID {
		current := mergeMissingTrackDetails(*m.current, track)
		m.current = &current
		if m.duration == 0 && current.Duration > 0 {
			m.duration = time.Duration(current.Duration) * time.Second
		}
		if m.eventTrack != nil && m.eventTrack.ID == updated.ID {
			m.eventTrack = songInfo(current)
		}
	}
	return updated
}

func (m *Model) applyPlayerTrackRPC(req control.Invocation, params playerSongParams, song store.Song) tea.Cmd {
	if req.Method == "player.play" {
		result, err, cmd := m.playSongRPC(params, song)
		req.Respond(result, err)
		return cmd
	}
	before := m.queueVersion
	if req.Method == "player.enqueue" {
		m.enqueueSong(song)
	} else if m.current != nil && m.current.ID == song.ID {
		req.Respond(map[string]any{"index": m.queueRPCIndex(), "changed": false}, nil)
		return nil
	} else {
		m.insertNext(song)
	}
	req.Respond(map[string]any{"index": m.queueCursor, "changed": before != m.queueVersion}, nil)
	return nil
}

func (m *Model) handlePlayerRPC(method string, raw json.RawMessage) (any, *control.RPCError, tea.Cmd) {
	switch method {
	case "player.state":
		return m.playerRPCSnapshot(), nil, nil
	case "player.queue":
		var params struct{ Offset, Limit int }
		if err := control.DecodeParams(raw, &params); err != nil {
			return nil, err, nil
		}
		return m.playerRPCQueue(params.Offset, params.Limit), nil, nil
	case "settings.get":
		return m.playbackSettings().fields(), nil, nil
	case "settings.set":
		return m.setRPCPlaybackSetting(raw)
	case "player.pause", "player.resume", "player.toggle":
		if m.awaitingStream || m.clip != nil {
			return nil, control.Conflict("当前播放状态暂不能暂停或继续"), nil
		}
		if (method == "player.pause" && m.state != audio.StatePlaying) || (method == "player.resume" && m.state == audio.StatePlaying) {
			return playerAccepted{}, nil, nil
		}
		if method == "player.resume" && m.current == nil && len(m.queue) > 0 {
			return m.acceptPlayerAction(func() tea.Cmd { return m.playQueueIndex(m.queueIdx) })
		}
		return m.acceptPlayerAction(m.togglePlayback)
	case "player.stop":
		m.stopPlayback("user")
		return struct{}{}, nil, nil
	case "player.next":
		return m.acceptPlayerAction(m.advance)
	case "player.prev":
		return m.acceptPlayerAction(m.rewind)
	case "player.seek":
		var params struct {
			Position *int64 `json:"position_ms"`
		}
		if err := control.DecodeParams(raw, &params); err != nil {
			return nil, err, nil
		}
		if params.Position == nil || *params.Position < 0 || *params.Position > math.MaxInt64/int64(time.Millisecond) {
			return nil, control.InvalidParams("position_ms 超出范围或未提供"), nil
		}
		if m.current == nil || m.awaitingStream || m.clip != nil {
			return nil, control.Conflict("当前播放状态暂不能跳转"), nil
		}
		return m.acceptPlayerAction(func() tea.Cmd { return m.seekTo(time.Duration(*params.Position) * time.Millisecond) })
	case "player.volume":
		var params struct{ Volume *float64 }
		if err := control.DecodeParams(raw, &params); err != nil {
			return nil, err, nil
		}
		if params.Volume == nil || *params.Volume < 0 || *params.Volume > 1 {
			return nil, control.InvalidParams("volume 必须在 0 到 1 之间"), nil
		}
		m.setPlaybackVolume(*params.Volume)
		return struct{}{}, nil, nil
	case "player.mode":
		var params struct{ Mode string }
		if err := control.DecodeParams(raw, &params); err != nil {
			return nil, err, nil
		}
		for _, mode := range []playMode{modeListLoop, modeLoopOne, modeShuffle, modeOrdered} {
			if params.Mode == eventPlayMode(mode) {
				m.setMode(mode)
				return struct{}{}, nil, nil
			}
		}
		return nil, control.InvalidParams("未知的播放模式"), nil
	case "player.queue_remove", "player.queue_move":
		var params struct {
			Index         *int   `json:"index"`
			Delta         *int   `json:"delta"`
			QueueRevision string `json:"queue_revision"`
		}
		if err := control.DecodeParams(raw, &params); err != nil {
			return nil, err, nil
		}
		if err := m.checkQueueRPCIndex(params.Index, params.QueueRevision); err != nil {
			return nil, err, nil
		}
		if method == "player.queue_remove" {
			m.queueCursor = *params.Index
			return m.acceptPlayerAction(m.removeQueueItem)
		}
		if params.Delta == nil {
			return nil, control.InvalidParams("缺少 delta"), nil
		}
		if *params.Delta < -*params.Index || *params.Delta >= len(m.queue)-*params.Index {
			return nil, control.InvalidParams("目标队列索引越界"), nil
		}
		m.queueCursor = *params.Index
		m.moveQueueItem(*params.Delta)
		return struct{}{}, nil, nil
	case "player.queue_clear":
		m.clearQueue()
		return struct{}{}, nil, nil
	default:
		return nil, &control.RPCError{Code: -32601, Message: "未知方法"}, nil
	}
}

func (m *Model) playRPCBatch(action, playlistID string, songs []store.Song) (any, *control.RPCError, tea.Cmd) {
	if len(songs) == 0 {
		return nil, control.InvalidParams("没有可处理的曲目"), nil
	}
	switch action {
	case "play", "enqueue", "next":
	default:
		return nil, control.InvalidParams("不支持此批量播放动作"), nil
	}
	prepared := make([]store.Song, 0, len(songs))
	for _, song := range songs {
		song = store.NormalizeSong(song)
		if action != "next" || m.current == nil || m.current.ID != song.ID {
			prepared = append(prepared, m.ensureStored(song))
		}
	}
	switch action {
	case "play":
		m.setPlayingPlaylist(playlistID)
		if m.mode == modeShuffle && playlistID != "" {
			m.withQueueChange("replace", func(c *player.Controller) { c.LoadQueueRandom(prepared) })
			m.queueCursor = m.queueIdx
		} else {
			m.loadQueue(prepared, 0)
		}
		return m.acceptPlayerAction(func() tea.Cmd { return m.playSong(m.queue[m.queueIdx]) })
	case "enqueue":
		m.withQueueChange("enqueue", func(c *player.Controller) {
			for _, song := range prepared {
				m.queueCursor = c.Enqueue(song)
			}
		})
	case "next":
		m.withQueueChange("insert_next", func(c *player.Controller) {
			for i := len(prepared) - 1; i >= 0; i-- {
				m.queueCursor = c.InsertNext(prepared[i])
			}
		})
	}
	m.persistQueue()
	return map[string]int{"count": len(prepared)}, nil, nil
}
