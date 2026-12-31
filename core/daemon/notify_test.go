package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/notify"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeNotifier struct {
	mu     sync.Mutex
	msgs   []notify.Message
	nextID uint32
	closed bool
}

func newFakeNotifier(startID uint32) *fakeNotifier {
	if startID == 0 {
		startID = 1
	}
	return &fakeNotifier{nextID: startID}
}

func (f *fakeNotifier) Notify(_ context.Context, msg notify.Message) (uint32, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, msg)
	id := f.nextID
	f.nextID++
	return id, nil
}

func (f *fakeNotifier) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeNotifier) snapshot() []notify.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]notify.Message, len(f.msgs))
	copy(out, f.msgs)
	return out
}

func (f *fakeNotifier) waitCount(t *testing.T, want int) []notify.Message {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		msgs := f.snapshot()
		if len(msgs) >= want {
			return msgs
		}
		time.Sleep(15 * time.Millisecond)
	}
	msgs := f.snapshot()
	t.Fatalf("timed out waiting for %d notifications, got %d: %+v", want, len(msgs), msgs)
	return nil
}

type selectiveFailSource struct {
	*fakeSource
	failIDs map[string]error
}

func (s *selectiveFailSource) Resolve(ctx context.Context, ref source.Ref, q source.Quality) (source.Resolved, error) {
	if err, ok := s.failIDs[ref.ExternalID]; ok {
		return source.Resolved{}, err
	}
	return s.fakeSource.Resolve(ctx, ref, q)
}

