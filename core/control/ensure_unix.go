//go:build unix

package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const ensureLockName = "daemon-ensure.lock"

// EnsureDaemon 确保指定数据目录下有在线的 Core Daemon。
//
// 先直接探测 socket / core.info；若未在线，则通过文件锁防并发竞态，
// 再次确认仍未在线后以脱离终端会话（Setsid: true）的方式后台拉起 daemon，
// 并轮询等待直到控制端点就绪或超时返回清晰错误。
func EnsureDaemon(ctx context.Context, dir string, opts EnsureOptions) error {
	if dir == "" {
		return errors.New("control: 数据目录不能为空")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	startTimeout := opts.StartTimeout
	if startTimeout <= 0 {
		startTimeout = DefaultEnsureStartTimeout
	}
	pollInterval := opts.PollInterval
	if pollInterval <= 0 {
		pollInterval = DefaultEnsurePollInterval
	}

	waitCtx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()

	// 快速路径：daemon 已在线时直接放行，不争抢启动锁。
	if probeDaemon(waitCtx, dir) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("control: 创建数据目录: %w", err)
	}

	lockFile, err := acquireEnsureLock(waitCtx, filepath.Join(dir, ensureLockName), pollInterval)
	if err != nil {
		return err
	}
	defer releaseEnsureLock(lockFile)

	// 持锁后二次探测：可能已有并发客户端刚刚把 daemon 拉起来。
	if probeDaemon(waitCtx, dir) {
		return nil
	}

	binary := opts.BinaryPath
	if binary == "" {
		exe, exeErr := os.Executable()
		if exeErr != nil {
			return fmt.Errorf("control: 解析可执行文件路径: %w", exeErr)
		}
		binary = exe
	}
	args := opts.Args
	if len(args) == 0 {
		args = []string{"daemon"}
	}

	var exited <-chan error
	if opts.StartFunc != nil {
		if err := opts.StartFunc(waitCtx, binary, args); err != nil {
			return fmt.Errorf("control: 启动 daemon 失败: %w", err)
		}
	} else {
		ch, err := startDaemonDetached(binary, args)
		if err != nil {
			return fmt.Errorf("control: 启动 daemon 失败: %w", err)
		}
		exited = ch
	}

	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	for {
		if probeDaemon(waitCtx, dir) {
			return nil
		}
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return fmt.Errorf("control: 等待 daemon 就绪已取消: %w", ctx.Err())
			}
			return fmt.Errorf("control: 等待 daemon 在 %s 内就绪超时（socket: %s）: %w", startTimeout, SocketPath(dir), waitCtx.Err())
		case exitErr := <-exited:
			// 进程退出后再探测一次（兼容双 fork 守护进程场景）。
			if probeDaemon(waitCtx, dir) {
				return nil
			}
			if exitErr != nil {
				return fmt.Errorf("control: daemon 进程提前退出: %w", exitErr)
			}
			// 进程正常退出（如双 fork）但 socket 尚未就绪，停止监听 exited 并继续轮询直到超时。
			exited = nil
		case <-timer.C:
			timer.Reset(pollInterval)
		}
	}
}

func startDaemonDetached(binary string, args []string) (<-chan error, error) {
	cmd := exec.Command(binary, args...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid: true,
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() {
		exited <- cmd.Wait()
	}()
	return exited, nil
}

func acquireEnsureLock(ctx context.Context, path string, pollInterval time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("control: 打开 daemon 启动锁文件: %w", err)
	}
	retryInterval := pollInterval
	if retryInterval > 20*time.Millisecond {
		retryInterval = 20 * time.Millisecond
	}
	timer := time.NewTimer(retryInterval)
	defer timer.Stop()
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return f, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("control: 获取 daemon 启动锁: %w", err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("control: 等待 daemon 启动锁超时: %w", ctx.Err())
		case <-timer.C:
			timer.Reset(retryInterval)
		}
	}
}

func releaseEnsureLock(f *os.File) {
	if f == nil {
		return
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	_ = f.Close()
}

func probeDaemon(ctx context.Context, dir string) bool {
	probeTimeout := 500 * time.Millisecond
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < probeTimeout {
			probeTimeout = remaining
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	err := CallRPC(probeCtx, dir, MethodCoreInfo, nil, func(json.RawMessage) error {
		return nil
	})
	if err == nil {
		return true
	}
	var rpcErr *RPCError
	if errors.As(err, &rpcErr) && rpcErr.Code == -32601 {
		// 兼容尚未实现 core.info 的旧实例：降级探测 core.hello。
		return CallRPC(probeCtx, dir, MethodCoreHello, nil, func(json.RawMessage) error {
			return nil
		}) == nil
	}
	return false
}
