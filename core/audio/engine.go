// Package audio 实现播放引擎：ffmpeg 解码 + oto 输出 + 自研增益链。
//
// 选型理由见 docs/adr/0003-audio-decoder-abstraction.md：先用外部解码器把
// 编解码矩阵（AAC-LC / HE-AAC / FLAC / EC-3）全部覆盖，把纯 Go 解码留给后续。
package audio

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"

	"github.com/sheyiyuan/zero-beat/core/audio/dsp"
	"github.com/sheyiyuan/zero-beat/core/media"
)

const (
	sampleRate   = 48000
	channelCount = 2

	// bytesPerSecond 是 s16le 立体声 48kHz 的字节速率。
	bytesPerSecond = sampleRate * channelCount * 2

	eventBuffer = 16

	// loudnormFilter 是自动响度均衡的单遍滤镜：目标 -16 LUFS、真峰值 -1.5 dBTP。
	// 单遍模式不需要预分析整首歌，代价是增益会随节目动态缓慢调整。
	loudnormFilter = "loudnorm=I=-16:TP=-1.5:LRA=11"

	minSpeed     = 0.5
	maxSpeed     = 2.0
	defaultSpeed = 1.0
)

type State = media.State
type EventType = media.EventType
type Event = media.Event

const (
	StateIdle         = media.StateIdle
	StateBuffering    = media.StateBuffering
	StatePlaying      = media.StatePlaying
	StatePaused       = media.StatePaused
	StateEnded        = media.StateEnded
	StateFailed       = media.StateFailed
	EventStateChanged = media.EventStateChanged
	EventEnded        = media.EventEnded
	EventFailed       = media.EventFailed
)

// Engine 是播放引擎。
type Engine struct {
	ctx    *oto.Context
	events chan Event

	ffmpeg string

	mu       sync.Mutex
	state    State
	volume   float64
	compDB   float64
	autoGain bool
	// speed 是用户期望的播放倍速（0.5–2.0），activeSpeed 是当前 ffmpeg 实例实际使用的倍速快照。
	speed       float64
	activeSpeed float64
	// autoGainSupported 表示本机 ffmpeg 提供 loudnorm 滤镜；没有时开关会明确拒绝。
	autoGainSupported bool
	stream            Stream
	cmd               *exec.Cmd
	proxy             *media.HeaderProxy
	player            *oto.Player
	gain              *gainReader
	seekBase          time.Duration
	gen               int
	tag               string
	onEvent           func(tag string, ev Event)
	closed            bool
}

// New 创建引擎并初始化音频设备（PulseAudio / WASAPI / CoreAudio）。
func New() (*Engine, error) {
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      sampleRate,
		ChannelCount:    channelCount,
		Format:          oto.FormatSignedInt16LE,
		BufferSize:      80 * time.Millisecond,
		ApplicationName: "zero-beat",
	})
	if err != nil {
		return nil, fmt.Errorf("audio: 初始化音频设备: %w", err)
	}
	<-ready
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("audio: 音频设备不可用: %w", err)
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("audio: 未找到 ffmpeg，请先安装（Debian/Ubuntu: sudo apt install ffmpeg）")
	}
	return &Engine{
		ctx:               ctx,
		events:            make(chan Event, eventBuffer),
		ffmpeg:            ffmpeg,
		volume:            0.8,
		speed:             defaultSpeed,
		activeSpeed:       defaultSpeed,
		state:             StateIdle,
		autoGainSupported: detectLoudnorm(ffmpeg),
	}, nil
}

// detectLoudnorm 检查 ffmpeg 是否带 loudnorm 滤镜。少数精简构建会裁掉
// libebur128，此时自动响度均衡需要优雅地不可用，而不是每次播放都失败。
func detectLoudnorm(ffmpeg string) bool {
	out, err := exec.Command(ffmpeg, "-hide_banner", "-h", "filter=loudnorm").CombinedOutput()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "loudnorm")
}

// setEventHook 注册带播放代次标签的事件回调，供 SessionEngine 精确绑定事件归属。
func (e *Engine) setEventHook(fn func(tag string, ev Event)) {
	e.mu.Lock()
	e.onEvent = fn
	e.mu.Unlock()
}

// AutoGainSupported 返回本机 ffmpeg 是否支持自动响度均衡。
func (e *Engine) AutoGainSupported() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.autoGainSupported
}

// SetAutoGain 开关自动响度均衡；对正在播放的流要在重启后生效。
func (e *Engine) SetAutoGain(enabled bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.autoGain = enabled && e.autoGainSupported
}

func clampSpeed(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return defaultSpeed
	}
	if v < minSpeed {
		return minSpeed
	}
	if v > maxSpeed {
		return maxSpeed
	}
	return v
}

