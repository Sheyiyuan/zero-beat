package audio

import (
	"context"
	"errors"
	"math"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
)

const sessionEventBuffer = 32

var (
	errEngineClosed                   = errors.New("audio: 引擎已关闭")
	errEngineNil                      = errors.New("audio: 未初始化底层音频引擎")
	errEmptyPlaybackID                = errors.New("audio: playbackID 不能为空")
	_                  session.Engine = (*SessionEngine)(nil)
)

// sessionBackend 抽象 *Engine 的能力，便于在无音频设备的环境里单测 SessionEngine。
type sessionBackend interface {
	playAtTagged(ctx context.Context, tag string, s Stream, at time.Duration, playWhenReady bool) error
	Pause()
	Resume()
	Stop()
	Seek(ctx context.Context, pos time.Duration) error
	SetVolume(v float64)
	SetCompensationDB(db float64)
	SetAutoGain(enabled bool)
	AutoGainSupported() bool
	setSpeed(ctx context.Context, speed float64) error
	setSpeedOnly(speed float64)
	Position() time.Duration
	Duration() time.Duration
	State() State
	CurrentStream() Stream
	Close() error
	setEventHook(fn func(tag string, ev Event))
}

// SessionEngine 把 *audio.Engine 适配为 session.Engine，
// 使 session.Session 可以无头直接驱动 ffmpeg + oto 播放。
type SessionEngine struct {
	raw     *Engine
	backend sessionBackend
	events  chan session.EngineEvent

	mu         sync.Mutex
	playbackID string
	seq        uint64
	terminal   bool
	playCancel context.CancelFunc
	closed     bool

	hasVolume   bool
	volume      float64
	hasCompDB   bool
	compDB      float64
	hasAutoGain bool
	autoGain    bool
	hasSpeed    bool
	speed       float64
}

// NewSessionEngine 创建包装 *Engine 的 session.Engine 适配器。
func NewSessionEngine(engine *Engine) *SessionEngine {
	var backend sessionBackend
	if engine != nil {
		backend = engine
	}
	se := newSessionEngine(backend)
	se.raw = engine
	return se
}

func newSessionEngine(backend sessionBackend) *SessionEngine {
	se := &SessionEngine{
		backend: backend,
		events:  make(chan session.EngineEvent, sessionEventBuffer),
		speed:   defaultSpeed,
	}
	if backend != nil {
		backend.setEventHook(se.onBackendEvent)
	}
	return se
}

// Engine 返回被包装的底层 *Engine；由测试假实现构造时返回 nil。
func (s *SessionEngine) Engine() *Engine {
	return s.raw
}

// Load 接受新的播放代次并启动底层解码输出。
// 调用方的 ctx 仅用于检查接受前是否已取消，不绑定到后台 ffmpeg 生命周期。
func (s *SessionEngine) Load(ctx context.Context, playbackID string, stream media.Stream, at time.Duration, intent session.PlayIntent) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if playbackID == "" {
		return errEmptyPlaybackID
	}

	playCtx, playCancel := context.WithCancel(context.Background())

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		playCancel()
		return errEngineClosed
	}
	if s.backend == nil {
		s.mu.Unlock()
		playCancel()
		return errEngineNil
	}
	prevCancel := s.playCancel
	s.playbackID = playbackID
	s.seq = 0
	s.terminal = false
	s.playCancel = playCancel

	hasVol, vol := s.hasVolume, s.volume
	hasComp, comp := s.hasCompDB, s.compDB
	hasAuto, auto := s.hasAutoGain, s.autoGain
	hasSpeed, speed := s.hasSpeed, s.speed
	backend := s.backend
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if hasVol {
		backend.SetVolume(vol)
	}
	if hasComp {
		backend.SetCompensationDB(comp)
	}
	if hasAuto {
		backend.SetAutoGain(auto)
	}
	if hasSpeed {
		backend.setSpeedOnly(speed)
	}

	if err := backend.playAtTagged(playCtx, playbackID, stream, at, intent.PlayWhenReady); err != nil {
		s.mu.Lock()
		if s.playbackID == playbackID {
			s.playbackID = ""
			s.terminal = true
			s.playCancel = nil
		}
		s.mu.Unlock()
		playCancel()
		return err
	}
	return nil
}

