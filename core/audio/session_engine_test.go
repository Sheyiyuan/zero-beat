package audio

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
)

type fakeBackend struct {
	mu                sync.Mutex
	state             State
	stream            Stream
	position          time.Duration
	volume            float64
	compDB            float64
	autoGain          bool
	autoGainSupported bool
	speed             float64
	tag               string
	hook              func(tag string, ev Event)
	playCtx           context.Context
	loadErr           error
	seekErr           error
	closed            bool

	volCalls   []float64
	compCalls  []float64
	autoCalls  []bool
	speedCalls []float64
}

func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		state:             StateIdle,
		volume:            0.8,
		speed:             1.0,
		autoGainSupported: true,
	}
}

func (f *fakeBackend) setEventHook(fn func(tag string, ev Event)) {
	f.mu.Lock()
	f.hook = fn
	f.mu.Unlock()
}

func (f *fakeBackend) emit(tag string, ev Event) {
	f.mu.Lock()
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(tag, ev)
	}
}

func (f *fakeBackend) playAtTagged(ctx context.Context, tag string, s Stream, at time.Duration, playWhenReady bool) error {
	f.mu.Lock()
	if f.loadErr != nil {
		err := f.loadErr
		f.mu.Unlock()
		return err
	}
	at = s.ClampPosition(at, false)
	f.tag = tag
	f.stream = s
	f.position = at
	f.playCtx = ctx
	state := StatePaused
	if playWhenReady {
		state = StatePlaying
	}
	f.state = state
	hook := f.hook
	f.mu.Unlock()

	if hook != nil {
		hook(tag, Event{Type: EventStateChanged, State: state})
	}
	return nil
}

func (f *fakeBackend) Pause() {
	f.mu.Lock()
	if f.state != StatePlaying {
		f.mu.Unlock()
		return
	}
	f.state = StatePaused
	tag := f.tag
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(tag, Event{Type: EventStateChanged, State: StatePaused})
	}
}

func (f *fakeBackend) Resume() {
	f.mu.Lock()
	if f.state != StatePaused {
		f.mu.Unlock()
		return
	}
	f.state = StatePlaying
	tag := f.tag
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(tag, Event{Type: EventStateChanged, State: StatePlaying})
	}
}

func (f *fakeBackend) Stop() {
	f.mu.Lock()
	tag := f.tag
	f.tag = ""
	f.state = StateIdle
	f.stream = Stream{}
	f.position = 0
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(tag, Event{Type: EventStateChanged, State: StateIdle})
	}
}

func (f *fakeBackend) Seek(ctx context.Context, pos time.Duration) error {
	f.mu.Lock()
	if f.seekErr != nil {
		err := f.seekErr
		f.mu.Unlock()
		return err
	}
	pos = f.stream.ClampPosition(pos, true)
	f.position = pos
	f.playCtx = ctx
	state := f.state
	tag := f.tag
	hook := f.hook
	f.mu.Unlock()
	if hook != nil {
		hook(tag, Event{Type: EventStateChanged, State: state})
	}
	return nil
}

func (f *fakeBackend) SetVolume(v float64) {
	f.mu.Lock()
	f.volume = v
	f.volCalls = append(f.volCalls, v)
	f.mu.Unlock()
}

func (f *fakeBackend) SetCompensationDB(db float64) {
	f.mu.Lock()
	f.compDB = db
	f.compCalls = append(f.compCalls, db)
	f.mu.Unlock()
}

func (f *fakeBackend) SetAutoGain(enabled bool) {
	f.mu.Lock()
	f.autoGain = enabled && f.autoGainSupported
	f.autoCalls = append(f.autoCalls, enabled)
	f.mu.Unlock()
}

func (f *fakeBackend) AutoGainSupported() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autoGainSupported
}

func (f *fakeBackend) setSpeed(ctx context.Context, speed float64) error {
	f.mu.Lock()
	f.speed = speed
	f.playCtx = ctx
	f.speedCalls = append(f.speedCalls, speed)
	f.mu.Unlock()
	return nil
}

func (f *fakeBackend) setSpeedOnly(speed float64) {
	f.mu.Lock()
	f.speed = speed
	f.speedCalls = append(f.speedCalls, speed)
	f.mu.Unlock()
}

func (f *fakeBackend) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.position
}

func (f *fakeBackend) Duration() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Duration(f.stream.DurationMS) * time.Millisecond
}

func (f *fakeBackend) State() State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeBackend) CurrentStream() Stream {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stream
}

func (f *fakeBackend) Close() error {
	f.mu.Lock()
	f.closed = true
	f.state = StateIdle
	f.mu.Unlock()
	return nil
}

func mustRecvEvent(t *testing.T, ch <-chan session.EngineEvent) session.EngineEvent {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if !ok {
			t.Fatal("事件通道意外关闭")
		}
		return ev
	case <-time.After(time.Second):
		t.Fatal("等待引擎事件超时")
		return session.EngineEvent{}
	}
}

