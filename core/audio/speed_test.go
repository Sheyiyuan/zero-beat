package audio

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestFFmpegArgsSpeedAndClipScaling(t *testing.T) {
	// 1.0x 不加 atempo，-t 不缩放。
	args := ffmpegArgs("http://stream", 10*time.Second, 40*time.Second, false, 1.0)
	if got := argValue(args, "-af"); got != "" {
		t.Fatalf("1.0x 不应设置 -af，实际 %q", got)
	}
	if got := argValue(args, "-t"); got != "30.000" {
		t.Fatalf("1.0x -t = %q，期望 30.000", got)
	}

	// 1.5x 单独设置 atempo，-t 应按 30/1.5 = 20s 折算。
	args = ffmpegArgs("http://stream", 10*time.Second, 40*time.Second, false, 1.5)
	if got := argValue(args, "-af"); got != "atempo=1.50" {
		t.Fatalf("1.5x -af = %q，期望 atempo=1.50", got)
	}
	if got := argValue(args, "-t"); got != "20.000" {
		t.Fatalf("1.5x -t = %q，期望 20.000", got)
	}

	// 0.5x + loudnorm 组合，-t 应按 2/0.5 = 4s 折算。
	args = ffmpegArgs("http://stream", 1*time.Second, 3*time.Second, true, 0.5)
	wantAF := "atempo=0.50," + loudnormFilter
	if got := argValue(args, "-af"); got != wantAF {
		t.Fatalf("0.5x+loudnorm -af = %q，期望 %q", got, wantAF)
	}
	if got := argValue(args, "-t"); got != "4.000" {
		t.Fatalf("0.5x -t = %q，期望 4.000", got)
	}

	// 越界倍速自动夹断到 [0.5, 2.0]。
	args = ffmpegArgs("http://stream", 0, 0, false, 5.0)
	if got := argValue(args, "-af"); got != "atempo=2.00" {
		t.Fatalf("5.0x 应夹断为 atempo=2.00，实际 %q", got)
	}
	args = ffmpegArgs("http://stream", 0, 0, false, 0.1)
	if got := argValue(args, "-af"); got != "atempo=0.50" {
		t.Fatalf("0.1x 应夹断为 atempo=0.50，实际 %q", got)
	}
}

func TestEnginePositionScalingByActiveSpeed(t *testing.T) {
	for _, tc := range []struct {
		name        string
		seekBase    time.Duration
		activeSpeed float64
		pcmSeconds  float64
		want        time.Duration
	}{
		{"1.0x", 10 * time.Second, 1.0, 4.0, 14 * time.Second},
		{"2.0x", 10 * time.Second, 2.0, 4.0, 18 * time.Second},
		{"0.5x", 10 * time.Second, 0.5, 4.0, 12 * time.Second},
		{"1.25x", 0, 1.25, 8.0, 10 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGainReader(bytes.NewReader(nil))
			g.read.Store(int64(tc.pcmSeconds * float64(bytesPerSecond)))
			e := &Engine{
				seekBase:    tc.seekBase,
				activeSpeed: tc.activeSpeed,
				gain:        g,
			}
			got := e.Position()
			if diff := math.Abs((got - tc.want).Seconds()); diff > 1e-3 {
				t.Fatalf("Position() = %v，期望 %v", got, tc.want)
			}
		})
	}
}

func TestEngineSetSpeedInactiveStoresClamped(t *testing.T) {
	e := &Engine{state: StateIdle, speed: 1.0, activeSpeed: 1.0}
	e.SetSpeed(1.5)
	if e.speed != 1.5 {
		t.Fatalf("speed = %v，期望 1.5", e.speed)
	}
	e.SetSpeed(0.1)
	if e.speed != 0.5 {
		t.Fatalf("低越界应夹断为 0.5，实际 %v", e.speed)
	}
	e.SetSpeed(4.0)
	if e.speed != 2.0 {
		t.Fatalf("高越界应夹断为 2.0，实际 %v", e.speed)
	}
}

func TestFFmpegSpeedOutputDuration(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg 未安装")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "in.wav")
	if err := os.WriteFile(input, testWAV(4), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name        string
		speed       float64
		wantSeconds float64
	}{
		{"0.5x", 0.5, 8.0},
		{"1.25x", 1.25, 3.2},
		{"2.0x", 2.0, 2.0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := ffmpegArgs(input, 0, 0, false, tc.speed)
			out, err := exec.Command(ffmpeg, args...).Output()
			if err != nil {
				t.Fatalf("ffmpeg %s 失败: %v", tc.name, err)
			}
			gotSec := float64(len(out)) / float64(bytesPerSecond)
			if math.Abs(gotSec-tc.wantSeconds) > 0.15 {
				t.Fatalf("ffmpeg %s 输出时长 %.3fs，期望约 %.3fs", tc.name, gotSec, tc.wantSeconds)
			}
			// 验证 Engine.Position() 将输出 PCM 折算回源文件时间轴后接近原始 4.0s。
			g := newGainReader(bytes.NewReader(nil))
			g.read.Store(int64(len(out)))
			e := &Engine{activeSpeed: tc.speed, gain: g}
			posSec := e.Position().Seconds()
			if math.Abs(posSec-4.0) > 0.25 {
				t.Fatalf("Position() 折算回源时长 %.3fs，期望约 4.0s", posSec)
			}
		})
	}
}

func TestFFmpegSpeedWithClipAndLoudnorm(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg 未安装")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "in.wav")
	if err := os.WriteFile(input, testWAV(6), 0o644); err != nil {
		t.Fatal(err)
	}

	// 源区间 [1s, 4s] = 3s，以 1.5x 输出应为 2.0s PCM，折算回源时间轴从 1s 走到 4s。
	args := ffmpegArgs(input, 1*time.Second, 4*time.Second, false, 1.5)
	out, err := exec.Command(ffmpeg, args...).Output()
	if err != nil {
		t.Fatalf("ffmpeg clip+speed 失败: %v", err)
	}
	gotSec := float64(len(out)) / float64(bytesPerSecond)
	if math.Abs(gotSec-2.0) > 0.05 {
		t.Fatalf("1.5x 3s 片段输出时长 %.3fs，期望约 2.000s", gotSec)
	}
	g := newGainReader(bytes.NewReader(nil))
	g.read.Store(int64(len(out)))
	e := &Engine{seekBase: 1 * time.Second, activeSpeed: 1.5, gain: g}
	if diff := math.Abs(e.Position().Seconds() - 4.0); diff > 0.1 {
		t.Fatalf("clip+speed 结束位置 %.3fs，期望约 4.0s", e.Position().Seconds())
	}

	// atempo + loudnorm 联用。
	if !detectLoudnorm(ffmpeg) {
		t.Skip("ffmpeg 未提供 loudnorm 滤镜")
	}
	outCombo, err := exec.Command(ffmpeg, ffmpegArgs(input, 0, 0, true, 1.25)...).Output()
	if err != nil {
		t.Fatalf("ffmpeg atempo+loudnorm 失败: %v", err)
	}
	if len(outCombo) == 0 {
		t.Fatal("atempo+loudnorm 输出为空")
	}
}
