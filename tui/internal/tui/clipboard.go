package tui

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// clipboardCmd 始终发送 OSC 52。Linux 桌面额外尝试本机工具，兼容不支持
// OSC 52 的终端。进程在独立的 Bubble Tea 命令中运行，不阻塞界面。
func clipboardCmd(text string) tea.Cmd {
	osc := tea.SetClipboard(text)
	wayland := os.Getenv("WAYLAND_DISPLAY") != ""
	x11 := os.Getenv("DISPLAY") != ""
	if runtime.GOOS != "linux" || (!wayland && !x11) {
		return osc
	}
	return tea.Batch(osc, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		write := func(name string, args ...string) bool {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdin = strings.NewReader(text)
			return cmd.Run() == nil
		}
		if wayland && write("wl-copy") {
			return nil
		}
		if x11 && !write("xclip", "-selection", "clipboard") {
			write("xsel", "--clipboard", "--input")
		}
		return nil
	})
}
