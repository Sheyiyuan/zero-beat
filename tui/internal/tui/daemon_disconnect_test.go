package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

type controllableTestDaemon struct {
	dir    string
	daemon *daemon.Daemon
	cancel context.CancelFunc
	done   chan struct{}
}

func startControllableTestDaemon(t *testing.T, dir string, reg *source.Registry) *controllableTestDaemon {
	t.Helper()
	if dir == "" {
		dir = t.TempDir()
	}
	if reg == nil {
		reg = source.NewRegistry(&testDaemonSource{id: source.NetEase})
	}
	eng := newTestDaemonEngine()
	ctx, cancel := context.WithCancel(context.Background())
	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "test-v1",
		Engine:       eng,
		Sources:      reg,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		cancel()
		t.Fatalf("daemon.New: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = d.Run(ctx)
	}()

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	for {
		if err := corecontrol.CallRPC(waitCtx, dir, "core.info", nil, func(json.RawMessage) error { return nil }); err == nil {
			break
		}
		if waitCtx.Err() != nil {
			cancel()
			_ = d.Close()
			<-done
			t.Fatalf("daemon socket not ready in %s", dir)
		}
		time.Sleep(15 * time.Millisecond)
	}

	cd := &controllableTestDaemon{
		dir:    dir,
		daemon: d,
		cancel: cancel,
		done:   done,
	}
	t.Cleanup(func() {
		cd.stopAbrupt()
	})
	return cd
}

func (cd *controllableTestDaemon) stopAbrupt() {
	if cd == nil {
		return
	}
	_ = cd.daemon.Close()
	cd.cancel()
	<-cd.done
}

// waitDaemonModelCondition 直接从 client.events 驱动 Model 更新，不启动会争抢 channel 的 waitDaemonEventCmd。
func waitDaemonModelCondition(t *testing.T, m *Model, client *DaemonClient, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !check() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for model condition (state=%v current=%+v mode=%v)", m.state, m.current, m.mode)
		}
		select {
		case msg := <-client.events:
			m.Update(msg)
		case <-time.After(minDuration(remaining, 25*time.Millisecond)):
		}
	}
}

func waitDaemonDisconnectedMsg(t *testing.T, client *DaemonClient, timeout time.Duration) daemonDisconnectedMsg {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case msg := <-client.events:
			if disc, ok := msg.(daemonDisconnectedMsg); ok {
				return disc
			}
		case <-deadline:
			t.Fatalf("timed out waiting for daemonDisconnectedMsg")
		}
	}
}

func isQuitCmd(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

func TestLoadTUIConfig(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "")

	t.Run("default when missing", func(t *testing.T) {
		dir := t.TempDir()
		cfg := LoadTUIConfig(dir)
		if cfg.OnCoreDisconnect != DisconnectSmart {
			t.Fatalf("got %q, want %q", cfg.OnCoreDisconnect, DisconnectSmart)
		}
	})

	t.Run("reads tui.toml", func(t *testing.T) {
		for _, tc := range []struct {
			raw  string
			want CoreDisconnectPolicy
		}{
			{"smart", DisconnectSmart},
			{"prompt", DisconnectPrompt},
			{"quit", DisconnectQuit},
			{"PROMPT", DisconnectPrompt},
			{"invalid-value", DisconnectSmart},
		} {
			dir := t.TempDir()
			content := "on_core_disconnect = \"" + tc.raw + "\"\n"
			if err := os.WriteFile(filepath.Join(dir, tuiConfigFileName), []byte(content), 0o600); err != nil {
				t.Fatalf("write tui.toml: %v", err)
			}
			cfg := LoadTUIConfig(dir)
			if cfg.OnCoreDisconnect != tc.want {
				t.Fatalf("raw=%q: got %q, want %q", tc.raw, cfg.OnCoreDisconnect, tc.want)
			}
		}
	})

	t.Run("env overrides tui.toml and invalid env falls back to smart", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, tuiConfigFileName), []byte("on_core_disconnect = \"prompt\"\n"), 0o600); err != nil {
			t.Fatalf("write tui.toml: %v", err)
		}

		t.Setenv(envOnCoreDisconnectKey, "quit")
		if got := LoadTUIConfig(dir).OnCoreDisconnect; got != DisconnectQuit {
			t.Fatalf("env quit: got %q, want %q", got, DisconnectQuit)
		}

		t.Setenv(envOnCoreDisconnectKey, "bogus")
		if got := LoadTUIConfig(dir).OnCoreDisconnect; got != DisconnectSmart {
			t.Fatalf("env bogus: got %q, want %q", got, DisconnectSmart)
		}
	})
}