// setSpeedOnly 只更新缓存倍速而不重启当前 ffmpeg，供 SessionEngine.Load 在切换曲目前应用。
func (e *Engine) setSpeedOnly(speed float64) {
	speed = clampSpeed(speed)
	e.mu.Lock()
	e.speed = speed
	e.mu.Unlock()
}

// SetSpeed 设置播放倍速（0.5–2.0）；播放/暂停/缓冲中会自动从当前位置重启 ffmpeg 应用新倍速。
func (e *Engine) SetSpeed(speed float64) {
	_ = e.setSpeed(context.Background(), speed)
}

func (e *Engine) setSpeed(ctx context.Context, speed float64) error {
	speed = clampSpeed(speed)
	e.mu.Lock()
	cur := e.speed
	if cur <= 0 {
		cur = defaultSpeed
	}
	if math.Abs(cur-speed) <= 1e-4 {
		e.speed = speed
		e.mu.Unlock()
		return nil
	}
	state := e.state
	s := e.stream
	tag := e.tag
	active := (state == StatePlaying || state == StatePaused || state == StateBuffering) && s.URL != ""
	if !active {
		e.speed = speed
		e.mu.Unlock()
		return nil
	}
	pos := e.positionLocked()
	wasPaused := state == StatePaused
	e.speed = speed
	e.mu.Unlock()

	duration := time.Duration(s.DurationMS) * time.Millisecond
	if duration > 0 && pos > duration {
		pos = duration
	}
	pos = s.ClampPosition(pos, true)
	e.stopLocked()
	return e.startLocked(ctx, s, pos, !wasPaused, tag)
}

// Events 返回事件通道。
func (e *Engine) Events() <-chan Event { return e.events }

// State 返回当前状态。
func (e *Engine) State() State {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

// SetVolume 调整用户音量。
func (e *Engine) SetVolume(v float64) {
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	e.mu.Lock()
	e.volume = v
	gain := e.gain
	comp := e.compDB
	vol := e.volume
	e.mu.Unlock()
	if gain != nil {
		gain.setGain(vol * dbToGain(comp))
	}
}

// SetCompensationDB 调整音量补偿（分贝）。
func (e *Engine) SetCompensationDB(db float64) {
	if db < -20 {
		db = -20
	}
	if db > 12 {
		db = 12
	}
	e.mu.Lock()
	e.compDB = db
	gain := e.gain
	vol := e.volume
	e.mu.Unlock()
	if gain != nil {
		gain.setGain(vol * dbToGain(db))
	}
}

func dbToGain(db float64) float64 {
	return dsp.DBToGain(db)
}

// Play 开始播放一个流；会先停掉当前曲目。
func (e *Engine) Play(ctx context.Context, s Stream) error {
	return e.PlayAt(ctx, s, 0)
}

// PlayAt 从指定位置开始播放；用于断点恢复，避免「先起播再 seek」的双重启动。
func (e *Engine) PlayAt(ctx context.Context, s Stream, at time.Duration) error {
	return e.playAtTagged(ctx, "", s, at, true)
}

// playAtTagged 在保留 PlayAt 语义的基础上绑定播放代次标签与出声意图。
func (e *Engine) playAtTagged(ctx context.Context, tag string, s Stream, at time.Duration, playWhenReady bool) error {
	if s.URL == "" {
		return errors.New("audio: 播放地址为空")
	}
	if at < 0 {
		at = 0
	}
	if duration := time.Duration(s.DurationMS) * time.Millisecond; duration > 0 && at > duration {
		at = duration
	}
	at = s.ClampPosition(at, false)
	e.stopLocked()

	e.mu.Lock()
	e.stream = s
	e.seekBase = at
	e.mu.Unlock()

	return e.startLocked(ctx, s, at, playWhenReady, tag)
}

// startLocked 启动 ffmpeg 与播放器；调用方需保证没有正在播放的实例。
func (e *Engine) startLocked(ctx context.Context, s Stream, seek time.Duration, playWhenReady bool, tag string) error {
	streamURL := s.URL
	var proxy *media.HeaderProxy
	if s.Policy != nil || len(s.Headers) > 0 {
		var err error
		if s.Policy != nil {
			proxy, err = media.NewHeaderProxy(s.URL, s.Headers, *s.Policy)
		} else {
			proxy, err = newHeaderProxy(s.URL, s.Headers)
		}
		if err != nil {
			return err
		}
		streamURL = proxy.URL()
	}

	e.mu.Lock()
	autoGain := e.autoGain
	speed := e.speed
	if speed <= 0 {
		speed = defaultSpeed
	}
	speed = clampSpeed(speed)
	e.mu.Unlock()
	args := ffmpegArgs(streamURL, seek, s.ClipEnd(), autoGain, speed)

	cmd := exec.CommandContext(ctx, e.ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		if proxy != nil {
			_ = proxy.Close()
		}
		return fmt.Errorf("audio: 获取解码输出: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		if proxy != nil {
			_ = proxy.Close()
		}
		return fmt.Errorf("audio: 获取解码日志: %w", err)
	}
	if err := cmd.Start(); err != nil {
		if proxy != nil {
			_ = proxy.Close()
		}
		return fmt.Errorf("audio: 启动 ffmpeg: %w", err)
	}

	gain := newGainReader(stdout)
	player := e.ctx.NewPlayer(gain)
	player.SetVolume(1)

	state := StatePaused
	if playWhenReady {
		// 在 ffmpeg 真正输出第一帧 PCM 之前保持 StateBuffering，避免前端在网络建连静音期提前读秒后进度回退。
		state = StateBuffering
	}

	e.mu.Lock()
	e.gen++
	gen := e.gen
	e.cmd = cmd
	e.proxy = proxy
	e.player = player
	e.gain = gain
	e.seekBase = seek
	e.activeSpeed = speed
	e.state = state
	e.tag = tag
	volume := e.volume
	comp := e.compDB
	e.mu.Unlock()

	gain.onFirstRead = func() {
		e.mu.Lock()
		if e.gen != gen || e.state != StateBuffering {
			e.mu.Unlock()
			return
		}
		e.state = StatePlaying
		e.mu.Unlock()
		e.emit(tag, Event{Type: EventStateChanged, State: StatePlaying})
	}

	gain.setGain(volume * dbToGain(comp))
	if playWhenReady {
		player.Play()
	}
	e.emit(tag, Event{Type: EventStateChanged, State: state})

	go e.collectStderr(stderr, gen, tag)
	go e.watch(cmd, player, gen, tag)
	return nil
}

func (e *Engine) collectStderr(r io.Reader, gen int, tag string) {
	scanner := bufio.NewScanner(r)
	var last bytes.Buffer
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		last.Reset()
		last.WriteString(line)
	}
	msg := strings.TrimSpace(last.String())
	if msg == "" {
		return
	}
	e.mu.Lock()
	if e.gen != gen {
		e.mu.Unlock()
		return
	}
	failed := e.state == StatePlaying || e.state == StatePaused || e.state == StateBuffering
	if failed {
		e.state = StateFailed
	}
	e.mu.Unlock()
	if failed {
		e.emit(tag, Event{Type: EventFailed, State: StateFailed, Err: errors.New("audio: " + msg)})
	}
}

