package tui

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestClipboardLinuxHelpers(t *testing.T) {
	const text = "原文\ntranslation"
	for _, tc := range []struct {
		tool string
		args string
	}{
		{"wl-copy", ""},
		{"xclip", "-selection clipboard"},
		{"xsel", "--clipboard --input"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			// PATH 中只有本用例的替身，缺少首选工具时应按顺序回退。
			dir := t.TempDir()
			t.Setenv("PATH", dir)
			t.Setenv("WAYLAND_DISPLAY", "test")
			t.Setenv("DISPLAY", ":999")
			out := filepath.Join(dir, "out")
			t.Setenv("COPY_OUT", out)
			script := `#!/bin/sh
printf '%s\n' "$*" > "$COPY_OUT"
/bin/cat >> "$COPY_OUT"
`
			if err := os.WriteFile(filepath.Join(dir, tc.tool), []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			cmds, ok := clipboardCmd(text)().(tea.BatchMsg)
			if !ok || len(cmds) != 2 || cmds[0]() != tea.SetClipboard(text)() {
				t.Fatal("本机工具应与终端剪贴板命令独立运行")
			}
			cmds[1]()
			got, err := os.ReadFile(out)
			if err != nil || string(got) != tc.args+"\n"+text {
				t.Fatalf("剪贴板参数或标准输入不符：%q, %v", got, err)
			}
		})
	}
}