func TestDaemonDisconnectSmartGracefulShutdownQuits(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "")
	dir := t.TempDir()
	reg := source.NewRegistry(&testDaemonSource{id: source.NetEase})
	cd := startControllableTestDaemon(t, dir, reg)

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	m, client := attachTestTUI(t, dir, st, reg)
	if m.disconnectPolicy != DisconnectSmart {
		t.Fatalf("expected default smart policy, got %q", m.disconnectPolicy)
	}

	// Trigger graceful shutdown via core.shutdown RPC.
	if err := corecontrol.CallRPC(context.Background(), dir, "core.shutdown", nil, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("core.shutdown: %v", err)
	}
	<-cd.done

	disc := waitDaemonDisconnectedMsg(t, client, 3*time.Second)
	if !disc.Graceful {
		t.Fatalf("expected Graceful=true after core.shutdown, got %+v", disc)
	}

	_, cmd := m.Update(disc)
	if !isQuitCmd(cmd) {
		t.Fatalf("expected smart mode graceful shutdown to return tea.Quit, got %v", cmd)
	}
	if m.daemonDisconnected {
		t.Fatalf("expected smart mode graceful shutdown not to enter frozen modal")
	}
}

func TestDaemonDisconnectSmartUnexpectedFreezesAndBlocksInput(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "")
	dir := t.TempDir()
	reg := source.NewRegistry(&testDaemonSource{id: source.NetEase})
	cd := startControllableTestDaemon(t, dir, reg)

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	s1 := seedDaemonSong(t, st, "501", "Frozen Song", "Artist")
	raw, _ := json.Marshal(map[string]any{"song_id": s1.ID})
	if err := corecontrol.CallRPC(context.Background(), dir, "player.play", raw, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("player.play: %v", err)
	}

	m, client := attachTestTUI(t, dir, st, reg)
	m.width, m.height = 100, 30
	waitDaemonModelCondition(t, m, client, 2*time.Second, func() bool {
		return m.state == audio.StatePlaying && m.current != nil && m.current.ID == s1.ID
	})

	// Simulate abrupt core loss (Close without core.shutdown).
	cd.stopAbrupt()

	disc := waitDaemonDisconnectedMsg(t, client, 3*time.Second)
	if disc.Graceful {
		t.Fatalf("expected Graceful=false on abrupt disconnect, got %+v", disc)
	}

	_, cmd := m.Update(disc)
	if cmd != nil {
		t.Fatalf("expected nil cmd on entering frozen modal, got %v", cmd)
	}
	if !m.daemonDisconnected || m.daemonDisconnectGraceful {
		t.Fatalf("expected frozen unexpected disconnect state, got disconnected=%v graceful=%v", m.daemonDisconnected, m.daemonDisconnectGraceful)
	}

	// Local progress interpolation must stay frozen on tickMsg.
	m.position = 15 * time.Second
	m.daemonPosBase = 15 * time.Second
	m.daemonPosAt = time.Now().Add(-5 * time.Second)
	m.Update(tickMsg{})
	if m.position != 15*time.Second {
		t.Fatalf("expected frozen position=15s, got %v", m.position)
	}

	// Normal keys (playback, view switching) and mouse clicks must be intercepted.
	origView := m.view
	for _, k := range []tea.Key{
		{Code: tea.KeySpace, Text: " "},
		{Code: 'n', Text: "n"},
		{Code: '2', Text: "2"},
	} {
		_, keyCmd := m.Update(tea.KeyPressMsg(k))
		if keyCmd != nil {
			t.Fatalf("expected normal key %+v to be intercepted, got cmd %v", k, keyCmd)
		}
		if m.view != origView {
			t.Fatalf("expected view to stay frozen at %v, got %v", origView, m.view)
		}
	}
	_, clickCmd := m.Update(tea.MouseClickMsg(tea.Mouse{X: 2, Y: m.height - 3, Button: tea.MouseLeft}))
	if clickCmd != nil {
		t.Fatalf("expected mouse click to be intercepted while frozen")
	}

	rendered := m.View().Content
	for _, want := range []string{"核心连接已断开", "重启核心并重连", "关闭窗口"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected modal view to contain %q, got:\n%s", want, rendered)
		}
	}
}