func waitForState(t *testing.T, dir, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		raw := callJSONRPC(t, dir, "player.state", nil)
		var st map[string]any
		if err := json.Unmarshal(raw, &st); err == nil && st["state"] == want {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	raw := callJSONRPC(t, dir, "player.state", nil)
	t.Fatalf("timed out waiting for player state %q, last=%s", want, string(raw))
}

func TestDaemonDesktopNotificationsDefaultOffAndSettingsToggle(t *testing.T) {
	notifier := newFakeNotifier(1)
	d, dir, _ := startTestDaemon(t, Options{
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	// 默认关闭。
	raw := callJSONRPC(t, dir, "settings.get", nil)
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatalf("unmarshal settings.get: %v", err)
	}
	if settings["desktop_notifications"] != false {
		t.Fatalf("default desktop_notifications = %v, want false", settings["desktop_notifications"])
	}

	// 播放曲目不应触发任何通知。
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "n1", Title: "Silent Track", Artist: "Artist A", Duration: 180})
	seedSongs(t, d, s1)
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	waitForState(t, dir, "playing")
	time.Sleep(80 * time.Millisecond)
	if msgs := notifier.snapshot(); len(msgs) != 0 {
		t.Fatalf("expected 0 notifications when disabled, got %+v", msgs)
	}

	// 支持简化 JSON 格式 {"desktop_notifications": true}，并广播 playback.settings 事件。
	beforeBatch, _ := d.Events().Read("")
	setRaw := callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})
	var afterSet map[string]any
	if err := json.Unmarshal(setRaw, &afterSet); err != nil {
		t.Fatalf("unmarshal settings.set result: %v", err)
	}
	if afterSet["desktop_notifications"] != true {
		t.Fatalf("settings.set result desktop_notifications = %v, want true", afterSet["desktop_notifications"])
	}

	getRaw := callJSONRPC(t, dir, "settings.get", nil)
	_ = json.Unmarshal(getRaw, &settings)
	if settings["desktop_notifications"] != true {
		t.Fatalf("settings.get desktop_notifications = %v, want true", settings["desktop_notifications"])
	}

	evBatch, _ := d.Events().Read(beforeBatch.Cursor)
	foundEvent := false
	for _, ev := range evBatch.Events {
		if ev.Type == control.EventPlaybackSettings {
			var payload struct {
				Changes map[string]any `json:"changes"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err == nil && payload.Changes["desktop_notifications"] == true {
				foundEvent = true
			}
		}
	}
	if !foundEvent {
		t.Fatalf("expected %q with desktop_notifications=true, got %+v", control.EventPlaybackSettings, evBatch.Events)
	}

	// 同时支持标准 {key, value} 格式关闭。
	beforeOff, _ := d.Events().Read("")
	callJSONRPC(t, dir, "settings.set", map[string]any{"key": "desktop_notifications", "value": false})
	getRaw = callJSONRPC(t, dir, "settings.get", nil)
	_ = json.Unmarshal(getRaw, &settings)
	if settings["desktop_notifications"] != false {
		t.Fatalf("settings.get desktop_notifications after disable = %v, want false", settings["desktop_notifications"])
	}
	offBatch, _ := d.Events().Read(beforeOff.Cursor)
	foundOff := false
	for _, ev := range offBatch.Events {
		if ev.Type == control.EventPlaybackSettings {
			var payload struct {
				Changes map[string]any `json:"changes"`
			}
			if err := json.Unmarshal(ev.Data, &payload); err == nil && payload.Changes["desktop_notifications"] == false {
				foundOff = true
			}
		}
	}
	if !foundOff {
		t.Fatalf("expected %q with desktop_notifications=false, got %+v", control.EventPlaybackSettings, offBatch.Events)
	}
}

func TestDaemonDesktopNotificationsTrackChangeAndReplacesID(t *testing.T) {
	notifier := newFakeNotifier(100)
	d, dir, _ := startTestDaemon(t, Options{
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})

	s1 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "t1",
		Title:    "Original Song One",
		Artist:   "Artist One",
		Album:    "Album One",
		Duration: 180,
	})
	s2 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "t2",
		Title:    "Song Two",
		Artist:   "Artist Two",
		Duration: 200,
	})
	seedSongs(t, d, s1, s2)
	callJSONRPC(t, dir, "library.alias.set", map[string]any{"song_id": s1.ID, "custom_title": "自定义歌名一"})

	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	msgs := notifier.waitCount(t, 1)
	if msgs[0].Summary != "自定义歌名一" {
		t.Fatalf("first notify Summary = %q, want 自定义歌名一", msgs[0].Summary)
	}
	if msgs[0].Body != "Artist One · Album One" {
		t.Fatalf("first notify Body = %q, want Artist One · Album One", msgs[0].Body)
	}
	if msgs[0].Category != "x-gnome.music" || !msgs[0].Transient || msgs[0].ExpireMS != 4000 || msgs[0].AppIcon != "zero-beat" || msgs[0].Urgency != notify.UrgencyNormal {
		t.Fatalf("first notify metadata mismatch: %+v", msgs[0])
	}
	if msgs[0].ReplacesID != 0 {
		t.Fatalf("first notify ReplacesID = %d, want 0", msgs[0].ReplacesID)
	}

	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s2.ID})
	msgs = notifier.waitCount(t, 2)
	if msgs[1].Summary != "Song Two" {
		t.Fatalf("second notify Summary = %q, want Song Two", msgs[1].Summary)
	}
	if msgs[1].Body != "Artist Two" {
		t.Fatalf("second notify Body = %q, want Artist Two", msgs[1].Body)
	}
	if msgs[1].ReplacesID != 100 {
		t.Fatalf("second notify ReplacesID = %d, want 100 (first returned ID)", msgs[1].ReplacesID)
	}
}

func TestDaemonDesktopNotificationsNoFireOnStartupRestore(t *testing.T) {
	dir := t.TempDir()

	// 先启动一个实例，打开桌面通知并播放一首曲目以持久化上次队列和曲目。
	firstNotifier := newFakeNotifier(1)
	d1, _, _ := startTestDaemon(t, Options{
		DataDir:      dir,
		Notifier:     firstNotifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})
	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})
	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "restore1", Title: "Restored Song", Artist: "Artist R", Duration: 180})
	seedSongs(t, d1, s1)
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	firstNotifier.waitCount(t, 1)
	_ = d1.Close()

	// 重启新实例加载同一 DataDir，启动恢复不得触发桌面通知。
	secondNotifier := newFakeNotifier(10)
	d2, _, _ := startTestDaemon(t, Options{
		DataDir:      dir,
		Notifier:     secondNotifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})
	raw := callJSONRPC(t, dir, "settings.get", nil)
	var settings map[string]any
	_ = json.Unmarshal(raw, &settings)
	if settings["desktop_notifications"] != true {
		t.Fatalf("persisted desktop_notifications = %v, want true", settings["desktop_notifications"])
	}
	time.Sleep(100 * time.Millisecond)
	if msgs := secondNotifier.snapshot(); len(msgs) != 0 {
		t.Fatalf("startup restore should not fire notifications, got %+v", msgs)
	}

	// 验证 !hasPrev 时 syncSnapshot 也不触发通知。
	d2.mu.Lock()
	d2.hasSnap = false
	d2.mu.Unlock()
	d2.syncSnapshot(session.Snapshot{
		Player: player.State{
			Current:       &s1,
			PlaybackState: media.StatePlaying,
		},
	})
	time.Sleep(80 * time.Millisecond)
	if msgs := secondNotifier.snapshot(); len(msgs) != 0 {
		t.Fatalf("first syncSnapshot (!hasPrev) should not fire notifications, got %+v", msgs)
	}
}

func TestDaemonDesktopNotificationsPlaybackFailureSeparateReplacesID(t *testing.T) {
	notifier := newFakeNotifier(10)
	src := &selectiveFailSource{
		fakeSource: &fakeSource{id: source.NetEase},
		failIDs: map[string]error{
			"fail1": errors.New("资源已下架"),
			"fail2": errors.New("网络超时"),
		},
	}
	d, dir, _ := startTestDaemon(t, Options{
		Sources:      source.NewRegistry(src),
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})

	okSong := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "ok1", Title: "Good Track", Artist: "Artist OK", Duration: 180})
	fail1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "fail1", Title: "Broken Track One", Artist: "Artist F", Duration: 180})
	fail2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "fail2", Title: "Broken Track Two", Artist: "Artist F", Duration: 180})
	seedSongs(t, d, okSong, fail1, fail2)

	// 1. 正常起播（获得曲目通知 ID=10）。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": okSong.ID})
	notifier.waitCount(t, 1)
	waitForState(t, dir, "playing")

	// 2. 切到失败曲目（先切歌缓冲通知 ReplacesID=10 -> ID=11，再失败通知 ReplacesID=0 -> ID=12）。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": fail1.ID})
	waitForState(t, dir, "failed")
	msgs := notifier.waitCount(t, 3)

	errMsg1 := msgs[2]
	if errMsg1.Summary != "播放失败 · Broken Track One" {
		t.Fatalf("error notify Summary = %q, want 播放失败 · Broken Track One", errMsg1.Summary)
	}
	if strings.TrimSpace(errMsg1.Body) == "" {
		t.Fatalf("error notify Body should not be empty")
	}
	if errMsg1.ReplacesID != 0 {
		t.Fatalf("first error notify ReplacesID = %d, want 0 (separate from track notify ID)", errMsg1.ReplacesID)
	}
	if errMsg1.ExpireMS != 5000 || errMsg1.Urgency != notify.UrgencyNormal {
		t.Fatalf("error notify params mismatch: %+v", errMsg1)
	}

	// 3. 再次失败应复用错误通知 ID（12），而不是曲目通知 ID（11）。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": fail2.ID})
	waitForState(t, dir, "failed")
	msgs = notifier.waitCount(t, 5)
	if msgs[3].ReplacesID != 11 {
		t.Fatalf("second track notify ReplacesID = %d, want 11", msgs[3].ReplacesID)
	}
	if msgs[4].ReplacesID != 12 {
		t.Fatalf("second error notify ReplacesID = %d, want 12 (separate error ID)", msgs[4].ReplacesID)
	}
	if msgs[4].Summary != "播放失败 · Broken Track Two" {
		t.Fatalf("second error notify Summary = %q", msgs[4].Summary)
	}
}

func TestDaemonDesktopNotificationsAsyncCoverReplacesInPlace(t *testing.T) {
	coverBytes := []byte("\x89PNG\r\n\x1a\nfake-png-cover-payload")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(coverBytes)
	}))
	defer ts.Close()

	notifier := newFakeNotifier(50)
	d, dir, _ := startTestDaemon(t, Options{
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})

	song := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "cover1",
		Title:    "Cover Track",
		Artist:   "Cover Artist",
		Album:    "Cover Album",
		Cover:    ts.URL + "/cover.png",
		Duration: 180,
	})
	seedSongs(t, d, song)

	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": song.ID})
	msgs := notifier.waitCount(t, 2)

	if msgs[0].ReplacesID != 0 || msgs[0].ImagePath != "" {
		t.Fatalf("initial track notify = %+v, want ReplacesID=0 and empty ImagePath", msgs[0])
	}
	if msgs[1].ReplacesID != 50 {
		t.Fatalf("cover update ReplacesID = %d, want 50", msgs[1].ReplacesID)
	}
	if msgs[1].ImagePath == "" {
		t.Fatalf("cover update ImagePath should be populated")
	}
	if info, err := os.Stat(msgs[1].ImagePath); err != nil || info.Size() == 0 {
		t.Fatalf("cover ImagePath %q should exist on disk: err=%v", msgs[1].ImagePath, err)
	}
}

func TestDaemonMultiChannelNotificationSettingsDefaultsAndToggle(t *testing.T) {
	d, dir, _ := startTestDaemon(t, Options{
		DisableMPRIS:         true,
		DisableTray:          true,
		DisableNotifications: true,
	})

	// 1. 验证默认值。
	raw := callJSONRPC(t, dir, "settings.get", nil)
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatalf("unmarshal settings.get: %v", err)
	}
	wantDefaults := map[string]bool{
		"desktop_notifications": false,
		"notify_sound":          false,
		"notify_pet_bubble":     true,
		"notify_music_card":     true,
	}
	for k, want := range wantDefaults {
		if settings[k] != want {
			t.Fatalf("default %s = %v, want %v", k, settings[k], want)
		}
	}

	assertSettingsEvent := func(cursor, key string, want bool) {
		t.Helper()
		batch, _ := d.Events().Read(cursor)
		for _, ev := range batch.Events {
			if ev.Type == control.EventPlaybackSettings {
				var payload struct {
					Changes map[string]any `json:"changes"`
				}
				if err := json.Unmarshal(ev.Data, &payload); err == nil && payload.Changes[key] == want {
					return
				}
			}
		}
		t.Fatalf("expected %q event with %s=%v, got %+v", control.EventPlaybackSettings, key, want, batch.Events)
	}

	// 2. 逐项验证 shorthand 和 {key, value} 两种格式切换及 playback.settings 广播。
	for _, tc := range []struct {
		key       string
		firstVal  bool
		secondVal bool
	}{
		{"notify_sound", true, false},
		{"notify_pet_bubble", false, true},
		{"notify_music_card", false, true},
	} {
		// shorthand 格式
		before1, _ := d.Events().Read("")
		setRaw := callJSONRPC(t, dir, "settings.set", map[string]any{tc.key: tc.firstVal})
		var res map[string]any
		if err := json.Unmarshal(setRaw, &res); err != nil {
			t.Fatalf("unmarshal shorthand set %s: %v", tc.key, err)
		}
		if res[tc.key] != tc.firstVal {
			t.Fatalf("shorthand settings.set %s = %v, want %v", tc.key, res[tc.key], tc.firstVal)
		}
		assertSettingsEvent(before1.Cursor, tc.key, tc.firstVal)

		// {key, value} 标准格式
		before2, _ := d.Events().Read("")
		setRaw = callJSONRPC(t, dir, "settings.set", map[string]any{"key": tc.key, "value": tc.secondVal})
		if err := json.Unmarshal(setRaw, &res); err != nil {
			t.Fatalf("unmarshal kv set %s: %v", tc.key, err)
		}
		if res[tc.key] != tc.secondVal {
			t.Fatalf("kv settings.set %s = %v, want %v", tc.key, res[tc.key], tc.secondVal)
		}
		assertSettingsEvent(before2.Cursor, tc.key, tc.secondVal)
	}
}

func TestDaemonNotifySuppressSoundRespectsNotifySoundSetting(t *testing.T) {
	notifier := newFakeNotifier(1)
	src := &selectiveFailSource{
		fakeSource: &fakeSource{id: source.NetEase},
		failIDs: map[string]error{
			"silent_fail": errors.New("模拟失败"),
		},
	}
	d, dir, _ := startTestDaemon(t, Options{
		Sources:      source.NewRegistry(src),
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})

	s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "ss1", Title: "Quiet Track", Artist: "Artist Q", Duration: 180})
	sFail := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "silent_fail", Title: "Quiet Fail", Artist: "Artist F", Duration: 180})
	s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "ss2", Title: "Audible Track", Artist: "Artist A", Duration: 180})
	seedSongs(t, d, s1, sFail, s2)

	// 默认 notify_sound=false：切歌通知与错误通知均必须静音（SuppressSound=true）。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	msgs := notifier.waitCount(t, 1)
	if !msgs[0].SuppressSound {
		t.Fatalf("default track notify should have SuppressSound=true, got %+v", msgs[0])
	}

	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": sFail.ID})
	waitForState(t, dir, "failed")
	msgs = notifier.waitCount(t, 3)
	if !msgs[1].SuppressSound || !msgs[2].SuppressSound {
		t.Fatalf("default track/error notifies should have SuppressSound=true, got %+v", msgs[1:3])
	}

	// 开启 notify_sound=true 后，后续通知 SuppressSound=false。
	callJSONRPC(t, dir, "settings.set", map[string]any{"notify_sound": true})
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s2.ID})
	msgs = notifier.waitCount(t, 4)
	if msgs[3].SuppressSound {
		t.Fatalf("track notify with notify_sound=true should have SuppressSound=false, got %+v", msgs[3])
	}
}

func TestDaemonCoverPathExposureAndPlaybackCoverEventWithoutNotifierOrMPRIS(t *testing.T) {
	coverBytes := []byte("\x89PNG\r\n\x1a\nfake-png-music-card-cover")
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(coverBytes)
	}))
	defer ts.Close()

	// 刻意同时禁用 MPRIS 与系统通知，验证仅靠默认开启的 notify_music_card 仍会缓存封面并广播 playback.cover。
	d, dir, _ := startTestDaemon(t, Options{
		DisableMPRIS:         true,
		DisableTray:          true,
		DisableNotifications: true,
	})

	httpSong := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "card_cover_1",
		Title:    "Card Track",
		Artist:   "Card Artist",
		Cover:    ts.URL + "/card.png",
		Duration: 180,
	})
	localSong := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "local_cover_1",
		Title:    "Local Cover Track",
		Artist:   "Local Artist",
		Cover:    "/tmp/local-cover.jpg",
		Duration: 180,
	})
	seedSongs(t, d, httpSong, localSong)

	beforeBatch, _ := d.Events().Read("")
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": httpSong.ID})

	// 等待 playback.cover 事件到达。
	var coverEventPath string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		batch, _ := d.Events().Read(beforeBatch.Cursor)
		for _, ev := range batch.Events {
			if ev.Type == control.EventPlaybackCover {
				var payload struct {
					SongID    string `json:"song_id"`
					CoverPath string `json:"cover_path"`
				}
				if err := json.Unmarshal(ev.Data, &payload); err == nil && payload.SongID == httpSong.ID && payload.CoverPath != "" {
					coverEventPath = payload.CoverPath
					break
				}
			}
		}
		if coverEventPath != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if coverEventPath == "" {
		t.Fatalf("timed out waiting for %q event for %s", control.EventPlaybackCover, httpSong.ID)
	}
	if info, err := os.Stat(coverEventPath); err != nil || info.Size() == 0 {
		t.Fatalf("playback.cover cover_path %q should exist on disk: err=%v", coverEventPath, err)
	}

	// player.state.current 应返回相同的 cover_path。
	stateRaw := callJSONRPC(t, dir, "player.state", nil)
	var stateResp struct {
		Current *struct {
			ID        string `json:"id"`
			Cover     string `json:"cover"`
			CoverPath string `json:"cover_path"`
		} `json:"current"`
	}
	if err := json.Unmarshal(stateRaw, &stateResp); err != nil {
		t.Fatalf("unmarshal player.state: %v", err)
	}
	if stateResp.Current == nil || stateResp.Current.CoverPath != coverEventPath {
		t.Fatalf("player.state.current.cover_path = %+v, want %q", stateResp.Current, coverEventPath)
	}

	// 本地文件路径封面应直接透传为 cover_path（不经网络缓存）。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": localSong.ID})
	waitForState(t, dir, "playing")
	stateRaw = callJSONRPC(t, dir, "player.state", nil)
	stateResp.Current = nil
	if err := json.Unmarshal(stateRaw, &stateResp); err != nil {
		t.Fatalf("unmarshal player.state for local cover: %v", err)
	}
	if stateResp.Current == nil || stateResp.Current.CoverPath != "/tmp/local-cover.jpg" {
		t.Fatalf("local song cover_path = %+v, want /tmp/local-cover.jpg", stateResp.Current)
	}
}

func TestDaemonDesktopNotificationsClearsExpiredReplacesID(t *testing.T) {
	notifier := newFakeNotifier(200)
	d, dir, _ := startTestDaemon(t, Options{
		Notifier:     notifier,
		DisableMPRIS: true,
		DisableTray:  true,
	})

	var clockMu sync.Mutex
	curTime := time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)
	d.mu.Lock()
	d.notifyNow = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	d.mu.Unlock()

	callJSONRPC(t, dir, "settings.set", map[string]any{"desktop_notifications": true})

	s1 := store.NormalizeSong(store.Song{Source: "test", RemoteID: "exp1", Title: "Track 1", Artist: "A", Duration: 180})
	s2 := store.NormalizeSong(store.Song{Source: "test", RemoteID: "exp2", Title: "Track 2", Artist: "B", Duration: 180})
	s3 := store.NormalizeSong(store.Song{Source: "test", RemoteID: "exp3", Title: "Track 3", Artist: "C", Duration: 180})
	seedSongs(t, d, s1, s2, s3)

	// Track 1: fresh notification (ReplacesID == 0) -> returns ID 200.
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	msgs := notifier.waitCount(t, 1)
	if msgs[0].ReplacesID != 0 {
		t.Fatalf("track 1 ReplacesID = %d, want 0", msgs[0].ReplacesID)
	}

	// Track 2 within 1s (< trackExpireMS): still visible -> reuses ReplacesID 200.
	clockMu.Lock()
	curTime = curTime.Add(1 * time.Second)
	clockMu.Unlock()
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s2.ID})
	msgs = notifier.waitCount(t, 2)
	if msgs[1].ReplacesID != 200 {
		t.Fatalf("track 2 (within expire window) ReplacesID = %d, want 200", msgs[1].ReplacesID)
	}

	// Track 3 after 10s (>= trackExpireMS): expired -> MUST reset ReplacesID to 0 for KDE Plasma 6.
	clockMu.Lock()
	curTime = curTime.Add(10 * time.Second)
	clockMu.Unlock()
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s3.ID})
	msgs = notifier.waitCount(t, 3)
	if msgs[2].ReplacesID != 0 {
		t.Fatalf("track 3 (after expire window) ReplacesID = %d, want 0", msgs[2].ReplacesID)
	}
}
