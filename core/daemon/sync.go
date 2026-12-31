package daemon

import (
	"context"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/core/tray"
)

const coverFetchTimeout = 10 * time.Second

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
		d.events.Append(control.EventActivePlaylistChanged, map[string]any{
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

		if next.LastEnded.Seq > prev.LastEnded.Seq {
			endedTrack := next.LastEnded.Track
			if endedTrack == nil {
				endedTrack = prev.Player.Current
			}
			reason := next.LastEnded.Reason
			if reason == "" {
				reason = "natural_end"
			}
			d.events.Append(control.EventTrackEnded, map[string]any{
				"track":       rpcSongInfoPtr(endedTrack),
				"playlist_id": playlistID,
				"reason":      reason,
			})
			if next.LastEnded.QueueEnded {
				d.events.Append(control.EventQueueEnded, map[string]any{
					"track":       rpcSongInfoPtr(endedTrack),
					"playlist_id": playlistID,
					"length":      len(next.Player.Queue),
					"mode":        eventPlayMode(next.Player.Mode),
				})
			}
		} else if prev.Player.PlaybackState != media.StateEnded && next.Player.PlaybackState == media.StateEnded {
			endedTrack := next.Player.Current
			if endedTrack == nil {
				endedTrack = prev.Player.Current
			}
			d.events.Append(control.EventTrackEnded, map[string]any{
				"track":       rpcSongInfoPtr(endedTrack),
				"playlist_id": playlistID,
				"reason":      "natural_end",
			})
			if next.Player.Mode == player.ModeOrdered && (len(next.Player.Queue) == 0 || next.Player.Index >= len(next.Player.Queue)-1) {
				d.events.Append(control.EventQueueEnded, map[string]any{
					"track":       rpcSongInfoPtr(endedTrack),
					"playlist_id": playlistID,
					"length":      len(next.Player.Queue),
					"mode":        eventPlayMode(next.Player.Mode),
				})
			}
		}

		if prevTrackID != nextTrackID {
			d.events.Append(control.EventPlaybackTrack, map[string]any{
				"track":       d.rpcSongInfoWithCoverPtr(next.Player.Current),
				"playlist_id": playlistID,
				"duration_ms": next.Player.Duration.Milliseconds(),
				"fm_source":   string(next.FMSource),
			})
		}

		if prev.Player.PlaybackState != next.Player.PlaybackState {
			d.events.Append(control.EventPlaybackState, map[string]any{
				"state":       publicPlaybackState(next.Player.PlaybackState),
				"position_ms": next.Player.Position.Milliseconds(),
				"duration_ms": next.Player.Duration.Milliseconds(),
				"track":       d.rpcSongInfoWithCoverPtr(next.Player.Current),
				"playlist_id": playlistID,
				"fm_source":   string(next.FMSource),
			})
			if next.Player.PlaybackState == media.StateFailed {
				d.events.Append(control.EventPlaybackFailed, map[string]any{
					"track":       d.rpcSongInfoWithCoverPtr(next.Player.Current),
					"notice":      next.Notice,
					"playlist_id": playlistID,
				})
			}
		}

		if queueChanged {
			d.events.Append(control.EventQueueUpdated, map[string]any{
				"length":         len(next.Player.Queue),
				"index":          queueRPCIndex(next.Player),
				"queue_revision": queueRev,
				"fm_source":      string(next.FMSource),
			})
		}

		if prev.Player.Mode != next.Player.Mode {
			d.events.Append(control.EventPlaybackMode, map[string]any{
				"previous_mode": eventPlayMode(prev.Player.Mode),
				"mode":          eventPlayMode(next.Player.Mode),
			})
		}

		if changes := diffPlaybackSettings(prev.Player, next.Player); len(changes) > 0 {
			d.events.Append(control.EventPlaybackSettings, map[string]any{
				"changes": changes,
			})
		}
	}

	if hasPrev {
		if songIDOf(prev.Player.Current) != songIDOf(next.Player.Current) &&
			next.Player.Current != nil &&
			d.coverCache != nil &&
			d.notifyMusicCardEnabled() {
			d.ensureCoverCached(next.Player.Current)
		}
		d.maybeNotifySnapshot(prev, next)
	}

	d.publishExternal(next, false)
}

func (d *Daemon) publishExternal(snap session.Snapshot, forceTray bool) {
	if d.sysMedia != nil {
		artwork := d.resolveSysMediaArtwork(snap.Player.Current)
		d.sysMedia.Publish(toSysMediaSnapshotWithArtwork(snap.Player, artwork))
	}
	ts := toTrayState(snap.Player)
	d.trayOpMu.Lock()
	defer d.trayOpMu.Unlock()

	d.trayMu.Lock()
	changed := forceTray || !d.hasTray || d.lastTray.Playback != ts.Playback ||
		d.lastTray.Title != ts.Title || d.lastTray.Subtitle != ts.Subtitle
	if changed {
		d.lastTray = ts
		d.hasTray = true
	}
	svc := d.traySvc
	if d.closed.Load() || (d.trayLeases > 0 && d.trayFactory != nil) {
		svc = nil
	}
	d.trayMu.Unlock()
	if changed && svc != nil {
		svc.Update(ts)
	}
}