func TestDaemonDisconnectPromptModeGracefulFreezes(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, tuiConfigFileName), []byte("on_core_disconnect = \"prompt\"\n"), 0o600); err != nil {
		t.Fatalf("write tui.toml: %v", err)
	}
	reg := source.NewRegistry(&testDaemonSource{id: source.NetEase})
	cd := startControllableTestDaemon(t, dir, reg)

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	m, client := attachTestTUI(t, dir, st, reg)
	m.width, m.height = 100, 30
	if m.disconnectPolicy != DisconnectPrompt {
		t.Fatalf("expected prompt policy from tui.toml, got %q", m.disconnectPolicy)
	}

	if err := corecontrol.CallRPC(context.Background(), dir, "core.shutdown", nil, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("core.shutdown: %v", err)
	}
	<-cd.done

	disc := waitDaemonDisconnectedMsg(t, client, 3*time.Second)
	if !disc.Graceful {
		t.Fatalf("expected Graceful=true, got %+v", disc)
	}

	_, cmd := m.Update(disc)
	if cmd != nil {
		t.Fatalf("expected prompt mode not to quit on graceful shutdown, got %v", cmd)
	}
	if !m.daemonDisconnected || !m.daemonDisconnectGraceful {
		t.Fatalf("expected frozen graceful disconnect modal, got disconnected=%v graceful=%v", m.daemonDisconnected, m.daemonDisconnectGraceful)
	}

	rendered := m.View().Content
	for _, want := range []string{"核心已关闭", "重启核心并重连", "关闭窗口"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("expected modal view to contain %q, got:\n%s", want, rendered)
		}
	}
}

func TestDaemonDisconnectQuitModeUnexpectedQuits(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "quit")
	dir := t.TempDir()
	client := NewDaemonClient(dir)
	t.Cleanup(func() { client.Close() })

	m := NewDaemonModel(nil, nil, nil, client)
	if m.disconnectPolicy != DisconnectQuit {
		t.Fatalf("expected quit policy from env, got %q", m.disconnectPolicy)
	}

	_, cmd := m.Update(daemonDisconnectedMsg{Graceful: false, Err: errors.New("connection reset")})
	if !isQuitCmd(cmd) {
		t.Fatalf("expected quit mode unexpected disconnect to return tea.Quit, got %v", cmd)
	}
	if m.daemonDisconnected {
		t.Fatalf("expected quit mode not to enter frozen modal")
	}
}

