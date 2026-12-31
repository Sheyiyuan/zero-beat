package daemon

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/core/tray"
)

// fakeEngine 是用于无头单元测试的 mock session.Engine。
type fakeEngine struct {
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
	speed       float64
	events      chan session.EngineEvent
}

func newFakeEngine() *fakeEngine {
	return &fakeEngine{
		state:       media.StateIdle,
		dur:         3 * time.Minute,
		volume:      0.8,
		speed:       1.0,
		autoGainSup: true,
		events:      make(chan session.EngineEvent, 32),
	}
}

func (e *fakeEngine) Load(_ context.Context, playbackID string, stream media.Stream, at time.Duration, intent session.PlayIntent) error {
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

func (e *fakeEngine) Pause(_ context.Context, playbackID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.state = media.StatePaused
	return nil
}

func (e *fakeEngine) Resume(_ context.Context, playbackID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.state = media.StatePlaying
	return nil
}

func (e *fakeEngine) Stop(_ context.Context, playbackID string) error {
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

func (e *fakeEngine) Seek(_ context.Context, playbackID string, at time.Duration) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if playbackID != e.playbackID {
		return session.ErrStalePlayback
	}
	e.pos = at
	return nil
}

func (e *fakeEngine) SetVolume(_ context.Context, _ string, v float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.volume = v
	return nil
}

func (e *fakeEngine) SetCompensationDB(_ context.Context, _ string, db float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.compDB = db
	return nil
}

func (e *fakeEngine) SetAutoGain(_ context.Context, _ string, on bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.autoGain = on
	return nil
}

func (e *fakeEngine) SetSpeed(_ context.Context, _ string, speed float64) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.speed = speed
	return nil
}

func (e *fakeEngine) AutoGainSupported() bool            { return e.autoGainSup }
func (e *fakeEngine) Events() <-chan session.EngineEvent { return e.events }

func (e *fakeEngine) Position() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pos
}

func (e *fakeEngine) Duration() time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.dur
}

func (e *fakeEngine) State() media.State {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

func (e *fakeEngine) CurrentStream() media.Stream {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stream
}

// fakeSource 提供可解析音流的测试音源，避免访问外部网络。
type fakeSource struct {
	id source.ID
}

func (f *fakeSource) ID() source.ID           { return f.id }
func (f *fakeSource) Name() string            { return string(f.id) }
func (f *fakeSource) Mark() string            { return "F" }
func (f *fakeSource) Caps() source.Capability { return source.CapSearch }
func (f *fakeSource) LoggedIn() bool          { return false }
func (f *fakeSource) User() source.User       { return source.User{} }
func (f *fakeSource) Account(context.Context) (source.User, error) {
	return source.User{}, nil
}
func (f *fakeSource) SetSession(map[string]string) {}
func (f *fakeSource) Session() map[string]string   { return nil }
func (f *fakeSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{}, nil
}
func (f *fakeSource) PollQRLogin(context.Context, string) (source.LoginStatus, error) {
	return source.LoginStatus{}, nil
}
func (f *fakeSource) Logout() {}
func (f *fakeSource) Search(context.Context, string, int) (source.SearchPage, error) {
	return source.SearchPage{}, nil
}
func (f *fakeSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	return source.Resolved{
		Stream: source.Stream{
			URL: "http://127.0.0.1/mock/" + ref.ExternalID,
		},
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Duration:   180,
		},
	}, nil
}
func (f *fakeSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return nil, "", nil
}
func (f *fakeSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return nil, nil
}
func (f *fakeSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return nil, nil
}

type fakeTray struct {
	mu         sync.Mutex
	started    bool
	closed     bool
	startCount int
	closeCount int
	states     []tray.State
	cb         tray.Callbacks
	onStart    func()
	onClose    func()
	onUpdate   func(tray.State)
}

