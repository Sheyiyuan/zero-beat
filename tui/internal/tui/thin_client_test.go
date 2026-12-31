package tui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

type thinClientMockSource struct {
	mu       sync.Mutex
	id       source.ID
	loggedIn bool
	user     source.User
	session  map[string]string
	polls    int
}

func newThinClientMockSource() *thinClientMockSource {
	return &thinClientMockSource{
		id:       source.NetEase,
		loggedIn: true,
		user:     source.User{ID: "u-42", Name: "社老师", LoggedIn: true},
		session:  map[string]string{"cookie": "ok"},
	}
}

func (s *thinClientMockSource) ID() source.ID { return s.id }
func (s *thinClientMockSource) Name() string  { return "网易云音乐" }
func (s *thinClientMockSource) Mark() string  { return "网" }
func (s *thinClientMockSource) Caps() source.Capability {
	return source.CapAccount | source.CapSearch | source.CapBrowse |
		source.CapComments | source.CapRelated | source.CapRemotePlaylists |
		source.CapPlaylistWrite | source.CapOfficialLyrics
}
func (s *thinClientMockSource) LoggedIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loggedIn
}
func (s *thinClientMockSource) User() source.User {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loggedIn {
		return source.User{}
	}
	return s.user
}
func (s *thinClientMockSource) Account(context.Context) (source.User, error) {
	return s.User(), nil
}
func (s *thinClientMockSource) SetSession(sess map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.session = sess
	s.loggedIn = len(sess) > 0
}
func (s *thinClientMockSource) Session() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}
func (s *thinClientMockSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{Key: "qr-key-1", URL: "https://music.163.com/login?codekey=qr-key-1"}, nil
}
func (s *thinClientMockSource) PollQRLogin(_ context.Context, key string) (source.LoginStatus, error) {
	if key != "qr-key-1" {
		return source.LoginStatus{Expired: true, Message: "已过期"}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.polls++
	if s.polls == 1 {
		return source.LoginStatus{Code: 801, Message: "等待扫码"}, nil
	}
	s.loggedIn = true
	s.user = source.User{ID: "u-42", Name: "社老师", LoggedIn: true}
	s.session = map[string]string{"cookie": "fresh"}
	return source.LoginStatus{LoggedIn: true, Message: "登录成功"}, nil
}
func (s *thinClientMockSource) Logout() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loggedIn = false
	s.user = source.User{}
	s.session = nil
}
func (s *thinClientMockSource) Search(_ context.Context, kw string, page int) (source.SearchPage, error) {
	return source.SearchPage{
		Candidates: []source.Candidate{{
			Track: source.Track{
				Source:     s.id,
				ExternalID: "5001",
				Page:       1,
				Title:      "搜索命中-" + kw,
				Artist:     "测试歌手",
				Duration:   210,
			},
		}},
		Pages: 2,
	}, nil
}
func (s *thinClientMockSource) SearchTyped(_ context.Context, kw string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
	return source.TypedSearchResult{
		Entries: []source.BrowseEntry{{
			Title:    "播客-" + kw,
			Subtitle: "主播",
			Ref:      source.BrowseRef{Source: s.id, Kind: source.BrowseRadio, ID: "r-1"},
		}},
	}, nil
}
func (s *thinClientMockSource) Resolve(_ context.Context, ref source.Ref, _ source.Quality) (source.Resolved, error) {
	if ref.ExternalID == "dl-fail" {
		return source.Resolved{}, errors.New("simulated download error")
	}
	return source.Resolved{
		Track: source.Track{
			Source:     ref.Source,
			ExternalID: ref.ExternalID,
			Page:       max(1, ref.Page),
			Title:      "曲目-" + ref.ExternalID,
			Artist:     "测试歌手",
			Duration:   180,
		},
		Stream: source.Stream{
			URL:      "http://example.invalid/stream.mp3",
			Codec:    "mp3",
			Duration: 3 * time.Minute,
			Quality:  "high",
		},
	}, nil
}
func (s *thinClientMockSource) Lyrics(_ context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	return []lyrics.Line{
		{
			StartMS:     1000,
			EndMS:       4500,
			Text:        "你好世界",
			Translation: "Hello World",
			Words: []lyrics.Word{
				{StartMS: 1000, DurationMS: 1500, Text: "你好"},
				{StartMS: 2500, DurationMS: 2000, Text: "世界"},
			},
		},
		{StartMS: 5000, EndMS: 9000, Text: "第二句"},
	}, "网易云歌词", nil
}
func (s *thinClientMockSource) RemotePlaylists(context.Context) ([]source.Playlist, error) {
	return []source.Playlist{
		{ID: "remote-ne-1", Source: s.id, RemoteID: "999", Title: "云端歌单", Count: 3},
	}, nil
}
func (s *thinClientMockSource) PlaylistTracks(context.Context, string) ([]source.Track, error) {
	return []source.Track{
		{Source: s.id, ExternalID: "7001", Page: 1, Title: "远端曲目", Artist: "歌手", Duration: 200},
	}, nil
}
func (s *thinClientMockSource) ParseTarget(string, int) (source.Ref, bool, error) {
	return source.Ref{}, false, nil
}
func (s *thinClientMockSource) LoginAppName() string { return "网易云音乐 App" }
func (s *thinClientMockSource) LyricName() string    { return "网易云歌词" }

