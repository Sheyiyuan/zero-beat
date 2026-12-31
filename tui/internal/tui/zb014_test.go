package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type zb014CloudSource struct {
	*thinClientMockSource
	mu      sync.Mutex
	name    string
	mark    string
	created []struct {
		title   string
		private bool
	}
	renamed      []struct{ remoteID, title string }
	deleted      []string
	unsubscribed []string
	removed      []struct{ remoteID, extID string }
}

func newZB014CloudSource(id source.ID, name, mark string, loggedIn bool) *zb014CloudSource {
	base := newThinClientMockSource()
	base.id = id
	base.loggedIn = loggedIn
	if !loggedIn {
		base.user = source.User{}
		base.session = nil
	}
	return &zb014CloudSource{
		thinClientMockSource: base,
		name:                 name,
		mark:                 mark,
	}
}

func (s *zb014CloudSource) Name() string { return s.name }
func (s *zb014CloudSource) Mark() string { return s.mark }

func (s *zb014CloudSource) Manifest() source.SourceManifest {
	m := source.DefaultManifest(s)
	if s.id == source.Bilibili {
		// This fixture also declares the legacy hyphenated alias.
		m.NonWritableRemotePrefixes = []string{"season:", "series:", "watchlater", "watch-later"}
	}
	return m
}

func (s *zb014CloudSource) CreatePlaylist(_ context.Context, title string, private bool) (source.Playlist, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = append(s.created, struct {
		title   string
		private bool
	}{title, private})
	rid := fmt.Sprintf("%d", 300+len(s.created))
	return source.Playlist{
		ID:       fmt.Sprintf("%s-pl-%s", s.id, rid),
		Source:   s.id,
		RemoteID: rid,
		Title:    title,
	}, nil
}

func (s *zb014CloudSource) RenamePlaylist(_ context.Context, remoteID, title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renamed = append(s.renamed, struct{ remoteID, title string }{remoteID, title})
	return nil
}

func (s *zb014CloudSource) DeletePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleted = append(s.deleted, remoteID)
	return nil
}

func (s *zb014CloudSource) UnsubscribePlaylist(_ context.Context, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unsubscribed = append(s.unsubscribed, remoteID)
	return nil
}

func (s *zb014CloudSource) RemoveFromPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.removed = append(s.removed, struct{ remoteID, extID string }{remoteID, ref.ExternalID})
	return nil
}

func startZB014TestDaemon(t *testing.T, srcs ...source.Source) (string, *daemon.Daemon) {
	t.Helper()
	dir := t.TempDir()
	reg := source.NewRegistry(srcs...)
	eng := newTestDaemonEngine()

	ctx, cancel := context.WithCancel(context.Background())
	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "zb014-test",
		Engine:       eng,
		Sources:      reg,
		DisableAudio: true,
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

	waitCtx, waitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer waitCancel()
	for {
		if err := corecontrol.CallRPC(waitCtx, dir, "core.info", nil, func(json.RawMessage) error { return nil }); err == nil {
			break
		}
		if waitCtx.Err() != nil {
			t.Fatalf("daemon socket not ready")
		}
		time.Sleep(15 * time.Millisecond)
	}
	return dir, d
}

func findMenuItemByAct(items []menuItem, act menuAct) (int, menuItem, bool) {
	for i, it := range items {
		if it.act == act {
			return i, it, true
		}
	}
	return -1, menuItem{}, false
}

func findMenuItemByLabel(items []menuItem, label string) (int, menuItem, bool) {
	for i, it := range items {
		if it.label == label {
			return i, it, true
		}
	}
	return -1, menuItem{}, false
}

func findPaletteItemByAction(items []paletteItem, act paletteAction) (int, paletteItem, bool) {
	for i, it := range items {
		if it.action == act {
			return i, it, true
		}
	}
	return -1, paletteItem{}, false
}