func (t *fakeTray) Start(context.Context) error {
	if t.onStart != nil {
		t.onStart()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.started = true
	t.startCount++
	return nil
}

func (t *fakeTray) Update(st tray.State) {
	if t.onUpdate != nil {
		t.onUpdate(st)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.states = append(t.states, st)
}

func (t *fakeTray) Close() error {
	if t.onClose != nil {
		t.onClose()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	t.closeCount++
	return nil
}

type fakeSysMedia struct {
	mu    sync.Mutex
	snaps []sysmedia.Snapshot
	cmds  chan sysmedia.Command
}

func newFakeSysMedia() *fakeSysMedia {
	return &fakeSysMedia{cmds: make(chan sysmedia.Command, 8)}
}

func (m *fakeSysMedia) Publish(s sysmedia.Snapshot) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.snaps = append(m.snaps, s)
}

func (m *fakeSysMedia) Commands() <-chan sysmedia.Command { return m.cmds }
func (m *fakeSysMedia) Close()                            {}

func callJSONRPC(t *testing.T, dir, method string, params any) json.RawMessage {
	t.Helper()
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal params for %s: %v", method, err)
		}
		rawParams = b
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var result json.RawMessage
	err := control.CallRPC(ctx, dir, method, rawParams, func(reply json.RawMessage) error {
		var resp struct {
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(reply, &resp); err != nil {
			return err
		}
		result = resp.Result
		return nil
	})
	if err != nil {
		t.Fatalf("CallRPC %s failed: %v", method, err)
	}
	return result
}

func startTestDaemon(t *testing.T, opts Options) (*Daemon, string, <-chan error) {
	t.Helper()
	if opts.DataDir == "" {
		opts.DataDir = t.TempDir()
	}
	if opts.Engine == nil && !opts.DisableAudio {
		opts.Engine = newFakeEngine()
	}
	if opts.Sources == nil {
		opts.Sources = source.NewRegistry(&fakeSource{id: source.NetEase})
	}
	if opts.Version == "" {
		opts.Version = "1.0.0-test"
	}
	if opts.SysMedia == nil {
		opts.DisableMPRIS = true
	}
	if opts.Tray == nil && opts.TrayFactory == nil {
		opts.DisableTray = true
	}
	if opts.Notifier == nil {
		opts.DisableNotifications = true
	}

	d, err := New(context.Background(), opts)
	if err != nil {
		t.Fatalf("daemon.New failed: %v", err)
	}
	done := make(chan error, 1)
	finished := make(chan struct{})
	runCtx, cancel := context.WithCancel(context.Background())
	go func() {
		err := d.Run(runCtx)
		done <- err
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
		}
	})

	// 等待 socket 就绪。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ctx, c := context.WithTimeout(context.Background(), 200*time.Millisecond)
		err := control.CallRPC(ctx, opts.DataDir, control.MethodCoreInfo, nil, func(json.RawMessage) error { return nil })
		c()
		if err == nil {
			return d, opts.DataDir, done
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("daemon did not become ready on %s", opts.DataDir)
	return nil, "", nil
}

func seedSongs(t *testing.T, d *Daemon, songs ...store.Song) {
	t.Helper()
	st := d.Session().Store()
	for _, s := range songs {
		if _, err := st.UpsertSong(store.NormalizeSong(s)); err != nil {
			t.Fatalf("UpsertSong(%s): %v", s.ID, err)
		}
	}
}

func TestDaemonCoreInfoAndShutdown(t *testing.T) {
	_, dir, done := startTestDaemon(t, Options{Version: "1.2.3-test"})

	raw := callJSONRPC(t, dir, control.MethodCoreInfo, nil)
	var info control.CoreInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v", err)
	}
	if info.Version != "1.2.3-test" {
		t.Fatalf("version = %q, want 1.2.3-test", info.Version)
	}
	if info.PID != os.Getpid() {
		t.Fatalf("pid = %d, want %d", info.PID, os.Getpid())
	}
	if info.DataDir != dir {
		t.Fatalf("data_dir = %q, want %q", info.DataDir, dir)
	}
	if info.SocketPath != control.SocketPath(dir) {
		t.Fatalf("socket_path = %q, want %q", info.SocketPath, control.SocketPath(dir))
	}

	// core.shutdown 必须先返回正常响应，再优雅关闭守护进程并删除 socket。
	shutRaw := callJSONRPC(t, dir, control.MethodCoreShutdown, nil)
	var shutResp struct {
		ShuttingDown bool `json:"shutting_down"`
	}
	if err := json.Unmarshal(shutRaw, &shutResp); err != nil {
		t.Fatalf("unmarshal core.shutdown: %v", err)
	}
	if !shutResp.ShuttingDown {
		t.Fatalf("shutting_down = false, want true")
	}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error after core.shutdown: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after core.shutdown")
	}

	if _, err := os.Stat(control.SocketPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("control.sock should be removed after shutdown, stat err = %v", err)
	}
}