func (s *thinClientMockSource) BrowseRoots() []source.BrowseEntry {
	return []source.BrowseEntry{
		{
			Title:    "网易云 · 热门榜单",
			Subtitle: "官方榜单",
			Ref:      source.BrowseRef{Source: s.id, Kind: source.BrowseToplist},
		},
	}
}
func (s *thinClientMockSource) Browse(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	return source.BrowsePage{
		Title: "热门榜单",
		Page:  page,
		Entries: []source.BrowseEntry{
			{
				Title:    "榜单曲目 1",
				Subtitle: "歌手 A",
				Track: &source.Track{
					Source:     s.id,
					ExternalID: "8001",
					Page:       1,
					Title:      "榜单曲目 1",
					Artist:     "歌手 A",
					Duration:   195,
				},
			},
		},
	}, nil
}
func (s *thinClientMockSource) TrackProfiles(_ context.Context, _ source.Ref) ([]source.BrowseEntry, error) {
	return []source.BrowseEntry{
		{
			Title: "测试歌手",
			Ref:   source.BrowseRef{Source: s.id, Kind: source.BrowseArtist, ID: "artist-1"},
		},
	}, nil
}
func (s *thinClientMockSource) Comments(_ context.Context, _ source.Ref, page int) (source.CommentPage, error) {
	return source.CommentPage{
		Page: page,
		Comments: []source.Comment{
			{ID: "c-1", Author: "乐迷甲", Content: "很好听！", Likes: 99},
		},
	}, nil
}
func (s *thinClientMockSource) Related(_ context.Context, _ source.Ref) ([]source.Candidate, error) {
	return []source.Candidate{
		{
			Track: source.Track{
				Source:     s.id,
				ExternalID: "8002",
				Page:       1,
				Title:      "相似推荐曲",
				Artist:     "歌手 B",
				Duration:   188,
			},
			Play: 12345,
		},
	}, nil
}
func (s *thinClientMockSource) AddToPlaylist(context.Context, string, source.Ref) error {
	return nil
}

