package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/cover"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
)

type fakeAccountSource struct {
	fakeSource
	mu          sync.Mutex
	cookies     map[string]string
	setCalls    int
	logoutCalls int
	resolveErr  error
	coverHdrs   map[string]string
}

func (s *fakeAccountSource) Caps() source.Capability {
	return source.CapSearch | source.CapAccount
}

func (s *fakeAccountSource) CoverHeaders() map[string]string {
	if len(s.coverHdrs) == 0 {
		return nil
	}
	out := make(map[string]string, len(s.coverHdrs))
	for k, v := range s.coverHdrs {
		out[k] = v
	}
	return out
}

func (s *fakeAccountSource) LoggedIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.cookies) > 0
}

func (s *fakeAccountSource) User() source.User {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cookies) == 0 {
		return source.User{}
	}
	return source.User{
		ID:       s.cookies["uid"],
		Name:     s.cookies["name"],
		LoggedIn: true,
	}
}

func (s *fakeAccountSource) Session() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]string, len(s.cookies))
	for k, v := range s.cookies {
		out[k] = v
	}
	return out
}

func (s *fakeAccountSource) SetSession(cookies map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setCalls++
	s.cookies = make(map[string]string, len(cookies))
	for k, v := range cookies {
		s.cookies[k] = v
	}
}

func (s *fakeAccountSource) Logout() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logoutCalls++
	s.cookies = nil
}

func (s *fakeAccountSource) Resolve(ctx context.Context, ref source.Ref, quality source.Quality) (source.Resolved, error) {
	s.mu.Lock()
	err := s.resolveErr
	s.mu.Unlock()
	if err != nil {
		return source.Resolved{}, err
	}
	return s.fakeSource.Resolve(ctx, ref, quality)
}

func (e *fakeEngine) emitEnded() {
	e.mu.Lock()
	id := e.playbackID
	e.seq++
	seq := e.seq
	e.state = media.StateEnded
	ev := session.EngineEvent{
		PlaybackID: id,
		Seq:        seq,
		Type:       media.EventEnded,
		State:      media.StateEnded,
		Position:   e.dur,
		Duration:   e.dur,
	}
	e.mu.Unlock()
	if id != "" {
		e.events <- ev
	}
}

