package audio

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	// SampleRate is the mono PCM sample rate captured from PulseAudio/PipeWire monitor.
	SampleRate = 16000
	// ChunkSamples is 20ms of audio at 16 kHz.
	ChunkSamples = 320
	// ChunkBytes is 320 samples * 2 bytes (s16le).
	ChunkBytes = ChunkSamples * 2
)

// AnalysisResult holds the real-time energy metrics computed from one 20ms PCM chunk.
type AnalysisResult struct {
	Energy       float64 // Smoothed perceptual energy in [0, 1]
	RMS          float64 // Raw chunk RMS in [0, 1]
	LowEnergy    float64 // Low-band (40-160 Hz) RMS
	HighEnergy   float64 // High-band (>3 kHz) RMS
	OnsetFlux    float64 // Half-wave low-band onset flux
	Beat         bool    // True when a rhythmic drum onset triggers
	BeatStrength float64 // Normalized strength in [0, 1] when Beat is true
}

// biquad is a lightweight Direct Form II Transposed 2nd-order IIR filter.
type biquad struct {
	b0, b1, b2 float64
	a1, a2     float64
	z1, z2     float64
}

func newBandpassBiquad(fs, f0, q float64) biquad {
	w0 := 2.0 * math.Pi * f0 / fs
	alpha := math.Sin(w0) / (2.0 * q)
	cosW0 := math.Cos(w0)
	a0 := 1.0 + alpha
	return biquad{
		b0: alpha / a0,
		b1: 0,
		b2: -alpha / a0,
		a1: (-2.0 * cosW0) / a0,
		a2: (1.0 - alpha) / a0,
	}
}

