package daemon

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/notify"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	notifyTimeout   = 3 * time.Second
	notifyQueueSize = 16
	notifyAppIcon   = "zero-beat"
	notifyCategory  = "x-gnome.music"
	trackExpireMS   = 4000
	errorExpireMS   = 5000
)

type notifyJobKind uint8

const (
	notifyJobTrack notifyJobKind = iota + 1
	notifyJobTrackCover
	notifyJobError
)

type notifyJob struct {
	kind      notifyJobKind
	song      store.Song
	hasSong   bool
	imagePath string
	notice    string
}

func notifyDisabledByEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("ZERO_NOTIFY"))) {
	case "0", "false", "off", "no":
		return true
	default:
		return false
	}
}

func (d *Daemon) desktopNotificationsEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.desktopNotifications
}

func (d *Daemon) notifySoundEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.notifySound
}

func (d *Daemon) notifyMusicCardEnabled() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.notifyMusicCard
}

func (d *Daemon) startNotifyWorker() {
	if d.notifier == nil {
		return
	}
	d.notifyCh = make(chan notifyJob, notifyQueueSize)
	d.notifyWG.Add(1)
	go func() {
		defer d.notifyWG.Done()
		for {
			select {
			case <-d.ctx.Done():
				return
			case job := <-d.notifyCh:
				d.processNotifyJob(job)
			}
		}
	}()
}

func (d *Daemon) enqueueNotify(job notifyJob) {
	if d.closed.Load() || d.notifier == nil || d.notifyCh == nil {
		return
	}
	select {
	case d.notifyCh <- job:
	default:
		// 通知队列满（如 D-Bus 守护进程卡顿）时丢弃以避免阻塞状态同步。
	}
}

func (d *Daemon) maybeNotifySnapshot(prev, next session.Snapshot) {
	if d.notifier == nil || !d.desktopNotificationsEnabled() {
		return
	}
	prevTrackID := songIDOf(prev.Player.Current)
	nextTrackID := songIDOf(next.Player.Current)

	if prevTrackID != nextTrackID && next.Player.Current != nil &&
		next.Player.PlaybackState != media.StateIdle &&
		next.Player.PlaybackState != media.StateFailed {
		song := *next.Player.Current
		imagePath := d.resolveNotificationCover(&song)
		d.enqueueNotify(notifyJob{
			kind:      notifyJobTrack,
			song:      song,
			hasSong:   true,
			imagePath: imagePath,
		})
	}

	if prev.Player.PlaybackState != media.StateFailed && next.Player.PlaybackState == media.StateFailed {
		job := notifyJob{
			kind:   notifyJobError,
			notice: strings.TrimSpace(next.Notice),
		}
		if next.Player.Current != nil {
			job.song = *next.Player.Current
			job.hasSong = true
		}
		d.enqueueNotify(job)
	}
}

func (d *Daemon) notifyCoverReady(song store.Song, localPath string) {
	if d.notifier == nil || !d.desktopNotificationsEnabled() || localPath == "" {
		return
	}
	d.enqueueNotify(notifyJob{
		kind:      notifyJobTrackCover,
		song:      song,
		hasSong:   true,
		imagePath: localPath,
	})
}