// watch 等待 ffmpeg 退出并给出结束/失败事件。
func (e *Engine) watch(cmd *exec.Cmd, player *oto.Player, gen int, tag string) {
	err := cmd.Wait()

	e.mu.Lock()
	if e.gen != gen {
		e.mu.Unlock()
		return // 已经被新的播放替换
	}
	state := e.state
	proxy := e.proxy
	e.proxy = nil
	e.mu.Unlock()
	if proxy != nil {
		_ = proxy.Close()
	}

	// 让 oto 把缓冲里的数据放完。
	time.Sleep(120 * time.Millisecond)
	_ = player.Close()

	if state == StateFailed {
		return // stderr 已报告过
	}
	if err != nil {
		e.mu.Lock()
		if e.gen != gen {
			e.mu.Unlock()
			return
		}
		e.state = StateFailed
		e.mu.Unlock()
		e.emit(tag, Event{Type: EventFailed, State: StateFailed, Err: fmt.Errorf("audio: ffmpeg 退出: %w", err)})
		return
	}

	e.mu.Lock()
	if e.gen != gen {
		e.mu.Unlock()
		return
	}
	e.state = StateEnded
	e.mu.Unlock()
	e.emit(tag, Event{Type: EventEnded, State: StateEnded})
}

// Pause 暂停播放（同时停止读取，避免继续下载）。
func (e *Engine) Pause() {
	e.mu.Lock()
	player := e.player
	tag := e.tag
	if e.state != StatePlaying && e.state != StateBuffering {
		e.mu.Unlock()
		return
	}
	e.state = StatePaused
	e.mu.Unlock()
	if player != nil {
		player.PauseAndStopReading()
	}
	e.emit(tag, Event{Type: EventStateChanged, State: StatePaused})
}

// Resume 恢复播放。
func (e *Engine) Resume() {
	e.mu.Lock()
	player := e.player
	gain := e.gain
	tag := e.tag
	if e.state != StatePaused {
		e.mu.Unlock()
		return
	}
	nextState := StatePlaying
	if gain != nil && gain.BytesRead() == 0 {
		nextState = StateBuffering
	}
	e.state = nextState
	e.mu.Unlock()
	if player != nil {
		player.Play()
	}
	e.emit(tag, Event{Type: EventStateChanged, State: nextState})
}