func TestDaemonAuthReloadRPC(t *testing.T) {
	neteaseSrc := &fakeAccountSource{fakeSource: fakeSource{id: source.NetEase}}
	biliSrc := &fakeAccountSource{fakeSource: fakeSource{id: source.Bilibili}}

	d, dir, _ := startTestDaemon(t, Options{
		Sources: source.NewRegistry(neteaseSrc, biliSrc),
	})

	// 1. 外部写入 netease 登录态后调用 auth.reload，live source 立即生效。
	if err := d.Session().Store().SaveAccount("netease", []byte(`{"MUSIC_U":"token-v1","uid":"42","name":"Tester"}`)); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}

	raw := callJSONRPC(t, dir, control.MethodAuthReload, nil)
	var res rpcAuthReloadResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal auth.reload: %v", err)
	}
	if !slices.Equal(res.Reloaded, []string{"netease"}) {
		t.Fatalf("reloaded = %v, want [netease]", res.Reloaded)
	}
	if !neteaseSrc.LoggedIn() || neteaseSrc.Session()["MUSIC_U"] != "token-v1" {
		t.Fatalf("live netease session not reloaded: loggedIn=%v session=%v", neteaseSrc.LoggedIn(), neteaseSrc.Session())
	}
	if biliSrc.LoggedIn() {
		t.Fatalf("bilibili should remain logged out")
	}
	var foundNetease, foundBili bool
	for _, acc := range res.Accounts {
		switch acc.Source {
		case "netease":
			foundNetease = true
			if !acc.LoggedIn || acc.UserID != "42" || acc.Username != "Tester" {
				t.Fatalf("unexpected netease account summary: %+v", acc)
			}
		case "bilibili":
			foundBili = true
			if acc.LoggedIn {
				t.Fatalf("unexpected bilibili account summary: %+v", acc)
			}
		}
	}
	if !foundNetease || !foundBili {
		t.Fatalf("missing account summaries: %+v", res.Accounts)
	}

	// 2. 无变更时再次调用 auth.reload，不应重复 SetSession。
	setsBefore := neteaseSrc.setCalls
	raw = callJSONRPC(t, dir, control.MethodAuthReload, nil)
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal second auth.reload: %v", err)
	}
	if len(res.Reloaded) != 0 {
		t.Fatalf("expected empty reloaded on unchanged store, got %v", res.Reloaded)
	}
	if neteaseSrc.setCalls != setsBefore {
		t.Fatalf("SetSession called again on unchanged store: %d -> %d", setsBefore, neteaseSrc.setCalls)
	}

	// 3. 更新 cookie 后热重载立即反映新 token。
	if err := d.Session().Store().SaveAccount("netease", []byte(`{"MUSIC_U":"token-v2","uid":"42","name":"Tester"}`)); err != nil {
		t.Fatalf("SaveAccount v2: %v", err)
	}
	raw = callJSONRPC(t, dir, control.MethodAuthReload, nil)
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal v2 auth.reload: %v", err)
	}
	if !slices.Equal(res.Reloaded, []string{"netease"}) || neteaseSrc.Session()["MUSIC_U"] != "token-v2" {
		t.Fatalf("expected token-v2 after reload, got reloaded=%v session=%v", res.Reloaded, neteaseSrc.Session())
	}

	// 4. 外部删除 cookie（模拟登出）后调用 auth.reload，应清空 live session。
	if err := d.Session().Store().DeleteAccount("netease"); err != nil {
		t.Fatalf("DeleteAccount: %v", err)
	}
	raw = callJSONRPC(t, dir, control.MethodAuthReload, nil)
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal logout auth.reload: %v", err)
	}
	if !slices.Equal(res.Reloaded, []string{"netease"}) {
		t.Fatalf("reloaded after delete = %v, want [netease]", res.Reloaded)
	}
	if neteaseSrc.LoggedIn() || neteaseSrc.logoutCalls != 1 {
		t.Fatalf("expected netease logged out cleanly: loggedIn=%v logoutCalls=%d", neteaseSrc.LoggedIn(), neteaseSrc.logoutCalls)
	}
	for _, acc := range res.Accounts {
		if acc.Source == "netease" && acc.LoggedIn {
			t.Fatalf("expected netease logged_in=false in summary: %+v", acc)
		}
	}
}