func TestDaemonPlayerRPCAndSeekEvent(t *testing.T) {
	eng := newFakeEngine()
	sm := newFakeSysMedia()
	d, dir, _ := startTestDaemon(t, Options{Engine: eng, SysMedia: sm})

	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "1001", Title: "Song One", Artist: "Artist A", Duration: 180})
	s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "1002", Title: "Song Two", Artist: "Artist B", Duration: 200})
	seedSongs(t, d, s1, s2)

	// 1. player.play
	playRaw := callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	var accepted playerAccepted
	if err := json.Unmarshal(playRaw, &accepted); err != nil {
		t.Fatalf("unmarshal player.play: %v", err)
	}
	if !accepted.Started {
		t.Fatalf("expected started=true")
	}

	// 等待异步解析完成并进入 playing 状态。
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		stateRaw := callJSONRPC(t, dir, "player.state", nil)
		var st map[string]any
		_ = json.Unmarshal(stateRaw, &st)
		if st["state"] == "playing" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	stateRaw := callJSONRPC(t, dir, "player.state", nil)
	var stateMap map[string]any
	if err := json.Unmarshal(stateRaw, &stateMap); err != nil {
		t.Fatalf("unmarshal player.state: %v", err)
	}
	if stateMap["state"] != "playing" {
		t.Fatalf("state = %v, want playing", stateMap["state"])
	}

	// 2. player.seek 必须立即广播 playback.seeked（含 position_ms, duration_ms, state）。
	initialBatch, _ := d.Events().Read("")
	callJSONRPC(t, dir, "player.seek", map[string]any{"position_ms": 42000})

	seekBatch, _ := d.Events().Read(initialBatch.Cursor)
	foundSeek := false
	for _, ev := range seekBatch.Events {
		if ev.Type == control.EventPlaybackSeeked {
			var payload map[string]any
			if err := json.Unmarshal(ev.Data, &payload); err != nil {
				t.Fatalf("unmarshal playback.seeked: %v", err)
			}
			if int64(payload["position_ms"].(float64)) != 42000 {
				t.Fatalf("seeked position_ms = %v, want 42000", payload["position_ms"])
			}
			if _, ok := payload["duration_ms"]; !ok {
				t.Fatalf("playback.seeked missing duration_ms")
			}
			if _, ok := payload["state"]; !ok {
				t.Fatalf("playback.seeked missing state")
			}
			foundSeek = true
		}
	}
	if !foundSeek {
		t.Fatalf("expected %q event after player.seek, got %+v", control.EventPlaybackSeeked, seekBatch.Events)
	}

	// 3. player.pause / player.volume / player.mode
	callJSONRPC(t, dir, "player.pause", nil)
	stateRaw = callJSONRPC(t, dir, "player.state", nil)
	_ = json.Unmarshal(stateRaw, &stateMap)
	if stateMap["state"] != "paused" {
		t.Fatalf("state = %v, want paused", stateMap["state"])
	}

	callJSONRPC(t, dir, "player.volume", map[string]any{"volume": 0.45})
	callJSONRPC(t, dir, "player.mode", map[string]any{"mode": "loop_one"})
	stateRaw = callJSONRPC(t, dir, "player.state", nil)
	_ = json.Unmarshal(stateRaw, &stateMap)
	if stateMap["volume"] != 0.45 {
		t.Fatalf("volume = %v, want 0.45", stateMap["volume"])
	}
	if stateMap["mode"] != "loop_one" {
		t.Fatalf("mode = %v, want loop_one", stateMap["mode"])
	}

	// 4. settings.get / settings.set
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "quality", "value": "lossless"})
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "local_first", "value": true})
	settingsRaw := callJSONRPC(t, dir, "settings.get", nil)
	var settings map[string]any
	if err := json.Unmarshal(settingsRaw, &settings); err != nil {
		t.Fatalf("unmarshal settings.get: %v", err)
	}
	if settings["quality"] != "lossless" {
		t.Fatalf("quality = %v, want lossless", settings["quality"])
	}
	if settings["local_first"] != true {
		t.Fatalf("local_first = %v, want true", settings["local_first"])
	}

	// 5. player.enqueue / player.queue / player.queue_move / player.queue_remove / player.queue_clear
	callJSONRPC(t, dir, "player.enqueue", map[string]any{"song_id": s2.ID})
	qRaw := callJSONRPC(t, dir, "player.queue", map[string]any{"offset": 0, "limit": 10})
	var qPage playerQueuePage
	if err := json.Unmarshal(qRaw, &qPage); err != nil {
		t.Fatalf("unmarshal player.queue: %v", err)
	}
	if qPage.Total != 2 || qPage.QueueRevision == "" {
		t.Fatalf("unexpected queue page: %+v", qPage)
	}

	callJSONRPC(t, dir, "player.queue_move", map[string]any{
		"index":          1,
		"delta":          -1,
		"queue_revision": qPage.QueueRevision,
	})
	qRaw = callJSONRPC(t, dir, "player.queue", nil)
	_ = json.Unmarshal(qRaw, &qPage)
	if qPage.Items[0].Track.ID != s2.ID {
		t.Fatalf("expected moved track %s at index 0, got %s", s2.ID, qPage.Items[0].Track.ID)
	}

	callJSONRPC(t, dir, "player.queue_remove", map[string]any{
		"index":          0,
		"queue_revision": qPage.QueueRevision,
	})
	qRaw = callJSONRPC(t, dir, "player.queue", nil)
	_ = json.Unmarshal(qRaw, &qPage)
	if qPage.Total != 1 {
		t.Fatalf("expected queue total=1 after remove, got %d", qPage.Total)
	}

	callJSONRPC(t, dir, "player.queue_clear", nil)
	callJSONRPC(t, dir, "player.stop", nil)
}