func TestDaemonDisconnectModalReconnectAndQuit(t *testing.T) {
	t.Setenv(envOnCoreDisconnectKey, "")
	dir := t.TempDir()
	reg := source.NewRegistry(&testDaemonSource{id: source.NetEase})
	cd1 := startControllableTestDaemon(t, dir, reg)

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	s1 := seedDaemonSong(t, st, "601", "Before Restart", "Artist 1")
	s2 := seedDaemonSong(t, st, "602", "After Restart", "Artist 2")

	raw1, _ := json.Marshal(map[string]any{"song_id": s1.ID})
	if err := corecontrol.CallRPC(context.Background(), dir, "player.play", raw1, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("player.play s1: %v", err)
	}

	m, client := attachTestTUI(t, dir, st, reg)
	m.width, m.height = 100, 30
	waitDaemonModelCondition(t, m, client, 2*time.Second, func() bool {
		return m.current != nil && m.current.ID == s1.ID && m.state == audio.StatePlaying
	})

	// Abruptly stop daemon #1 to trigger frozen modal.
	cd1.stopAbrupt()
	disc := waitDaemonDisconnectedMsg(t, client, 3*time.Second)
	m.Update(disc)
	if !m.daemonDisconnected {
		t.Fatalf("expected frozen modal after abrupt stop")
	}

	// Verify cursor navigation: ↓, ↑, j, k, Tab.
	if m.daemonDisconnectCursor != 0 {
		t.Fatalf("expected initial cursor=0, got %d", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	if m.daemonDisconnectCursor != 1 {
		t.Fatalf("after Down: got %d, want 1", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	if m.daemonDisconnectCursor != 0 {
		t.Fatalf("after Up: got %d, want 0", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'j', Text: "j"}))
	if m.daemonDisconnectCursor != 1 {
		t.Fatalf("after j: got %d, want 1", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: 'k', Text: "k"}))
	if m.daemonDisconnectCursor != 0 {
		t.Fatalf("after k: got %d, want 0", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if m.daemonDisconnectCursor != 1 {
		t.Fatalf("after Tab: got %d, want 1", m.daemonDisconnectCursor)
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if m.daemonDisconnectCursor != 0 {
		t.Fatalf("after second Tab: got %d, want 0", m.daemonDisconnectCursor)
	}

	// First attempt: EnsureFunc fails -> displays error in modal, stays frozen.
	client.EnsureFunc = func(context.Context, string, corecontrol.EnsureOptions) error {
		return errors.New("start daemon failed")
	}
	_, failCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	if failCmd == nil {
		t.Fatalf("expected reconnect cmd on pressing r")
	}
	if !m.daemonReconnecting {
		t.Fatalf("expected daemonReconnecting=true while reconnecting")
	}
	if !strings.Contains(m.View().Content, "正在重启核心...") {
		t.Fatalf("expected modal to show '正在重启核心...', got:\n%s", m.View().Content)
	}
	m.Update(failCmd())
	if m.daemonReconnecting || !m.daemonDisconnected {
		t.Fatalf("expected reconnect failure to stay frozen, reconnecting=%v disconnected=%v", m.daemonReconnecting, m.daemonDisconnected)
	}
	if !strings.Contains(m.View().Content, "start daemon failed") {
		t.Fatalf("expected modal to display reconnect error, got:\n%s", m.View().Content)
	}

	// Second attempt: EnsureFunc starts daemon #2 and plays s2 -> press Enter on option 0.
	ensureCalls := 0
	client.EnsureFunc = func(_ context.Context, targetDir string, _ corecontrol.EnsureOptions) error {
		ensureCalls++
		startControllableTestDaemon(t, targetDir, reg)
		raw2, _ := json.Marshal(map[string]any{"song_id": s2.ID})
		if err := corecontrol.CallRPC(context.Background(), targetDir, "player.play", raw2, func(json.RawMessage) error { return nil }); err != nil {
			return err
		}
		// Wait until daemon #2 loads s2.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			var snap daemonPlayerState
			if err := client.Call(context.Background(), "player.state", nil, &snap); err == nil && snap.Current != nil && snap.Current.ID == s2.ID {
				return nil
			}
			time.Sleep(15 * time.Millisecond)
		}
		return nil
	}

	_, okCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if okCmd == nil {
		t.Fatalf("expected reconnect cmd on pressing Enter at cursor 0")
	}
	reconnMsg := okCmd()
	m.Update(reconnMsg)

	if ensureCalls != 1 {
		t.Fatalf("expected EnsureFunc called once, got %d", ensureCalls)
	}
	if m.daemonDisconnected {
		t.Fatalf("expected modal unfrozen after successful reconnect")
	}
	if m.current == nil || m.current.ID != s2.ID {
		t.Fatalf("expected synced current=%s after reconnect, got %+v", s2.ID, m.current)
	}
	if strings.Contains(m.View().Content, "核心连接已断开") {
		t.Fatalf("expected disconnect modal cleared from View after reconnect")
	}

	// Confirm event subscription was resumed: changing mode on daemon #2 propagates to TUI.
	rawMode, _ := json.Marshal(map[string]any{"mode": "shuffle"})
	if err := corecontrol.CallRPC(context.Background(), dir, "player.mode", rawMode, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("player.mode: %v", err)
	}
	waitDaemonModelCondition(t, m, client, 2*time.Second, func() bool {
		return m.mode == modeShuffle
	})

	// Selecting "关闭窗口" via Enter at cursor 1 returns tea.Quit.
	m.Update(daemonDisconnectedMsg{Graceful: false, Err: errors.New("lost again")})
	if !m.daemonDisconnected {
		t.Fatalf("expected frozen modal")
	}
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	_, quitCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if !isQuitCmd(quitCmd) {
		t.Fatalf("expected selecting '关闭窗口' via Enter to return tea.Quit")
	}

	// Also verify q / Esc / Ctrl+C shortcuts return tea.Quit.
	for _, k := range []tea.Key{
		{Code: 'q', Text: "q"},
		{Code: tea.KeyEscape},
		{Code: 'c', Mod: tea.ModCtrl},
	} {
		m2 := NewDaemonModel(nil, nil, nil, NewDaemonClient(t.TempDir()))
		m2.Update(daemonDisconnectedMsg{Graceful: false, Err: errors.New("lost")})
		_, qCmd := m2.Update(tea.KeyPressMsg(k))
		if !isQuitCmd(qCmd) {
			t.Fatalf("expected key %+v in disconnect modal to return tea.Quit", k)
		}
	}
}
