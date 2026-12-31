package audio

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func synthChunk(startSample int, fn func(t float64) float64) []int16 {
	out := make([]int16, ChunkSamples)
	for i := 0; i < ChunkSamples; i++ {
		t := float64(startSample+i) / float64(SampleRate)
		v := fn(t)
		if v > 1 {
			v = 1
		} else if v < -1 {
			v = -1
		}
		out[i] = int16(v * 32767)
	}
	return out
}

func TestDSPAnalyzerClassifiesSilenceSoftAndRockDrums(t *testing.T) {
	// 1) Silence
	silence := NewDSPAnalyzer()
	var res AnalysisResult
	for i := 0; i < 80; i++ {
		res = silence.ProcessPCM16(make([]int16, ChunkSamples))
	}
	if res.Energy >= 0.15 || res.Beat {
		t.Fatalf("silence should produce low energy (<0.15) & no beat, got energy=%.3f beat=%v", res.Energy, res.Beat)
	}

	// 2) Soft ballad at BOTH 1.0x and 0.10x volume: smooth 440Hz sine (no drums)
	for _, scale := range []float64{1.0, 0.10} {
		soft := NewDSPAnalyzer()
		for i := 0; i < 120; i++ {
			chunk := synthChunk(i*ChunkSamples, func(sec float64) float64 {
				return scale * 0.22 * math.Sin(2*math.Pi*440*sec)
			})
			res = soft.ProcessPCM16(chunk)
		}
		if res.Energy >= 0.32 {
			t.Fatalf("soft ballad (scale=%.2f) should classify in soft tier (<0.32), got energy=%.3f", scale, res.Energy)
		}
	}

	// 3) Dense rock / DJ drums at BOTH 1.0x and 0.10x (10% app volume!):
	// 132 BPM (~0.454s period) punchy 90Hz kick + crisp 4.5kHz hi-hat + guitar/synth bed
	for _, scale := range []float64{1.0, 0.10} {
		rock := NewDSPAnalyzer()
		beats := 0
		for i := 0; i < 150; i++ { // 3.0 seconds
			chunk := synthChunk(i*ChunkSamples, func(sec float64) float64 {
				beatPos := math.Mod(sec, 0.45)
				kickEnv := math.Exp(-beatPos * 26.0)
				kick := 0.72 * kickEnv * math.Sin(2*math.Pi*90.0*sec)
				hatPos := math.Mod(sec, 0.225)
				hatEnv := math.Exp(-hatPos * 45.0)
				hat := 0.28 * hatEnv * math.Sin(2*math.Pi*4600.0*sec)
				bed := 0.18 * math.Sin(2*math.Pi*220.0*sec)
				return scale * (kick + hat + bed)
			})
			res = rock.ProcessPCM16(chunk)
			if res.Beat {
				beats++
			}
		}
		if res.Energy < 0.70 {
			t.Fatalf("dense rock drums (scale=%.2f) should classify in rock tier (>=0.70), got energy=%.3f", scale, res.Energy)
		}
		if beats < 4 {
			t.Fatalf("dense rock drums (scale=%.2f): expected >=4 detected drum beats over 3s at 132 BPM, got %d", scale, beats)
		}
	}
}

func TestClamp01GuardsNaN(t *testing.T) {
	if got := clamp01(math.NaN()); got != 0 {
		t.Fatalf("clamp01(NaN) = %v, want 0", got)
	}
	if got := clamp01(-0.5); got != 0 {
		t.Fatalf("clamp01(-0.5) = %v, want 0", got)
	}
	if got := clamp01(1.5); got != 1 {
		t.Fatalf("clamp01(1.5) = %v, want 1", got)
	}
}