func assertNoEvent(t *testing.T, ch <-chan session.EngineEvent) {
	t.Helper()
	select {
	case ev, ok := <-ch:
		if ok {
			t.Fatalf("不应收到事件，实际收到: %+v", ev)
		}
	default:
	}
}

func TestSessionEngineLoadPlayIntentAndDetachedContext(t *testing.T) {
	fb := newFakeBackend()
	se := newSessionEngine(fb)
	defer se.Close()

	loadCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	stream := media.Stream{
		URL:         "http://example.com/a.flac",
		DurationMS:  180000,
		ClipStartMS: 10000,
		ClipEndMS:   60000,
	}
	if err := se.Load(loadCtx, "pb-1", stream, 0, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatalf("Load 失败: %v", err)
	}
	// 模拟 session/adapter.go 在 Load 返回后立即 cancel RPC 上下文。
	cancel()
	if fb.playCtx.Err() != nil {
		t.Fatalf("Load 返回后取消调用方 ctx 不应取消后台播放 ctx: %v", fb.playCtx.Err())
	}

	ev := mustRecvEvent(t, se.Events())
	if ev.PlaybackID != "pb-1" || ev.Seq != 1 || ev.Type != media.EventStateChanged || ev.State != media.StatePlaying {
		t.Fatalf("首个事件不符: %+v", ev)
	}
	if ev.Position != 10*time.Second || ev.Duration != 180*time.Second {
		t.Fatalf("片段起点与时长不符: pos=%v dur=%v", ev.Position, ev.Duration)
	}

	// PlayWhenReady=false 应直接进入 Paused，避免先出声再暂停。
	if err := se.Load(context.Background(), "pb-2", stream, 20*time.Second, session.PlayIntent{PlayWhenReady: false}); err != nil {
		t.Fatalf("暂停意图 Load 失败: %v", err)
	}
	ev = mustRecvEvent(t, se.Events())
	if ev.PlaybackID != "pb-2" || ev.Seq != 1 || ev.State != media.StatePaused || ev.Position != 20*time.Second {
		t.Fatalf("暂停意图事件不符: %+v", ev)
	}
	if se.State() != media.StatePaused {
		t.Fatalf("State = %v，期望 Paused", se.State())
	}
}

func TestSessionEngineStalePlaybackRejected(t *testing.T) {
	fb := newFakeBackend()
	se := newSessionEngine(fb)
	defer se.Close()

	stream := media.Stream{URL: "http://example.com/a.mp3", DurationMS: 120000}
	if err := se.Load(context.Background(), "pb-1", stream, 0, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatal(err)
	}
	_ = mustRecvEvent(t, se.Events())

	if err := se.Load(context.Background(), "pb-2", stream, 5*time.Second, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatal(err)
	}
	_ = mustRecvEvent(t, se.Events())

	ctx := context.Background()
	if err := se.Pause(ctx, "pb-1"); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 Pause 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.Resume(ctx, "pb-1"); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 Resume 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.Seek(ctx, "pb-1", 30*time.Second); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 Seek 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.Stop(ctx, "pb-1"); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 Stop 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.SetVolume(ctx, "pb-1", 0.1); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 SetVolume 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.SetCompensationDB(ctx, "pb-1", -6); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 SetCompensationDB 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.SetAutoGain(ctx, "pb-1", true); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 SetAutoGain 应返回 ErrStalePlayback，实际 %v", err)
	}
	if err := se.SetSpeed(ctx, "pb-1", 1.5); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 SetSpeed 应返回 ErrStalePlayback，实际 %v", err)
	}

	// 新曲目不应受过期命令影响。
	if se.State() != media.StatePlaying || se.Position() != 5*time.Second {
		t.Fatalf("过期命令污染了当前曲目: state=%v pos=%v", se.State(), se.Position())
	}
	assertNoEvent(t, se.Events())
}