func TestZB014PlaybackSpeedThinDaemon(t *testing.T) {
	ne := newZB014CloudSource(source.NetEase, "网易云音乐", "网", true)
	dir, d := startZB014TestDaemon(t, ne)

	client := NewDaemonClient(dir)
	defer client.Close()
	m := NewThinDaemonModel(client)
	m.width, m.height = 120, 32

	// 1. Snapshot sync: default speed 1.0, badge omitted from nowPlayingMeta, modeZone/qualityZone intact.
	execThinCmd(t, m, m.daemonFetchSnapshotCmd())
	if math.Abs(m.playbackSpeed()-1.0) > 1e-4 {
		t.Fatalf("initial speed = %v, want 1.0", m.playbackSpeed())
	}
	meta, _, _ := m.nowPlayingMeta()
	if strings.Contains(meta, "1x") || strings.Contains(meta, "1.0x") {
		t.Fatalf("default speed must be omitted in nowPlayingMeta, got %q", meta)
	}
	if _, _, ok := m.modeZone(); !ok {
		t.Fatalf("modeZone should be valid at 1.0x")
	}
	if _, _, ok := m.qualityZone(); !ok {
		t.Fatalf("qualityZone should be valid at 1.0x")
	}

	// 2. playback.settings event sync updates speed & renders 1.25x badge with hit zones intact.
	evData, _ := json.Marshal(map[string]any{
		"changes": map[string]any{"speed": 1.25},
	})
	m.applyDaemonEvent(daemonEventMsg{
		event: corecontrol.Event{Type: "playback.settings", Data: evData},
	})
	if math.Abs(m.playbackSpeed()-1.25) > 1e-4 {
		t.Fatalf("speed after playback.settings = %v, want 1.25", m.playbackSpeed())
	}
	meta, _, _ = m.nowPlayingMeta()
	if !strings.Contains(meta, "1.25x") {
		t.Fatalf("nowPlayingMeta should contain 1.25x, got %q", meta)
	}
	mx, mw, mok := m.modeZone()
	qx, qw, qok := m.qualityZone()
	if !mok || !qok || mw <= 0 || qw <= 0 {
		t.Fatalf("hit zones broken with speed badge: mode=(%d,%d,%v) quality=(%d,%d,%v)", mx, mw, mok, qx, qw, qok)
	}
	if qx+qw > mx {
		t.Fatalf("qualityZone (%d..%d) overlaps modeZone (%d..%d)", qx, qx+qw, mx, mx+mw)
	}

	// 3. Command palette cycling & reset over live daemon RPC.
	// Reset daemon to 1.0 first so cycle starts cleanly at 1.0 -> 1.25 -> ... -> 1.0.
	execThinCmd(t, m, m.resetPlaybackSpeed())
	if math.Abs(d.Session().Snapshot().Player.Speed-1.0) > 1e-4 {
		t.Fatalf("daemon speed after reset = %v, want 1.0", d.Session().Snapshot().Player.Speed)
	}

	expectedCycle := []struct {
		speed float64
		badge string
		label string
	}{
		{1.25, "1.25x", "1.25x"},
		{1.5, "1.5x", "1.5x"},
		{1.75, "1.75x", "1.75x"},
		{2.0, "2x", "2x"},
		{0.5, "0.5x", "0.5x"},
		{0.75, "0.75x", "0.75x"},
		{1.0, "", "1.0x"},
	}
	for _, want := range expectedCycle {
		m.openPalette()
		idx, item, ok := findPaletteItemByAction(m.filteredPaletteItems(), palSpeedCycle)
		if !ok {
			t.Fatalf("palette missing palSpeedCycle")
		}
		if !strings.Contains(item.label, "播放倍速：切换档位") {
			t.Fatalf("unexpected palette speed label: %q", item.label)
		}
		m.palette.idx = idx
		execThinCmd(t, m, m.commitPaletteSelection())

		if math.Abs(m.playbackSpeed()-want.speed) > 1e-4 {
			t.Fatalf("TUI speed = %v, want %v", m.playbackSpeed(), want.speed)
		}
		if math.Abs(d.Session().Snapshot().Player.Speed-want.speed) > 1e-4 {
			t.Fatalf("daemon speed = %v, want %v", d.Session().Snapshot().Player.Speed, want.speed)
		}
		if !strings.Contains(m.note.text, "已切换倍速："+want.label) {
			t.Fatalf("notice = %q, want substring %q", m.note.text, "已切换倍速："+want.label)
		}
		meta, _, _ = m.nowPlayingMeta()
		if want.badge == "" {
			if strings.Contains(meta, "1x") || strings.Contains(meta, "1.0x") {
				t.Fatalf("1.0x badge should be omitted, got %q", meta)
			}
		} else if !strings.Contains(meta, want.badge) {
			t.Fatalf("nowPlayingMeta = %q, want badge %q", meta, want.badge)
		}
	}

	// Cycle once to 1.25x, then reset via Command Palette.
	execThinCmd(t, m, m.cyclePlaybackSpeed())
	if math.Abs(m.playbackSpeed()-1.25) > 1e-4 {
		t.Fatalf("expected 1.25x before palette reset, got %v", m.playbackSpeed())
	}
	m.openPalette()
	resetIdx, resetItem, ok := findPaletteItemByAction(m.filteredPaletteItems(), palSpeedReset)
	if !ok || resetItem.label != "重置播放倍速为 1.0x" {
		t.Fatalf("palette missing reset speed item: ok=%v item=%+v", ok, resetItem)
	}
	m.palette.idx = resetIdx
	execThinCmd(t, m, m.commitPaletteSelection())
	if math.Abs(m.playbackSpeed()-1.0) > 1e-4 || math.Abs(d.Session().Snapshot().Player.Speed-1.0) > 1e-4 {
		t.Fatalf("palette reset failed: tui=%v daemon=%v", m.playbackSpeed(), d.Session().Snapshot().Player.Speed)
	}

	// 4. Lyrics context menu: no reset at 1.0x; shows cycle + reset when != 1.0x.
	m.openLyricsMenu(-1, 10, 10)
	cycleIdx, cycleItem, ok := findMenuItemByAct(m.menu.items, actSpeedCycle)
	if !ok || !strings.Contains(cycleItem.label, "切换播放倍速（当前 1.0x）") {
		t.Fatalf("lyrics menu missing cycle speed item: ok=%v items=%+v", ok, m.menu.items)
	}
	if _, _, hasReset := findMenuItemByAct(m.menu.items, actSpeedReset); hasReset {
		t.Fatalf("lyrics menu should hide reset speed at 1.0x")
	}
	m.menu.idx = cycleIdx
	_, cmd := m.applyMenu()
	execThinCmd(t, m, cmd)
	if math.Abs(m.playbackSpeed()-1.25) > 1e-4 {
		t.Fatalf("speed after lyrics menu cycle = %v, want 1.25", m.playbackSpeed())
	}

	m.openLyricsMenu(-1, 10, 10)
	resetMenuIdx, resetMenuItem, hasReset := findMenuItemByAct(m.menu.items, actSpeedReset)
	if !hasReset || resetMenuItem.label != "重置倍速为 1.0x" {
		t.Fatalf("lyrics menu missing reset item at 1.25x: %+v", m.menu.items)
	}
	m.menu.idx = resetMenuIdx
	_, cmd = m.applyMenu()
	execThinCmd(t, m, cmd)
	if math.Abs(m.playbackSpeed()-1.0) > 1e-4 {
		t.Fatalf("speed after lyrics menu reset = %v, want 1.0", m.playbackSpeed())
	}

	// 5. FetchSnapshot reflects daemon speed set externally via player.speed.
	if _, err := client.SetSpeed(context.Background(), 1.5); err != nil {
		t.Fatalf("client.SetSpeed(1.5): %v", err)
	}
	m2 := NewThinDaemonModel(client)
	execThinCmd(t, m2, m2.daemonFetchSnapshotCmd())
	if math.Abs(m2.playbackSpeed()-1.5) > 1e-4 {
		t.Fatalf("fresh client snapshot speed = %v, want 1.5", m2.playbackSpeed())
	}
}