// Stop 停止播放并释放资源。
func (e *Engine) Stop() {
	e.stopLocked()
	e.mu.Lock()
	tag := e.tag
	e.tag = ""
	e.state = StateIdle
	e.stream = Stream{}
	e.seekBase = 0
	e.mu.Unlock()
	e.emit(tag, Event{Type: EventStateChanged, State: StateIdle})
}

func (e *Engine) stopLocked() {
	e.mu.Lock()
	player := e.player
	cmd := e.cmd
	proxy := e.proxy
	gain := e.gain
	e.player = nil
	e.cmd = nil
	e.proxy = nil
	e.gain = nil
	e.gen++
	e.mu.Unlock()

	if player != nil {
		_ = player.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	if proxy != nil {
		_ = proxy.Close()
	}
	_ = gain
}

// Seek 跳转到指定位置（重启 ffmpeg，定位到目标时间）。
func (e *Engine) Seek(ctx context.Context, pos time.Duration) error {
	if pos < 0 {
		pos = 0
	}
	e.mu.Lock()
	s := e.stream
	duration := time.Duration(s.DurationMS) * time.Millisecond
	wasPaused := e.state == StatePaused
	tag := e.tag
	e.mu.Unlock()
	if s.URL == "" {
		return errors.New("audio: 还没有正在播放的曲目")
	}
	if duration > 0 && pos > duration {
		pos = duration
	}
	pos = s.ClampPosition(pos, true)
	e.stopLocked()
	// 暂停中跳转不应把播放叫起来：seek 只是换起点，播放状态由用户决定。
	return e.startLocked(ctx, s, pos, !wasPaused, tag)
}

// Position 返回当前播放位置（按当前 ffmpeg 实例的倍速折算回源文件时间轴）。
func (e *Engine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.positionLocked()
}

func (e *Engine) positionLocked() time.Duration {
	if e.gain == nil {
		return e.seekBase
	}
	speed := e.activeSpeed
	if speed <= 0 {
		speed = defaultSpeed
	}
	return e.seekBase + time.Duration(float64(e.gain.BytesRead())*speed*float64(time.Second)/float64(bytesPerSecond))
}

// Duration 返回当前曲目总时长。
func (e *Engine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return time.Duration(e.stream.DurationMS) * time.Millisecond
}

// CurrentStream 返回当前流的副本。
func (e *Engine) CurrentStream() Stream {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stream
}

// Close 停止播放并释放设备；可重复调用。
func (e *Engine) Close() error {
	e.stopLocked()
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return nil
	}
	e.closed = true
	e.state = StateIdle
	e.onEvent = nil
	// 持锁关闭，保证 emit 不会向已关闭的 channel 发送而 panic。
	close(e.events)
	e.mu.Unlock()
	return nil
}

func (e *Engine) emit(tag string, ev Event) {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	select {
	case e.events <- ev:
	default:
	}
	hook := e.onEvent
	e.mu.Unlock()
	if hook != nil {
		hook(tag, ev)
	}
}

// ffmpegArgs 拼装解码参数；clipEnd > 0 时用 -t 把输出限制到区间末尾。
// speed 非 1.0 时在滤镜链前端串接 atempo 并按输出时长折算 -t；
// autoGain 打开时接 loudnorm，把曲目响度拉向统一目标。
func ffmpegArgs(streamURL string, seek, clipEnd time.Duration, autoGain bool, speed float64) []string {
	if speed <= 0 {
		speed = defaultSpeed
	}
	speed = clampSpeed(speed)
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
	}
	if seek > 0 {
		args = append(args, "-ss", formatSeconds(seek))
	}
	args = append(args, "-i", streamURL)
	var filters []string
	if math.Abs(speed-defaultSpeed) > 1e-4 {
		filters = append(filters, fmt.Sprintf("atempo=%.2f", speed))
	}
	if autoGain {
		filters = append(filters, loudnormFilter)
	}
	if len(filters) > 0 {
		args = append(args, "-af", strings.Join(filters, ","))
	}
	if clipEnd > seek {
		dur := clipEnd - seek
		if math.Abs(speed-defaultSpeed) > 1e-4 {
			dur = time.Duration(float64(dur) / speed)
		}
		args = append(args, "-t", formatSeconds(dur))
	}
	args = append(args,
		"-vn", "-f", "s16le", "-ac", strconv.Itoa(channelCount), "-ar", strconv.Itoa(sampleRate),
		"pipe:1",
	)
	return args
}

func formatSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', 3, 64)
}