func startThinClientTestDaemon(t *testing.T) (string, *daemon.Daemon, *thinClientMockSource) {
	t.Helper()
	dir := t.TempDir()
	mockSrc := newThinClientMockSource()
	reg := source.NewRegistry(mockSrc)
	eng := newTestDaemonEngine()

	ctx, cancel := context.WithCancel(context.Background())
	d, err := daemon.New(ctx, daemon.Options{
		DataDir:      dir,
		Version:      "thin-test",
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
	return dir, d, mockSrc
}

// execThinCmd executes a tea.Cmd (expanding tea.BatchMsg recursively), skipping infinite/blocking event-loop & tick cmds.
func execThinCmd(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() {
		done <- cmd()
	}()
	select {
	case msg := <-done:
		if msg == nil {
			return
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			for _, sub := range batch {
				execThinCmd(t, m, sub)
			}
			return
		}
		if _, isTick := msg.(tickMsg); isTick {
			return
		}
		_, next := m.Update(msg)
		if next != nil {
			execThinCmd(t, m, next)
		}
	case <-time.After(300 * time.Millisecond):
		// Blocking listeners such as waitDaemonEventCmd or tickCmd time out cleanly here.
	}
}

// Keep the real all-provider search and daemon RPC, without depending on a
// public HTTP service completing inside execThinCmd's 300 ms window.
type lyricSearchTransport struct{ http.RoundTripper }

func (tr lyricSearchTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() != "lrclib.net" || req.URL.Path != "/api/search" {
		return tr.RoundTripper.RoundTrip(req)
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(`[{"id":42,"trackName":"薄客户端测试曲","syncedLyrics":"[00:01.00]测试"}]`)),
		Request:    req,
	}, nil
}

func TestThinClientNilStoreFullFlows(t *testing.T) {
	transport := http.DefaultTransport
	http.DefaultTransport = lyricSearchTransport{transport}
	t.Cleanup(func() { http.DefaultTransport = transport })

	prevPalette := curPalette
	t.Cleanup(func() { applyTheme(prevPalette) })

	dir, d, _ := startThinClientTestDaemon(t)

	// Seed one song and theme settings on the daemon side.
	daemonStore := d.Session().Store()
	seedSong := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1001",
		Page:     1,
		Title:    "薄客户端测试曲",
		Artist:   "测试歌手",
		Duration: 180,
	})
	if _, err := daemonStore.UpsertSong(seedSong); err != nil {
		t.Fatalf("UpsertSong: %v", err)
	}
	basePl, err := d.Session().Service().CreatePlaylist("初始歌单")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := daemonStore.AddSongToPlaylist(basePl.ID, seedSong); err != nil {
		t.Fatalf("AddSongToPlaylist: %v", err)
	}
	_ = daemonStore.SetSetting("theme", "dark")
	_ = daemonStore.SetSetting("theme_palette", "hanpai-blue")

	// Strictly nil sources, nil store, nil syncMgr!
	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)
	m := NewDaemonModel(nil, nil, nil, client)
	m.width, m.height = 120, 36
	if m.store != nil || m.sources != nil || m.syncMgr != nil {
		t.Fatalf("expected nil store/sources/syncMgr")
	}

	// 1. Init loads playlists, sources, accounts, and settings without panicking.
	execThinCmd(t, m, m.Init())
	if len(m.sourceInfos) == 0 {
		t.Fatalf("expected sourceInfos populated via auth.sources")
	}
	if m.sourceName(source.NetEase) != "网易云音乐" || m.sourceMark(source.NetEase) != "网" {
		t.Fatalf("unexpected source metadata: name=%q mark=%q", m.sourceName(source.NetEase), m.sourceMark(source.NetEase))
	}
	if !m.sourceLoggedIn(source.NetEase) {
		t.Fatalf("expected NetEase logged in from auth.accounts/auth.sources")
	}
	if m.daemonThemePalette != "hanpai-blue" {
		t.Fatalf("expected theme_palette loaded from settings.get, got %q", m.daemonThemePalette)
	}
	if len(m.playlists) == 0 || len(m.songs) == 0 || m.songs[0].ID != seedSong.ID {
		t.Fatalf("expected playlists & songs loaded via RPC, playlists=%d songs=%+v", len(m.playlists), m.songs)
	}

	// 2. Create, rename, add song, mixin refs, remove song, delete playlist via RPC.
	m.beginPrompt(promptNewPlaylist)
	m.promptInput = "RPC新建歌单"
	execThinCmd(t, m, m.commitPrompt())

	var created store.Playlist
	for _, p := range m.playlists {
		if p.Title == "RPC新建歌单" {
			created = p
			break
		}
	}
	if created.ID == "" {
		t.Fatalf("expected created playlist in m.playlists: %+v", m.playlists)
	}

	// Rename created playlist.
	for i, p := range m.playlists {
		if p.ID == created.ID {
			m.playlistIdx = i
			break
		}
	}
	m.beginPrompt(promptRenamePlaylist)
	m.promptInput = "RPC重命名歌单"
	execThinCmd(t, m, m.commitPrompt())
	foundRenamed := false
	for _, p := range m.playlists {
		if p.ID == created.ID && p.Title == "RPC重命名歌单" {
			foundRenamed = true
		}
	}
	if !foundRenamed {
		t.Fatalf("expected renamed playlist: %+v", m.playlists)
	}

	// Add song to playlist via playlist_picker (and verify last_add_playlist setting).
	execThinCmd(t, m, m.openAddSongPicker(seedSong))
	if m.picker == nil {
		t.Fatal("expected picker open")
	}
	for i, item := range m.picker.items {
		if item.ID == created.ID {
			m.picker.idx = i
			break
		}
	}
	execThinCmd(t, m, m.chooseTarget())
	if m.lastAddPlaylistID != created.ID {
		t.Fatalf("expected lastAddPlaylistID=%q, got %q", created.ID, m.lastAddPlaylistID)
	}

	// Load songs of created playlist and remove seedSong.
	for i, p := range m.playlists {
		if p.ID == created.ID {
			m.playlistIdx = i
			break
		}
	}
	execThinCmd(t, m, m.loadSongsCmd(false))
	if len(m.songs) != 1 || m.songs[0].ID != seedSong.ID {
		t.Fatalf("expected 1 song in created playlist, got %+v", m.songs)
	}
	m.songIdx = 0
	execThinCmd(t, m, m.removeSelected())
	if len(m.songs) != 0 {
		t.Fatalf("expected song removed via RPC, got %+v", m.songs)
	}

	// Create mixin referencing basePl & created, then open/edit MixinRefs.
	execThinCmd(t, m, m.openMixEditor(""))
	if m.mix == nil || len(m.mix.items) < 2 {
		t.Fatalf("expected mix editor items, got %+v", m.mix)
	}
	m.mix.selected[basePl.ID] = true
	m.mix.selected[created.ID] = true
	execThinCmd(t, m, m.commitMix())
	if m.palette == nil || m.palette.action != palNewMix {
		t.Fatalf("expected palette for palNewMix")
	}
	m.palette.input = "RPC混合歌单"
	execThinCmd(t, m, m.commitPaletteName())
	var mixPl store.Playlist
	for _, p := range m.playlists {
		if p.Title == "RPC混合歌单" && p.Kind == "mixin" {
			mixPl = p
			break
		}
	}
	if mixPl.ID == "" {
		t.Fatalf("expected created mixin playlist, got %+v", m.playlists)
	}
	execThinCmd(t, m, m.openMixEditor(mixPl.ID))
	if m.mix == nil || !m.mix.selected[basePl.ID] || !m.mix.selected[created.ID] {
		t.Fatalf("expected MixinRefs loaded via RPC, got %+v", m.mix)
	}
	m.mix.selected[created.ID] = false
	execThinCmd(t, m, m.commitMix())
	refs, err := client.MixinRefs(context.Background(), mixPl.ID)
	if err != nil || len(refs) != 1 || refs[0].ID != basePl.ID {
		t.Fatalf("expected updated mixin refs=[%s], got %+v err=%v", basePl.ID, refs, err)
	}

	// Delete created playlist.
	for i, p := range m.playlists {
		if p.ID == created.ID {
			m.playlistIdx = i
			break
		}
	}
	m.beginPrompt(promptDeletePlaylist)
	execThinCmd(t, m, m.commitPrompt())
	for _, p := range m.playlists {
		if p.ID == created.ID {
			t.Fatalf("expected playlist %s deleted", created.ID)
		}
	}

	// 3. Song detail & alias get/set.
	detail, err := client.SongDetail(context.Background(), seedSong.ID)
	if err != nil || detail.Track.ID != seedSong.ID {
		t.Fatalf("SongDetail failed: detail=%+v err=%v", detail, err)
	}
	execThinCmd(t, m, m.openAliasEditor(seedSong))
	if m.aliasEdit == nil {
		t.Fatal("expected aliasEdit open")
	}
	m.aliasEdit.input = "我的自定义别名"
	execThinCmd(t, m, m.commitAliasEdit())
	aliasRes, err := client.AliasGet(context.Background(), seedSong.ID)
	if err != nil || aliasRes.CustomTitle != "我的自定义别名" {
		t.Fatalf("AliasGet mismatch: %+v err=%v", aliasRes, err)
	}

	// 4. Online search (tracks & typed) without m.sources.
	if !m.supportsTypedSearch() {
		t.Fatalf("expected supportsTypedSearch=true via auth.sources")
	}
	m.searchMode = searchSource
	m.searchKeyword = "测试"
	m.searchPage = 1
	m.searchKind = source.SearchTracks
	execThinCmd(t, m, m.searchCmd("测试", 1))
	if len(m.searchResults) != 1 || !strings.Contains(m.searchResults[0].Title, "搜索命中-测试") {
		t.Fatalf("expected track search results, got %+v", m.searchResults)
	}
	m.searchKind = source.SearchRadios
	execThinCmd(t, m, m.searchCmd("测试", 1))
	if len(m.searchTypedEntries) != 1 || !strings.Contains(m.searchTypedEntries[0].Title, "播客-测试") {
		t.Fatalf("expected typed search entries, got %+v", m.searchTypedEntries)
	}

	// 5. Browse roots, page, profiles, content comments & related.
	roots := m.allBrowseRoots()
	if len(roots) == 0 {
		t.Fatalf("expected browse roots populated")
	}
	execThinCmd(t, m, m.openBrowse(roots[0].Ref))
	if m.browse == nil || len(m.browse.result.Entries) != 1 || m.browse.result.Entries[0].Track == nil {
		t.Fatalf("expected browse page entries via RPC, got %+v", m.browse)
	}
	execThinCmd(t, m, m.openComments(seedSong))
	if m.content == nil || len(m.content.comments) != 1 || m.content.comments[0].Author != "乐迷甲" {
		t.Fatalf("expected comments via RPC, got %+v", m.content)
	}
	execThinCmd(t, m, m.openRelated(seedSong))
	if m.content == nil || len(m.content.related) != 1 || m.content.related[0].Title != "相似推荐曲" {
		t.Fatalf("expected related via RPC, got %+v", m.content)
	}
	m.closeContent()
	m.closeBrowse()

	// 6. Start playing seedSong so lyrics, offset, lyric binding, and clip edit work end-to-end.
	execThinCmd(t, m, m.playSong(seedSong))
	waitForDaemonCondition(t, m, client, 2*time.Second, func() bool {
		return m.current != nil && m.current.ID == seedSong.ID
	})

	// Lyrics load with YRC words + translation + offset save.
	execThinCmd(t, m, m.lyricsCmd(*m.current))
	if len(m.lyricBase) < 2 || len(m.lyricBase[0].Words) != 2 || m.lyricBase[0].Translation != "Hello World" {
		t.Fatalf("expected YRC words & translation from lyrics.get, got %+v", m.lyricBase)
	}
	execThinCmd(t, m, m.shiftLyrics(500))
	lyrAfter, err := client.Lyrics(context.Background(), *m.current, false)
	if err != nil || lyrAfter.OffsetMS != 500 {
		t.Fatalf("expected persisted lyric offset=500, got %+v err=%v", lyrAfter, err)
	}

	// Lyric binding candidates/preview/bind/unbind via RPC.
	execThinCmd(t, m, m.openLyricBind())
	if m.lyricBind == nil || len(m.lyricBind.cands) != 2 ||
		m.lyricBind.cands[0].Source != source.NetEase || m.lyricBind.cands[1].LRCLIBID != 42 {
		t.Fatalf("expected lyric candidates via RPC, got %+v", m.lyricBind)
	}
	cand := app.LyricCandidate{Kind: store.BindingKindNone}
	execThinCmd(t, m, m.bindLyricsCmd(*m.current, cand))
	execThinCmd(t, m, m.clearLyricBindingCmd(*m.current))

	// 7. Clip begin / preview / save / get purely via clip.* RPCs.
	m.duration = 3 * time.Minute
	execThinCmd(t, m, m.openClipEditor())
	if m.clip == nil || m.clip.token == "" {
		t.Fatalf("expected clip editor opened with daemon token, got %+v", m.clip)
	}
	m.clip.startMS = 10000
	m.clip.endMS = 45000
	execThinCmd(t, m, m.saveClip())
	if m.clip != nil {
		t.Fatalf("expected clip closed after save, err=%q", m.clip.err)
	}
	savedClip, err := client.ClipGet(context.Background(), *m.current)
	if err != nil || savedClip.StartMS != 10000 || savedClip.EndMS != 45000 {
		t.Fatalf("expected saved clip [10000,45000], got %+v err=%v", savedClip, err)
	}

	// 8. Auth logout + QR login start/poll purely via auth.* RPCs.
	execThinCmd(t, m, m.logout(source.NetEase))
	if m.sourceLoggedIn(source.NetEase) {
		t.Fatalf("expected NetEase logged out after auth.logout")
	}
	// Open login view & start QR login (first poll is pending, second poll succeeds).
	m.loginSource = source.NetEase
	execThinCmd(t, m, m.refreshLoginQR())
	if m.qr == nil || m.qr.Key != "qr-key-1" {
		t.Fatalf("expected active QR after refreshLoginQR, qr=%+v status=%q", m.qr, m.qrStatus)
	}
	execThinCmd(t, m, m.pollLoginForSourceCmd(source.NetEase, "qr-key-1"))
	if !m.sourceLoggedIn(source.NetEase) {
		t.Fatalf("expected NetEase logged in after second auth.login.poll")
	}

	// 9. Verify View() renders cleanly across key screens with nil store/sources.
	for _, v := range []view{viewLibrary, viewDiscover, viewSearch, viewQueue, viewLyrics, viewLogin} {
		m.view = v
		_ = m.View()
	}

	// Suppress unused import warnings in case filepath isn't used elsewhere.
	_ = filepath.Clean(dir)
}