func TestZB014PlaybackSpeedStandalone(t *testing.T) {
	st, err := store.Open(t.TempDir() + "/zb014.db")
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	var recordedSpeed float64
	eng := &zb014SpeedEngine{onSpeed: func(v float64) { recordedSpeed = v }}
	m := New(nil, st, eng, nil)
	if math.Abs(m.playbackSpeed()-1.0) > 1e-4 {
		t.Fatalf("initial standalone speed = %v, want 1.0", m.playbackSpeed())
	}

	_ = m.cyclePlaybackSpeed()
	if math.Abs(m.playbackSpeed()-1.25) > 1e-4 || math.Abs(recordedSpeed-1.25) > 1e-4 {
		t.Fatalf("standalone cycle speed failed: model=%v engine=%v", m.playbackSpeed(), recordedSpeed)
	}
	if got := m.service().PlaybackSpeed(); math.Abs(got-1.25) > 1e-4 {
		t.Fatalf("standalone speed not persisted: %v", got)
	}

	_ = m.resetPlaybackSpeed()
	if math.Abs(m.playbackSpeed()-1.0) > 1e-4 || math.Abs(recordedSpeed-1.0) > 1e-4 {
		t.Fatalf("standalone reset speed failed: model=%v engine=%v", m.playbackSpeed(), recordedSpeed)
	}
}

