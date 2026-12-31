package session

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type durationFakeSource struct {
	*fakeSource
	durations map[string]time.Duration
	expires   time.Time
	mu        sync.Mutex
	calls     []string
}

func newDurationFakeSource(id source.ID, durations map[string]time.Duration, expires time.Time) *durationFakeSource {
	base := newFakeSource()
	base.id = id
	return &durationFakeSource{
		fakeSource: base,
		durations:  durations,
		expires:    expires,
	}
}

func (f *durationFakeSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	f.mu.Lock()
	f.calls = append(f.calls, ref.ExternalID)
	dur := f.durations[ref.ExternalID]
	if dur <= 0 {
		dur = 180 * time.Second
	}
	expires := f.expires
	f.mu.Unlock()
	return source.Resolved{
		Track: source.Track{
			Source: ref.Source, ExternalID: ref.ExternalID, Page: ref.Page,
			Title: ref.ExternalID, Duration: int(dur.Seconds()),
		},
		Stream: source.Stream{
			URL:       "mem://" + string(ref.Source) + "/" + ref.ExternalID,
			Duration:  dur,
			ExpiresAt: expires,
		},
	}, nil
}

func waitResolvesDone(t *testing.T, s *Session, n uint64) {
	t.Helper()
	waitFor(t, 2*time.Second, func() bool {
		return s.resolvesDone.Load() >= n
	})
}

func waitEventsSeen(t *testing.T, s *Session, n uint64) {
	t.Helper()
	waitFor(t, 2*time.Second, func() bool {
		return s.eventsSeen.Load() >= n
	})
}

func TestShouldRememberProgress(t *testing.T) {
	podcast := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "program:42", Duration: 180})
	shortMusic := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "12345", Duration: 240})
	longBili := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1long", Duration: 900})
	unknownDur := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1meta0", Duration: 0})

	if !ShouldRememberProgress(podcast, 180_000, store.Clip{}) {
		t.Fatal("网易云播客（不足 10 分钟）应启用进度记忆")
	}
	if ShouldRememberProgress(podcast, 180_000, store.Clip{StartMS: 10_000}) {
		t.Fatal("启用片段裁剪时不应记住进度")
	}
	if ShouldRememberProgress(shortMusic, 240_000, store.Clip{}) {
		t.Fatal("普通短音乐不应启用进度记忆")
	}
	if !ShouldRememberProgress(longBili, 900_000, store.Clip{}) {
		t.Fatal(">=10 分钟长音频应启用进度记忆")
	}
	if !ShouldRememberProgress(longBili, 0, store.Clip{}) {
		t.Fatal("durationMS=0 但 song.Duration>=600s 应启用进度记忆")
	}
	if !ShouldRememberProgress(unknownDur, 10*60*1000, store.Clip{}) {
		t.Fatal("durationMS 达到 10 分钟阈值应启用进度记忆")
	}
	if ShouldRememberProgress(unknownDur, 9*60*1000, store.Clip{}) {
		t.Fatal("小于 10 分钟的非播客曲目不应启用进度记忆")
	}
}

