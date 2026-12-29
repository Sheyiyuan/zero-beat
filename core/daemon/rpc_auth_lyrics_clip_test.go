package daemon

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeRichSource struct {
	fakeSource
	mu          sync.Mutex
	loggedIn    bool
	user        source.User
	sess        map[string]string
	pollCount   int
	lyricLines  map[string][]lyrics.Line
	lyricCalls  int
	searchTrack source.Track
}

func newFakeRichSource(id source.ID) *fakeRichSource {
	return &fakeRichSource{
		fakeSource: fakeSource{id: id},
		lyricLines: map[string][]lyrics.Line{},
	}
}

func (f *fakeRichSource) Name() string            { return "测试云音乐" }
func (f *fakeRichSource) Mark() string            { return "测" }
func (f *fakeRichSource) LoginAppName() string    { return "测试 App" }
func (f *fakeRichSource) LyricName() string       { return "测试歌词" }
func (f *fakeRichSource) Aliases() []string       { return []string{"testmusic", "tm"} }
func (f *fakeRichSource) Caps() source.Capability { return source.CapSearch | source.CapAccount | source.CapOfficialLyrics | source.CapRemotePlaylists }

func (f *fakeRichSource) LoggedIn() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loggedIn
}

func (f *fakeRichSource) User() source.User {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.user
}

func (f *fakeRichSource) Account(context.Context) (source.User, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.user, nil
}

func (f *fakeRichSource) Session() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]string, len(f.sess))
	for k, v := range f.sess {
		out[k] = v
	}
	return out
}

func (f *fakeRichSource) SetSession(s map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sess = make(map[string]string, len(s))
	for k, v := range s {
		f.sess[k] = v
	}
	f.loggedIn = len(f.sess) > 0
}

func (f *fakeRichSource) StartQRLogin(context.Context) (source.QRCode, error) {
	return source.QRCode{Key: "qr-key-1", URL: "https://example.test/qr/1"}, nil
}

func (f *fakeRichSource) PollQRLogin(_ context.Context, key string) (source.LoginStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pollCount++
	if f.pollCount == 1 {
		return source.LoginStatus{Code: 801, Message: "等待扫码"}, nil
	}
	f.loggedIn = true
	f.sess = map[string]string{"MUSIC_U": "tok-" + key}
	f.user = source.User{ID: "u-99", Name: "社老师", Avatar: "https://example.test/a.png", LoggedIn: true}
	return source.LoginStatus{Code: 803, Message: "登录成功", LoggedIn: true}, nil
}

func (f *fakeRichSource) Logout() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.loggedIn = false
	f.sess = nil
	f.user = source.User{}
}

func (f *fakeRichSource) Search(_ context.Context, _ string, page int) (source.SearchPage, error) {
	f.mu.Lock()
	tr := f.searchTrack
	f.mu.Unlock()
	if tr.ExternalID == "" {
		return source.SearchPage{Page: page, Pages: 1}, nil
	}
	return source.SearchPage{
		Page:       page,
		Pages:      1,
		Candidates: []source.Candidate{{Track: tr}},
	}, nil
}

func (f *fakeRichSource) Lyrics(_ context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lyricCalls++
	if lines, ok := f.lyricLines[ref.ExternalID]; ok {
		return lines, "测试歌词", nil
	}
	return nil, "", nil
}

