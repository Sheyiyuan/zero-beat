package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/sheyiyuan/zero-beat/core/config"
)

const (
	tuiConfigFileName      = "tui.toml"
	envOnCoreDisconnectKey = "ZERO_TUI_ON_CORE_DISCONNECT"
)

// CoreDisconnectPolicy 定义 TUI 与后台核心断开连接时的前端本地响应策略。
type CoreDisconnectPolicy string

const (
	// DisconnectSmart（默认）：收到 core.shutting_down 时跟随关闭 TUI；
	// 意外断开/失联时冻结页面并弹出选择菜单。
	DisconnectSmart CoreDisconnectPolicy = "smart"
	// DisconnectPrompt：无论主动退出还是意外断开，一律冻结页面并弹出选择菜单。
	DisconnectPrompt CoreDisconnectPolicy = "prompt"
	// DisconnectQuit：无论何种原因断开，一律直接关闭 TUI。
	DisconnectQuit CoreDisconnectPolicy = "quit"
)

// TUIConfig 保存 TUI 前端本地配置（读取自 <DataDir>/tui.toml，不归 Core 管理）。
type TUIConfig struct {
	OnCoreDisconnect CoreDisconnectPolicy `toml:"on_core_disconnect"`
}

// ParseCoreDisconnectPolicy 规范化断开策略；非法或空值回退为 smart。
func ParseCoreDisconnectPolicy(raw string) CoreDisconnectPolicy {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(DisconnectPrompt):
		return DisconnectPrompt
	case string(DisconnectQuit):
		return DisconnectQuit
	case string(DisconnectSmart):
		return DisconnectSmart
	default:
		return DisconnectSmart
	}
}

// LoadTUIConfig 读取 <dir>/tui.toml（dir 为空时回退到默认 DataDir），
// 并应用 ZERO_TUI_ON_CORE_DISCONNECT 环境变量覆盖。
// 文件缺失、解析失败或非法值均安全回退为默认策略 smart。
func LoadTUIConfig(dir string) TUIConfig {
	cfg := TUIConfig{
		OnCoreDisconnect: DisconnectSmart,
	}
	if strings.TrimSpace(dir) == "" {
		if d, err := config.DataDir(); err == nil {
			dir = d
		}
	}
	if strings.TrimSpace(dir) != "" {
		path := filepath.Join(dir, tuiConfigFileName)
		if data, err := os.ReadFile(path); err == nil {
			var parsed TUIConfig
			if _, err := toml.Decode(string(data), &parsed); err == nil {
				cfg.OnCoreDisconnect = ParseCoreDisconnectPolicy(string(parsed.OnCoreDisconnect))
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			// 读取失败时保持默认 smart，不阻断启动。
		}
	}
	if env := strings.TrimSpace(os.Getenv(envOnCoreDisconnectKey)); env != "" {
		cfg.OnCoreDisconnect = ParseCoreDisconnectPolicy(env)
	}
	return cfg
}