func TestSessionEngineCachesControlsBeforeLoad(t *testing.T) {
	fb := newFakeBackend()
	se := newSessionEngine(fb)
	defer se.Close()

	ctx := context.Background()
	if err := se.SetVolume(ctx, "", 0.35); err != nil {
		t.Fatalf("尚无代次时 SetVolume 应成功: %v", err)
	}
	if err := se.SetCompensationDB(ctx, "", 4.5); err != nil {
		t.Fatalf("尚无代次时 SetCompensationDB 应成功: %v", err)
	}
	if err := se.SetAutoGain(ctx, "", true); err != nil {
		t.Fatalf("尚无代次时 SetAutoGain 应成功: %v", err)
	}
	if err := se.SetSpeed(ctx, "", 1.5); err != nil {
		t.Fatalf("尚无代次时 SetSpeed 应成功: %v", err)
	}
	if len(fb.volCalls) != 0 || len(fb.compCalls) != 0 || len(fb.autoCalls) != 0 || len(fb.speedCalls) != 0 {
		t.Fatalf("尚无代次时不应提前下发到底层: vol=%v comp=%v auto=%v speed=%v", fb.volCalls, fb.compCalls, fb.autoCalls, fb.speedCalls)
	}

	stream := media.Stream{URL: "http://example.com/a.mp3", DurationMS: 60000}
	if err := se.Load(ctx, "pb-1", stream, 0, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatal(err)
	}
	_ = mustRecvEvent(t, se.Events())

	if fb.volume != 0.35 || fb.compDB != 4.5 || !fb.autoGain || fb.speed != 1.5 {
		t.Fatalf("Load 时未应用缓存参数: vol=%v comp=%v auto=%v speed=%v", fb.volume, fb.compDB, fb.autoGain, fb.speed)
	}

	// 活跃代次时实时生效，包括静音（0）和边界夹断。
	if err := se.SetVolume(ctx, "pb-1", 0); err != nil {
		t.Fatal(err)
	}
	if err := se.SetCompensationDB(ctx, "pb-1", 99); err != nil {
		t.Fatal(err)
	}
	if err := se.SetAutoGain(ctx, "pb-1", false); err != nil {
		t.Fatal(err)
	}
	if err := se.SetSpeed(ctx, "pb-1", 3.5); err != nil {
		t.Fatal(err)
	}
	if fb.volume != 0 || fb.compDB != 12 || fb.autoGain || fb.speed != 2.0 {
		t.Fatalf("活跃代次参数更新不符: vol=%v comp=%v auto=%v speed=%v", fb.volume, fb.compDB, fb.autoGain, fb.speed)
	}
}

func TestSessionEngineEventSeqLateDropAndTerminal(t *testing.T) {
	fb := newFakeBackend()
	se := newSessionEngine(fb)
	defer se.Close()

	ctx := context.Background()
	stream := media.Stream{URL: "http://example.com/a.mp3", DurationMS: 60000}
	if err := se.Load(ctx, "pb-1", stream, 0, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatal(err)
	}
	ev1 := mustRecvEvent(t, se.Events())
	if ev1.Seq != 1 || ev1.State != media.StatePlaying {
		t.Fatalf("ev1 = %+v", ev1)
	}

	if err := se.Pause(ctx, "pb-1"); err != nil {
		t.Fatal(err)
	}
	ev2 := mustRecvEvent(t, se.Events())
	if ev2.PlaybackID != "pb-1" || ev2.Seq != 2 || ev2.State != media.StatePaused {
		t.Fatalf("ev2 = %+v", ev2)
	}

	seekCtx, cancel := context.WithCancel(ctx)
	if err := se.Seek(seekCtx, "pb-1", 25*time.Second); err != nil {
		t.Fatal(err)
	}
	cancel()
	if fb.playCtx.Err() != nil {
		t.Fatalf("Seek 返回后取消调用方 ctx 不应取消后台播放 ctx: %v", fb.playCtx.Err())
	}
	ev3 := mustRecvEvent(t, se.Events())
	if ev3.PlaybackID != "pb-1" || ev3.Seq != 3 || ev3.State != media.StatePaused || ev3.Position != 25*time.Second {
		t.Fatalf("ev3 = %+v", ev3)
	}

	if err := se.Resume(ctx, "pb-1"); err != nil {
		t.Fatal(err)
	}
	ev4 := mustRecvEvent(t, se.Events())
	if ev4.PlaybackID != "pb-1" || ev4.Seq != 4 || ev4.State != media.StatePlaying {
		t.Fatalf("ev4 = %+v", ev4)
	}

	// 旧代次迟到事件不得改写成 pb-1。
	fb.emit("pb-0", Event{Type: EventEnded, State: StateEnded})
	assertNoEvent(t, se.Events())

	// 终态事件发出后，同代次后续事件不再转发。
	fb.emit("pb-1", Event{Type: EventEnded, State: StateEnded})
	ev5 := mustRecvEvent(t, se.Events())
	if ev5.PlaybackID != "pb-1" || ev5.Seq != 5 || ev5.Type != media.EventEnded {
		t.Fatalf("ev5 = %+v", ev5)
	}
	fb.emit("pb-1", Event{Type: EventFailed, State: StateFailed, Err: errors.New("late")})
	assertNoEvent(t, se.Events())
}

func TestSessionEngineNilBackendAndCloseIdempotent(t *testing.T) {
	se := NewSessionEngine(nil)
	if se.AutoGainSupported() || se.State() != media.StateIdle || se.Position() != 0 || se.Duration() != 0 {
		t.Fatal("nil 底层引擎应返回安全零值")
	}
	if err := se.Load(context.Background(), "pb-1", media.Stream{URL: "http://x"}, 0, session.PlayIntent{PlayWhenReady: true}); err == nil {
		t.Fatal("nil 底层引擎 Load 应返回错误")
	}
	if err := se.Close(); err != nil {
		t.Fatalf("首次 Close 失败: %v", err)
	}
	if err := se.Close(); err != nil {
		t.Fatalf("重复 Close 应安全: %v", err)
	}
}
