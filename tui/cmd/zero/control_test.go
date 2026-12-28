package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
)

func TestPlainFrameStripsStyleAndTrailingSpace(t *testing.T) {
	frame := "\x1b[31m曲库\x1b[0m   \n第二行\t  \n"
	if got, want := plainFrame(frame), "曲库\n第二行"; got != want {
		t.Fatalf("plainFrame = %q，应为 %q", got, want)
	}
}

func TestCallCoreRPCAutoStartsDaemonAndSkipsShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	var startCount atomic.Int32
	daemonDone := make(chan error, 1)
	daemonCtx, daemonCancel := context.WithCancel(ctx)
	defer daemonCancel()

	ensureOpts := control.EnsureOptions{
		StartTimeout: 5 * time.Second,
		PollInterval: 20 * time.Millisecond,
		StartFunc: func(_ context.Context, _ string, _ []string) error {
			startCount.Add(1)
			d, err := daemon.New(daemonCtx, daemon.Options{
				DataDir:      dir,
				Version:      "1.0.0-rpc-test",
				DisableAudio: true,
				DisableTray:  true,
				DisableMPRIS: true,
			})
			if err != nil {
				return err
			}
			go func() {
				daemonDone <- d.Run(daemonCtx)
			}()
			return nil
		},
	}

	// core.shutdown 在未运行时不应触发自动拉起。
	err := callCoreRPC(ctx, dir, control.MethodCoreShutdown, nil, func(json.RawMessage) error {
		return nil
	}, ensureOpts)
	if !errors.Is(err, control.ErrNotRunning) {
		t.Fatalf("core.shutdown when not running = %v, want ErrNotRunning", err)
	}
	if startCount.Load() != 0 {
		t.Fatalf("startCount = %d, want 0", startCount.Load())
	}

	// 普通 RPC（core.info）在未运行时自动拉起 daemon 并返回结果。
	var reply json.RawMessage
	err = callCoreRPC(ctx, dir, control.MethodCoreInfo, nil, func(msg json.RawMessage) error {
		reply = append(reply[:0], msg...)
		return nil
	}, ensureOpts)
	if err != nil {
		t.Fatalf("callCoreRPC core.info failed: %v", err)
	}
	if startCount.Load() != 1 {
		t.Fatalf("startCount = %d, want 1", startCount.Load())
	}
	var resp struct {
		Result control.CoreInfo `json:"result"`
	}
	if err := json.Unmarshal(reply, &resp); err != nil || resp.Result.Version != "1.0.0-rpc-test" {
		t.Fatalf("unexpected core.info reply: %s (%v)", reply, err)
	}

	// 关闭 daemon。
	if err := callCoreRPC(ctx, dir, control.MethodCoreShutdown, nil, func(json.RawMessage) error {
		return nil
	}, ensureOpts); err != nil {
		t.Fatalf("core.shutdown failed: %v", err)
	}
	select {
	case runErr := <-daemonDone:
		if runErr != nil {
			t.Fatalf("daemon exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after core.shutdown")
	}
}

func TestReadCoreEventsAutoStartsDaemon(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	var startCount atomic.Int32
	daemonDone := make(chan error, 1)
	daemonCtx, daemonCancel := context.WithCancel(ctx)
	defer daemonCancel()

	ensureOpts := control.EnsureOptions{
		StartTimeout: 5 * time.Second,
		PollInterval: 20 * time.Millisecond,
		StartFunc: func(_ context.Context, _ string, _ []string) error {
			startCount.Add(1)
			d, err := daemon.New(daemonCtx, daemon.Options{
				DataDir:      dir,
				Version:      "1.0.0-events-test",
				DisableAudio: true,
				DisableTray:  true,
				DisableMPRIS: true,
			})
			if err != nil {
				return err
			}
			go func() {
				daemonDone <- d.Run(daemonCtx)
			}()
			return nil
		},
	}

	var gotBatch control.EventBatch
	if err := readCoreEvents(ctx, dir, "", false, func(batch control.EventBatch) error {
		gotBatch = batch
		return nil
	}, ensureOpts); err != nil {
		t.Fatalf("readCoreEvents failed: %v", err)
	}
	if startCount.Load() != 1 {
		t.Fatalf("startCount = %d, want 1", startCount.Load())
	}
	if gotBatch.Cursor == "" {
		t.Fatalf("expected non-empty cursor in event batch: %+v", gotBatch)
	}

	if err := callCoreRPC(ctx, dir, control.MethodCoreShutdown, nil, func(json.RawMessage) error {
		return nil
	}, ensureOpts); err != nil {
		t.Fatalf("core.shutdown failed: %v", err)
	}
	select {
	case runErr := <-daemonDone:
		if runErr != nil {
			t.Fatalf("daemon exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after core.shutdown")
	}
}

func TestNotifyDaemonAuthReloadBestEffort(t *testing.T) {
	// 1. 无运行中守护进程时应静默返回，且绝不自动拉起守护进程。
	emptyDir := t.TempDir()
	notifyDaemonAuthReload(emptyDir)

	// 2. 守护进程运行时，外部写入数据库后调用 notifyDaemonAuthReload 应触发热重载。
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "1.0.0-auth-reload-test",
		DisableAudio: true,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		done <- d.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})

	// 等待 socket 就绪。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := control.CallRPC(probeCtx, dir, control.MethodCoreInfo, nil, func(json.RawMessage) error { return nil })
		probeCancel()
		if err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	if err := d.Session().Store().SaveAccount("bilibili", []byte(`{"SESSDATA":"cli-cookie"}`)); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	notifyDaemonAuthReload(dir)

	biliSrc := d.Session().Service().Sources().Get("bilibili")
	if biliSrc == nil || !biliSrc.LoggedIn() || biliSrc.Session()["SESSDATA"] != "cli-cookie" {
		t.Fatalf("expected bilibili session reloaded via notifyDaemonAuthReload, got loggedIn=%v session=%v",
			biliSrc != nil && biliSrc.LoggedIn(), biliSrc.Session())
	}
}