func waitForEventType(t *testing.T, events *control.EventLog, cursor, wantType string) control.Event {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	cur := cursor
	for time.Now().Before(deadline) {
		batch, changed := events.Read(cur)
		cur = batch.Cursor
		for _, ev := range batch.Events {
			if ev.Type == wantType {
				return ev
			}
		}
		select {
		case <-changed:
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Fatalf("timed out waiting for event %q", wantType)
	return control.Event{}
}

func TestDaemonAuthRPCAndEvents(t *testing.T) {
	src := newFakeRichSource(source.NetEase)
	d, dir, _ := startTestDaemon(t, Options{Sources: source.NewRegistry(src)})

	// 1. auth.sources
	rawSources := callJSONRPC(t, dir, "auth.sources", nil)
	var sourcesResp struct {
		Sources []rpcAuthSourceInfo `json:"sources"`
	}
	if err := json.Unmarshal(rawSources, &sourcesResp); err != nil {
		t.Fatal(err)
	}
	if len(sourcesResp.Sources) != 1 {
		t.Fatalf("expected 1 source, got %+v", sourcesResp.Sources)
	}
	s0 := sourcesResp.Sources[0]
	if s0.ID != "netease" || s0.Name != "测试云音乐" || s0.Mark != "测" || !s0.SupportsLogin || s0.LoginAppName != "测试 App" {
		t.Fatalf("unexpected source info: %+v", s0)
	}

	// 2. auth.accounts (initial logged out)
	rawAccts := callJSONRPC(t, dir, "auth.accounts", map[string]any{"refresh": false})
	var acctsResp struct {
		Accounts []rpcAuthAccount `json:"accounts"`
	}
	if err := json.Unmarshal(rawAccts, &acctsResp); err != nil {
		t.Fatal(err)
	}
	if len(acctsResp.Accounts) != 1 || acctsResp.Accounts[0].LoggedIn {
		t.Fatalf("unexpected initial accounts: %+v", acctsResp.Accounts)
	}

	// 3. auth.login.start + cancel
	rawStart := callJSONRPC(t, dir, "auth.login.start", map[string]any{"source": "netease", "method": "qr"})
	var startResp struct {
		Source string `json:"source"`
		Key    string `json:"key"`
		URL    string `json:"url"`
		State  string `json:"state"`
	}
	if err := json.Unmarshal(rawStart, &startResp); err != nil {
		t.Fatal(err)
	}
	if startResp.Key != "qr-key-1" || startResp.URL != "https://example.test/qr/1" || startResp.State != "pending" {
		t.Fatalf("unexpected start resp: %+v", startResp)
	}
	callJSONRPC(t, dir, "auth.login.cancel", map[string]any{"source": "netease", "key": startResp.Key})

	// 4. Restart login and poll until logged_in, verify auth.changed event
	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	callJSONRPC(t, dir, "auth.login.start", map[string]any{"source": "netease"})

	rawPoll1 := callJSONRPC(t, dir, "auth.login.poll", map[string]any{"source": "netease", "key": "qr-key-1"})
	var pollResp struct {
		LoggedIn bool            `json:"logged_in"`
		State    string          `json:"state"`
		Account  *rpcAuthAccount `json:"account"`
	}
	if err := json.Unmarshal(rawPoll1, &pollResp); err != nil || pollResp.LoggedIn || pollResp.State != "pending" {
		t.Fatalf("expected pending poll, got %s (%v)", rawPoll1, err)
	}

	rawPoll2 := callJSONRPC(t, dir, "auth.login.poll", map[string]any{"source": "netease", "key": "qr-key-1"})
	if err := json.Unmarshal(rawPoll2, &pollResp); err != nil || !pollResp.LoggedIn || pollResp.State != "logged_in" || pollResp.Account == nil || pollResp.Account.Username != "社老师" {
		t.Fatalf("expected logged_in poll, got %s (%v)", rawPoll2, err)
	}
	waitForEventType(t, d.Events(), cursor, control.EventAuthChanged)

	// 5. auth.logout emits auth.changed
	batch, _ = d.Events().Read("")
	cursor = batch.Cursor
	callJSONRPC(t, dir, "auth.logout", map[string]any{"source": "netease"})
	waitForEventType(t, d.Events(), cursor, control.EventAuthChanged)

	rawAcctsAfter := callJSONRPC(t, dir, "auth.accounts", map[string]any{"refresh": false})
	if err := json.Unmarshal(rawAcctsAfter, &acctsResp); err != nil || acctsResp.Accounts[0].LoggedIn {
		t.Fatalf("expected logged out after logout: %s", rawAcctsAfter)
	}
}

func TestDaemonLyricsRPCAndEvents(t *testing.T) {
	src := newFakeRichSource(source.NetEase)
	src.loggedIn = true
	src.lyricLines["100"] = []lyrics.Line{
		{
			StartMS:     1000,
			EndMS:       3000,
			Text:        "你好世界",
			Translation: "Hello World",
			Words: []lyrics.Word{
				{StartMS: 1000, DurationMS: 500, Text: "你好"},
				{StartMS: 1500, DurationMS: 600, Text: "世界"},
			},
		},
	}
	src.lyricLines["200"] = []lyrics.Line{
		{StartMS: 2000, EndMS: 4000, Text: "绑定歌词行"},
	}
	src.searchTrack = source.Track{
		Source:     source.NetEase,
		ExternalID: "200",
		Title:      "候选曲目",
		Artist:     "候选歌手",
		Duration:   210,
	}

	d, dir, _ := startTestDaemon(t, Options{Sources: source.NewRegistry(src)})
	song := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "100",
		Title:    "原曲",
		Artist:   "原唱",
		Duration: 200,
	})
	if _, err := d.Session().Store().UpsertSong(song); err != nil {
		t.Fatal(err)
	}

	// 1. lyrics.get returns full structured YRC words + translation
	rawGet := callJSONRPC(t, dir, "lyrics.get", map[string]any{"song_id": song.ID})
	var got rpcLyricsResult
	if err := json.Unmarshal(rawGet, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Synced || got.Plain != "你好世界" || len(got.Lines) != 1 || got.Lines[0].Translation != "Hello World" || len(got.Lines[0].Words) != 2 || got.Lines[0].Words[1].DurationMS != 600 {
		t.Fatalf("unexpected lyrics.get result: %+v", got)
	}

	// 2. lyrics.get with force bypasses cache and re-fetches
	callsBefore := src.lyricCalls
	callJSONRPC(t, dir, "lyrics.get", map[string]any{"song_id": song.ID, "force": true})
	if src.lyricCalls <= callsBefore {
		t.Fatalf("expected force lyrics.get to re-fetch from source, calls stayed %d", src.lyricCalls)
	}

	// 3. lyrics.candidates + preview + bind + offset + unbind
	rawCands := callJSONRPC(t, dir, "lyrics.candidates", map[string]any{
		"song_id": song.ID,
		"query":   "候选曲目",
		"source":  "netease",
	})
	var candsResp struct {
		Candidates []rpcLyricCandidate `json:"candidates"`
	}
	if err := json.Unmarshal(rawCands, &candsResp); err != nil || len(candsResp.Candidates) == 0 {
		t.Fatalf("expected candidates, got %s (%v)", rawCands, err)
	}
	var chosen rpcLyricCandidate
	for _, c := range candsResp.Candidates {
		if c.ExternalID == "200" {
			chosen = c
			break
		}
	}
	if chosen.Kind == "" {
		t.Fatalf("candidate 200 not found in %+v", candsResp.Candidates)
	}

	rawPreview := callJSONRPC(t, dir, "lyrics.preview", map[string]any{
		"song_id":   song.ID,
		"candidate": chosen,
	})
	var previewResp struct {
		Count int            `json:"count"`
		Lines []rpcLyricLine `json:"lines"`
	}
	if err := json.Unmarshal(rawPreview, &previewResp); err != nil || previewResp.Count != 1 || previewResp.Lines[0].Text != "绑定歌词行" {
		t.Fatalf("unexpected preview: %s (%v)", rawPreview, err)
	}

	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	rawBind := callJSONRPC(t, dir, "lyrics.bind", map[string]any{
		"song_id":   song.ID,
		"candidate": chosen,
	})
	var bindResp struct {
		Bound bool `json:"bound"`
	}
	if err := json.Unmarshal(rawBind, &bindResp); err != nil || !bindResp.Bound {
		t.Fatalf("expected bound=true, got %s", rawBind)
	}
	waitForEventType(t, d.Events(), cursor, control.EventLyricsChanged)

	// Offset on active binding
	batch, _ = d.Events().Read("")
	cursor = batch.Cursor
	callJSONRPC(t, dir, "lyrics.offset", map[string]any{
		"song_id":   song.ID,
		"offset_ms": 500,
	})
	waitForEventType(t, d.Events(), cursor, control.EventLyricsChanged)

	rawAfterBind := callJSONRPC(t, dir, "lyrics.get", map[string]any{"song_id": song.ID})
	if err := json.Unmarshal(rawAfterBind, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Bound || got.BoundInfo == nil || got.BoundInfo.ExternalID != "200" || got.OffsetMS != 500 || got.Lines[0].Text != "绑定歌词行" {
		t.Fatalf("unexpected bound lyrics.get: %+v", got)
	}

	// Unbind
	batch, _ = d.Events().Read("")
	cursor = batch.Cursor
	callJSONRPC(t, dir, "lyrics.unbind", map[string]any{"song_id": song.ID})
	waitForEventType(t, d.Events(), cursor, control.EventLyricsChanged)

	rawAfterUnbind := callJSONRPC(t, dir, "lyrics.get", map[string]any{"song_id": song.ID})
	if err := json.Unmarshal(rawAfterUnbind, &got); err != nil || got.Bound {
		t.Fatalf("expected unbound after lyrics.unbind: %+v", got)
	}
}

func TestDaemonClipRPC(t *testing.T) {
	d, dir, _ := startTestDaemon(t, Options{})
	song := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "clip-1",
		Title:    "片段测试",
		Duration: 180,
	})
	if _, err := d.Session().Store().UpsertSong(song); err != nil {
		t.Fatal(err)
	}
	callJSONRPC(t, dir, "player.play", map[string]any{"song_id": song.ID})

	// clip.begin
	rawBegin := callJSONRPC(t, dir, "clip.begin", map[string]any{"song_id": song.ID})
	var beginResp struct {
		Token      string `json:"token"`
		DurationMS int64  `json:"duration_ms"`
	}
	if err := json.Unmarshal(rawBegin, &beginResp); err != nil || beginResp.Token == "" || beginResp.DurationMS <= 0 {
		t.Fatalf("unexpected clip.begin: %s (%v)", rawBegin, err)
	}

	// clip.edit preview -> save -> get -> clear
	callJSONRPC(t, dir, "clip.edit", map[string]any{
		"song_id":     song.ID,
		"token":       beginResp.Token,
		"action":      "preview",
		"start_ms":    5000,
		"end_ms":      25000,
		"position_ms": 5000,
	})

	batch, _ := d.Events().Read("")
	cursor := batch.Cursor
	callJSONRPC(t, dir, "clip.edit", map[string]any{
		"song_id":  song.ID,
		"token":    beginResp.Token,
		"action":   "save",
		"start_ms": 5000,
		"end_ms":   25000,
	})
	waitForEventType(t, d.Events(), cursor, control.EventLyricsChanged)

	rawGet := callJSONRPC(t, dir, "clip.get", map[string]any{"song_id": song.ID})
	var clipResp struct {
		StartMS int64 `json:"start_ms"`
		EndMS   int64 `json:"end_ms"`
		Active  bool  `json:"active"`
	}
	if err := json.Unmarshal(rawGet, &clipResp); err != nil || !clipResp.Active || clipResp.StartMS != 5000 || clipResp.EndMS != 25000 {
		t.Fatalf("unexpected clip.get: %s (%v)", rawGet, err)
	}

	callJSONRPC(t, dir, "clip.edit", map[string]any{
		"song_id": song.ID,
		"token":   beginResp.Token,
		"action":  "clear",
	})
	rawCleared := callJSONRPC(t, dir, "clip.get", map[string]any{"song_id": song.ID})
	if err := json.Unmarshal(rawCleared, &clipResp); err != nil || clipResp.Active {
		t.Fatalf("expected cleared clip: %s (%v)", rawCleared, err)
	}
}

func TestDaemonLocalSongsFilterRPC(t *testing.T) {
	d, dir, _ := startTestDaemon(t, Options{})
	st := d.Session().Store()
	localSong := store.NormalizeSong(store.Song{
		Source:   string(source.Local),
		RemoteID: "/tmp/local-track.flac",
		Title:    "本地测试曲",
		Artist:   "本地歌手",
		Duration: 150,
	})
	if _, err := st.UpsertSong(localSong); err != nil {
		t.Fatal(err)
	}
	remoteSong := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "999",
		Title:    "在线测试曲",
	})
	if _, err := st.UpsertSong(remoteSong); err != nil {
		t.Fatal(err)
	}

	raw := callJSONRPC(t, dir, "library.songs", map[string]any{"source": "local"})
	var resp struct {
		Songs []rpcLibraryTrack `json:"songs"`
		Total int               `json:"total"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal library.songs: %v", err)
	}
	if resp.Total != 1 || len(resp.Songs) != 1 || resp.Songs[0].ID != localSong.ID {
		t.Fatalf("expected only local song %s, got %+v", localSong.ID, resp)
	}
}