func (d *Daemon) processNotifyJob(job notifyJob) {
	if d.closed.Load() || d.notifier == nil || !d.desktopNotificationsEnabled() {
		return
	}
	baseCtx := d.ctx
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(baseCtx, notifyTimeout)
	defer cancel()

	suppressSound := !d.notifySoundEnabled()
	d.mu.Lock()
	nowFn := d.notifyNow
	d.mu.Unlock()
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	switch job.kind {
	case notifyJobTrack:
		// 仅在上一条切歌通知仍在展示窗口内（< trackExpireMS）时复用 ReplacesID，避免快切堆叠；
		// 超过过期时间后清零，防止 KDE Plasma 6 对已过期 ID 静默抑制重新弹窗。
		var replacesID uint32
		if d.lastTrackNotifyID != 0 && !d.lastTrackNotifyAt.IsZero() &&
			now.Sub(d.lastTrackNotifyAt) < time.Duration(trackExpireMS)*time.Millisecond {
			replacesID = d.lastTrackNotifyID
		}
		msg := buildTrackNotifyMessage(job.song, job.imagePath, replacesID, suppressSound)
		id, err := d.notifier.Notify(ctx, msg)
		if err != nil {
			d.lastTrackNotifySongID = ""
			d.lastTrackNotifyID = 0
			d.lastTrackNotifyAt = time.Time{}
			return
		}
		if id != 0 {
			d.lastTrackNotifyID = id
		}
		d.lastTrackNotifyAt = now
		d.lastTrackNotifySongID = job.song.ID

	case notifyJobTrackCover:
		if d.lastTrackNotifyID == 0 || d.lastTrackNotifySongID != job.song.ID || job.imagePath == "" {
			return
		}
		if !d.lastTrackNotifyAt.IsZero() && now.Sub(d.lastTrackNotifyAt) >= time.Duration(trackExpireMS)*time.Millisecond {
			return
		}
		if d.session != nil {
			cur := d.session.Snapshot().Player.Current
			if cur == nil || songIDOf(cur) != job.song.ID {
				return
			}
		}
		msg := buildTrackNotifyMessage(job.song, job.imagePath, d.lastTrackNotifyID, suppressSound)
		id, err := d.notifier.Notify(ctx, msg)
		if err == nil && id != 0 {
			d.lastTrackNotifyID = id
			d.lastTrackNotifyAt = now
		}

	case notifyJobError:
		summary := "播放失败"
		if job.hasSong {
			if title := strings.TrimSpace(job.song.DisplayTitle()); title != "" {
				summary = "播放失败 · " + title
			}
		}
		body := strings.TrimSpace(job.notice)
		if body == "" {
			body = "无法播放当前曲目"
		}
		var errReplacesID uint32
		if d.lastErrorNotifyID != 0 && !d.lastErrorNotifyAt.IsZero() &&
			now.Sub(d.lastErrorNotifyAt) < time.Duration(errorExpireMS)*time.Millisecond {
			errReplacesID = d.lastErrorNotifyID
		}
		msg := notify.Message{
			Summary:       summary,
			Body:          body,
			AppIcon:       notifyAppIcon,
			ReplacesID:    errReplacesID,
			ExpireMS:      errorExpireMS,
			SuppressSound: suppressSound,
			Urgency:       notify.UrgencyNormal,
		}
		id, err := d.notifier.Notify(ctx, msg)
		if err == nil && id != 0 {
			d.lastErrorNotifyID = id
			d.lastErrorNotifyAt = now
		}
	}
}

func buildTrackNotifyMessage(song store.Song, imagePath string, replacesID uint32, suppressSound bool) notify.Message {
	return notify.Message{
		Summary:       song.DisplayTitle(),
		Body:          formatTrackNotifyBody(song),
		AppIcon:       notifyAppIcon,
		ImagePath:     imagePath,
		Category:      notifyCategory,
		ReplacesID:    replacesID,
		ExpireMS:      trackExpireMS,
		Transient:     true,
		SuppressSound: suppressSound,
		// 使用 Normal 优先级：KDE Plasma 默认屏蔽 Low 优先级弹窗，叠加 transient 后会完全不可见；
		// 通过 Transient + SuppressSound + ReplacesID 保持轻量、静音且不污染通知历史。
		Urgency: notify.UrgencyNormal,
	}
}

func formatTrackNotifyBody(song store.Song) string {
	artist := strings.TrimSpace(song.Artist)
	album := strings.TrimSpace(song.Album)
	switch {
	case artist != "" && album != "":
		return artist + " · " + album
	case artist != "":
		return artist
	case album != "":
		return album
	default:
		return ""
	}
}