// Pause 暂停当前播放代次；过期的 playbackID 返回 session.ErrStalePlayback。
func (s *SessionEngine) Pause(ctx context.Context, playbackID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	backend, err := s.requirePlayback(playbackID)
	if err != nil {
		return err
	}
	backend.Pause()
	return nil
}

// Resume 恢复当前播放代次；过期的 playbackID 返回 session.ErrStalePlayback。
func (s *SessionEngine) Resume(ctx context.Context, playbackID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	backend, err := s.requirePlayback(playbackID)
	if err != nil {
		return err
	}
	backend.Resume()
	return nil
}

// Stop 停止当前播放代次并清空代次绑定；过期的 playbackID 返回 session.ErrStalePlayback。
func (s *SessionEngine) Stop(ctx context.Context, playbackID string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errEngineClosed
	}
	if s.backend == nil {
		s.mu.Unlock()
		return errEngineNil
	}
	if playbackID == "" || playbackID != s.playbackID {
		s.mu.Unlock()
		return session.ErrStalePlayback
	}
	s.playbackID = ""
	s.terminal = true
	cancel := s.playCancel
	s.playCancel = nil
	backend := s.backend
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	backend.Stop()
	return nil
}

// Seek 在当前播放代次内跳转位置；保留同一 playbackID 与单调递增的 Seq。
func (s *SessionEngine) Seek(ctx context.Context, playbackID string, at time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	playCtx, playCancel := context.WithCancel(context.Background())

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		playCancel()
		return errEngineClosed
	}
	if s.backend == nil {
		s.mu.Unlock()
		playCancel()
		return errEngineNil
	}
	if playbackID == "" || playbackID != s.playbackID {
		s.mu.Unlock()
		playCancel()
		return session.ErrStalePlayback
	}
	prevCancel := s.playCancel
	s.playCancel = playCancel
	s.terminal = false
	backend := s.backend
	s.mu.Unlock()

	if prevCancel != nil {
		prevCancel()
	}
	if err := backend.Seek(playCtx, at); err != nil {
		playCancel()
		return err
	}
	return nil
}

// SetVolume 调整音量；尚无播放代次时仅更新缓存，待下次 Load 应用。
func (s *SessionEngine) SetVolume(ctx context.Context, playbackID string, volume float64) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if volume < 0 {
		volume = 0
	}
	if volume > 1 {
		volume = 1
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errEngineClosed
	}
	if playbackID != s.playbackID {
		s.mu.Unlock()
		return session.ErrStalePlayback
	}
	s.volume = volume
	s.hasVolume = true
	active := s.playbackID != "" && s.backend != nil
	backend := s.backend
	s.mu.Unlock()

	if active {
		backend.SetVolume(volume)
	}
	return nil
}

// SetCompensationDB 调整音量补偿（分贝）；尚无播放代次时仅更新缓存，待下次 Load 应用。
func (s *SessionEngine) SetCompensationDB(ctx context.Context, playbackID string, db float64) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if db < -20 {
		db = -20
	}
	if db > 12 {
		db = 12
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errEngineClosed
	}
	if playbackID != s.playbackID {
		s.mu.Unlock()
		return session.ErrStalePlayback
	}
	s.compDB = db
	s.hasCompDB = true
	active := s.playbackID != "" && s.backend != nil
	backend := s.backend
	s.mu.Unlock()

	if active {
		backend.SetCompensationDB(db)
	}
	return nil
}

