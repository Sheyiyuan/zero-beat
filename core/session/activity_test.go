package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestActivityRealPlayedDurationSeekCoalesceReplayAndRepeatOne(t *testing.T) {
	ctx := context.Background()
	eng := newFakeEngine()
	src := newFakeSource()
	baseTime := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

	s := openTestSession(t, eng, src, func(o *OpenOptions) {
		o.Now = func() time.Time { return baseTime }
		o.Client = "tui"
		o.DeviceID = "dev-test"
	})

	a := testSong("a", "Song A")
	a.Artist = "Artist A"
	if _, err := s.Play(ctx, PlayInput{Song: &a, QueueIndex: -1, Origin: "search"}); err != nil {
		t.Fatal(err)
	}
	load1 := waitLoad(t, eng, 1)

	// 缓冲期间推进 4 秒，不应计入真实播放时长。
	advanceTestClock(t, s, 4*time.Second)

	// 引擎真正开始出声。
	eng.emit(EngineEvent{PlaybackID: load1.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s, media.StatePlaying)

	// 出声 10 秒。
	advanceTestClock(t, s, 10*time.Second)
	setFakePos(eng, 10*time.Second)

	// 暂停 30 秒，暂停时长绝不计入真实出声时长。
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	advanceTestClock(t, s, 30*time.Second)

	// 继续播放 5 秒。
	if err := s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	advanceTestClock(t, s, 5*time.Second)
	setFakePos(eng, 15*time.Second)

	// 400ms 内连续 Seek 3 次：应合并为 1 条 seek 事件（from=15000, to=75000），且跳跃的 60 秒不计入 played_ms。
	if err := s.SeekMS(ctx, 30000); err != nil {
		t.Fatal(err)
	}
	advanceTestClock(t, s, 100*time.Millisecond)
	setFakePos(eng, 30*time.Second)
	if err := s.SeekMS(ctx, 50000); err != nil {
		t.Fatal(err)
	}
	advanceTestClock(t, s, 100*time.Millisecond)
	setFakePos(eng, 50*time.Second)
	if err := s.SeekMS(ctx, 75000); err != nil {
		t.Fatal(err)
	}
	setFakePos(eng, 75*time.Second)

	// 推进 2 秒，然后重播一次，再播 3 秒。
	advanceTestClock(t, s, 2*time.Second)
	if err := s.Restart(ctx); err != nil {
		t.Fatal(err)
	}
	advanceTestClock(t, s, 3*time.Second)

	// 切换到单曲循环，验证 switched_repeat_one=true，并验证自然播完后开启新 play_id。
	if err := s.SetMode(ctx, player.ModeLoopOne); err != nil {
		t.Fatal(err)
	}
	// 音质切换与睡眠定时。
	if err := s.Features().PlaybackSetting(ctx, "quality", float64(source.QualityLossless)); err != nil {
		t.Fatal(err)
	}
	if err := s.Features().PlaybackSetting(ctx, "sleep", 15); err != nil {
		t.Fatal(err)
	}

	// 第 1 遍自然播完 → 触发单曲循环自动起播第 2 遍（新 play_id）。
	eng.emit(EngineEvent{PlaybackID: load1.id, Seq: 2, Type: media.EventEnded, State: media.StateEnded})
	load2 := waitLoad(t, eng, 2)
	eng.emit(EngineEvent{PlaybackID: load2.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s, media.StatePlaying)
	advanceTestClock(t, s, 2*time.Second)

	// 显式停止第 2 遍。
	if err := s.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	runs, err := s.Features().HistoryRecent(ctx, 10, 0, false)
	if err != nil {
		t.Fatalf("HistoryRecent: %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("want 2 play_runs (loop_one creates new play_id), got %d: %+v", len(runs), runs)
	}
	if runs[0].PlayID == runs[1].PlayID {
		t.Fatalf("loop_one should allocate distinct play_id: %s", runs[0].PlayID)
	}

	first := runs[1] // 较早的第 1 遍
	// 真实出声时长 = 10s + 5s + 0.1s + 0.1s + 2s + 3s = 20200ms（扣除了 4s 缓冲、30s 暂停、60s seek 跳跃）。
	if first.PlayedMS != 20200 {
		t.Fatalf("want played_ms=20200, got %d", first.PlayedMS)
	}
	if first.PauseCount != 1 || first.ReplayCount != 1 || first.SeekCount != 1 || !first.SwitchedRepeatOne || first.EndReason != "completed" {
		t.Fatalf("first run metrics mismatch: %+v", first)
	}

	second := runs[0]
	if second.EndReason != "stopped" || second.PlayedMS != 2000 {
		t.Fatalf("second run mismatch: %+v", second)
	}

	// 检查合并后的 seek 事件只有 1 条且 from_ms=15000, to_ms=75000。
	seeks, err := s.Features().HistoryEvents(ctx, store.ActivityQuery{PlayID: first.PlayID, EventType: string(app.EventSeek)})
	if err != nil {
		t.Fatal(err)
	}
	if len(seeks) != 1 {
		t.Fatalf("want 1 coalesced seek event, got %d: %+v", len(seeks), seeks)
	}
	var seekPayload map[string]float64
	if err := json.Unmarshal([]byte(seeks[0].Payload), &seekPayload); err != nil {
		t.Fatal(err)
	}
	if seekPayload["from_ms"] != 15000 || seekPayload["to_ms"] != 75000 {
		t.Fatalf("coalesced seek payload mismatch: %+v", seekPayload)
	}

	stats, err := s.Features().HistoryStats(ctx, 0, 0, 5)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ByEventType[string(app.EventQualityChange)] != 1 ||
		stats.ByEventType[string(app.EventSleepTimerSet)] != 1 ||
		stats.ByEventType[string(app.EventModeChange)] != 1 ||
		stats.ByEventType[string(app.EventReplay)] != 1 ||
		stats.RepeatOneSwitches != 1 {
		t.Fatalf("stats missing expected events: %+v", stats)
	}
}

func TestActivityQueueSkipFailAndLibrarySignals(t *testing.T) {
	ctx := context.Background()
	eng := newFakeEngine()
	src := newFakeSource()
	s := openTestSession(t, eng, src)

	a := testSong("a", "Track A")
	b := testSong("b", "Track B")
	c := testSong("c", "Track C")

	if _, err := s.Play(ctx, PlayInput{Queue: []store.Song{a, b}, QueueIndex: 0, Origin: "playlist"}); err != nil {
		t.Fatal(err)
	}
	load1 := waitLoad(t, eng, 1)
	eng.emit(EngineEvent{PlaybackID: load1.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s, media.StatePlaying)

	// 下一首（track_skip next）
	if _, err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	load2 := waitLoad(t, eng, 2)
	// 播放失败（play_failed，注意先让后续重试的解析失败以进入终态 StateFailed）
	src.mu.Lock()
	src.failN = 100
	src.mu.Unlock()
	eng.emit(EngineEvent{PlaybackID: load2.id, Seq: 1, Type: media.EventFailed, State: media.StateFailed, Err: context.DeadlineExceeded})
	waitState(t, s, media.StateFailed)

	// 队列增删移清
	if _, err := s.Enqueue(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertNext(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveAt(ctx, 2, -1); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAt(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearUpcoming(ctx); err != nil {
		t.Fatal(err)
	}

	// 曲库偏好信号：加歌单、隐藏/取消隐藏、歌名别名、片段编辑
	pl, err := s.Service().CreatePlaylist("喜欢")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Service().AddSongToPlaylist(pl.ID, a); err != nil {
		t.Fatal(err)
	}
	if err := s.Service().SetPlaylistSongHidden(ctx, pl.ID, a, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Service().SetPlaylistSongHidden(ctx, pl.ID, a, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Service().SaveCustomTitle(store.NormalizeSong(a).ID, "别名 A"); err != nil {
		t.Fatal(err)
	}
	if err := s.Service().SaveClip(store.NormalizeSong(a).ID, store.Clip{StartMS: 1000, EndMS: 5000}); err != nil {
		t.Fatal(err)
	}

	stats, err := s.Features().HistoryStats(ctx, 0, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	wantTypes := []app.ActivityEventType{
		app.EventSessionStart,
		app.EventPlayStart,
		app.EventTrackSkip,
		app.EventPlayFailed,
		app.EventQueueAdd,
		app.EventQueueReorder,
		app.EventQueueRemove,
		app.EventQueueClear,
		app.EventPlaylistAdd,
		app.EventSongHide,
		app.EventSongUnhide,
		app.EventAliasSet,
		app.EventClipEdit,
	}
	for _, et := range wantTypes {
		if stats.ByEventType[string(et)] < 1 {
			t.Fatalf("missing event type %s in stats: %+v", et, stats.ByEventType)
		}
	}
}

func TestActivityPauseExitAndRestartResume(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	lock := false
	t1 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

	// 会话 1：起播 -> 播 8 秒 -> 暂停 -> 正常 Close。
	eng1 := newFakeEngine()
	src1 := newFakeSource()
	s1, err := Open(ctx, OpenOptions{
		DataDir: dir,
		Lock:    &lock,
		Engine:  eng1,
		Sources: source.NewRegistry(src1),
		Now:     func() time.Time { return t1 },
	})
	if err != nil {
		t.Fatal(err)
	}
	song := testSong("p1", "Paused Song")
	if _, err := s1.Play(ctx, PlayInput{Song: &song, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}
	load1 := waitLoad(t, eng1, 1)
	eng1.emit(EngineEvent{PlaybackID: load1.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s1, media.StatePlaying)
	advanceTestClock(t, s1, 8*time.Second)
	setFakePos(eng1, 8*time.Second)
	if err := s1.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s1.Close(); err != nil {
		t.Fatal(err)
	}

	// 会话 2：10 分钟后重启，自动恢复队列并续播同一首歌。
	t2 := t1.Add(10*time.Minute + 8*time.Second)
	eng2 := newFakeEngine()
	src2 := newFakeSource()
	s2, err := Open(ctx, OpenOptions{
		DataDir: dir,
		Lock:    &lock,
		Engine:  eng2,
		Sources: source.NewRegistry(src2),
		Now:     func() time.Time { return t2 },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	// 恢复后按 Resume 继续播放同一首歌。
	if err := s2.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	load2 := waitLoad(t, eng2, 1)
	eng2.emit(EngineEvent{PlaybackID: load2.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s2, media.StatePlaying)

	restores, err := s2.Features().HistoryEvents(ctx, store.ActivityQuery{EventType: string(app.EventSessionRestore)})
	if err != nil || len(restores) != 1 {
		t.Fatalf("want 1 session_restore, got %d err=%v", len(restores), err)
	}
	var restorePayload map[string]any
	if err := json.Unmarshal([]byte(restores[0].Payload), &restorePayload); err != nil {
		t.Fatal(err)
	}
	if after, _ := restorePayload["after_restart"].(bool); !after {
		t.Fatalf("session_restore should mark after_restart=true: %+v", restorePayload)
	}
	if gap, _ := restorePayload["paused_gap_ms"].(float64); gap < float64((10 * time.Minute).Milliseconds()) {
		t.Fatalf("unexpected paused_gap_ms: %v", gap)
	}

	runs, err := s2.Features().HistoryRecent(ctx, 10, 0, false)
	if err != nil || len(runs) != 2 {
		t.Fatalf("want 2 runs, got %d err=%v", len(runs), err)
	}
	if !runs[0].AfterRestart || runs[0].Origin != "resume" {
		t.Fatalf("resumed run after restart should mark AfterRestart=true & origin=resume: %+v", runs[0])
	}
}

func TestActivityHardExitAutoLogsInterrupted(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "zero-beat.db")

	// 模拟进程在播放中硬退出（未调 Close，clean_shutdown=0 且 state="playing"）。
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	hbTime := time.Date(2026, 12, 22, 14, 0, 0, 0, time.UTC)
	rec := app.NewActivityRecorder(st, "dev-hard", "daemon")
	rec.SetClock(func() time.Time { return hbTime })
	rec.SetHeartbeatInterval(time.Millisecond)
	if err := rec.StartSession(); err != nil {
		t.Fatal(err)
	}
	song := testSong("crash-1", "Crash Song")
	playID := rec.StartPlay(song, "local-1", "playlist", 0, 180000)
	rec.MarkPlaying(0, 180000)
	hbLater := hbTime.Add(12 * time.Second)
	rec.SetClock(func() time.Time { return hbLater })
	rec.Heartbeat(12000)
	rec.Flush()
	// 故意只关闭后台 worker 与 DB，不调用 StopSession()，完整复现进程被 SIGKILL 的磁盘状态！
	rec.Close()
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// 新会话启动：应自动检测到硬退出，补录 session_interrupted 并结算 play_runs 为 interrupted。
	lock := false
	s2, err := Open(ctx, OpenOptions{
		DataDir: dir,
		Lock:    &lock,
		Engine:  newFakeEngine(),
		Sources: source.NewRegistry(newFakeSource()),
		Now:     func() time.Time { return hbLater.Add(5 * time.Minute) },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()

	interrupted, err := s2.Features().HistoryEvents(ctx, store.ActivityQuery{EventType: string(app.EventSessionInterrupted)})
	if err != nil || len(interrupted) != 1 {
		t.Fatalf("want 1 session_interrupted event, got %d err=%v", len(interrupted), err)
	}
	if interrupted[0].PlayID != playID || interrupted[0].TS != hbLater.UnixMilli() {
		t.Fatalf("session_interrupted metadata mismatch: %+v", interrupted[0])
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(interrupted[0].Payload), &payload); err != nil {
		t.Fatal(err)
	}
	if payload["reason"] != "hard_exit" {
		t.Fatalf("want reason=hard_exit, got %+v", payload)
	}

	runs, err := s2.Features().HistoryRecent(ctx, 10, 0, false)
	if err != nil || len(runs) != 1 {
		t.Fatalf("want 1 play_run, got %d err=%v", len(runs), err)
	}
	if runs[0].PlayID != playID || runs[0].EndReason != "interrupted" || runs[0].PlayedMS != 12000 {
		t.Fatalf("interrupted play_run mismatch: %+v", runs[0])
	}
}

func setFakePos(eng *fakeEngine, d time.Duration) {
	eng.mu.Lock()
	eng.position = d
	eng.mu.Unlock()
}
