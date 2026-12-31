package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type testDaemonEngine struct {
	mu          sync.Mutex
	playbackID  string
	seq         uint64
	stream      media.Stream
	state       media.State
	pos         time.Duration
	dur         time.Duration
	volume      float64
	compDB      float64
	autoGain    bool
	autoGainSup bool
	events      chan session.EngineEvent
}

func newTestDaemonEngine() *testDaemonEngine {
	return &testDaemonEngine{
		state:       media.StateIdle,
		dur:         3 * time.Minute,
		volume:      0.8,
		autoGainSup: true,
		events:      make(chan session.EngineEvent, 32),
	}
}

func (e *testDaemonEngine) Load(_ context.Context, playbackID string, stream media.Stream, at time.Duration, intent session.PlayIntent) error {
	e.mu.Lock()
	e.playbackID = playbackID
	e.seq = 1
	e.stream = stream
	e.pos = at
	if intent.PlayWhenReady {
		e.state = media.StatePlaying
	} else {
		e.state = media.StatePaused
	}
	ev := session.EngineEvent{
		PlaybackID: playbackID,
		Seq:        e.seq,
		Type:       media.EventStateChanged,
		State:      e.state,
		Position:   e.pos,
		Duration:   e.dur,
	}
	e.mu.Unlock()
	e.events <- ev
	return nil
}

func (e *testDaemonEngine) Pause(_ context.Context, playbackID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.state = media.StatePaused
	return nil
}

func (e *testDaemonEngine) Resume(_ context.Context, playbackID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.state = media.StatePlaying
	return nil
}

func (e *testDaemonEngine) Stop(_ context.Context, playbackID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.playbackID = ""
	e.state = media.StateIdle
	e.pos = 0
	return nil
}

func (e *testDaemonEngine) Seek(_ context.Context, playbackID string, at time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.pos = at
	return nil
}

func (e *testDaemonEngine) SetVolume(_ context.Context, _ string, v float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.volume = v
	return nil
}

func (e *testDaemonEngine) SetCompensationDB(_ context.Context, _ string, db float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.compDB = db
	return nil
}

func (e *testDaemonEngine) SetAutoGain(_ context.Context, _ string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.autoGain = on
	return nil
}

func (e *testDaemonEngine) SetSpeed(_ context.Context, _ string, _ float64) error {
	return nil
}

func (e *testDaemonEngine) AutoGainSupported() bool            { return e.autoGainSup }
func (e *testDaemonEngine) Events() <-chan session.EngineEvent { return e.events }
func (e *testDaemonEngine) Position() time.Duration            { e.mu.Lock(); defer e.mu.Unlock(); return e.pos }
func (e *testDaemonEngine) Duration() time.Duration            { e.mu.Lock(); defer e.mu.Unlock(); return e.dur }
func (e *testDaemonEngine) State() media.State                 { e.mu.Lock(); defer e.mu.Unlock(); return e.state }
func (e *testDaemonEngine) CurrentStream() media.Stream {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stream
}

type testDaemonSource struct {
	id source.ID
}

