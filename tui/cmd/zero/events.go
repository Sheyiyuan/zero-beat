package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
)

func runEvents(args []string) error {
	fs := flag.NewFlagSet("zero events", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	after := fs.String("after", "", "读取游标之后的事件，省略时从当前开始")
	follow := fs.Bool("follow", false, "持续输出事件，直到按 Ctrl+C 或实例退出")
	fs.Bool("json", true, "输出 JSON（默认）")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("多余参数 %q", fs.Arg(0))
	}

	dir, err := config.DataDirPath()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	encoder := json.NewEncoder(os.Stdout)
	err = readCoreEvents(ctx, dir, *after, *follow, func(batch control.EventBatch) error {
		return encoder.Encode(batch)
	}, control.EnsureOptions{})
	if ctx.Err() != nil {
		return nil
	}
	return err
}