func TestDaemonLibraryAndSearchRPC(t *testing.T) {
	d, dir, _ := startTestDaemon(t, Options{})

	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "2001", Title: "Midnight Rain", Artist: "Zero Band", Duration: 210})
	seedSongs(t, d, s1)

	// library.create
	createRaw := callJSONRPC(t, dir, "library.create", map[string]any{"title": "My Favorites"})
	var created rpcLibraryPlaylist
	if err := json.Unmarshal(createRaw, &created); err != nil {
		t.Fatalf("unmarshal library.create: %v", err)
	}
	if created.ID == "" || created.Title != "My Favorites" {
		t.Fatalf("unexpected created playlist: %+v", created)
	}

	// library.playlists
	listRaw := callJSONRPC(t, dir, "library.playlists", nil)
	var listResp struct {
		Playlists []rpcLibraryPlaylist `json:"playlists"`
	}
	if err := json.Unmarshal(listRaw, &listResp); err != nil {
		t.Fatalf("unmarshal library.playlists: %v", err)
	}
	found := false
	for _, p := range listResp.Playlists {
		if p.ID == created.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("created playlist %s not found in library.playlists", created.ID)
	}

	// library.rename
	renameRaw := callJSONRPC(t, dir, "library.rename", map[string]any{"playlist_id": created.ID, "title": "Renamed List"})
	var renamed rpcLibraryPlaylist
	if err := json.Unmarshal(renameRaw, &renamed); err != nil {
		t.Fatalf("unmarshal library.rename: %v", err)
	}
	if renamed.Title != "Renamed List" {
		t.Fatalf("renamed title = %q, want Renamed List", renamed.Title)
	}

	// search.local
	searchRaw := callJSONRPC(t, dir, "search.local", map[string]any{"query": "Midnight"})
	var searchResp struct {
		Songs []rpcLibraryTrack `json:"songs"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(searchRaw, &searchResp); err != nil {
		t.Fatalf("unmarshal search.local: %v", err)
	}
	if searchResp.Total != 1 || searchResp.Songs[0].ID != s1.ID {
		t.Fatalf("unexpected search.local result: %+v", searchResp)
	}

	// library.delete
	delRaw := callJSONRPC(t, dir, "library.delete", map[string]any{"playlist_id": created.ID})
	var delResp struct {
		PlaylistID string `json:"playlist_id"`
		Deleted    bool   `json:"deleted"`
	}
	if err := json.Unmarshal(delRaw, &delResp); err != nil {
		t.Fatalf("unmarshal library.delete: %v", err)
	}
	if !delResp.Deleted || delResp.PlaylistID != created.ID {
		t.Fatalf("unexpected library.delete result: %+v", delResp)
	}
}

func TestDaemonTrayActivateAndQuit(t *testing.T) {
	var ft *fakeTray
	var activateCalled atomic.Bool
	d, _, done := startTestDaemon(t, Options{
		TrayFactory: func(cb tray.Callbacks) tray.Service {
			ft = &fakeTray{cb: cb}
			return ft
		},
		OnActivateUI: func() {
			activateCalled.Store(true)
		},
	})

	if ft == nil {
		t.Fatalf("TrayFactory was not called")
	}

	initial, _ := d.Events().Read("")
	ft.cb.OnActivate()

	if !activateCalled.Load() {
		t.Fatalf("expected OnActivateUI callback to be invoked")
	}
	batch, _ := d.Events().Read(initial.Cursor)
	foundActivate := false
	for _, ev := range batch.Events {
		if ev.Type == control.EventUIActivate {
			foundActivate = true
			break
		}
	}
	if !foundActivate {
		t.Fatalf("expected %q event on tray OnActivate, got %+v", control.EventUIActivate, batch.Events)
	}

	// 托盘 OnQuit 触发守护进程优雅退出。
	ft.cb.OnQuit()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned error on tray OnQuit: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after tray OnQuit")
	}
}

func TestDaemonEnsureDaemonEndToEnd(t *testing.T) {
	dir := t.TempDir()
	var startedCount atomic.Int32
	var startedDaemon *Daemon
	done := make(chan error, 1)

	err := control.EnsureDaemon(context.Background(), dir, control.EnsureOptions{
		StartTimeout: 3 * time.Second,
		PollInterval: 20 * time.Millisecond,
		StartFunc: func(_ context.Context, _ string, _ []string) error {
			startedCount.Add(1)
			d, err := New(context.Background(), Options{
				DataDir:      dir,
				Version:      "1.0.0-ensure",
				Engine:       newFakeEngine(),
				Sources:      source.NewRegistry(&fakeSource{id: source.NetEase}),
				DisableTray:  true,
				DisableMPRIS: true,
			})
			if err != nil {
				return err
			}
			startedDaemon = d
			go func() {
				done <- d.Run(context.Background())
			}()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("EnsureDaemon failed: %v", err)
	}
	t.Cleanup(func() {
		if startedDaemon != nil {
			_ = startedDaemon.Close()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
			}
		}
	})

	if startedCount.Load() != 1 {
		t.Fatalf("StartFunc called %d times, want 1", startedCount.Load())
	}

	// 二次调用 EnsureDaemon 应走快速探测路径，不再重复拉起。
	err = control.EnsureDaemon(context.Background(), dir, control.EnsureOptions{
		StartTimeout: 2 * time.Second,
		StartFunc: func(context.Context, string, []string) error {
			startedCount.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("second EnsureDaemon failed: %v", err)
	}
	if startedCount.Load() != 1 {
		t.Fatalf("StartFunc called %d times on second EnsureDaemon, want 1", startedCount.Load())
	}

	// 验证 core.info 连通。
	raw := callJSONRPC(t, dir, control.MethodCoreInfo, nil)
	var info control.CoreInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v", err)
	}
	if info.Version != "1.0.0-ensure" {
		t.Fatalf("version = %q, want 1.0.0-ensure", info.Version)
	}
}

func TestDaemonSteadyPlaybackDoesNotFloodEventLog(t *testing.T) {
	eng := newFakeEngine()
	d, dir, _ := startTestDaemon(t, Options{Engine: eng})

	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "3001", Title: "Steady Track", Artist: "Tester", Duration: 180})
	seedSongs(t, d, s1)
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if d.Session().Snapshot().Player.PlaybackState == media.StatePlaying {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	// 等初始同步完成。
	time.Sleep(50 * time.Millisecond)
	baseline, _ := d.Events().Read("")

	// 模拟正常匀速播放期间引擎位置多次推进（超过 2 个 250ms tick）。
	for i := 1; i <= 5; i++ {
		eng.mu.Lock()
		eng.pos = time.Duration(i*250) * time.Millisecond
		eng.mu.Unlock()
		time.Sleep(120 * time.Millisecond)
	}

	after, _ := d.Events().Read(baseline.Cursor)
	if len(after.Events) != 0 {
		t.Fatalf("expected 0 events during steady playback ticks, got %d: %+v", len(after.Events), after.Events)
	}
}

func acquireTrayLeaseConn(t *testing.T, dir, owner string) (net.Conn, int) {
	t.Helper()
	conn, err := net.DialTimeout("unix", control.SocketPath(dir), 2*time.Second)
	if err != nil {
		t.Fatalf("dial control.sock: %v", err)
	}
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  control.MethodCoreTrayAcquire,
		"params":  map[string]any{"owner": owner},
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		_ = conn.Close()
		t.Fatalf("encode core.tray.acquire: %v", err)
	}
	var resp struct {
		JSONRPC string `json:"jsonrpc"`
		Result  struct {
			Acquired     bool `json:"acquired"`
			ActiveLeases int  `json:"active_leases"`
		} `json:"result"`
		Error *control.RPCError `json:"error"`
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		_ = conn.Close()
		t.Fatalf("decode core.tray.acquire response: %v", err)
	}
	if resp.Error != nil {
		_ = conn.Close()
		t.Fatalf("core.tray.acquire returned error: %+v", resp.Error)
	}
	if !resp.Result.Acquired {
		_ = conn.Close()
		t.Fatalf("core.tray.acquire returned acquired=false: %+v", resp.Result)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, resp.Result.ActiveLeases
}

func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestDaemonTrayLeaseLifecycleAndOverlap(t *testing.T) {
	var mu sync.Mutex
	var trays []*fakeTray
	d, dir, _ := startTestDaemon(t, Options{
		TrayFactory: func(cb tray.Callbacks) tray.Service {
			ft := &fakeTray{cb: cb}
			mu.Lock()
			trays = append(trays, ft)
			mu.Unlock()
			return ft
		},
	})

	// core.info 应包含 tray 与 tray_lease 能力。
	rawInfo := callJSONRPC(t, dir, control.MethodCoreInfo, nil)
	var info control.CoreInfo
	if err := json.Unmarshal(rawInfo, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v", err)
	}
	if !slices.Contains(info.Capabilities, "tray_lease") {
		t.Fatalf("expected tray_lease capability, got %v", info.Capabilities)
	}

	waitUntil(t, 2*time.Second, "initial tray started", func() bool {
		mu.Lock()
		defer mu.Unlock()
		if len(trays) != 1 {
			return false
		}
		trays[0].mu.Lock()
		defer trays[0].mu.Unlock()
		return trays[0].started && len(trays[0].states) > 0
	})

	// 1. 获取首个租约：关闭守护进程当前托盘。
	conn1, count1 := acquireTrayLeaseConn(t, dir, "zero-pet")
	t.Cleanup(func() { _ = conn1.Close() })
	if count1 != 1 {
		t.Fatalf("first lease active_leases = %d, want 1", count1)
	}

	mu.Lock()
	firstTray := trays[0]
	mu.Unlock()
	waitUntil(t, 2*time.Second, "initial tray closed on acquire", func() bool {
		firstTray.mu.Lock()
		defer firstTray.mu.Unlock()
		return firstTray.closed
	})

	// 在托盘被接管期间切换播放状态，守护进程仍应记录最新 lastTray 供归还后立刻回放。
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "9001", Title: "Leased Track", Artist: "Zero Artist", Duration: 180})
	seedSongs(t, d, s1)
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	waitUntil(t, 3*time.Second, "track playing while tray leased", func() bool {
		d.trayMu.Lock()
		defer d.trayMu.Unlock()
		return d.hasTray && d.lastTray.Playback == tray.PlaybackPlaying && d.lastTray.Title == "Leased Track"
	})

	// 2. 重叠第二个租约：关闭第一个连接后托盘仍保持隐藏。
	conn2, count2 := acquireTrayLeaseConn(t, dir, "zero-pet-2")
	t.Cleanup(func() { _ = conn2.Close() })
	if count2 != 2 {
		t.Fatalf("second lease active_leases = %d, want 2", count2)
	}

	_ = conn1.Close()
	time.Sleep(120 * time.Millisecond)
	mu.Lock()
	countAfterFirstClose := len(trays)
	mu.Unlock()
	if countAfterFirstClose != 1 {
		t.Fatalf("tray should stay hidden while second lease is active, created=%d", countAfterFirstClose)
	}

	// 3. 断开第二个连接：立即重建并启动托盘，并回放最新播放状态。
	_ = conn2.Close()
	waitUntil(t, 2*time.Second, "tray recreated with latest state", func() bool {
		mu.Lock()
		if len(trays) < 2 {
			mu.Unlock()
			return false
		}
		restored := trays[1]
		mu.Unlock()
		restored.mu.Lock()
		defer restored.mu.Unlock()
		if !restored.started || len(restored.states) == 0 {
			return false
		}
		last := restored.states[len(restored.states)-1]
		return last.Playback == tray.PlaybackPlaying && last.Title == "Leased Track" && last.Subtitle == "Zero Artist"
	})
}

func TestDaemonTrayLeaseWithFixedTrayDoesNotPanic(t *testing.T) {
	fixed := &fakeTray{}
	d, dir, _ := startTestDaemon(t, Options{Tray: fixed})

	rawInfo := callJSONRPC(t, dir, control.MethodCoreInfo, nil)
	var info control.CoreInfo
	if err := json.Unmarshal(rawInfo, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v", err)
	}
	if !slices.Contains(info.Capabilities, "tray") {
		t.Fatalf("expected tray capability for fixed tray, got %v", info.Capabilities)
	}
	if slices.Contains(info.Capabilities, "tray_lease") {
		t.Fatalf("fixed non-recreatable tray must not advertise tray_lease, got %v", info.Capabilities)
	}

	waitUntil(t, 2*time.Second, "fixed tray started once", func() bool {
		fixed.mu.Lock()
		defer fixed.mu.Unlock()
		return fixed.startCount == 1 && len(fixed.states) > 0
	})

	conn, count := acquireTrayLeaseConn(t, dir, "zero-pet")
	if count != 1 {
		t.Fatalf("active_leases = %d, want 1", count)
	}
	fixed.mu.Lock()
	closeAfterAcquire := fixed.closeCount
	startAfterAcquire := fixed.startCount
	fixed.mu.Unlock()
	if closeAfterAcquire != 0 || startAfterAcquire != 1 {
		t.Fatalf("fixed tray should not be destroyed on lease: startCount=%d closeCount=%d", startAfterAcquire, closeAfterAcquire)
	}

	_ = conn.Close()
	waitUntil(t, 2*time.Second, "fixed tray lease count returns to 0", func() bool {
		d.trayMu.Lock()
		defer d.trayMu.Unlock()
		return d.trayLeases == 0
	})
	fixed.mu.Lock()
	closeAfterRelease := fixed.closeCount
	startAfterRelease := fixed.startCount
	fixed.mu.Unlock()
	if closeAfterRelease != 0 || startAfterRelease != 1 {
		t.Fatalf("fixed tray should remain alive without restart: startCount=%d closeCount=%d", startAfterRelease, closeAfterRelease)
	}
}

func TestDaemonDisableTrayOverridesTrayAndFactory(t *testing.T) {
	fixed := &fakeTray{}
	var factoryCalls atomic.Int32
	_, dir, _ := startTestDaemon(t, Options{
		DisableTray: true,
		Tray:        fixed,
		TrayFactory: func(cb tray.Callbacks) tray.Service {
			factoryCalls.Add(1)
			return &fakeTray{cb: cb}
		},
	})

	rawInfo := callJSONRPC(t, dir, control.MethodCoreInfo, nil)
	var info control.CoreInfo
	if err := json.Unmarshal(rawInfo, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v", err)
	}
	if slices.Contains(info.Capabilities, "tray") || slices.Contains(info.Capabilities, "tray_lease") {
		t.Fatalf("DisableTray=true must not advertise tray or tray_lease, got %v", info.Capabilities)
	}
	if factoryCalls.Load() != 0 {
		t.Fatalf("TrayFactory called %d times with DisableTray=true, want 0", factoryCalls.Load())
	}
	fixed.mu.Lock()
	defer fixed.mu.Unlock()
	if fixed.startCount != 0 || fixed.closeCount != 0 || len(fixed.states) != 0 {
		t.Fatalf("fixed tray should not be used when DisableTray=true: start=%d close=%d updates=%d",
			fixed.startCount, fixed.closeCount, len(fixed.states))
	}
}

func TestDaemonTrayLeaseConcurrentOrderingAndReplay(t *testing.T) {
	var (
		mu             sync.Mutex
		trays          []*fakeTray
		closingStarted = make(chan struct{})
		allowClose     = make(chan struct{})
		recreateStart  = make(chan struct{})
		allowStart     = make(chan struct{})
	)
	var firstCloseOnce, secondStartOnce sync.Once

	d, _, _ := startTestDaemon(t, Options{
		TrayFactory: func(cb tray.Callbacks) tray.Service {
			mu.Lock()
			idx := len(trays)
			ft := &fakeTray{cb: cb}
			if idx == 0 {
				ft.onClose = func() {
					firstCloseOnce.Do(func() {
						close(closingStarted)
						<-allowClose
					})
				}
			} else if idx == 1 {
				ft.onStart = func() {
					secondStartOnce.Do(func() {
						close(recreateStart)
						<-allowStart
					})
				}
			}
			trays = append(trays, ft)
			mu.Unlock()
			return ft
		},
	})

	mu.Lock()
	if len(trays) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 initial tray, got %d", len(trays))
	}
	first := trays[0]
	mu.Unlock()
	first.mu.Lock()
	if first.startCount != 1 || len(first.states) == 0 {
		first.mu.Unlock()
		t.Fatalf("initial tray should be started and synced before serving: start=%d updates=%d", first.startCount, len(first.states))
	}
	first.mu.Unlock()

	// 1. 并发 0 -> 1 -> 2 申请：第二个申请者必须等到首个托盘 Close() 彻底完成后才返回。
	type leaseResult struct {
		release func()
		count   int
	}
	acq1Done := make(chan leaseResult, 1)
	go func() {
		rel, cnt := d.AcquireTrayLease()
		acq1Done <- leaseResult{release: rel, count: cnt}
	}()

	select {
	case <-closingStarted:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for first tray Close to start")
	}

	// 验证在 trayOpMu 被慢 Close 占用期间，Info() 不会被阻塞。
	infoDone := make(chan control.CoreInfo, 1)
	go func() {
		infoDone <- d.Info()
	}()
	select {
	case info := <-infoDone:
		if !slices.Contains(info.Capabilities, "tray_lease") {
			t.Fatalf("expected tray_lease while close in flight, got %v", info.Capabilities)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("Info() blocked on trayOpMu during tray Close")
	}

	acq2Done := make(chan leaseResult, 1)
	go func() {
		rel, cnt := d.AcquireTrayLease()
		acq2Done <- leaseResult{release: rel, count: cnt}
	}()

	select {
	case res := <-acq2Done:
		t.Fatalf("second acquirer returned early before first tray Close finished: count=%d", res.count)
	case <-time.After(80 * time.Millisecond):
	}

	close(allowClose)
	res1 := <-acq1Done
	res2 := <-acq2Done
	if res1.count != 1 || res2.count != 2 {
		t.Fatalf("lease counts = (%d, %d), want (1, 2)", res1.count, res2.count)
	}
	first.mu.Lock()
	if first.closeCount != 1 {
		first.mu.Unlock()
		t.Fatalf("first tray closeCount = %d, want 1", first.closeCount)
	}
	first.mu.Unlock()

	// 2. 释放 2 -> 1 不重建；随后在 1 -> 0 重建期间并发 publishExternal，最终回放顺序必须保留最新状态。
	res1.release()
	mu.Lock()
	if len(trays) != 1 {
		mu.Unlock()
		t.Fatalf("unexpected tray recreated while 1 lease remains: %d", len(trays))
	}
	mu.Unlock()

	d.publishExternal(session.Snapshot{
		Player: player.State{
			PlaybackState: media.StatePaused,
			Current:       &store.Song{ID: "s-a", Title: "Track A", Artist: "Artist A"},
		},
	}, false)

	releaseDone := make(chan struct{})
	go func() {
		res2.release()
		close(releaseDone)
	}()

	select {
	case <-recreateStart:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for recreated tray Start")
	}

	pubDone := make(chan struct{})
	go func() {
		d.publishExternal(session.Snapshot{
			Player: player.State{
				PlaybackState: media.StatePlaying,
				Current:       &store.Song{ID: "s-b", Title: "Track B", Artist: "Artist B"},
			},
		}, false)
		close(pubDone)
	}()

	// 给并发 publishExternal 一点时间进入 trayOpMu 等待队列，然后放行 Start。
	time.Sleep(50 * time.Millisecond)
	close(allowStart)

	select {
	case <-releaseDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for lease release")
	}
	select {
	case <-pubDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for concurrent publishExternal")
	}

	mu.Lock()
	if len(trays) != 2 {
		mu.Unlock()
		t.Fatalf("expected 2 trays total, got %d", len(trays))
	}
	second := trays[1]
	mu.Unlock()

	second.mu.Lock()
	defer second.mu.Unlock()
	if second.startCount != 1 || second.closeCount != 0 {
		t.Fatalf("second tray counts: start=%d close=%d, want 1/0", second.startCount, second.closeCount)
	}
	if len(second.states) == 0 {
		t.Fatalf("second tray received no updates")
	}
	last := second.states[len(second.states)-1]
	if last.Playback != tray.PlaybackPlaying || last.Title != "Track B" || last.Subtitle != "Artist B" {
		t.Fatalf("final tray state = %+v (history=%+v), want Track B playing", last, second.states)
	}
}