func (d *Daemon) lookupCachedCover(raw string) (string, bool) {
	if d.coverCache == nil || raw == "" {
		return "", false
	}
	d.mu.Lock()
	cached := d.coverPaths[raw]
	d.mu.Unlock()
	if cached != "" {
		if info, err := os.Stat(cached); err == nil && !info.IsDir() && info.Size() > 0 {
			return cached, true
		}
		d.mu.Lock()
		if d.coverPaths[raw] == cached {
			delete(d.coverPaths, raw)
		}
		d.mu.Unlock()
	}

	if path, ok := d.coverCache.Lookup(raw); ok {
		d.mu.Lock()
		if d.coverPaths == nil {
			d.coverPaths = make(map[string]string)
		}
		d.coverPaths[raw] = path
		d.mu.Unlock()
		return path, true
	}
	return "", false
}

func (d *Daemon) resolveSysMediaArtwork(song *store.Song) string {
	if song == nil {
		return ""
	}
	raw := strings.TrimSpace(song.Cover)
	if raw == "" {
		return ""
	}
	if !isHTTPURL(raw) {
		return raw
	}
	if d.coverCache == nil {
		return raw
	}
	if path, ok := d.lookupCachedCover(raw); ok {
		return path
	}
	d.fetchCoverAsync(song.ID, song.Source, raw)
	return ""
}

// resolveLocalCoverPath 返回曲目已就绪的本地封面路径（本地文件或已落盘缓存），不触发网络拉取。
func (d *Daemon) resolveLocalCoverPath(song *store.Song) string {
	if d == nil || song == nil {
		return ""
	}
	raw := strings.TrimSpace(song.Cover)
	if raw == "" {
		return ""
	}
	if !isHTTPURL(raw) {
		return raw
	}
	if d.coverCache == nil {
		return ""
	}
	if path, ok := d.lookupCachedCover(raw); ok {
		return path
	}
	return ""
}

// ensureCoverCached 优先返回本地封面路径；若为远端 URL 且未命中缓存，则异步拉取并落盘。
func (d *Daemon) ensureCoverCached(song *store.Song) string {
	if path := d.resolveLocalCoverPath(song); path != "" {
		return path
	}
	if d == nil || song == nil || d.coverCache == nil {
		return ""
	}
	raw := strings.TrimSpace(song.Cover)
	if isHTTPURL(raw) {
		d.fetchCoverAsync(song.ID, song.Source, raw)
	}
	return ""
}

func (d *Daemon) resolveNotificationCover(song *store.Song) string {
	return d.ensureCoverCached(song)
}