func TestMonitorSelfHealsAndReResolvesSource(t *testing.T) {
	var (
		mu       sync.Mutex
		events   []bool
		sinks    []string
		attempts atomic.Int32
	)
	healed := make(chan struct{})

	mon := NewMonitor(func(_ float64, ok bool) {
		mu.Lock()
		events = append(events, ok)
		mu.Unlock()
	}, nil)
	mon.backoffs = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}

	mon.sourceFn = func(_ context.Context) (string, error) {
		n := attempts.Add(1)
		switch n {
		case 1:
			return "", errors.New("pipewire restarting")
		case 2:
			return "old-sink.monitor", nil
		default:
			return "bt-headphones.monitor", nil
		}
	}
	mon.captureFn = func(ctx context.Context, sink string, gen uint64) bool {
		mu.Lock()
		sinks = append(sinks, sink)
		mu.Unlock()
		if sink == "old-sink.monitor" {
			// Emit one chunk, then simulate sink disconnect/switch
			mon.emitEnergy(gen, 0.42, true)
			return true
		}
		mon.emitEnergy(gen, 0.85, true)
		select {
		case <-healed:
		default:
			close(healed)
		}
		<-ctx.Done()
		return true
	}

	mon.SetActive(true)
	select {
	case <-healed:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for monitor to self-heal after failure and sink switch")
	}
	mon.Close()

	mu.Lock()
	defer mu.Unlock()
	if len(sinks) < 2 || sinks[0] != "old-sink.monitor" || sinks[1] != "bt-headphones.monitor" {
		t.Fatalf("expected re-resolved sinks [old-sink.monitor, bt-headphones.monitor], got %v", sinks)
	}
	if len(events) == 0 || events[len(events)-1] {
		t.Fatalf("expected final event after Close to be ok=false, got %v", events)
	}
}

func TestMonitorGenerationDropsStaleCallbacks(t *testing.T) {
	var (
		mu      sync.Mutex
		lastOK  bool
		lastVal float64
	)
	mon := NewMonitor(func(energy float64, ok bool) {
		mu.Lock()
		lastVal = energy
		lastOK = ok
		mu.Unlock()
	}, nil)
	mon.backoffs = []time.Duration{5 * time.Millisecond}

	gen1Entered := make(chan struct{})
	releaseGen1 := make(chan struct{})
	gen2Emitted := make(chan struct{})
	var gen1Val atomic.Uint64
	var calls atomic.Int32

	mon.sourceFn = func(_ context.Context) (string, error) { return "sink.monitor", nil }
	mon.captureFn = func(ctx context.Context, _ string, gen uint64) bool {
		if calls.Add(1) == 1 {
			gen1Val.Store(gen)
			close(gen1Entered)
			<-releaseGen1
			// Stale generation tries to emit after a newer generation took over
			mon.emitEnergy(gen, 0, false)
			return false
		}
		mon.emitEnergy(gen, 0.77, true)
		close(gen2Emitted)
		<-ctx.Done()
		return true
	}

	mon.SetActive(true)
	<-gen1Entered

	// Start stopping gen1 in background; while it's waiting for gen1, start gen2!
	stopDone := make(chan struct{})
	go func() {
		mon.SetActive(false)
		close(stopDone)
	}()

	// Wait until SetActive(false) has flipped m.active to false, then immediately re-activate gen2.
	deadline := time.Now().Add(2 * time.Second)
	for {
		mon.mu.Lock()
		inactive := !mon.active
		mon.mu.Unlock()
		if inactive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for SetActive(false) to clear active flag")
		}
		time.Sleep(time.Millisecond)
	}

	mon.SetActive(true)
	select {
	case <-gen2Emitted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for gen2 emission")
	}

	// Now unblock gen1 AND allow SetActive(false) to finish and attempt its trailing emitEnergy(stopGen, 0, false).
	close(releaseGen1)
	select {
	case <-stopDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SetActive(false) to return")
	}

	// Also explicitly attempt stale gen1 emission directly
	mon.emitEnergy(gen1Val.Load(), 0, false)

	mu.Lock()
	gotOK, gotVal := lastOK, lastVal
	mu.Unlock()
	if !gotOK || gotVal != 0.77 {
		t.Fatalf("stale generation overwrote active gen2 state: ok=%v val=%.2f, want (true, 0.77)", gotOK, gotVal)
	}

	mon.Close()
}