// SetAutoGain 开关自动响度均衡；尚无播放代次时仅更新缓存，待下次 Load 应用。
func (s *SessionEngine) SetAutoGain(ctx context.Context, playbackID string, on bool) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errEngineClosed
	}
	if playbackID != s.playbackID {
		s.mu.Unlock()
		return session.ErrStalePlayback
	}
	s.autoGain = on
	s.hasAutoGain = true
	active := s.playbackID != "" && s.backend != nil
	backend := s.backend
	s.mu.Unlock()

	if active {
		backend.SetAutoGain(on)
	}
	return nil
}

// AutoGainSupported 返回本机 ffmpeg 是否支持自动响度均衡。
func (s *SessionEngine) AutoGainSupported() bool {
	if s.backend == nil {
		return false
	}
	return s.backend.AutoGainSupported()
}

// SetSpeed 调整播放倍速（0.5–2.0）；尚无播放代次时仅更新缓存，待下次 Load 应用。
func (s *SessionEngine) SetSpeed(ctx context.Context, playbackID string, speed float64) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	speed = clampSpeed(speed)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errEngineClosed
	}
	if playbackID != s.playbackID {
		s.mu.Unlock()
		return session.ErrStalePlayback
	}
	unchanged := s.hasSpeed && math.Abs(s.speed-speed) <= 1e-4
	s.speed = speed
	s.hasSpeed = true
	active := s.playbackID != "" && s.backend != nil
	if !active || unchanged {
		s.mu.Unlock()
		return nil
	}
	playCtx, playCancel := context.WithCancel(context.Background())
	prevCancel := s.playCancel
	s.playCancel = playCancel
	s.terminal = false
	backend := s.backend
	s.mu.Unlock()

	err := backend.setSpeed(playCtx, speed)
	if prevCancel != nil {
		prevCancel()
	}
	if err != nil {
		playCancel()
		return err
	}
	return nil
}

// Position 返回当前播放位置。
func (s *SessionEngine) Position() time.Duration {
	if s.backend == nil {
		return 0
	}
	return s.backend.Position()
}

// Duration 返回当前曲目总时长。
func (s *SessionEngine) Duration() time.Duration {
	if s.backend == nil {
		return 0
	}
	return s.backend.Duration()
}

// State 返回当前播放状态。
func (s *SessionEngine) State() media.State {
	if s.backend == nil {
		return media.StateIdle
	}
	return s.backend.State()
}

// CurrentStream 返回当前播放流。
func (s *SessionEngine) CurrentStream() media.Stream {
	if s.backend == nil {
		return media.Stream{}
	}
	return s.backend.CurrentStream()
}

// Events 返回带播放代次和序号的引擎事件通道。
func (s *SessionEngine) Events() <-chan session.EngineEvent {
	return s.events
}

// Close 停止播放、关闭事件通道并释放底层引擎；可重复调用。
func (s *SessionEngine) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.playbackID = ""
	s.terminal = true
	cancel := s.playCancel
	s.playCancel = nil
	backend := s.backend
	close(s.events)
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if backend != nil {
		backend.setEventHook(nil)
		return backend.Close()
	}
	return nil
}

func (s *SessionEngine) requirePlayback(playbackID string) (sessionBackend, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errEngineClosed
	}
	if s.backend == nil {
		return nil, errEngineNil
	}
	if playbackID == "" || playbackID != s.playbackID {
		return nil, session.ErrStalePlayback
	}
	return s.backend, nil
}

func (s *SessionEngine) onBackendEvent(tag string, ev Event) {
	if tag == "" || s.backend == nil {
		return
	}
	pos := s.backend.Position()
	dur := s.backend.Duration()

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || tag != s.playbackID || s.terminal {
		return
	}
	s.seq++
	out := session.EngineEvent{
		PlaybackID: tag,
		Seq:        s.seq,
		Type:       ev.Type,
		State:      ev.State,
		Position:   pos,
		Duration:   dur,
		Err:        ev.Err,
	}
	if ev.Type == media.EventEnded || ev.Type == media.EventFailed {
		s.terminal = true
	}
	select {
	case s.events <- out:
	default:
	}
}