func (d *Daemon) fetchCoverAsync(trackID, songSource, rawURL string) {
	if d.closed.Load() || d.coverCache == nil || rawURL == "" {
		return
	}
	d.mu.Lock()
	if d.coverInFlight == nil {
		d.coverInFlight = make(map[string]struct{})
	}
	if _, busy := d.coverInFlight[rawURL]; busy {
		d.mu.Unlock()
		return
	}
	d.coverInFlight[rawURL] = struct{}{}
	d.mu.Unlock()

	headers := d.coverHeaders(songSource, rawURL)
	baseCtx := d.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	d.coverWG.Add(1)
	go func() {
		defer d.coverWG.Done()
		defer func() {
			d.mu.Lock()
			delete(d.coverInFlight, rawURL)
			d.mu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(baseCtx, coverFetchTimeout)
		defer cancel()

		localPath, err := d.coverCache.Fetch(ctx, rawURL, headers)
		if err != nil || localPath == "" || d.closed.Load() || baseCtx.Err() != nil {
			return
		}

		d.mu.Lock()
		if d.coverPaths == nil {
			d.coverPaths = make(map[string]string)
		}
		d.coverPaths[rawURL] = localPath
		d.mu.Unlock()

		if d.session == nil {
			return
		}
		curSnap := d.session.Snapshot()
		if curSnap.Player.Current == nil || strings.TrimSpace(curSnap.Player.Current.Cover) != rawURL {
			return
		}
		curSongID := songIDOf(curSnap.Player.Current)
		if d.events != nil && curSongID != "" {
			d.events.Append(control.EventPlaybackCover, map[string]any{
				"song_id":    curSongID,
				"cover_path": localPath,
			})
		}
		if d.sysMedia != nil {
			d.sysMedia.Publish(toSysMediaSnapshotWithArtwork(curSnap.Player, localPath))
		}
		if d.notifier != nil {
			d.notifyCoverReady(*curSnap.Player.Current, localPath)
		}
	}()
}

func (d *Daemon) coverHeaders(songSource, rawURL string) map[string]string {
	if d.session != nil {
		if svc := d.session.Service(); svc != nil && svc.Sources() != nil {
			if src := svc.Sources().GetString(songSource); src != nil {
				if p, ok := src.(source.CoverHeadersProvider); ok {
					if headers := p.CoverHeaders(); len(headers) > 0 {
						return headers
					}
				}
			}
		}
	}
	if strings.EqualFold(strings.TrimSpace(songSource), string(source.Bilibili)) {
		return map[string]string{"Referer": "https://www.bilibili.com/"}
	}
	if u, err := url.Parse(rawURL); err == nil {
		host := strings.ToLower(u.Hostname())
		if host == "hdslb.com" || strings.HasSuffix(host, ".hdslb.com") ||
			host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com") {
			return map[string]string{"Referer": "https://www.bilibili.com/"}
		}
	}
	return nil
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (d *Daemon) handleFeatureInvalidation(kind string) {
	if d.events == nil {
		return
	}
	switch kind {
	case "library.changed":
		d.events.Append(control.EventLibraryChanged, map[string]any{"action": "updated"})
	case "auth.changed":
		d.events.Append(control.EventAuthChanged, map[string]any{"action": "updated"})
	case "lyrics.changed":
		d.events.Append(control.EventLyricsChanged, map[string]any{"action": "updated"})
	case "download.changed":
		d.events.Append(control.EventDownloadChanged, map[string]any{"action": "updated"})
	case "sync.changed":
		d.events.Append(control.EventSyncChanged, map[string]any{"action": "updated"})
	case "settings.changed":
		d.syncPreferenceChanges()
		d.events.Append(control.EventSettingsChanged, map[string]any{"action": "updated"})
	case "all.changed":
		d.events.Append(control.EventLibraryChanged, map[string]any{"action": "updated"})
		d.events.Append(control.EventAuthChanged, map[string]any{"action": "updated"})
		d.events.Append(control.EventLyricsChanged, map[string]any{"action": "updated"})
		d.events.Append(control.EventDownloadChanged, map[string]any{"action": "updated"})
		d.events.Append(control.EventSyncChanged, map[string]any{"action": "updated"})
		d.events.Append(control.EventSettingsChanged, map[string]any{"action": "updated"})
	}
}

func (d *Daemon) syncPreferenceChanges() {
	if d.session == nil {
		return
	}
	svc := d.session.Service()
	if svc == nil {
		return
	}
	prefs := svc.Preferences()
	d.mu.Lock()
	prevLF := d.localFirst
	prevDN := d.desktopNotifications
	prevNS := d.notifySound
	prevNPB := d.notifyPetBubble
	prevNMC := d.notifyMusicCard
	d.localFirst = prefs.LocalFirst
	d.desktopNotifications = prefs.DesktopNotifications
	d.notifySound = prefs.NotifySound
	d.notifyPetBubble = prefs.NotifyPetBubble
	d.notifyMusicCard = prefs.NotifyMusicCard
	d.mu.Unlock()

	if d.events == nil {
		return
	}
	changes := make(map[string]any)
	if prevLF != prefs.LocalFirst {
		changes["local_first"] = prefs.LocalFirst
	}
	if prevDN != prefs.DesktopNotifications {
		changes["desktop_notifications"] = prefs.DesktopNotifications
	}
	if prevNS != prefs.NotifySound {
		changes["notify_sound"] = prefs.NotifySound
	}
	if prevNPB != prefs.NotifyPetBubble {
		changes["notify_pet_bubble"] = prefs.NotifyPetBubble
	}
	if prevNMC != prefs.NotifyMusicCard {
		changes["notify_music_card"] = prefs.NotifyMusicCard
	}
	if len(changes) > 0 {
		d.events.Append(control.EventPlaybackSettings, map[string]any{
			"changes": changes,
		})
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
		_ = d.restartAndBroadcast(ctx)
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

func (d *Daemon) restartAndBroadcast(ctx context.Context) error {
	before := d.session.Snapshot()
	if err := d.session.Restart(ctx); err != nil {
		return err
	}
	after := d.session.Snapshot()
	if d.events != nil {
		d.events.Append(control.EventPlaybackSeeked, map[string]any{
			"track":                rpcSongInfoPtr(after.Player.Current),
			"previous_position_ms": before.Player.Position.Milliseconds(),
			"position_ms":          int64(0),
			"duration_ms":          after.Player.Duration.Milliseconds(),
			"state":                publicPlaybackState(after.Player.PlaybackState),
		})
	}
	d.publishExternal(after, false)
	return nil
}

func toSysMediaSnapshot(st player.State) sysmedia.Snapshot {
	artwork := ""
	if st.Current != nil {
		artwork = st.Current.Cover
	}
	return toSysMediaSnapshotWithArtwork(st, artwork)
}

func toSysMediaSnapshotWithArtwork(st player.State, artwork string) sysmedia.Snapshot {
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
		snap.Artwork = artwork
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
	prevSpeed := normalizedSpeed(prev.Speed)
	nextSpeed := normalizedSpeed(next.Speed)
	if prevSpeed != nextSpeed {
		changes["speed"] = nextSpeed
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
