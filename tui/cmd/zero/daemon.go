package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sheyiyuan/zero-beat/core/config"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
)

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("zero daemon", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	wsAddr := fs.String("ws", "", "启用本机 WebSocket 控制地址（如 127.0.0.1:0 或 127.0.0.1:18420）")
	wsToken := fs.String("ws-token", "", "指定 WebSocket 写权限令牌（为空时自动随机生成）")
	wsOrigin := fs.String("ws-origin", "", "允许直接连接 WebSocket 的浏览器 Origin")
	dataDir := fs.String("data-dir", "", "数据目录（默认使用系统配置目录）")
	disableAudio := fs.Bool("no-audio", false, "禁用音频引擎（仅无头控制/测试）")
	disableTray := fs.Bool("no-tray", false, "禁用系统托盘")
	disableMPRIS := fs.Bool("no-mpris", false, "禁用系统媒体集成（MPRIS）")
	disableNotify := fs.Bool("no-notify", false, "禁用桌面通知（D-Bus Notifications）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("多余参数 %q", fs.Arg(0))
	}

	dir, err := resolveDaemonDataDirReadOnly(*dataDir)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	d, err := daemon.New(ctx, daemon.Options{
		DataDir:              dir,
		Version:              version,
		WSAddr:               strings.TrimSpace(*wsAddr),
		WSToken:              *wsToken,
		WSOrigin:             strings.TrimSpace(*wsOrigin),
		DisableAudio:         *disableAudio,
		DisableTray:          *disableTray,
		DisableMPRIS:         *disableMPRIS,
		DisableNotifications: *disableNotify,
	})
	if err != nil {
		return err
	}
	defer d.Close()

	if err := d.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func runStop(args []string) error {
	fs := flag.NewFlagSet("zero stop", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dataDir := fs.String("data-dir", "", "数据目录（默认使用系统配置目录）")
	timeout := fs.Duration("timeout", 5*time.Second, "等待守护进程响应的超时时间")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("多余参数 %q", fs.Arg(0))
	}

	dir, err := resolveDaemonDataDirReadOnly(*dataDir)
	if err != nil {
		return err
	}
	if *timeout <= 0 {
		*timeout = 5 * time.Second
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	err = corecontrol.CallRPC(ctx, dir, corecontrol.MethodCoreShutdown, nil, func(json.RawMessage) error {
		return nil
	})
	if err != nil {
		return err
	}
	return nil
}

func resolveDaemonDataDir(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed, nil
	}
	return config.DataDir()
}

func resolveDaemonDataDirReadOnly(override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		return trimmed, nil
	}
	return config.DataDirPath()
}