func (f *testDaemonSource) ID() source.ID           { return f.id }
func (f *testDaemonSource) Name() string            { return string(f.id) }
func (f *testDaemonSource) Mark() string            { return "F" }
func (f *testDaemonSource) Caps() source.Capability { return source.CapSearch }
func (f *testDaemonSource) LoggedIn() bool          { return false }
func (f *testDaemonSource) User() source.User       { return source.User{} }
func (f *testDaemonSource) Account(context.Context) (source.User, error) {
	return source.User{}, nil
}
func (f *testDaemonSource) SetSession(map[string]string) {}
func (f *testDaemonSource) Session() map[string]string   { return nil }
func (f *testDaemonSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (f *testDaemonSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (f *testDaemonSource) Logout() {}
func (f *testDaemonSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (f *testDaemonSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Page:       max(1, ref.Page),
			Title:      "Track " + ref.ExternalID,
			Artist:     "Tester",
			Duration:   180,
		},
		Stream: source.Stream{
			URL:      "http://example.invalid/audio.mp3",
			Codec:    "mp3",
			Duration: 3 * time.Minute,
			Quality:  "high",
		},
	}, nil
}
func (f *testDaemonSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (f *testDaemonSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (f *testDaemonSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}
func (f *testDaemonSource) ParseTarget(string, int) (source.Ref, bool, error) {
	return source.Ref{}, false, nil
}
func (f *testDaemonSource) LoginAppName() string { return "Test" }

func startTestDaemon(t *testing.T) (string, *store.Store, *source.Registry) {
	t.Helper()
	dir := t.TempDir()
	eng := newTestDaemonEngine()
	src := &testDaemonSource{id: source.NetEase}
	reg := source.NewRegistry(src)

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
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
		<-done
	})

	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// Wait briefly for socket to accept connections.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	for {
		if err := corecontrol.CallRPC(waitCtx, dir, "player.state", nil, func(json.RawMessage) error { return nil }); err == nil {
			break
		}
		if waitCtx.Err() != nil {
			t.Fatalf("daemon socket not ready")
		}
		time.Sleep(15 * time.Millisecond)
	}
	return dir, st, reg
}

func seedDaemonSong(t *testing.T, st *store.Store, extID, title, artist string) store.Song {
	t.Helper()
	s := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: extID,
		Page:     1,
		Title:    title,
		Artist:   artist,
		Duration: 180,
	})
	s, err := st.UpsertSong(s)
	if err != nil {
		t.Fatalf("UpsertSong: %v", err)
	}
	return s
}

func attachTestTUI(t *testing.T, dir string, st *store.Store, reg *source.Registry) (*Model, *DaemonClient) {
	t.Helper()
	client := NewDaemonClient(dir)
	t.Cleanup(func() { client.Close() })
	m := NewDaemonModel(reg, st, nil, client)
	snapMsg := m.daemonFetchSnapshotCmd()()
	m.Update(snapMsg)
	return m, client
}

func waitForDaemonCondition(t *testing.T, m *Model, client *DaemonClient, timeout time.Duration, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !check() {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("timed out waiting for daemon event condition (state=%v current=%+v mode=%v queueLen=%d note=%q)", m.state, m.current, m.mode, len(m.queue), m.note.text)
		}
		select {
		case msg := <-client.events:
			_, cmd := m.Update(msg)
			if cmd != nil {
				// Execute immediate queue fetch cmds if returned by queue.updated.
				runSyncSubCmd(m, cmd)
			}
		case <-time.After(minDuration(remaining, 25*time.Millisecond)):
		}
	}
}

func runSyncSubCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	// Run single-shot commands (like daemonFetchQueueCmd / daemonRPCResultMsg) without blocking on waitDaemonEventCmd.
	done := make(chan tea.Msg, 1)
	go func() {
		done <- cmd()
	}()
	select {
	case msg := <-done:
		switch msg := msg.(type) {
		case daemonQueueMsg, daemonSnapshotMsg, daemonRPCResultMsg, daemonEventMsg, daemonResyncMsg,
			daemonDownloadTasksMsg, downloadsMsg, downloadedSetMsg, syncStatusMsg:
			m.Update(msg)
		case tea.BatchMsg:
			for _, sub := range msg {
				runSyncSubCmd(m, sub)
			}
		}
	case <-time.After(100 * time.Millisecond):
	}
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func TestDaemonClientAttachSnapshotAndControls(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	s1 := seedDaemonSong(t, st, "101", "Song One", "Artist A")
	s2 := seedDaemonSong(t, st, "102", "Song Two", "Artist B")

	// Play s1 on daemon before TUI attaches.
	raw, _ := json.Marshal(map[string]any{"song_id": s1.ID})
	if err := corecontrol.CallRPC(context.Background(), dir, "player.play", raw, func(json.RawMessage) error { return nil }); err != nil {
		t.Fatalf("player.play: %v", err)
	}
	// Wait until daemon enters playing state.
	var stSnap daemonPlayerState
	adminClient := NewDaemonClient(dir)
	defer adminClient.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := adminClient.Call(context.Background(), "player.state", nil, &stSnap); err == nil && stSnap.State == "playing" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if stSnap.State != "playing" {
		t.Fatalf("expected daemon playing, got %q", stSnap.State)
	}

	// Attach TUI thin client.
	m, client := attachTestTUI(t, dir, st, reg)
	if m.current == nil || m.current.ID != s1.ID {
		t.Fatalf("expected attached current=%s, got %+v", s1.ID, m.current)
	}
	if m.state != media.StatePlaying {
		t.Fatalf("expected attached state=playing, got %v", m.state)
	}
	if len(m.queue) != 1 || m.queue[0].ID != s1.ID {
		t.Fatalf("expected attached queue=[%s], got %+v", s1.ID, m.queue)
	}

	// TUI controls route through RPC: enqueue s2, change volume, mute, change mode.
	if cmd := m.enqueueSong(s2); cmd != nil {
		m.Update(cmd())
	}
	waitForDaemonCondition(t, m, client, 2*time.Second, func() bool {
		return len(m.queue) == 2 && m.queue[1].ID == s2.ID
	})

	if cmd := m.changeVolume(-0.2); cmd != nil {
		m.Update(cmd())
	}
	if cmd := m.setMode(modeLoopOne); cmd != nil {
		m.Update(cmd())
	}
	waitForDaemonCondition(t, m, client, 2*time.Second, func() bool {
		return m.mode == modeLoopOne
	})

	// Verify daemon state matches TUI commands.
	if err := adminClient.Call(context.Background(), "player.state", nil, &stSnap); err != nil {
		t.Fatalf("player.state: %v", err)
	}
	if stSnap.Mode != "loop_one" {
		t.Fatalf("expected daemon mode=loop_one, got %q", stSnap.Mode)
	}
	if stSnap.Queue.Length != 2 {
		t.Fatalf("expected daemon queue len=2, got %d", stSnap.Queue.Length)
	}
}

