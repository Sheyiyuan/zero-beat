package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcControlSong struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album,omitempty"`
	Duration      int            `json:"duration,omitempty"`
	Cover         string         `json:"cover,omitempty"`
	CoverPath     string         `json:"cover_path,omitempty"`
	Source        string         `json:"source"`
	RemoteID      string         `json:"remote_id,omitempty"`
	Page          int            `json:"page,omitempty"`
	CID           int64          `json:"cid,omitempty"`
	Extra         map[string]any `json:"extra,omitempty"`
	PartCount     int            `json:"part_count,omitempty"`
}

func rpcSongInfo(song store.Song) *rpcControlSong {
	remoteID := song.RemoteID
	if remoteID == "" {
		remoteID = song.ExternalID()
	}
	return &rpcControlSong{
		ID:            song.ID,
		Title:         song.DisplayTitle(),
		CustomTitle:   strings.TrimSpace(song.CustomTitle),
		OriginalTitle: song.Title,
		Artist:        song.Artist,
		Album:         song.Album,
		Duration:      song.Duration,
		Cover:         song.Cover,
		Source:        song.Source,
		RemoteID:      remoteID,
		Page:          song.Page,
		CID:           song.CID,
		Extra:         source.CloneExtra(song.Extra),
		PartCount:     song.PartCount,
	}
}

func rpcSongInfoPtr(song *store.Song) *rpcControlSong {
	if song == nil {
		return nil
	}
	return rpcSongInfo(*song)
}

func (d *Daemon) rpcSongInfoWithCoverPtr(song *store.Song) *rpcControlSong {
	info := rpcSongInfoPtr(song)
	if info == nil || d == nil {
		return info
	}
	info.CoverPath = d.resolveLocalCoverPath(song)
	return info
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

type playerAccepted struct {
	RequestID int             `json:"request_id,omitempty"`
	Started   bool            `json:"started"`
	State     string          `json:"state,omitempty"`
	Track     *rpcControlSong `json:"track,omitempty"`
}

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
	case "player.like":
		res, err := d.handlePlayerLike(ctx, req.Params)
		req.Respond(res, err)
	case "player.like_status":
		res, err := d.handlePlayerLikeStatus(ctx, req.Params)
		req.Respond(res, err)
	case "player.fm_trash":
		res, err := d.handlePlayerFMTrash(ctx, req.Params)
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
	case control.MethodPlayerSpeed:
		var params struct {
			Speed *float64 `json:"speed"`
		}
		if err := control.DecodeParams(req.Params, &params); err != nil {
			req.Respond(nil, err)
			return
		}
		if params.Speed == nil || math.IsNaN(*params.Speed) || math.IsInf(*params.Speed, 0) || *params.Speed < 0.5 || *params.Speed > 2.0 {
			req.Respond(nil, control.InvalidParams("speed 必须在 0.5 到 2.0 之间"))
			return
		}
		if err := d.session.SetSpeed(ctx, *params.Speed); err != nil {
			req.Respond(nil, control.Failed(err))
			return
		}
		after := d.session.Snapshot()
		d.syncSnapshot(after)
		req.Respond(map[string]any{"speed": normalizedSpeed(after.Player.Speed)}, nil)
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

func normalizedSpeed(v float64) float64 {
	if v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 1.0
	}
	return v
}

func (d *Daemon) playerRPCSnapshot() map[string]any {
	snap := d.session.Snapshot()
	st := snap.Player
	batch, _ := d.events.Read("")
	return map[string]any{
		"current":     d.rpcSongInfoWithCoverPtr(st.Current),
		"state":       publicPlaybackState(st.PlaybackState),
		"position_ms": st.Position.Milliseconds(),
		"duration_ms": st.Duration.Milliseconds(),
		"mode":        eventPlayMode(st.Mode),
		"volume":      st.Volume,
		"speed":       normalizedSpeed(st.Speed),
		"muted":       st.Muted,
		"playlist_id": d.playingPlaylist(),
		"fm_source":   string(snap.FMSource),
		"cursor":      batch.Cursor,
		"queue": map[string]any{
			"length":         len(st.Queue),
			"index":          queueRPCIndex(st),
			"queue_revision": d.queueRevision(),
		},
	}
}

func (d *Daemon) autoGainSupported() bool {
	if d.opts.Engine != nil {
		return d.opts.Engine.AutoGainSupported()
	}
	if d.ownedEngine != nil {
		return d.ownedEngine.AutoGainSupported()
	}
	return false
}

func (d *Daemon) playbackSettingsFields() map[string]any {
	st := d.session.Snapshot().Player
	localFirst := false
	desktopNotifications := false
	notifySound := false
	notifyPetBubble := true
	notifyMusicCard := true
	theme := "auto"
	themePalette := "zero-red"
	lastAddPlaylist := ""
	playingPlaylist := d.playingPlaylist()
	if svc := d.session.Service(); svc != nil {
		prefs := svc.Preferences()
		localFirst = prefs.LocalFirst
		desktopNotifications = prefs.DesktopNotifications
		notifySound = prefs.NotifySound
		notifyPetBubble = prefs.NotifyPetBubble
		notifyMusicCard = prefs.NotifyMusicCard
		lastAddPlaylist = svc.LastAddPlaylist()
		if playingPlaylist == "" {
			playingPlaylist = prefs.PlayingPlaylist
		}
		if db := svc.Store(); db != nil {
			if v := strings.TrimSpace(db.Setting("theme", "")); v != "" {
				theme = v
			}
			if v := strings.TrimSpace(db.Setting("theme_palette", "")); v != "" {
				themePalette = v
			}
		}
	}
	var sleepUntil any
	if !st.SleepUntil.IsZero() {
		sleepUntil = st.SleepUntil.UTC().Format(time.RFC3339Nano)
	}
	return map[string]any{
		"volume":                st.Volume,
		"speed":                 normalizedSpeed(st.Speed),
		"muted":                 st.Muted,
		"quality":               qualityName(st.Quality),
		"auto_gain":             st.AutoGain,
		"auto_gain_supported":   d.autoGainSupported(),
		"local_first":           localFirst,
		"desktop_notifications": desktopNotifications,
		"notify_sound":          notifySound,
		"notify_pet_bubble":     notifyPetBubble,
		"notify_music_card":     notifyMusicCard,
		"comp_db":               st.CompDB,
		"song_comp_db":          st.SongCompDB,
		"sleep_until":           sleepUntil,
		"theme":                 theme,
		"theme_palette":         themePalette,
		"last_add_playlist":     lastAddPlaylist,
		"playing_playlist":      playingPlaylist,
	}
}

