package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
)

func TestDaemonAndStopSubcommands(t *testing.T) {
	dir := t.TempDir()

	// 未运行时 zero stop 返回 ErrNotRunning。
	if err := runStop([]string{"--data-dir", dir}); !errors.Is(err, corecontrol.ErrNotRunning) {
		t.Fatalf("runStop when not running = %v, want ErrNotRunning", err)
	}

	// 启动无头守护进程。
	done := make(chan error, 1)
	go func() {
		done <- runDaemon([]string{
			"--data-dir", dir,
			"--no-audio",
			"--no-tray",
			"--no-mpris",
			"--no-notify",
		})
	}()

	// 等待 socket 就绪。
	deadline := time.Now().Add(3 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := corecontrol.CallRPC(ctx, dir, corecontrol.MethodCoreInfo, nil, func(json.RawMessage) error {
			return nil
		})
		cancel()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !ready {
		t.Fatalf("zero daemon did not become ready on %s", dir)
	}

	// 通过 zero stop 优雅关闭。
	if err := runStop([]string{"--data-dir", dir}); err != nil {
		t.Fatalf("runStop failed: %v", err)
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runDaemon returned error after stop: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("zero daemon did not exit after zero stop")
	}
}

func TestDaemonAndStopRejectExtraArgs(t *testing.T) {
	if err := runDaemon([]string{"extra"}); err == nil {
		t.Fatalf("expected error for extra arg in runDaemon")
	}
	if err := runStop([]string{"extra"}); err == nil {
		t.Fatalf("expected error for extra arg in runStop")
	}
}