func TestDaemonMPRISCoverCachingNonBlocking(t *testing.T) {
	var (
		hits        atomic.Int32
		gotReferer  atomic.Value
		cover1Gate  = make(chan struct{})
		cover2Gate  = make(chan struct{})
		cover1Start = make(chan struct{}, 1)
		cover2Start = make(chan struct{}, 1)
		hangStart   = make(chan struct{}, 1)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer.Store(r.Header.Get("Referer"))
		switch r.URL.Path {
		case "/cover1.jpg":
			hits.Add(1)
			select {
			case cover1Start <- struct{}{}:
			default:
			}
			select {
			case <-cover1Gate:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("fake-jpeg-cover-1"))
		case "/cover2.jpg":
			select {
			case cover2Start <- struct{}{}:
			default:
			}
			select {
			case <-cover2Gate:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("fake-jpeg-cover-2"))
		case "/hang.jpg":
			select {
			case hangStart <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	biliSrc := &fakeAccountSource{
		fakeSource: fakeSource{id: source.Bilibili},
		coverHdrs:  map[string]string{"Referer": "https://www.bilibili.com/"},
	}
	sm := newFakeSysMedia()
	coverDir := t.TempDir()
	d, dir, _ := startTestDaemon(t, Options{
		Sources:    source.NewRegistry(biliSrc),
		SysMedia:   sm,
		CoverCache: cover.New(coverDir),
	})

	s1 := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1cover0001",
		Title:    "Bili Track 1",
		Artist:   "UP 1",
		Duration: 180,
		Cover:    srv.URL + "/cover1.jpg",
	})
	s2 := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1cover0002",
		Title:    "Bili Track 2",
		Artist:   "UP 2",
		Duration: 180,
		Cover:    srv.URL + "/cover2.jpg",
	})
	s3 := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1cover0003",
		Title:    "Local Cover Track 3",
		Artist:   "UP 3",
		Duration: 180,
		Cover:    "",
	})
	sHang := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1cover0004",
		Title:    "Hang Cover Track",
		Artist:   "UP 4",
		Duration: 180,
		Cover:    srv.URL + "/hang.jpg",
	})
	seedSongs(t, d, s1, s2, s3, sHang)

	// 1. 播放 s1：必须立即完成 player.play 与初始 sysMedia 发布，绝不被阻塞在 cover1Gate 上。
	start := time.Now()
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("player.play blocked on cover download: %v", elapsed)
	}

	select {
	case <-cover1Start:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected background cover fetch for cover1.jpg")
	}

	// 初始发布不应传入原始 HTTP URL。
	sm.mu.Lock()
	for _, snap := range sm.snaps {
		if strings.HasPrefix(snap.Artwork, "http://") || strings.HasPrefix(snap.Artwork, "https://") {
			sm.mu.Unlock()
			t.Fatalf("raw HTTP artwork leaked to sysMedia: %q", snap.Artwork)
		}
	}
	sm.mu.Unlock()

	// 放行封面下载，应将本地缓存路径重新发布到 sysMedia，且携带 B 站 Referer。
	close(cover1Gate)

	var cachedArtwork string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sm.mu.Lock()
		for i := len(sm.snaps) - 1; i >= 0; i-- {
			if sm.snaps[i].TrackID == s1.ID && sm.snaps[i].Artwork != "" {
				cachedArtwork = sm.snaps[i].Artwork
				break
			}
		}
		sm.mu.Unlock()
		if cachedArtwork != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if cachedArtwork == "" {
		t.Fatalf("expected sysMedia to be republished with cached local cover path")
	}
	if !strings.HasPrefix(cachedArtwork, filepath.Clean(coverDir)+string(os.PathSeparator)) {
		t.Fatalf("artwork %q not inside cover cache dir %q", cachedArtwork, coverDir)
	}
	data, err := os.ReadFile(cachedArtwork)
	if err != nil || string(data) != "fake-jpeg-cover-1" {
		t.Fatalf("cached cover file invalid: data=%q err=%v", string(data), err)
	}
	if ref, _ := gotReferer.Load().(string); ref != "https://www.bilibili.com/" {
		t.Fatalf("cover request Referer = %q, want https://www.bilibili.com/", ref)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("expected single deduplicated cover download, got %d hits", got)
	}

	// 2. 切歌竞态保护：开始播放 s2，但在 cover2.jpg 下载完成前切到 s3，
	//    cover2.jpg 落盘后不得把 s2 的封面误发布覆盖当前 s3。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s2.ID})
	select {
	case <-cover2Start:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected background cover fetch for cover2.jpg")
	}
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s3.ID})
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if songIDOf(d.Session().Snapshot().Player.Current) == s3.ID {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	sm.mu.Lock()
	snapsBeforeRelease := len(sm.snaps)
	sm.mu.Unlock()

	close(cover2Gate)
	time.Sleep(80 * time.Millisecond)

	sm.mu.Lock()
	for _, snap := range sm.snaps[snapsBeforeRelease:] {
		if snap.TrackID == s2.ID && snap.Artwork != "" {
			sm.mu.Unlock()
			t.Fatalf("stale cover for s2 republished after switching to s3: %+v", snap)
		}
	}
	sm.mu.Unlock()

	// 3. 守护进程关闭时，正在挂起的封面下载必须被干净取消而非卡死 Close()。
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": sHang.ID})
	select {
	case <-hangStart:
	case <-time.After(3 * time.Second):
		t.Fatalf("expected hanging cover fetch to start")
	}
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- d.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon.Close hung waiting for in-flight cover fetch")
	}
}