func TestSessionSpeedPersistClampAndReResolveOnExpiry(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	eng := newFakeEngine()
	src := newDurationFakeSource(
		"netease",
		map[string]time.Duration{"100": 200 * time.Second},
		base.Add(2*time.Minute), // 5 分钟内临期
	)
	s, err := Open(context.Background(), OpenOptions{
		DataDir: dir,
		Now:     func() time.Time { return base },
		Engine:  eng,
		Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}

	if got := s.Snapshot().Player.Speed; got != 1.0 {
		t.Fatalf("默认倍速应为 1.0，实际 %v", got)
	}
	if err := s.SetSpeed(context.Background(), 1.5); err != nil {
		t.Fatalf("SetSpeed(1.5) 失败: %v", err)
	}
	if got := s.Snapshot().Player.Speed; got != 1.5 {
		t.Fatalf("快照倍速 = %v，期望 1.5", got)
	}
	if eng.speed != 1.5 {
		t.Fatalf("引擎未收到倍速 1.5，实际 %v", eng.speed)
	}

	// 越界夹断到 [0.5, 2.0]，通过 Features.PlaybackSetting 也能设置。
	if err := s.Features().PlaybackSetting(context.Background(), "speed", 3.5); err != nil {
		t.Fatalf("PlaybackSetting(speed=3.5) 失败: %v", err)
	}
	if got := s.Snapshot().Player.Speed; got != 2.0 {
		t.Fatalf("高越界应夹断为 2.0，实际 %v", got)
	}
	if err := s.SetSpeed(context.Background(), 0.2); err != nil {
		t.Fatalf("SetSpeed(0.2) 失败: %v", err)
	}
	if got := s.Snapshot().Player.Speed; got != 0.5 {
		t.Fatalf("低越界应夹断为 0.5，实际 %v", got)
	}

	// 临期流变更倍速时应自动在当前进度重解析。
	song := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "100", Title: "Song", Duration: 200})
	if _, err := s.Play(context.Background(), PlayInput{Song: &song, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 1)
	id1 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id1, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 42 * time.Second})
	waitEventsSeen(t, s, 1)

	if err := s.SetSpeed(context.Background(), 1.25); err != nil {
		t.Fatalf("临期流 SetSpeed 失败: %v", err)
	}
	waitResolvesDone(t, s, 2)
	loads := eng.snapshotLoads()
	if len(loads) != 2 {
		t.Fatalf("临期流改倍速应触发重新解析 Load，实际 loads=%d", len(loads))
	}
	if loads[1].at != 42*time.Second || !loads[1].ready {
		t.Fatalf("重解析 Load 参数不符: at=%v ready=%v", loads[1].at, loads[1].ready)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// 重启会话后应自动恢复持久化的倍速 1.25 并应用到引擎。
	eng2 := newFakeEngine()
	s2, err := Open(context.Background(), OpenOptions{
		DataDir: dir,
		Engine:  eng2,
		Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if got := s2.Snapshot().Player.Speed; got != 1.25 {
		t.Fatalf("重开会话应恢复倍速 1.25，实际 %v", got)
	}
	if eng2.speed != 1.25 {
		t.Fatalf("重开会话应向引擎下发倍速 1.25，实际 %v", eng2.speed)
	}
}

func TestSessionPodcastAndLongAudioProgressResumeAndNotice(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	eng := newFakeEngine()
	neteaseSrc := newDurationFakeSource(
		"netease",
		map[string]time.Duration{
			"program:77": 300 * time.Second, // 5 分钟播客（<10m 也应记忆）
			"music:1":    200 * time.Second, // 普通音乐（不应记忆）
		},
		base.Add(time.Hour),
	)
	biliSrc := newDurationFakeSource(
		"bilibili",
		map[string]time.Duration{
			"BV1long": 900 * time.Second, // 15 分钟长音频（>=10m 应记忆）
		},
		base.Add(time.Hour),
	)
	s, err := Open(context.Background(), OpenOptions{
		DataDir: dir,
		Now:     func() time.Time { return base },
		Engine:  eng,
		Sources: source.NewRegistry(neteaseSrc, biliSrc),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	podcast := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "program:77", Title: "播客节目", Duration: 300})
	shortSong := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "music:1", Title: "普通歌曲", Duration: 200})
	longVideo := store.NormalizeSong(store.Song{Source: "bilibili", RemoteID: "BV1long", Title: "长音频", Duration: 900})

	// 1. 播客播到 125s 后暂停 -> 应保存进度 125_000ms。
	if _, err := s.Play(context.Background(), PlayInput{Song: &podcast, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 1)
	id1 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id1, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 125 * time.Second})
	waitEventsSeen(t, s, 1)
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	prog, ok, err := s.Store().GetPlaybackProgress(podcast.ID)
	if err != nil || !ok || prog.PositionMS != 125_000 {
		t.Fatalf("暂停播客后应保存 125000ms，实际 ok=%v prog=%+v err=%v", ok, prog, err)
	}

	// 2. 切到普通音乐并播到 60s 后暂停 -> 普通音乐不应写进度记忆。
	if _, err := s.Play(context.Background(), PlayInput{Song: &shortSong, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 2)
	id2 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id2, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 60 * time.Second})
	waitEventsSeen(t, s, 2)
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Store().GetPlaybackProgress(shortSong.ID); err != nil || ok {
		t.Fatalf("普通短音乐不应保存续播进度: ok=%v err=%v", ok, err)
	}

	// 3. 重新点播播客（StartAt=0）-> 应自动从 125s 起播，且进入 StatePlaying 后保留“已从 02:05 继续播放”提示！
	if _, err := s.Play(context.Background(), PlayInput{Song: &podcast, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 3)
	loads := eng.snapshotLoads()
	if got := loads[len(loads)-1].at; got != 125*time.Second {
		t.Fatalf("播客重新点播应自动续播 125s，实际 %v", got)
	}
	id3 := s.Snapshot().PlaybackID
	// 即使中间触发了 slowNotice，进入 StatePlaying 后也应被替换成续播提示。
	advanceTestClock(t, s, 6*time.Second)
	eng.emit(EngineEvent{PlaybackID: id3, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 125 * time.Second})
	waitEventsSeen(t, s, 3)
	snap := s.Snapshot()
	if snap.Notice != "已从 02:05 继续播放" || snap.NoticeLevel != "info" {
		t.Fatalf("reachedReady 后应展示续播提示，实际 notice=%q level=%q", snap.Notice, snap.NoticeLevel)
	}

	// 4. 播客快播完（剩余 <= 15s 或 >= 95%）暂停时应清除进度。
	eng.mu.Lock()
	eng.position = 290 * time.Second // 剩余 10s
	eng.mu.Unlock()
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.Store().GetPlaybackProgress(podcast.ID); err != nil || ok {
		t.Fatalf("接近尾声暂停应清除进度: ok=%v err=%v", ok, err)
	}

	// 5. 长音频（15m）通过 5s tick 节流保存进度，自然播完后无条件清除。
	if _, err := s.Play(context.Background(), PlayInput{Song: &longVideo, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 4)
	id4 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id4, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 300 * time.Second})
	waitEventsSeen(t, s, 4)
	advanceTestClock(t, s, 6*time.Second)
	// 用同步 call 确保 onTick 已执行完。
	if err := s.call(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	prog, ok, err = s.Store().GetPlaybackProgress(longVideo.ID)
	if err != nil || !ok || prog.PositionMS != 300_000 {
		t.Fatalf("长音频播放中 tick 应保存 300000ms，实际 ok=%v prog=%+v err=%v", ok, prog, err)
	}

	// 自然播完后清除。
	eng.emit(EngineEvent{PlaybackID: id4, Seq: 2, Type: media.EventEnded, State: media.StateEnded})
	waitEventsSeen(t, s, 5)
	if _, ok, err := s.Store().GetPlaybackProgress(longVideo.ID); err != nil || ok {
		t.Fatalf("自然播完后应无条件清除进度: ok=%v err=%v", ok, err)
	}

	// 6. Restart 无条件清除进度并从 0 起播。
	if err := s.Store().SavePlaybackProgress(longVideo.ID, 400_000, 900_000); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Play(context.Background(), PlayInput{Song: &longVideo, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	// 自然播完可能触发自动切歌，累计解析次数包含该请求。等待本次点播实际加载。
	waitFor(t, 2*time.Second, func() bool { return s.Snapshot().PlaybackID != "" })
	id5 := s.Snapshot().PlaybackID
	loads = eng.snapshotLoads()
	if got := loads[len(loads)-1].at; got != 400*time.Second {
		t.Fatalf("长音频重新点播应自动续播 400s，实际 %v", got)
	}
	eng.emit(EngineEvent{PlaybackID: id5, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 400 * time.Second})
	waitEventsSeen(t, s, 6)
	if err := s.Restart(context.Background()); err != nil {
		t.Fatalf("Restart 失败: %v", err)
	}
	if _, ok, err := s.Store().GetPlaybackProgress(longVideo.ID); err != nil || ok {
		t.Fatalf("Restart 后应清除保存进度: ok=%v err=%v", ok, err)
	}
	if got := s.Snapshot().Player.Position; got != 0 {
		t.Fatalf("Restart 后位置应为 0，实际 %v", got)
	}

	// 7. 片段裁剪激活时跳过续播。
	if err := s.Store().SavePlaybackProgress(longVideo.ID, 200_000, 900_000); err != nil {
		t.Fatal(err)
	}
	if err := s.Store().SetClip(longVideo.ID, store.Clip{StartMS: 10_000, EndMS: 50_000}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Play(context.Background(), PlayInput{Song: &longVideo, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		id := s.Snapshot().PlaybackID
		return id != "" && id != id5
	})
	loads = eng.snapshotLoads()
	if got := loads[len(loads)-1].at; got != 0 {
		t.Fatalf("启用片段裁剪时不应从保存的 200s 续播，实际 at=%v", got)
	}
	id6 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id6, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 10 * time.Second})
	waitEventsSeen(t, s, 7)
	if strings.Contains(s.Snapshot().Notice, "继续播放") {
		t.Fatalf("启用片段裁剪时不应展示续播提示，实际 %q", s.Snapshot().Notice)
	}
}

func TestSessionProgressSyncNotificationLifecycle(t *testing.T) {
	dir := t.TempDir()
	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	eng := newFakeEngine()
	neteaseSrc := newDurationFakeSource(
		"netease",
		map[string]time.Duration{
			"program:88": 600 * time.Second,
			"short:1":    180 * time.Second,
		},
		base.Add(time.Hour),
	)
	localSrc := newDurationFakeSource(
		"local",
		map[string]time.Duration{
			"longlocal": 900 * time.Second,
		},
		base.Add(time.Hour),
	)
	s, err := Open(context.Background(), OpenOptions{
		DataDir: dir,
		Now:     func() time.Time { return base },
		Engine:  eng,
		Sources: source.NewRegistry(neteaseSrc, localSrc),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	var syncNotifications atomic.Int64
	s.features.onProgressSync = func() {
		syncNotifications.Add(1)
	}
	if err := s.SetMode(context.Background(), player.ModeOrdered); err != nil {
		t.Fatal(err)
	}
	featCh, unsub := s.Features().Subscribe()
	defer unsub()

	podcast := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "program:88", Title: "播客", Duration: 600})
	shortSong := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "short:1", Title: "短歌", Duration: 180})
	localLong := store.NormalizeSong(store.Song{Source: "local", RemoteID: "longlocal", Title: "本地长音频", Duration: 900})

	// 1. 播客播放中 5s 定期 tick 写入进度，但不触发同步通知。
	if _, err := s.Play(context.Background(), PlayInput{Song: &podcast, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 1)
	id1 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id1, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 120 * time.Second})
	waitEventsSeen(t, s, 1)
	advanceTestClock(t, s, 6*time.Second)
	if err := s.call(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if prog, ok, err := s.Store().GetPlaybackProgress(podcast.ID); err != nil || !ok || prog.PositionMS != 120_000 {
		t.Fatalf("5s tick 应保存进度: ok=%v prog=%+v err=%v", ok, prog, err)
	}
	if got := syncNotifications.Load(); got != 0 {
		t.Fatalf("5s 定期 tick 不应触发同步通知，实际=%d", got)
	}

	// 2. Pause 生命周期边界应触发同步通知，且不发送 library.changed。
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := syncNotifications.Load(); got != 1 {
		t.Fatalf("Pause 应触发 1 次同步通知，实际=%d", got)
	}
	select {
	case ev := <-featCh:
		if ev == "library.changed" {
			t.Fatal("续播进度同步通知不应触发 library.changed 刷新")
		}
	default:
	}

	// 3. 自然播完清除已有活跃进度 -> 应触发同步通知（墓碑）。
	if err := s.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	eng.emit(EngineEvent{PlaybackID: id1, Seq: 2, Type: media.EventEnded, State: media.StateEnded})
	waitEventsSeen(t, s, 2)
	if got := syncNotifications.Load(); got != 2 {
		t.Fatalf("播完清除活跃进度应触发同步通知，实际=%d", got)
	}

	// 4. 普通短音乐暂停与自然播完均不触发同步通知。
	if _, err := s.Play(context.Background(), PlayInput{Song: &shortSong, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 2)
	id2 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id2, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 60 * time.Second})
	waitEventsSeen(t, s, 3)
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.Resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	eng.emit(EngineEvent{PlaybackID: id2, Seq: 2, Type: media.EventEnded, State: media.StateEnded})
	waitEventsSeen(t, s, 4)
	if got := syncNotifications.Load(); got != 2 {
		t.Fatalf("普通短音乐暂停/播完不应触发同步通知，实际=%d", got)
	}

	// 5. local: 长音频保存与清除均不触发同步通知。
	if _, err := s.Play(context.Background(), PlayInput{Song: &localLong, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 3)
	id3 := s.Snapshot().PlaybackID
	eng.emit(EngineEvent{PlaybackID: id3, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 200 * time.Second})
	waitEventsSeen(t, s, 5)
	if err := s.Pause(context.Background()); err != nil {
		t.Fatal(err)
	}
	if prog, ok, err := s.Store().GetPlaybackProgress(localLong.ID); err != nil || !ok || prog.PositionMS != 200_000 {
		t.Fatalf("local 长音频仍应保存本地进度: ok=%v prog=%+v err=%v", ok, prog, err)
	}
	if err := s.Restart(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := syncNotifications.Load(); got != 2 {
		t.Fatalf("local: 长音频保存/清除不应触发同步通知，实际=%d", got)
	}
}
