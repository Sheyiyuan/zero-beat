package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
)

func runRPC(args []string) error {
	const usage = "用法: zero rpc <方法> [JSON 参数]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(os.Stderr, usage)
		return nil
	}
	if len(args) < 1 || len(args) > 2 || args[0] == "" {
		return errors.New(usage)
	}
	var params json.RawMessage
	if len(args) == 2 {
		params = json.RawMessage(args[1])
		var object map[string]json.RawMessage
		if len(params) == 0 {
			return errors.New(usage)
		}
		if err := control.DecodeParams(params, &object); err != nil {
			return err
		}
	}

	dir, err := config.DataDirPath()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	encoder := json.NewEncoder(os.Stdout)
	err = callCoreRPC(ctx, dir, args[0], params, func(message json.RawMessage) error {
		return encoder.Encode(message)
	}, control.EnsureOptions{})
	if ctx.Err() != nil {
		return nil
	}
	if errors.Is(err, control.ErrNotRunning) && args[0] == control.MethodCoreShutdown {
		return errors.New("Zero Core Daemon 当前未运行")
	}
	return err
}