func TestThinClientNilStoreDownloadAndSyncFlows(t *testing.T) {
	prevPalette := curPalette
	t.Cleanup(func() { applyTheme(prevPalette) })

	dir, d, _ := startThinClientTestDaemon(t)
	daemonStore := d.Session().Store()

	// Seed two downloaded records (one present on disk, one missing) and one song whose download fails.
	validFile := filepath.Join(t.TempDir(), "ok.flac")
	if err := os.WriteFile(validFile, []byte("audio-data"), 0o600); err != nil {
		t.Fatalf("write validFile: %v", err)
	}
	missingFile := filepath.Join(t.TempDir(), "gone.flac")

	s1 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "dl-1", Page: 1, Title: "已下载曲", Artist: "歌手A", Duration: 120})
	s2 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "dl-2", Page: 1, Title: "缺失文件曲", Artist: "歌手B", Duration: 130})
	s3 := store.NormalizeSong(store.Song{Source: string(source.NetEase), RemoteID: "dl-fail", Page: 1, Title: "失败下载曲", Artist: "歌手C", Duration: 140})
	for _, s := range []store.Song{s1, s2, s3} {
		if _, err := daemonStore.UpsertSong(s); err != nil {
			t.Fatalf("UpsertSong: %v", err)
		}
	}
	if err := daemonStore.UpsertDownload(store.Download{SongID: s1.ID, Path: validFile, Size: 10, Codec: "flac"}); err != nil {
		t.Fatalf("UpsertDownload s1: %v", err)
	}
	if err := daemonStore.UpsertDownload(store.Download{SongID: s2.ID, Path: missingFile, Size: 20, Codec: "flac"}); err != nil {
		t.Fatalf("UpsertDownload s2: %v", err)
	}
	if _, err := d.Session().Service().CreateLocalOnlyPlaylist("薄客户端仅本机歌单"); err != nil {
		t.Fatalf("CreateLocalOnlyPlaylist: %v", err)
	}

	// Strictly pure thin client: nil store, nil sources, nil syncMgr, nil downloads, nil engine.
	client := NewDaemonClient(dir)
	t.Cleanup(client.Close)
	m := NewThinDaemonModel(client)
	m.width, m.height = 120, 36
	if m.store != nil || m.sources != nil || m.syncMgr != nil || m.downloads != nil || m.engine != nil {
		t.Fatalf("expected all local runtime fields to be nil")
	}

	execThinCmd(t, m, m.Init())

	// ---- Download flows ----

	// 1. Enter downloads page: loads download.list (including missing flag & downloaded_song_ids) and download.tasks.
	execThinCmd(t, m, m.openDownloads())
	if len(m.downloadItems) != 2 {
		t.Fatalf("expected 2 download items via download.list, got %d", len(m.downloadItems))
	}
	if !m.downloadedSet[s1.ID] || m.downloadedSet[s2.ID] {
		t.Fatalf("unexpected downloadedSet: %+v", m.downloadedSet)
	}
	foundMissing := false
	for _, item := range m.downloadItems {
		if item.entry.Download.SongID == s2.ID && item.missing {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Fatalf("expected s2 marked missing in downloadItems: %+v", m.downloadItems)
	}

	// 2. Start download of s3 via download.start -> fails quickly -> download.changed refreshes m.daemonDownloadTasks.
	execThinCmd(t, m, m.enqueueDownload(s3, "开始下载："))
	var failedTaskID int
	waitForDaemonCondition(t, m, client, 3*time.Second, func() bool {
		for _, task := range m.daemonDownloadTasks {
			if task.SongID == s3.ID && task.State == "failed" {
				failedTaskID = task.ID
				return true
			}
		}
		return false
	})
	if m.downloads != nil {
		t.Fatalf("m.downloads must stay nil in daemon mode")
	}
	dlLine, dlVisible := m.downloadLineText()
	if !dlVisible || !strings.Contains(dlLine, "下载失败") {
		t.Fatalf("expected bottom bar failed download text, visible=%v line=%q", dlVisible, dlLine)
	}

	// 3. Retry failed task via download.action (retry) and wait for new task ID, then clear_finished.
	execThinCmd(t, m, m.daemonDownloadActionCmd("retry", failedTaskID, "", "", false, false))
	waitForDaemonCondition(t, m, client, 3*time.Second, func() bool {
		for _, task := range m.daemonDownloadTasks {
			if task.SongID == s3.ID && task.State == "failed" && task.ID != failedTaskID {
				return true
			}
		}
		return false
	})
	execThinCmd(t, m, m.daemonDownloadActionCmd("clear_finished", 0, "", "", false, false))
	waitForDaemonCondition(t, m, client, 2*time.Second, func() bool {
		return len(m.daemonDownloadTasks) == 0
	})
	if _, visible := m.downloadLineText(); visible {
		t.Fatalf("expected download bar hidden after clear_finished")
	}

	// 4. Cancel selected when no active download returns friendly notice (no panic/error).
	m.downloadIdx = 0
	execThinCmd(t, m, m.cancelSelectedDownload())
	if !strings.Contains(m.note.text, "没有进行中的下载") {
		t.Fatalf("expected friendly cancel notice, got %+v", m.note)
	}

	// 5. Render downloads view cleanly.
	dlView := m.View().Content
	if !strings.Contains(dlView, "下载管理") {
		t.Fatalf("expected viewDownloads header, got:\n%s", dlView)
	}

	// 6. Remove record (s2) and delete file (s1) via download.action.
	execThinCmd(t, m, m.removeDownloadRecord(s2.ID))
	if len(m.downloadItems) != 1 || m.downloadItems[0].entry.Download.SongID != s1.ID {
		t.Fatalf("expected only s1 remaining after remove_record, got %+v", m.downloadItems)
	}
	execThinCmd(t, m, m.deleteDownloadFile(s1.ID))
	if len(m.downloadItems) != 0 {
		t.Fatalf("expected 0 download items after delete_file, got %+v", m.downloadItems)
	}
	if _, err := os.Stat(validFile); !os.IsNotExist(err) {
		t.Fatalf("expected validFile deleted on disk, stat err=%v", err)
	}

	// ---- Sync flows ----

	// 7. Open sync view -> sync.status populates localOnly & archiveDir.
	execThinCmd(t, m, m.openSyncPage())
	if m.localOnly != 1 || m.daemonSyncArchiveDir == "" {
		t.Fatalf("unexpected initial sync status: localOnly=%d archiveDir=%q", m.localOnly, m.daemonSyncArchiveDir)
	}
	syncView := m.View().Content
	if !strings.Contains(syncView, "仓库地址") {
		t.Fatalf("expected viewSync content, got:\n%s", syncView)
	}

	// 8. Configure remote via sync.action configure.
	m.syncEdit = "remote"
	m.syncInput = "https://github.com/example/thin-sync.git"
	execThinCmd(t, m, m.commitSyncEdit())
	if !m.syncStatus.Configured || m.syncStatus.Remote != "https://github.com/example/thin-sync.git" {
		t.Fatalf("expected configured remote, got %+v", m.syncStatus)
	}

	// 9. Toggle mode (HTTPS -> SSH) via sync.action mode.
	execThinCmd(t, m, m.runSyncRow(syncRow{action: syncActMode}))
	if m.syncStatus.Remote != "git@github.com:example/thin-sync.git" {
		t.Fatalf("expected SSH remote after mode toggle, got %q", m.syncStatus.Remote)
	}

	// 10. Toggle auto, accounts (enabling deprecated accounts sync reports error cleanly), and forget key via sync.action.
	prevAuto := m.syncStatus.Auto
	execThinCmd(t, m, m.runSyncRow(syncRow{action: syncActAuto}))
	if m.syncStatus.Auto == prevAuto {
		t.Fatalf("expected sync Auto toggled from %v", prevAuto)
	}
	execThinCmd(t, m, m.runSyncRow(syncRow{action: syncActAccounts}))
	if !m.note.isErr || m.syncStatus.SyncAccounts {
		t.Fatalf("expected enabling deprecated SyncAccounts to report error and stay false, note=%+v status=%+v", m.note, m.syncStatus)
	}
	execThinCmd(t, m, m.runSyncRow(syncRow{action: syncActForget}))
	if m.note.isErr {
		t.Fatalf("unexpected error on forget key: %+v", m.note)
	}

	// 11. External sync.action emits sync.changed -> thin client updates m.syncStatus via event stream.
	targetAuto := !m.syncStatus.Auto
	if _, err := client.SyncAction(context.Background(), daemonSyncActionInput{Action: "auto", Auto: targetAuto}); err != nil {
		t.Fatalf("external SyncAction auto: %v", err)
	}
	waitForDaemonCondition(t, m, client, 3*time.Second, func() bool {
		return m.syncStatus.Auto == targetAuto
	})

	// 12. Seed conflict transaction & verify sync.conflicts, sync.conflict_version, and viewConflicts render.
	syncDir := filepath.Join(dir, "sync")
	txID := "20260102-120000-thin"
	txDir := coresync.ConflictDir(syncDir, txID)
	if err := os.MkdirAll(txDir, 0o700); err != nil {
		t.Fatalf("MkdirAll txDir: %v", err)
	}
	idx := coresync.ConflictIndex{
		Version: 1,
		TxID:    txID,
		Entities: []coresync.ConflictEntity{
			{Index: 0, Entity: "playlist:p1", Kind: coresync.KindPlaylist, ID: "p1", Path: "playlists/p1.json", Local: true, Remote: true, Title: "薄客户端冲突歌单"},
		},
	}
	idxBytes, _ := json.Marshal(idx)
	if err := os.WriteFile(filepath.Join(txDir, "index.json"), idxBytes, 0o600); err != nil {
		t.Fatalf("write conflict index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(txDir, "0.local"), []byte(`{"title":"本地冲突版"}`), 0o600); err != nil {
		t.Fatalf("write conflict local: %v", err)
	}
	if err := coresync.SaveState(filepath.Join(syncDir, "state.json"), coresync.State{ConflictTx: txID}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	execThinCmd(t, m, m.loadConflictsCmd())
	if m.view != viewConflicts || m.syncConflicts.TxID != txID || len(m.syncConflicts.Entities) != 1 {
		t.Fatalf("expected viewConflicts loaded via sync.conflicts, view=%v conflicts=%+v", m.view, m.syncConflicts)
	}
	ver, err := client.SyncConflictVersion(context.Background(), txID, 0, "local")
	if err != nil || ver != `{"title":"本地冲突版"}` {
		t.Fatalf("unexpected SyncConflictVersion: ver=%q err=%v", ver, err)
	}
	conflictView := m.View().Content
	if !strings.Contains(conflictView, "冲突事务") {
		t.Fatalf("expected viewConflicts content, got:\n%s", conflictView)
	}

	// 13. Seed archive file & verify sync.archives + sync.archive_text.
	archiveSubdir := filepath.Join(m.daemonSyncArchiveDir, "20260102-120000", "deleted-playlists")
	if err := os.MkdirAll(archiveSubdir, 0o700); err != nil {
		t.Fatalf("MkdirAll archiveSubdir: %v", err)
	}
	archiveBody := `{"id":"arc1","title":"归档测试歌单","kind":"local","items":[]}`
	if err := os.WriteFile(filepath.Join(archiveSubdir, "arc1.json"), []byte(archiveBody), 0o600); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	archives, err := client.SyncArchives(context.Background())
	if err != nil || len(archives.Archives) != 1 || archives.Archives[0].Title != "归档测试歌单" {
		t.Fatalf("unexpected SyncArchives: %+v err=%v", archives, err)
	}
	arcText, err := client.SyncArchiveText(context.Background(), archives.Archives[0].Name)
	if err != nil || arcText != archiveBody {
		t.Fatalf("unexpected SyncArchiveText: %q err=%v", arcText, err)
	}

	// 14. Render viewSync with configured state and verify shutdown panics nothing.
	m.view = viewSync
	_ = m.View()
	m.shutdown()
	if m.store != nil || m.sources != nil || m.syncMgr != nil || m.downloads != nil || m.engine != nil {
		t.Fatalf("expected all local runtime fields to remain nil")
	}
}
