package daemon

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/core/tray"
)

func (d *Daemon) seedInitialSnapshot(snap session.Snapshot) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hasSnap = true
	d.lastSnap = snap
	d.lastQueueIDs = extractQueueIDs(snap.Player.Queue)
}

func (d *Daemon) queueRevisionLocked() string {
	if d.queueEpoch == "" && d.events != nil {
		batch, _ := d.events.Read("")
		d.queueEpoch, _, _ = strings.Cut(batch.Cursor, ":")
	}
	return d.queueEpoch + ":" + strconv.FormatUint(d.queueVersion, 10)
}

func (d *Daemon) queueRevision() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.queueRevisionLocked()
}

func (d *Daemon) setPlayingPlaylist(id string) {
	d.mu.Lock()
	prev := d.playingPlaylistID
	d.playingPlaylistID = id
	d.mu.Unlock()
	if prev != id && d.events != nil {
		d.events.Append("active_playlist_changed", map[string]any{
			"previous_playlist_id": prev,
			"playlist_id":          id,
		})
	}
}

func (d *Daemon) playingPlaylist() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.playingPlaylistID
}

// syncSnapshot 比较前后会话快照，只在离散状态跳变点写入 EventLog，
// 正常匀速播放时的 Position 推进不会刷爆事件日志。
func (d *Daemon) syncSnapshot(next session.Snapshot) {
	d.mu.Lock()
	hasPrev := d.hasSnap
	prev := d.lastSnap
	prevQueueIDs := d.lastQueueIDs
	playlistID := d.playingPlaylistID

	nextQueueIDs := extractQueueIDs(next.Player.Queue)
	queueChanged := !hasPrev || !slices.Equal(prevQueueIDs, nextQueueIDs)
	var queueRev string
	if queueChanged && hasPrev {
		d.queueVersion++
	}
	queueRev = d.queueRevisionLocked()

	d.hasSnap = true
	d.lastSnap = next
	d.lastQueueIDs = nextQueueIDs
	d.mu.Unlock()

	if hasPrev && d.events != nil {
		prevTrackID := songIDOf(prev.Player.Current)
		nextTrackID := songIDOf(next.Player.Current)

		if prevTrackID != nextTrackID {
			d.events.Append("playback.track", map[string]any{
				"track":       rpcSongInfoPtr(next.Player.Current),
				"playlist_id": playlistID,
				"duration_ms": next.Player.Duration.Milliseconds(),
			})
		}

		if prev.Player.PlaybackState != next.Player.PlaybackState {
			d.events.Append("playback.state", map[string]any{
				"state":       publicPlaybackState(next.Player.PlaybackState),
				"position_ms": next.Player.Position.Milliseconds(),
				"duration_ms": next.Player.Duration.Milliseconds(),
				"track":       rpcSongInfoPtr(next.Player.Current),
				"playlist_id": playlistID,
			})
		}

		if queueChanged {
			d.events.Append("queue.updated", map[string]any{
				"length":         len(next.Player.Queue),
				"index":          queueRPCIndex(next.Player),
				"queue_revision": queueRev,
			})
		}

		if prev.Player.Mode != next.Player.Mode {
			d.events.Append("playback.mode", map[string]any{
				"previous_mode": eventPlayMode(prev.Player.Mode),
				"mode":          eventPlayMode(next.Player.Mode),
			})
		}

		if changes := diffPlaybackSettings(prev.Player, next.Player); len(changes) > 0 {
			d.events.Append("playback.settings", map[string]any{
				"changes": changes,
			})
		}
	}

	d.publishExternal(next, false)
}

func (d *Daemon) publishExternal(snap session.Snapshot, forceTray bool) {
	if d.sysMedia != nil {
		d.sysMedia.Publish(toSysMediaSnapshot(snap.Player))
	}
	if d.traySvc != nil {
		ts := toTrayState(snap.Player)
		d.mu.Lock()
		changed := forceTray || !d.hasTray || d.lastTray.Playback != ts.Playback ||
			d.lastTray.Title != ts.Title || d.lastTray.Subtitle != ts.Subtitle
		if changed {
			d.lastTray = ts
			d.hasTray = true
		}
		d.mu.Unlock()
		if changed {
			d.traySvc.Update(ts)
		}
	}
}

func (d *Daemon) handleFeatureInvalidation(kind string) {
	if d.events == nil {
		return
	}
	switch kind {
	case "library.changed":
		d.events.Append("library.changed", map[string]any{"action": "updated"})
	case "settings.changed":
		if svc := d.session.Service(); svc != nil {
			lf := svc.Preferences().LocalFirst
			d.mu.Lock()
			prev := d.localFirst
			d.localFirst = lf
			d.mu.Unlock()
			if prev != lf {
				d.events.Append("playback.settings", map[string]any{
					"changes": map[string]any{"local_first": lf},
				})
			}
		}
	}
}