func TestDaemonClientExternalSeekAndLyricSync(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	s1 := seedDaemonSong(t, st, "201", "Lyric Song", "Singer")

	admin := NewDaemonClient(dir)
	defer admin.Close()
	if err := admin.Call(context.Background(), "player.play", map[string]any{"song_id": s1.ID}, nil); err != nil {
		t.Fatalf("player.play: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var stSnap daemonPlayerState
		if err := admin.Call(context.Background(), "player.state", nil, &stSnap); err == nil && stSnap.State == "playing" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	m, client := attachTestTUI(t, dir, st, reg)
	m.lyricLines = []lyrics.Line{
		{StartMS: 0, Text: "Line 0"},
		{StartMS: 20000, Text: "Line 1"},
		{StartMS: 40000, Text: "Line 2"},
		{StartMS: 60000, Text: "Line 3"},
	}
	m.lyricFollow = true
	m.syncLyricIndex()
	if m.lyricIdx != 0 {
		t.Fatalf("expected initial lyricIdx=0, got %d", m.lyricIdx)
	}

	// Simulate smooth local interpolation on tickMsg.
	m.daemonPosBase = 21 * time.Second
	m.daemonPosAt = time.Now().Add(-500 * time.Millisecond)
	m.Update(tickMsg{})
	if m.position < 21*time.Second || m.lyricIdx != 1 {
		t.Fatalf("expected smooth tick interpolation to ~21.5s & lyricIdx=1, got pos=%v lyricIdx=%d", m.position, m.lyricIdx)
	}

	// External CLI/MCP seek to 45s -> daemon broadcasts playback.seeked -> TUI immediately syncs position & lyric line.
	if err := admin.Call(context.Background(), "player.seek", map[string]any{"position_ms": int64(45000)}, nil); err != nil {
		t.Fatalf("external player.seek: %v", err)
	}
	waitForDaemonCondition(t, m, client, 2*time.Second, func() bool {
		return m.position == 45*time.Second && m.lyricIdx == 2 && m.lyricFocus == 2
	})

	// Restart from the TUI and verify the daemon moved too.
	m.keys = defaultKeys
	_, cmd := m.Update(keyPress("", tea.KeyHome))
	if cmd == nil || m.position != 0 || m.lyricIdx != 0 || m.lyricFocus != 0 {
		t.Fatalf("restart should reset the position and lyrics: %+v", m.playerState())
	}
	m.Update(cmd())
	var snap daemonPlayerState
	if err := admin.Call(t.Context(), "player.state", nil, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.Current == nil || snap.Current.ID != s1.ID || snap.PositionMS != 0 || snap.State != "playing" {
		t.Fatalf("daemon should restart the same track: %+v", snap)
	}
}

func TestDaemonRestartKeyPausedClip(t *testing.T) {
	m := fixtureModel()
	m.store = nil
	m.sources = nil
	m.daemon = NewDaemonClient(t.TempDir())
	t.Cleanup(m.daemon.Close)
	m.state = media.StatePaused
	clip := store.Clip{StartMS: 12345, EndMS: 60000}
	m.Update(daemonClipLoadedMsg{songID: m.current.ID, clip: clip})

	_, cmd := m.Update(keyPress("", tea.KeyHome))
	if cmd == nil || m.position.Milliseconds() != clip.StartMS || m.daemonPosBase != m.position || m.state != media.StatePaused {
		t.Fatalf("TUI 应请求跳转并立即定位到已保存的片段起点，保持暂停: %+v", m.playerState())
	}
}

func TestDaemonClientDetachKeepsPlayingAndReattach(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	s1 := seedDaemonSong(t, st, "301", "Persistent Track", "Band")

	m1, _ := attachTestTUI(t, dir, st, reg)
	if cmd := m1.playSong(s1); cmd != nil {
		m1.Update(cmd())
	}
	// Wait until daemon is playing s1.
	admin := NewDaemonClient(dir)
	defer admin.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var stSnap daemonPlayerState
		if err := admin.Call(context.Background(), "player.state", nil, &stSnap); err == nil && stSnap.State == "playing" && stSnap.Current != nil && stSnap.Current.ID == s1.ID {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Detach TUI #1 via shutdown (simulating pressing 'q' or closing terminal).
	m1.shutdown()

	// Daemon MUST still be running and playing s1!
	var afterDetach daemonPlayerState
	if err := admin.Call(context.Background(), "player.state", nil, &afterDetach); err != nil {
		t.Fatalf("daemon should remain alive after TUI detach: %v", err)
	}
	if afterDetach.State != "playing" || afterDetach.Current == nil || afterDetach.Current.ID != s1.ID {
		t.Fatalf("expected daemon still playing %s after detach, got %+v", s1.ID, afterDetach)
	}

	// Re-attach TUI #2 seamlessly.
	m2, _ := attachTestTUI(t, dir, st, reg)
	if m2.current == nil || m2.current.ID != s1.ID || m2.state != media.StatePlaying {
		t.Fatalf("expected TUI #2 to seamlessly attach to playing %s, got state=%v current=%+v", s1.ID, m2.state, m2.current)
	}
}

func TestDaemonClientMultiTUIConcurrentAttach(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	s1 := seedDaemonSong(t, st, "401", "Shared Song", "Duo")

	// Two TUIs attach concurrently without any single-instance lock conflict.
	m1, c1 := attachTestTUI(t, dir, st, reg)
	m2, c2 := attachTestTUI(t, dir, st, reg)

	// TUI #1 starts playing s1 and switches mode to shuffle.
	if cmd := m1.playSong(s1); cmd != nil {
		m1.Update(cmd())
	}
	if cmd := m1.setMode(modeShuffle); cmd != nil {
		m1.Update(cmd())
	}

	// Both TUI #1 and TUI #2 observe the live track, playing state, and shuffle mode.
	waitForDaemonCondition(t, m1, c1, 2*time.Second, func() bool {
		return m1.current != nil && m1.current.ID == s1.ID && m1.state == media.StatePlaying && m1.mode == modeShuffle
	})
	waitForDaemonCondition(t, m2, c2, 2*time.Second, func() bool {
		return m2.current != nil && m2.current.ID == s1.ID && m2.state == media.StatePlaying && m2.mode == modeShuffle
	})
}

func TestDaemonClientDesktopNotificationsToggleAndSync(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	m1, c1 := attachTestTUI(t, dir, st, reg)
	m2, c2 := attachTestTUI(t, dir, st, reg)

	if m1.desktopNotifications || m2.desktopNotifications {
		t.Fatalf("desktop_notifications 应默认关闭: m1=%v m2=%v", m1.desktopNotifications, m2.desktopNotifications)
	}

	// 命令面板应展示关闭状态文案。
	m1.openPalette()
	foundLabel := ""
	for _, item := range m1.paletteItems() {
		if item.action == palDesktopNotifications {
			foundLabel = item.label
			break
		}
	}
	if foundLabel != "桌面通知：已关闭（点击开启）" {
		t.Fatalf("命令面板文案不符: %q", foundLabel)
	}

	// 通过 palDesktopNotifications 开启，应走 settings.set 并通过 playback.settings 同步到第二个 TUI。
	cmd := m1.runPaletteAction(palDesktopNotifications)
	if cmd == nil {
		t.Fatal("daemon 模式下切换桌面通知应返回 RPC 命令")
	}
	m1.Update(cmd())
	if !m1.desktopNotifications {
		t.Fatal("切换后 m1.desktopNotifications 应为 true")
	}
	if !strings.Contains(m1.note.text, "桌面通知已开启") {
		t.Fatalf("开启提示不符: %q", m1.note.text)
	}

	waitForDaemonCondition(t, m2, c2, 2*time.Second, func() bool {
		return m2.desktopNotifications
	})

	// 再次通过 palDesktopNotifications 关闭，验证回写与同步。
	foundLabel = ""
	for _, item := range m2.paletteItems() {
		if item.action == palDesktopNotifications {
			foundLabel = item.label
			break
		}
	}
	if foundLabel != "桌面通知：已开启（点击关闭）" {
		t.Fatalf("开启态命令面板文案不符: %q", foundLabel)
	}

	cmd = m2.runPaletteAction(palDesktopNotifications)
	if cmd == nil {
		t.Fatal("关闭桌面通知应返回 RPC 命令")
	}
	m2.Update(cmd())
	waitForDaemonCondition(t, m1, c1, 2*time.Second, func() bool {
		return !m1.desktopNotifications
	})
}

func TestDaemonClientMultiChannelNotificationTogglesSync(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	m1, c1 := attachTestTUI(t, dir, st, reg)
	m2, c2 := attachTestTUI(t, dir, st, reg)

	// 验证初始默认值：notifySound=false, notifyPetBubble=true, notifyMusicCard=true。
	if m1.notifySound || m2.notifySound {
		t.Fatalf("notify_sound 应默认关闭: m1=%v m2=%v", m1.notifySound, m2.notifySound)
	}
	if !m1.notifyPetBubble || !m2.notifyPetBubble {
		t.Fatalf("notify_pet_bubble 应默认开启: m1=%v m2=%v", m1.notifyPetBubble, m2.notifyPetBubble)
	}
	if !m1.notifyMusicCard || !m2.notifyMusicCard {
		t.Fatalf("notify_music_card 应默认开启: m1=%v m2=%v", m1.notifyMusicCard, m2.notifyMusicCard)
	}

	paletteLabel := func(m *Model, act paletteAction) string {
		for _, item := range m.paletteItems() {
			if item.action == act {
				return item.label
			}
		}
		return ""
	}
	if got := paletteLabel(m1, palNotifySound); got != "通知提示音：已关闭（点击开启）" {
		t.Fatalf("palNotifySound 文案不符: %q", got)
	}
	if got := paletteLabel(m1, palNotifyPetBubble); got != "桌宠切歌气泡：已开启（点击关闭）" {
		t.Fatalf("palNotifyPetBubble 文案不符: %q", got)
	}
	if got := paletteLabel(m1, palNotifyMusicCard); got != "桌宠音乐卡片：已开启（点击关闭）" {
		t.Fatalf("palNotifyMusicCard 文案不符: %q", got)
	}

	// 1. 切换通知提示音：false -> true -> false
	if cmd := m1.runPaletteAction(palNotifySound); cmd != nil {
		m1.Update(cmd())
	}
	if !m1.notifySound || !strings.Contains(m1.note.text, "通知提示音已开启") {
		t.Fatalf("开启通知提示音状态/提示不符: on=%v note=%q", m1.notifySound, m1.note.text)
	}
	waitForDaemonCondition(t, m2, c2, 2*time.Second, func() bool { return m2.notifySound })
	if got := paletteLabel(m2, palNotifySound); got != "通知提示音：已开启（点击关闭）" {
		t.Fatalf("开启态 palNotifySound 文案不符: %q", got)
	}

	// 2. 切换桌宠切歌气泡：true -> false
	if cmd := m1.runPaletteAction(palNotifyPetBubble); cmd != nil {
		m1.Update(cmd())
	}
	if m1.notifyPetBubble || !strings.Contains(m1.note.text, "桌宠切歌气泡已关闭") {
		t.Fatalf("关闭桌宠切歌气泡状态/提示不符: on=%v note=%q", m1.notifyPetBubble, m1.note.text)
	}
	waitForDaemonCondition(t, m2, c2, 2*time.Second, func() bool { return !m2.notifyPetBubble })

	// 3. 切换桌宠音乐卡片：true -> false，并由 m2 重新打开同步回 m1
	if cmd := m1.runPaletteAction(palNotifyMusicCard); cmd != nil {
		m1.Update(cmd())
	}
	if m1.notifyMusicCard || !strings.Contains(m1.note.text, "桌宠音乐卡片已关闭") {
		t.Fatalf("关闭桌宠音乐卡片状态/提示不符: on=%v note=%q", m1.notifyMusicCard, m1.note.text)
	}
	waitForDaemonCondition(t, m2, c2, 2*time.Second, func() bool { return !m2.notifyMusicCard })

	if cmd := m2.runPaletteAction(palNotifyMusicCard); cmd != nil {
		m2.Update(cmd())
	}
	waitForDaemonCondition(t, m1, c1, 2*time.Second, func() bool { return m1.notifyMusicCard })
}

func TestThinClientDownloadsFailureSectionKeys(t *testing.T) {
	dir, st, reg := startTestDaemon(t)
	sFail := seedDaemonSong(t, st, "601", "Daemon Fail Song", "Artist F")

	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)
	m := NewThinDaemonModel(client)
	m.width, m.height = 100, 28
	_ = reg

	snap := client.FetchSnapshot(context.Background())
	if snap.err != nil {
		t.Fatalf("FetchSnapshot: %v", snap.err)
	}
	m.applyDaemonSnapshot(snap)

	// 注入一个失败任务快照，验证下载页渲染失败区及按键触发对应 daemon download.action。
	m.daemonDownloadTasks = []daemonDownloadTask{{
		ID:      7,
		SongID:  sFail.ID,
		Title:   sFail.Title,
		Song:    &daemonSongInfo{ID: sFail.ID, Title: sFail.Title, Artist: sFail.Artist, Source: sFail.Source, RemoteID: sFail.RemoteID},
		State:   "failed",
		Error:   "HTTP 403",
		Quality: "auto",
	}}
	m.view = viewDownloads
	m.downloadIdx = 0

	body := strings.Join(m.renderDownloads(10), "\n")
	if !strings.Contains(body, "失败任务 · 1 个") || !strings.Contains(body, "Daemon Fail Song") || !strings.Contains(body, "HTTP 403") {
		t.Fatalf("薄客户端下载页应显示失败区:\n%s", body)
	}

	// 测试 enter / W / R / x / X 在薄客户端下均返回非空 RPC 命令。
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"enter", keyPress("", tea.KeyEnter)},
		{"W", keyPress("W", 'W')},
		{"R", keyPress("R", 'R')},
		{"x", keyPress("x", 'x')},
		{"X", keyPress("X", 'X')},
	} {
		_, cmd := m.Update(tc.key)
		if cmd == nil {
			t.Fatalf("薄客户端失败行按 %s 应返回 RPC 命令", tc.name)
		}
	}
}
