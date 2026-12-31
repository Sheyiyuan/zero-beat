package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/instance"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const pluginUsage = `用法:
  zero plugin list [--json]
  zero plugin install <file.js> [--source-url <url>]
  zero plugin enable|disable|reload|remove <id>`

type pluginParams struct {
	ID        string `json:"id,omitempty"`
	Enabled   *bool  `json:"enabled,omitempty"`
	Path      string `json:"path,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
}

func runPlugin(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println(pluginUsage)
		return nil
	}
	method := "plugins." + args[0]
	var p pluginParams
	switch args[0] {
	case "list":
		if len(args) > 2 || len(args) == 2 && args[1] != "--json" {
			return errors.New(pluginUsage)
		}
	case "install":
		if len(args) == 4 && args[2] == "--source-url" && args[3] != "" {
			p.SourceURL = args[3]
		} else if len(args) != 2 {
			return errors.New(pluginUsage)
		}
		path, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		p.Path = path
	case "enable", "disable", "reload", "remove":
		if len(args) != 2 || strings.TrimSpace(args[1]) == "" {
			return errors.New(pluginUsage)
		}
		p.ID = strings.TrimSpace(args[1])
		if args[0] == "enable" || args[0] == "disable" {
			method = "plugins.enable"
			enabled := args[0] == "enable"
			p.Enabled = &enabled
		}
	default:
		return errors.New(pluginUsage)
	}

	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	result, err := callPlugin(dir, method, p)
	if err != nil {
		return err
	}
	switch method {
	case "plugins.list":
		if len(args) == 2 {
			return json.NewEncoder(os.Stdout).Encode(result.Plugins)
		}
		if len(result.Plugins) == 0 {
			fmt.Println("未安装插件")
		}
		for _, item := range result.Plugins {
			printPlugin(item)
		}
	case "plugins.remove":
		fmt.Println("已移除插件", p.ID)
	default:
		printPlugin(result.PluginStatus)
	}
	return nil
}

func printPlugin(item plugin.PluginStatus) {
	state := "disabled"
	if item.Enabled {
		state = "enabled"
	}
	id := item.ID
	if id == "" {
		id = item.Path
	}
	fields := []string{id, item.Name, item.Kind, item.Version, state}
	if item.Error != "" {
		fields = append(fields, item.Error)
	}
	for i, field := range fields {
		if strings.IndexFunc(field, unicode.IsControl) >= 0 {
			fields[i] = strconv.Quote(field)
		}
	}
	fmt.Println(strings.Join(fields, "\t"))
}

type pluginResult struct {
	plugin.PluginStatus
	Plugins []plugin.PluginStatus `json:"plugins"`
}

func callPlugin(dir, method string, p pluginParams) (pluginResult, error) {
	// 没有 socket 时，离线管理无需连接本机控制通道。
	if sock := control.SocketPath(dir); sock != "" {
		if _, err := os.Stat(sock); errors.Is(err, os.ErrNotExist) {
			return offlinePlugin(dir, method, p)
		}
	} else {
		return offlinePlugin(dir, method, p)
	}
	var result pluginResult
	params, err := json.Marshal(p)
	if err != nil {
		return result, err
	}
	err = control.CallRPC(context.Background(), dir, method, params, func(raw json.RawMessage) error {
		var reply struct {
			Result pluginResult `json:"result"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			return err
		}
		result = reply.Result
		return nil
	})
	// 残留 socket 也可以离线处理。不要重试可能已经执行过的命令。
	if errors.Is(err, control.ErrNotRunning) || errors.Is(err, control.ErrUnsupported) {
		return offlinePlugin(dir, method, p)
	}
	return result, err
}

// The caller owns the data-directory lock and closes the manager before the
// store. Offline management needs no database, playback and login hydrate it.
func loadInstalledPlugins(ctx context.Context, dir string, svc *app.Service) (*plugin.Manager, error) {
	opts := plugin.ManagerOptions{Dir: filepath.Join(dir, "plugins"), Sources: svc.Sources(), App: svc}
	if st := svc.Store(); st != nil {
		opts.Store = st
	}
	m := plugin.NewManager(opts)
	if err := m.LoadAll(ctx); err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

func withOfflineSources(ctx context.Context, dir string, fn func(*app.Service) error) error {
	lock, err := instance.Acquire(dir)
	if err != nil {
		return err
	}
	defer lock.Release()
	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	svc := app.New(newSources(st), st, nil)
	defer svc.Close()
	m, err := loadInstalledPlugins(ctx, dir, svc)
	if err != nil {
		return err
	}
	defer m.Close()
	return fn(svc)
}

func offlinePlugin(dir, method string, p pluginParams) (pluginResult, error) {
	var result pluginResult
	lock, err := instance.Acquire(dir)
	if err != nil {
		return result, err
	}
	defer lock.Release()
	svc := app.New(newSources(nil), nil, nil)
	defer svc.Close()
	ctx := context.Background()
	m, err := loadInstalledPlugins(ctx, dir, svc)
	if err != nil {
		return result, err
	}
	defer m.Close()
	switch method {
	case "plugins.list":
		result.Plugins = m.List()
		if result.Plugins == nil {
			result.Plugins = []plugin.PluginStatus{}
		}
	case "plugins.install":
		result.PluginStatus, err = session.InstallLocalPlugin(ctx, m, p.Path, p.SourceURL)
	case "plugins.enable":
		result.PluginStatus, err = m.SetEnabled(ctx, p.ID, *p.Enabled)
	case "plugins.reload":
		result.PluginStatus, err = m.Reload(ctx, p.ID)
	case "plugins.remove":
		err = m.Remove(ctx, p.ID)
	}
	return result, err
}