func (d *Daemon) handleSysMediaCommand(cmd sysmedia.Command) {
	ctx, cancel := context.WithTimeout(d.ctx, 5*time.Second)
	defer cancel()

	switch cmd.Kind {
	case sysmedia.CommandToggle:
		_, _ = d.session.Toggle(ctx)
	case sysmedia.CommandPlay:
		_ = d.session.Resume(ctx)
	case sysmedia.CommandPause:
		_ = d.session.Pause(ctx)
	case sysmedia.CommandStop:
		_ = d.session.Stop(ctx)
	case sysmedia.CommandNext:
		_, _ = d.session.Next(ctx)
	case sysmedia.CommandPrevious:
		_, _ = d.session.Prev(ctx)
	case sysmedia.CommandRestart:
		d.seekAndBroadcast(ctx, 0)
	case sysmedia.CommandSeekTo:
		snap := d.session.Snapshot()
		if cmd.TrackID != "" && songIDOf(snap.Player.Current) != cmd.TrackID {
			return
		}
		d.seekAndBroadcast(ctx, cmd.Position.Milliseconds())
	case sysmedia.CommandSeekBy:
		snap := d.session.Snapshot()
		target := snap.Player.Position + cmd.Offset
		if target < 0 {
			target = 0
		}
		d.seekAndBroadcast(ctx, target.Milliseconds())
	case sysmedia.CommandSetVolume:
		_ = d.session.SetVolume(ctx, cmd.Volume)
	case sysmedia.CommandSetShuffle:
		if cmd.Shuffle {
			_ = d.session.SetMode(ctx, player.ModeShuffle)
		} else {
			_ = d.session.SetMode(ctx, player.ModeListLoop)
		}
	case sysmedia.CommandSetLoopStatus:
		switch cmd.Loop {
		case sysmedia.LoopNone:
			_ = d.session.SetMode(ctx, player.ModeOrdered)
		case sysmedia.LoopTrack:
			_ = d.session.SetMode(ctx, player.ModeLoopOne)
		case sysmedia.LoopPlaylist:
			_ = d.session.SetMode(ctx, player.ModeListLoop)
		}
	case sysmedia.CommandCycleMode:
		nextMode := d.session.Snapshot().Player.Mode.Next()
		_ = d.session.SetMode(ctx, nextMode)
	}
}

func (d *Daemon) seekAndBroadcast(ctx context.Context, posMS int64) error {
	if posMS < 0 {
		posMS = 0
	}
	before := d.session.Snapshot()
	if err := d.session.SeekMS(ctx, posMS); err != nil {
		return err
	}
	after := d.session.Snapshot()
	if d.events != nil {
		d.events.Append(control.EventPlaybackSeeked, map[string]any{
			"track":                rpcSongInfoPtr(after.Player.Current),
			"previous_position_ms": before.Player.Position.Milliseconds(),
			"position_ms":          posMS,
			"duration_ms":          after.Player.Duration.Milliseconds(),
			"state":                publicPlaybackState(after.Player.PlaybackState),
		})
	}
	d.publishExternal(after, false)
	return nil
}

func toSysMediaSnapshot(st player.State) sysmedia.Snapshot {
	snap := sysmedia.Snapshot{
		Duration: st.Duration,
		Position: st.Position,
		State:    st.PlaybackState,
		Volume:   st.Volume,
		Muted:    st.Muted,
		Shuffle:  st.Mode == player.ModeShuffle,
		CanNext:  len(st.Queue) > 0,
		CanPrev:  len(st.Queue) > 0,
	}
	if st.Current != nil {
		snap.TrackID = st.Current.ID
		snap.Title = st.Current.DisplayTitle()
		snap.Artist = st.Current.Artist
		snap.Album = st.Current.Album
		snap.Artwork = st.Current.Cover
	}
	switch st.Mode {
	case player.ModeLoopOne:
		snap.Loop = sysmedia.LoopTrack
	case player.ModeOrdered:
		snap.Loop = sysmedia.LoopNone
	default:
		snap.Loop = sysmedia.LoopPlaylist
	}
	return snap
}

func toTrayState(st player.State) tray.State {
	ts := tray.State{Playback: tray.PlaybackStopped}
	switch st.PlaybackState {
	case media.StatePlaying, media.StateBuffering:
		ts.Playback = tray.PlaybackPlaying
	case media.StatePaused:
		ts.Playback = tray.PlaybackPaused
	default:
		ts.Playback = tray.PlaybackStopped
	}
	if st.Current != nil {
		ts.Title = st.Current.DisplayTitle()
		ts.Subtitle = st.Current.Artist
	}
	return ts
}

func extractQueueIDs(queue []store.Song) []string {
	ids := make([]string, len(queue))
	for i, song := range queue {
		ids[i] = store.NormalizeSong(song).ID
	}
	return ids
}

func songIDOf(song *store.Song) string {
	if song == nil {
		return ""
	}
	return song.ID
}

func diffPlaybackSettings(prev, next player.State) map[string]any {
	changes := make(map[string]any)
	if prev.Volume != next.Volume {
		changes["volume"] = next.Volume
	}
	if prev.Muted != next.Muted {
		changes["muted"] = next.Muted
	}
	if prev.Quality != next.Quality {
		changes["quality"] = qualityName(next.Quality)
	}
	if prev.AutoGain != next.AutoGain {
		changes["auto_gain"] = next.AutoGain
	}
	if prev.CompDB != next.CompDB {
		changes["comp_db"] = next.CompDB
	}
	if prev.SongCompDB != next.SongCompDB {
		changes["song_comp_db"] = next.SongCompDB
	}
	if !prev.SleepUntil.Equal(next.SleepUntil) {
		var sleepUntil any
		if !next.SleepUntil.IsZero() {
			sleepUntil = next.SleepUntil.UTC().Format(time.RFC3339Nano)
		}
		changes["sleep_until"] = sleepUntil
	}
	return changes
}