func (f *biquad) process(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

// DSPAnalyzer extracts smoothed perceptual energy [0, 1] and drum beat onsets from 16 kHz mono PCM.
type DSPAnalyzer struct {
	lowBP      biquad  // 40-160 Hz bandpass centered around 95 Hz
	hpAlpha    float64 // >3 kHz 1st-order high-pass coefficient
	hpPrevX    float64
	hpPrevY    float64
	refRMS     float64 // Volume-invariant AGC running RMS reference
	refInit    bool
	prevLow    float64 // Previous AGC-normalized low-band RMS
	lowEnv     float64 // Peak-hold normalized low-band punch envelope
	highEnv    float64 // Peak-hold normalized high-band brightness envelope
	peakEnv    float64 // Peak-hold normalized overall RMS envelope (for crest factor)
	fluxAvg    float64
	beatRate   float64 // Smoothed onset rate indicator
	smoothE    float64
	cooldownMs float64
}

// NewDSPAnalyzer constructs a real-time DSP analyzer tuned for 16 kHz mono audio.
func NewDSPAnalyzer() *DSPAnalyzer {
	// 1st-order RC high-pass at 3000 Hz: alpha = 1 / (1 + 2*pi*fc/fs)
	fc := 3000.0
	rc := 1.0 / (2.0 * math.Pi * fc)
	dt := 1.0 / float64(SampleRate)
	hpAlpha := rc / (rc + dt)

	return &DSPAnalyzer{
		lowBP:   newBandpassBiquad(float64(SampleRate), 95.0, 0.8),
		hpAlpha: hpAlpha,
		refRMS:  0.02,
		smoothE: 0.45,
	}
}

// ProcessPCM16 analyzes a 20ms s16le mono PCM chunk and returns updated energy and beat detection.
func (a *DSPAnalyzer) ProcessPCM16(samples []int16) AnalysisResult {
	if len(samples) == 0 {
		return AnalysisResult{Energy: a.smoothE}
	}
	var sumSq, lowSq, highSq float64
	inv := 1.0 / 32768.0
	for _, s := range samples {
		x := float64(s) * inv
		sumSq += x * x

		lo := a.lowBP.process(x)
		lowSq += lo * lo

		hi := a.hpAlpha * (a.hpPrevY + x - a.hpPrevX)
		a.hpPrevX = x
		a.hpPrevY = hi
		highSq += hi * hi
	}
	n := float64(len(samples))
	rms := math.Sqrt(sumSq / n)
	lowRMS := math.Sqrt(lowSq / n)
	highRMS := math.Sqrt(highSq / n)

	chunkMs := n * 1000.0 / float64(SampleRate)

	// Volume-invariant Automatic Gain Control (AGC):
	// Tracks running average RMS (balanced 0.9s attack / 2.8s release so transient drum kicks
	// don't peak-clamp the reference upward) so playing at 10% app volume produces the same
	// beat onset & spectral energy as 100% volume.
	if rms > 0.0005 {
		if !a.refInit {
			a.refRMS = math.Max(0.0012, rms)
			a.refInit = true
		} else {
			tc := 2800.0
			if rms > a.refRMS {
				tc = 900.0
			}
			agAlpha := 1.0 - math.Exp(-chunkMs/tc)
			a.refRMS += (rms - a.refRMS) * agAlpha
			if a.refRMS < 0.0012 {
				a.refRMS = 0.0012
			}
		}
	}

	gain := 0.18 / math.Max(a.refRMS, 0.0012)
	if gain < 0.5 {
		gain = 0.5
	} else if gain > 45.0 {
		gain = 45.0
	}

	nRMS := rms * gain
	nLow := lowRMS * gain
	nHigh := highRMS * gain

	// Half-wave AGC-normalized low-band onset flux
	flux := nLow - a.prevLow
	if flux < 0 {
		flux = 0
	}
	a.prevLow = nLow
	a.fluxAvg = a.fluxAvg*0.90 + flux*0.10

	// Beat onset detector with 190ms refractory cooldown for dense DJ/rock tempos (up to ~160+ BPM)
	if a.cooldownMs > 0 {
		a.cooldownMs -= chunkMs
	}
	beat := false
	beatStrength := 0.0
	thresh := math.Max(0.012, a.fluxAvg*1.75)
	if rms >= 0.0004 && flux > thresh && nLow > 0.022 && a.cooldownMs <= 0 {
		beat = true
		beatStrength = clamp01((flux-thresh)/0.09 + 0.50)
		a.cooldownMs = 190.0
	}

	// Peak-hold envelopes for transient drum punch, hi-hat shimmer, and crest across inter-beat gaps (~650ms hold)
	envDecay := math.Exp(-chunkMs / 650.0)
	a.lowEnv = math.Max(nLow, a.lowEnv*envDecay)
	a.highEnv = math.Max(nHigh, a.highEnv*envDecay)
	a.peakEnv = math.Max(nRMS, a.peakEnv*envDecay)

	// Track rhythmic beat density (decays over ~1.6s, boosts on detected drum hits)
	decay := math.Exp(-chunkMs / 1600.0)
	a.beatRate *= decay
	if beat {
		a.beatRate = math.Min(1.5, a.beatRate+0.55*beatStrength)
	}

	// Combine scale-invariant rhythm density, low-band punch, high-band shimmer, and dynamic crest
	// so soft steady ballads stay <0.30 at any volume while dense DJ/rock drums hit >=0.75 at 10% or 100% volume.
	rhythmNorm := clamp01(a.beatRate)
	lowNorm := clamp01((a.lowEnv - 0.055) / 0.14)
	highNorm := clamp01((a.highEnv - 0.030) / 0.065)
	crestNorm := clamp01((a.peakEnv/0.18 - 1.08) / 0.65)

	rawEnergy := 0.12 + 0.88*(0.38*rhythmNorm+0.30*lowNorm+0.18*highNorm+0.14*crestNorm)
	if rms < 0.0004 {
		rawEnergy = 0.08
	}
	rawEnergy = clamp01(rawEnergy)

	// Asymmetric smoothing: responsive attack, gentle release
	alpha := 0.06
	if rawEnergy > a.smoothE {
		alpha = 0.14
	}
	a.smoothE += (rawEnergy - a.smoothE) * alpha

	return AnalysisResult{
		Energy:       a.smoothE,
		RMS:          rms,
		LowEnergy:    nLow,
		HighEnergy:   nHigh,
		OnsetFlux:    flux,
		Beat:         beat,
		BeatStrength: beatStrength,
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

var defaultMonitorBackoffs = []time.Duration{
	500 * time.Millisecond,
	1500 * time.Millisecond,
	3 * time.Second,
	5 * time.Second,
}

// Monitor manages an optional `parec` child process capturing system playback audio
// from `<default_sink>.monitor` ONLY while active. Stops and reaps `parec` immediately when inactive,
// and self-heals across PipeWire restarts or default sink switches while active.
type Monitor struct {
	mu        sync.Mutex
	cbMu      sync.Mutex
	active    bool
	gen       uint64
	cancel    context.CancelFunc
	done      chan struct{}
	onEnergy  func(energy float64, ok bool)
	onBeat    func(strength float64)
	sourceFn  func(context.Context) (string, error)
	captureFn func(context.Context, string, uint64) bool
	backoffs  []time.Duration
}

// NewMonitor creates a PulseAudio/PipeWire real-time audio energy monitor.
func NewMonitor(onEnergy func(energy float64, ok bool), onBeat func(strength float64)) *Monitor {
	return &Monitor{
		onEnergy: onEnergy,
		onBeat:   onBeat,
	}
}

func (m *Monitor) emitEnergy(gen uint64, energy float64, ok bool) {
	if m.onEnergy == nil {
		return
	}
	m.cbMu.Lock()
	defer m.cbMu.Unlock()
	m.mu.Lock()
	current := m.gen == gen
	m.mu.Unlock()
	if !current {
		return
	}
	m.onEnergy(energy, ok)
}

func (m *Monitor) emitBeat(gen uint64, strength float64) {
	if m.onBeat == nil {
		return
	}
	m.cbMu.Lock()
	defer m.cbMu.Unlock()
	m.mu.Lock()
	current := m.gen == gen
	m.mu.Unlock()
	if !current {
		return
	}
	m.onBeat(strength)
}

// SetActive starts or immediately stops the `parec` capture subprocess.
func (m *Monitor) SetActive(active bool) {
	m.mu.Lock()
	if m.active == active {
		m.mu.Unlock()
		return
	}
	if !active {
		m.gen++
		stopGen := m.gen
		cancel := m.cancel
		done := m.done
		m.active = false
		m.cancel = nil
		m.done = nil
		m.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		m.emitEnergy(stopGen, 0, false)
		return
	}

	m.gen++
	gen := m.gen
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.active = true
	m.cancel = cancel
	m.done = done
	m.mu.Unlock()

	go m.run(ctx, done, gen)
}

// Close stops any active capture process and waits for clean exit.
func (m *Monitor) Close() {
	m.SetActive(false)
}

func (m *Monitor) run(ctx context.Context, done chan struct{}, gen uint64) {
	defer close(done)

	sourceFn := m.sourceFn
	if sourceFn == nil {
		sourceFn = defaultMonitorSource
	}
	captureFn := m.captureFn
	if captureFn == nil {
		captureFn = m.captureParec
	}
	backoffs := m.backoffs
	if len(backoffs) == 0 {
		backoffs = defaultMonitorBackoffs
	}

	attempt := 0
	for ctx.Err() == nil {
		sink, err := sourceFn(ctx)
		if err == nil {
			if gotAudio := captureFn(ctx, sink, gen); gotAudio {
				attempt = 0
			}
		}
		if ctx.Err() != nil {
			return
		}
		m.emitEnergy(gen, 0, false)

		delay := backoffs[attempt]
		if attempt < len(backoffs)-1 {
			attempt++
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (m *Monitor) captureParec(ctx context.Context, sink string, gen uint64) bool {
	cmd := exec.CommandContext(ctx, "parec",
		"--format=s16le",
		"--rate=16000",
		"--channels=1",
		"--latency-msec=20",
		"-d", sink,
	)
	cmd.WaitDelay = 500 * time.Millisecond
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return false
	}
	if err := cmd.Start(); err != nil {
		return false
	}
	defer func() {
		if ctx.Err() == nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()

	analyzer := NewDSPAnalyzer()
	buf := make([]byte, ChunkBytes)
	samples := make([]int16, ChunkSamples)
	lastEmit := time.Time{}
	gotAudio := false

	for {
		if ctx.Err() != nil {
			return gotAudio
		}
		if _, err := io.ReadFull(stdout, buf); err != nil {
			return gotAudio
		}
		gotAudio = true
		for i := 0; i < ChunkSamples; i++ {
			samples[i] = int16(binary.LittleEndian.Uint16(buf[i*2 : i*2+2]))
		}
		res := analyzer.ProcessPCM16(samples)
		now := time.Now()
		if lastEmit.IsZero() || now.Sub(lastEmit) >= 40*time.Millisecond {
			lastEmit = now
			m.emitEnergy(gen, res.Energy, true)
		}
		if res.Beat {
			m.emitBeat(gen, res.BeatStrength)
		}
	}
}

func defaultMonitorSource(ctx context.Context) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(pctx, "pactl", "get-default-sink").Output()
	if err != nil {
		return "", err
	}
	sink := strings.TrimSpace(string(out))
	if sink == "" {
		return "", io.EOF
	}
	return sink + ".monitor", nil
}
