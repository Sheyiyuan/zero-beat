//go:build unix

package control

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func startMockDaemon(t *testing.T, dir string) *Server {
	t.Helper()
	rpc := NewRPC(func(msg any) {
		inv, ok := msg.(Invocation)
		if !ok {
			return
		}
		if inv.Method == MethodCoreInfo {
			inv.Respond(CoreInfo{
				Version:    "test",
				PID:        42,
				DataDir:    dir,
				SocketPath: SocketPath(dir),
			}, nil)
			return
		}
		inv.Respond(nil, nil)
	}, NewEventLog())
	srv, err := ListenRPC(dir, rpc)
	if err != nil {
		t.Fatalf("ListenRPC failed: %v", err)
	}
	t.Cleanup(srv.Close)
	go srv.Serve()
	return srv
}

func TestEnsureDaemonAlreadyOnline(t *testing.T) {
	dir := t.TempDir()
	startMockDaemon(t, dir)

	var starts atomic.Int32
	err := EnsureDaemon(t.Context(), dir, EnsureOptions{
		StartTimeout: time.Second,
		PollInterval: 10 * time.Millisecond,
		StartFunc: func(ctx context.Context, binary string, args []string) error {
			starts.Add(1)
			return errors.New("should not be called when daemon is already online")
		},
	})
	if err != nil {
		t.Fatalf("EnsureDaemon returned error when already online: %v", err)
	}
	if starts.Load() != 0 {
		t.Fatalf("StartFunc should not have been called, got %d", starts.Load())
	}
}

func TestEnsureDaemonStartsAndPollsUntilReady(t *testing.T) {
	dir := t.TempDir()
	var gotBinary string
	var gotArgs []string
	var starts atomic.Int32

	err := EnsureDaemon(t.Context(), dir, EnsureOptions{
		StartTimeout: 2 * time.Second,
		PollInterval: 15 * time.Millisecond,
		StartFunc: func(ctx context.Context, binary string, args []string) error {
			starts.Add(1)
			gotBinary = binary
			gotArgs = slices.Clone(args)
			go func() {
				time.Sleep(60 * time.Millisecond)
				startMockDaemon(t, dir)
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("EnsureDaemon failed: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 start call, got %d", starts.Load())
	}
	if gotBinary == "" {
		t.Fatal("expected default BinaryPath from os.Executable()")
	}
	if !slices.Equal(gotArgs, []string{"daemon"}) {
		t.Fatalf("expected default args [daemon], got %v", gotArgs)
	}
}

func TestEnsureDaemonConcurrentSingleStart(t *testing.T) {
	dir := t.TempDir()
	const callers = 10

	var starts atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, callers)
	ready := make(chan struct{})

	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			err := EnsureDaemon(t.Context(), dir, EnsureOptions{
				BinaryPath:   "/usr/local/bin/zero",
				Args:         []string{"daemon", "--headless"},
				StartTimeout: 3 * time.Second,
				PollInterval: 10 * time.Millisecond,
				StartFunc: func(ctx context.Context, binary string, args []string) error {
					starts.Add(1)
					go func() {
						time.Sleep(80 * time.Millisecond)
						startMockDaemon(t, dir)
					}()
					return nil
				},
			})
			errs <- err
		}()
	}

	close(ready)
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent EnsureDaemon returned error: %v", err)
		}
	}
	if got := starts.Load(); got != 1 {
		t.Fatalf("expected exactly 1 daemon start across %d concurrent callers, got %d", callers, got)
	}
}

func TestEnsureDaemonTimeout(t *testing.T) {
	dir := t.TempDir()
	var starts atomic.Int32

	start := time.Now()
	err := EnsureDaemon(t.Context(), dir, EnsureOptions{
		StartTimeout: 150 * time.Millisecond,
		PollInterval: 20 * time.Millisecond,
		StartFunc: func(ctx context.Context, binary string, args []string) error {
			starts.Add(1)
			return nil
		},
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected timeout error when daemon never becomes ready")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected error wrapping context.DeadlineExceeded, got: %v", err)
	}
	if !strings.Contains(err.Error(), "超时") {
		t.Fatalf("expected clear timeout message, got: %v", err)
	}
	if starts.Load() != 1 {
		t.Fatalf("expected 1 start attempt, got %d", starts.Load())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("timeout took too long: %v", elapsed)
	}
}

func TestEnsureDaemonStartError(t *testing.T) {
	dir := t.TempDir()
	boom := errors.New("exec permission denied")

	err := EnsureDaemon(t.Context(), dir, EnsureOptions{
		StartTimeout: time.Second,
		PollInterval: 10 * time.Millisecond,
		StartFunc: func(ctx context.Context, binary string, args []string) error {
			return boom
		},
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected error wrapping %v, got %v", boom, err)
	}
}

func TestEnsureDaemonEmptyDir(t *testing.T) {
	if err := EnsureDaemon(t.Context(), "", EnsureOptions{}); err == nil {
		t.Fatal("expected error for empty data dir")
	}
}

func TestEnsureDaemonDetachedProcessEarlyExit(t *testing.T) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not available")
	}
	dir := t.TempDir()
	start := time.Now()
	err = EnsureDaemon(t.Context(), dir, EnsureOptions{
		BinaryPath:   shPath,
		Args:         []string{"-c", "exit 1"},
		StartTimeout: 3 * time.Second,
		PollInterval: 20 * time.Millisecond,
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error when detached process exits immediately with non-zero status")
	}
	if !strings.Contains(err.Error(), "提前退出") {
		t.Fatalf("expected early exit error message, got: %v", err)
	}
	if elapsed > time.Second {
		t.Fatalf("early exit should fail promptly instead of waiting full timeout, took %v", elapsed)
	}
}