func TestDaemonFineGrainedPlaybackEvents(t *testing.T) {
	t.Run("playback_failed_deduplicated", func(t *testing.T) {
		src := &fakeAccountSource{
			fakeSource: fakeSource{id: source.NetEase},
			resolveErr: errors.New("mock upstream failure"),
		}
		eng := newFakeEngine()
		d, dir, _ := startTestDaemon(t, Options{
			Engine:  eng,
			Sources: source.NewRegistry(src),
		})
		s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "9001", Title: "Broken Song", Artist: "Tester", Duration: 120})
		seedSongs(t, d, s1)
		d.setPlayingPlaylist("pl-fail")

		baseline, _ := d.Events().Read("")
		callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})

		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if d.Session().Snapshot().Player.PlaybackState == media.StateFailed {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if got := d.Session().Snapshot().Player.PlaybackState; got != media.StateFailed {
			t.Fatalf("state = %v, want StateFailed", got)
		}
		// 再次同步相同失败快照，确认不会刷出重复 playback.failed。
		time.Sleep(60 * time.Millisecond)
		d.syncSnapshot(d.Session().Snapshot())

		batch, _ := d.Events().Read(baseline.Cursor)
		failedCount := 0
		for _, ev := range batch.Events {
			if ev.Type == control.EventPlaybackFailed {
				failedCount++
				var data map[string]any
				if err := json.Unmarshal(ev.Data, &data); err != nil {
					t.Fatalf("unmarshal playback.failed: %v", err)
				}
				if data["playlist_id"] != "pl-fail" {
					t.Fatalf("playlist_id = %v, want pl-fail", data["playlist_id"])
				}
				if notice, _ := data["notice"].(string); !strings.Contains(notice, "mock upstream failure") {
					t.Fatalf("notice = %q, want to contain mock upstream failure", notice)
				}
				track, _ := data["track"].(map[string]any)
				if track == nil || track["id"] != s1.ID {
					t.Fatalf("track = %+v, want id %s", track, s1.ID)
				}
			}
		}
		if failedCount != 1 {
			t.Fatalf("expected exactly 1 %q event, got %d (events=%+v)", control.EventPlaybackFailed, failedCount, batch.Events)
		}
	})

	t.Run("track_ended_and_queue_ended", func(t *testing.T) {
		eng := newFakeEngine()
		d, dir, _ := startTestDaemon(t, Options{Engine: eng})

		s1 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "9101", Title: "Track One", Artist: "A", Duration: 180})
		s2 := store.NormalizeSong(store.Song{Source: "netease", RemoteID: "9102", Title: "Track Two", Artist: "B", Duration: 200})
		seedSongs(t, d, s1, s2)
		d.setPlayingPlaylist("pl-ord")

		callJSONRPC(t, dir, "player.mode", map[string]any{"mode": "ordered"})
		callJSONRPC(t, dir, "player.play", map[string]any{"song_id": s1.ID})
		callJSONRPC(t, dir, "player.enqueue", map[string]any{"song_id": s2.ID})

		waitPlaying := func(wantID string) {
			t.Helper()
			deadline := time.Now().Add(3 * time.Second)
			for time.Now().Before(deadline) {
				snap := d.Session().Snapshot()
				if snap.Player.PlaybackState == media.StatePlaying && songIDOf(snap.Player.Current) == wantID {
					return
				}
				time.Sleep(15 * time.Millisecond)
			}
			t.Fatalf("timed out waiting for %s to enter StatePlaying (got %+v)", wantID, d.Session().Snapshot().Player)
		}

		waitPlaying(s1.ID)
		time.Sleep(50 * time.Millisecond)
		afterStart, _ := d.Events().Read("")

		// 第一首自然播完，应自动切到第二首：只发 track.ended（无 queue.ended）。
		eng.emitEnded()
		waitPlaying(s2.ID)
		time.Sleep(50 * time.Millisecond)

		midBatch, _ := d.Events().Read(afterStart.Cursor)
		var endedCount, queueEndedCount int
		for _, ev := range midBatch.Events {
			switch ev.Type {
			case control.EventTrackEnded:
				endedCount++
				var data map[string]any
				_ = json.Unmarshal(ev.Data, &data)
				track, _ := data["track"].(map[string]any)
				if track == nil || track["id"] != s1.ID {
					t.Fatalf("track.ended track = %+v, want %s", track, s1.ID)
				}
				if data["reason"] != "natural_end" || data["playlist_id"] != "pl-ord" {
					t.Fatalf("unexpected track.ended payload: %+v", data)
				}
			case control.EventQueueEnded:
				queueEndedCount++
			}
		}
		if endedCount != 1 || queueEndedCount != 0 {
			t.Fatalf("after track 1 end: track.ended=%d queue.ended=%d, want 1/0 (events=%+v)", endedCount, queueEndedCount, midBatch.Events)
		}

		// 第二首匀速播放期间不产生任何冗余事件。
		for i := 1; i <= 3; i++ {
			eng.mu.Lock()
			eng.pos = time.Duration(i*250) * time.Millisecond
			eng.mu.Unlock()
			time.Sleep(60 * time.Millisecond)
		}
		steadyBatch, _ := d.Events().Read(midBatch.Cursor)
		if len(steadyBatch.Events) != 0 {
			t.Fatalf("expected 0 events during steady playback, got %+v", steadyBatch.Events)
		}

		// 最后一首自然播完（顺序模式队尾）：应发 track.ended + queue.ended 各一次。
		eng.emitEnded()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if d.Session().Snapshot().Player.PlaybackState == media.StateEnded {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if got := d.Session().Snapshot().Player.PlaybackState; got != media.StateEnded {
			t.Fatalf("state = %v, want StateEnded", got)
		}
		time.Sleep(60 * time.Millisecond)
		// 再次同步相同 StateEnded 快照，验证不会重复发 track.ended / queue.ended。
		d.syncSnapshot(d.Session().Snapshot())

		endBatch, _ := d.Events().Read(steadyBatch.Cursor)
		var endTrackIdx, endQueueIdx = -1, -1
		var endTrackCount, endQueueCount int
		for i, ev := range endBatch.Events {
			switch ev.Type {
			case control.EventTrackEnded:
				endTrackCount++
				endTrackIdx = i
				var data map[string]any
				_ = json.Unmarshal(ev.Data, &data)
				track, _ := data["track"].(map[string]any)
				if track == nil || track["id"] != s2.ID {
					t.Fatalf("last track.ended track = %+v, want %s", track, s2.ID)
				}
			case control.EventQueueEnded:
				endQueueCount++
				endQueueIdx = i
				var data map[string]any
				_ = json.Unmarshal(ev.Data, &data)
				if data["mode"] != "ordered" || int(data["length"].(float64)) != 2 || data["playlist_id"] != "pl-ord" {
					t.Fatalf("unexpected queue.ended payload: %+v", data)
				}
			}
		}
		if endTrackCount != 1 || endQueueCount != 1 || endTrackIdx >= endQueueIdx {
			t.Fatalf("expected 1 track.ended before 1 queue.ended, got track=%d(idx=%d) queue=%d(idx=%d) events=%+v",
				endTrackCount, endTrackIdx, endQueueCount, endQueueIdx, endBatch.Events)
		}
	})
}

var _ sysmedia.Service = (*fakeSysMedia)(nil)