type zb014SpeedEngine struct {
	mouseFakeEngine
	onSpeed func(float64)
}

func (e *zb014SpeedEngine) SetSpeed(v float64) {
	if e.onSpeed != nil {
		e.onSpeed(v)
	}
}

func TestZB014CloudPlaylistFullWriteThinDaemon(t *testing.T) {
	ne := newZB014CloudSource(source.NetEase, "网易云音乐", "网", true)
	bili := newZB014CloudSource(source.Bilibili, "哔哩哔哩", "B", false)
	dir, d := startZB014TestDaemon(t, ne, bili)

	client := NewDaemonClient(dir)
	defer client.Close()
	m := NewThinDaemonModel(client)
	m.width, m.height = 120, 32

	execThinCmd(t, m, m.daemonFetchSnapshotCmd())
	execThinCmd(t, m, m.daemonFetchSourcesCmd())
	execThinCmd(t, m, m.loadPlaylistsCmd())

	// 1. Logged-out Bilibili create item shows clear login hint and does not open prompt.
	_, _ = m.openPlaylistListMenu(4, 4)
	if _, _, ok := findMenuItemByLabel(m.menu.items, "新建 网易云音乐 云端歌单…"); !ok {
		t.Fatalf("playlist list menu missing 新建 网易云音乐 云端歌单…: %+v", m.menu.items)
	}
	biliIdx, biliItem, ok := findMenuItemByLabel(m.menu.items, "新建 哔哩哔哩 云端歌单…")
	if !ok || biliItem.hint != "需登录" {
		t.Fatalf("expected logged-out bilibili create hint=需登录, got ok=%v item=%+v", ok, biliItem)
	}
	m.menu.idx = biliIdx
	_, _ = m.applyMenu()
	if m.prompt != promptNone || !strings.Contains(m.note.text, "请先按 L 登录") {
		t.Fatalf("logged-out create should show login hint without prompt: prompt=%v note=%q", m.prompt, m.note.text)
	}

	// 2. Create cloud playlist via Command Palette -> prompt -> CreateCloudPlaylist RPC.
	m.openPalette()
	palIdx, _, ok := findPaletteItemByAction(m.filteredPaletteItems(), paletteAction(palCreateCloudPrefix+string(source.NetEase)))
	if !ok {
		t.Fatalf("palette missing netease create cloud playlist action")
	}
	m.palette.idx = palIdx
	_, _ = m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.prompt != promptCreateCloudPlaylist {
		t.Fatalf("expected promptCreateCloudPlaylist, got %v", m.prompt)
	}
	m.promptInput = "云端测试歌单"
	execThinCmd(t, m, m.commitPrompt())

	ne.mu.Lock()
	createdCount := len(ne.created)
	ne.mu.Unlock()
	if createdCount != 1 || ne.created[0].title != "云端测试歌单" || ne.created[0].private {
		t.Fatalf("unexpected cloud create calls: %+v", ne.created)
	}
	createdPl, ok := m.currentPlaylist()
	if !ok || createdPl.Kind != store.PlaylistKindRemote || createdPl.Title != "云端测试歌单" {
		t.Fatalf("expected newly created cloud playlist selected, got ok=%v pl=%+v", ok, createdPl)
	}

	// 3. Read-only remote playlists (season/series/watchlater/daily) must NOT expose cloud write actions.
	for _, rid := range []string{"daily", "season:123", "series:456", "watchlater", "watch-later", "browse:toplist:1"} {
		roPl := store.Playlist{ID: "ro-" + rid, Kind: store.PlaylistKindRemote, Source: string(source.Bilibili), RemoteID: rid, Title: "只读"}
		if got := m.cloudPlaylistMenuItems(roPl); len(got) != 0 {
			t.Fatalf("read-only remote %q should not have cloud write items, got %+v", rid, got)
		}
	}

	// 4. Cloud rename via openPlaylistMenu -> prefilled prompt -> RenamePlaylistWithCloud(..., true).
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: m.playlistIdx}, 4, 4)
	renameIdx, _, ok := findMenuItemByAct(m.menu.items, actPlaylistCloudRename)
	if !ok {
		t.Fatalf("remote playlist menu missing actPlaylistCloudRename: %+v", m.menu.items)
	}
	m.menu.idx = renameIdx
	_, _ = m.applyMenu()
	if m.prompt != promptRenameCloudPlaylist || m.promptInput != "云端测试歌单" {
		t.Fatalf("cloud rename prompt not prefilled: prompt=%v input=%q", m.prompt, m.promptInput)
	}
	m.promptInput = "云端改名后"
	execThinCmd(t, m, m.commitPrompt())

	ne.mu.Lock()
	renamed := append([]struct{ remoteID, title string }(nil), ne.renamed...)
	ne.mu.Unlock()
	if len(renamed) != 1 || renamed[0].remoteID != createdPl.RemoteID || renamed[0].title != "云端改名后" {
		t.Fatalf("unexpected cloud rename calls: %+v", renamed)
	}
	if cur, ok := m.currentPlaylist(); !ok || cur.Title != "云端改名后" {
		t.Fatalf("local playlist title not refreshed after cloud rename: ok=%v pl=%+v", ok, cur)
	}

	// 5. Seed 2 songs into the remote playlist: default local remove MUST NOT call cloud; explicit cloud remove MUST call cloud.
	daemonStore := d.Session().Store()
	s1 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "101", Page: 1, Title: "曲目一", Artist: "歌手"})
	s2 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "102", Page: 1, Title: "曲目二", Artist: "歌手"})
	if err := daemonStore.ReplacePlaylistSongs(createdPl.ID, []store.Song{s1, s2}); err != nil {
		t.Fatalf("ReplacePlaylistSongs: %v", err)
	}
	execThinCmd(t, m, m.loadSongsCmd(false))
	if len(m.songs) != 2 {
		t.Fatalf("expected 2 songs loaded, got %d", len(m.songs))
	}

	// 5a. Default local remove ("从歌单移除") on s1.
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 6)
	localRemIdx, _, ok := findMenuItemByAct(m.menu.items, actRemove)
	if !ok {
		t.Fatalf("song menu missing default actRemove")
	}
	if _, cloudRemItem, hasCloudRem := findMenuItemByAct(m.menu.items, actCloudRemoveSong); !hasCloudRem || cloudRemItem.label != "从云端歌单移出（同步平台）" {
		t.Fatalf("song menu missing explicit cloud remove item: %+v", m.menu.items)
	}
	m.menu.idx = localRemIdx
	_, cmd := m.applyMenu()
	execThinCmd(t, m, cmd)

	ne.mu.Lock()
	removedAfterLocal := len(ne.removed)
	ne.mu.Unlock()
	if removedAfterLocal != 0 {
		t.Fatalf("default local remove MUST NOT call cloud RemoveFromPlaylist: %+v", ne.removed)
	}
	if len(m.songs) != 1 || m.songs[0].ID != s2.ID {
		t.Fatalf("expected only s2 left after local remove, got %+v", m.songs)
	}

	// 5b. Explicit cloud remove ("从云端歌单移出（同步平台）") on s2.
	_, _ = m.openSongMenu(hitZone{target: hitLibrarySong, index: 0}, 10, 6)
	cloudRemIdx, _, ok := findMenuItemByAct(m.menu.items, actCloudRemoveSong)
	if !ok {
		t.Fatalf("song menu missing actCloudRemoveSong")
	}
	m.menu.idx = cloudRemIdx
	_, cmd = m.applyMenu()
	execThinCmd(t, m, cmd)

	ne.mu.Lock()
	removedAfterCloud := append([]struct{ remoteID, extID string }(nil), ne.removed...)
	ne.mu.Unlock()
	if len(removedAfterCloud) != 1 || removedAfterCloud[0].remoteID != createdPl.RemoteID || removedAfterCloud[0].extID != "102" {
		t.Fatalf("expected cloud RemoveFromPlaylist for 102, got %+v", removedAfterCloud)
	}
	if len(m.songs) != 0 {
		t.Fatalf("expected 0 songs left after cloud remove, got %+v", m.songs)
	}
	if !strings.Contains(m.note.text, "已从云端歌单移出") {
		t.Fatalf("unexpected cloud remove notice: %q", m.note.text)
	}

	// 6. Default local delete ("删除歌单") MUST NOT invoke cloud DeletePlaylist or UnsubscribePlaylist.
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: m.playlistIdx}, 4, 4)
	localDelIdx, _, ok := findMenuItemByAct(m.menu.items, actPlaylistDelete)
	if !ok {
		t.Fatalf("playlist menu missing default actPlaylistDelete")
	}
	m.menu.idx = localDelIdx
	_, _ = m.applyMenu()
	if m.prompt != promptDeletePlaylist {
		t.Fatalf("expected promptDeletePlaylist, got %v", m.prompt)
	}
	execThinCmd(t, m, m.commitPrompt())

	ne.mu.Lock()
	delCount := len(ne.deleted)
	unsubCount := len(ne.unsubscribed)
	ne.mu.Unlock()
	if delCount != 0 || unsubCount != 0 {
		t.Fatalf("default local delete MUST NOT call cloud: del=%+v unsub=%+v", ne.deleted, ne.unsubscribed)
	}

	// 7. Explicit cloud delete ("删除云端歌单（同步平台）…") calls DeletePlaylist.
	m.beginCreateCloudPlaylistPrompt(source.NetEase)
	m.promptInput = "待云端删除单"
	execThinCmd(t, m, m.commitPrompt())
	plToDelete, ok := m.currentPlaylist()
	if !ok || plToDelete.Title != "待云端删除单" {
		t.Fatalf("failed to create second cloud playlist: ok=%v pl=%+v", ok, plToDelete)
	}
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: m.playlistIdx}, 4, 4)
	cloudDelIdx, _, ok := findMenuItemByAct(m.menu.items, actPlaylistCloudDelete)
	if !ok {
		t.Fatalf("playlist menu missing actPlaylistCloudDelete")
	}
	m.menu.idx = cloudDelIdx
	_, _ = m.applyMenu()
	if m.prompt != promptDeleteCloudPlaylist || !strings.Contains(m.promptLine(), "永久删除平台云端歌单") {
		t.Fatalf("unexpected cloud delete prompt: kind=%v line=%q", m.prompt, m.promptLine())
	}
	execThinCmd(t, m, m.commitPrompt())

	ne.mu.Lock()
	deleted := append([]string(nil), ne.deleted...)
	ne.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != plToDelete.RemoteID {
		t.Fatalf("expected cloud DeletePlaylist(%s), got %+v", plToDelete.RemoteID, deleted)
	}

	// 8. Explicit cloud unsubscribe ("取消平台收藏并移除…") calls UnsubscribePlaylist.
	m.beginCreateCloudPlaylistPrompt(source.NetEase)
	m.promptInput = "待取消收藏单"
	execThinCmd(t, m, m.commitPrompt())
	plToUnsub, ok := m.currentPlaylist()
	if !ok || plToUnsub.Title != "待取消收藏单" {
		t.Fatalf("failed to create third cloud playlist: ok=%v pl=%+v", ok, plToUnsub)
	}
	_, _ = m.openPlaylistMenu(hitZone{target: hitLibraryPlaylist, index: m.playlistIdx}, 4, 4)
	cloudUnsubIdx, _, ok := findMenuItemByAct(m.menu.items, actPlaylistCloudUnsubscribe)
	if !ok {
		t.Fatalf("playlist menu missing actPlaylistCloudUnsubscribe")
	}
	m.menu.idx = cloudUnsubIdx
	_, _ = m.applyMenu()
	if m.prompt != promptUnsubscribeCloudPlaylist || !strings.Contains(m.promptLine(), "取消平台收藏") {
		t.Fatalf("unexpected cloud unsubscribe prompt: kind=%v line=%q", m.prompt, m.promptLine())
	}
	execThinCmd(t, m, m.commitPrompt())

	ne.mu.Lock()
	unsubscribed := append([]string(nil), ne.unsubscribed...)
	ne.mu.Unlock()
	if len(unsubscribed) != 1 || unsubscribed[0] != plToUnsub.RemoteID {
		t.Fatalf("expected cloud UnsubscribePlaylist(%s), got %+v", plToUnsub.RemoteID, unsubscribed)
	}
}