func (d *Daemon) handleSettingsSet(ctx context.Context, raw json.RawMessage) (any, *control.RPCError) {
	var params struct {
		Key                  string          `json:"key"`
		Value                json.RawMessage `json:"value"`
		DesktopNotifications json.RawMessage `json:"desktop_notifications"`
		NotifySound          json.RawMessage `json:"notify_sound"`
		NotifyPetBubble      json.RawMessage `json:"notify_pet_bubble"`
		NotifyMusicCard      json.RawMessage `json:"notify_music_card"`
		Speed                json.RawMessage `json:"speed"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err
	}
	if params.Key == "" && len(params.DesktopNotifications) > 0 {
		params.Key = "desktop_notifications"
		params.Value = params.DesktopNotifications
	}
	if params.Key == "" && len(params.NotifySound) > 0 {
		params.Key = "notify_sound"
		params.Value = params.NotifySound
	}
	if params.Key == "" && len(params.NotifyPetBubble) > 0 {
		params.Key = "notify_pet_bubble"
		params.Value = params.NotifyPetBubble
	}
	if params.Key == "" && len(params.NotifyMusicCard) > 0 {
		params.Key = "notify_music_card"
		params.Value = params.NotifyMusicCard
	}
	if params.Key == "" && len(params.Speed) > 0 {
		params.Key = "speed"
		params.Value = params.Speed
	}
	if len(params.Value) == 0 || bytes.Equal(bytes.TrimSpace(params.Value), []byte("null")) {
		return nil, control.InvalidParams("缺少设置值")
	}

	features := d.session.Features()
	switch params.Key {
	case "muted", "mute", "auto_gain", "local_first", "desktop_notifications", "notify_sound", "notify_pet_bubble", "notify_music_card":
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
	case "comp_db", "song_comp_db", "sleep_minutes", "sleep", "speed":
		var value float64
		if json.Unmarshal(params.Value, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, control.InvalidParams("设置值必须是数字")
		}
		switch params.Key {
		case "speed":
			if value < 0.5 || value > 2.0 {
				return nil, control.InvalidParams("speed 必须在 0.5 到 2.0 之间")
			}
			if err := features.PlaybackSetting(ctx, "speed", value); err != nil {
				return nil, control.Failed(err)
			}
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
	case "theme":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("theme 必须是字符串")
		}
		value = strings.ToLower(strings.TrimSpace(value))
		switch value {
		case "auto", "dark", "light", "system":
		default:
			return nil, control.InvalidParams("theme 必须为 auto、dark、light 或 system")
		}
		st := d.session.Store()
		if st == nil {
			return nil, control.Failed(errors.New("没有可用的设置存储"))
		}
		if err := st.SetSetting("theme", value); err != nil {
			return nil, control.Failed(err)
		}
		if d.events != nil {
			d.events.Append(control.EventSettingsChanged, map[string]any{"key": "theme", "value": value})
		}
	case "theme_palette":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("theme_palette 必须是字符串")
		}
		value = strings.ToLower(strings.TrimSpace(value))
		switch value {
		case "zero-red", "hanpai-blue":
		default:
			return nil, control.InvalidParams("theme_palette 必须为 zero-red 或 hanpai-blue")
		}
		st := d.session.Store()
		if st == nil {
			return nil, control.Failed(errors.New("没有可用的设置存储"))
		}
		if err := st.SetSetting("theme_palette", value); err != nil {
			return nil, control.Failed(err)
		}
		if d.events != nil {
			d.events.Append(control.EventSettingsChanged, map[string]any{"key": "theme_palette", "value": value})
		}
	case "last_add_playlist":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("last_add_playlist 必须是字符串")
		}
		svc := d.session.Service()
		if svc == nil {
			return nil, control.Failed(errors.New("没有可用的设置存储"))
		}
		value = strings.TrimSpace(value)
		svc.SaveLastAddPlaylist(value)
		if d.events != nil {
			d.events.Append(control.EventSettingsChanged, map[string]any{"key": "last_add_playlist", "value": value})
		}
	case "playing_playlist":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("playing_playlist 必须是字符串")
		}
		svc := d.session.Service()
		if svc == nil {
			return nil, control.Failed(errors.New("没有可用的设置存储"))
		}
		value = strings.TrimSpace(value)
		svc.SavePlayingPlaylist(value)
		d.setPlayingPlaylist(value)
		if d.events != nil {
			d.events.Append(control.EventSettingsChanged, map[string]any{"key": "playing_playlist", "value": value})
		}
	default:
		return nil, control.InvalidParams("未知播放设置")
	}

	d.syncPreferenceChanges()
	d.syncSnapshot(d.session.Snapshot())
	return d.playbackSettingsFields(), nil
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
		Track:   d.rpcSongInfoWithCoverPtr(after.Player.Current),
	}
	if acc.Started {
		res.RequestID = acc.RequestID
	}
	return res, nil
}
