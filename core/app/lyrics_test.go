package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lrclib"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	localsource "github.com/sheyiyuan/zero-beat/core/source/local"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// lyricFake 按 ref 返回不同歌词，用来区分「自动来源」和「绑定来源」。
type lyricFake struct {
	*baseFake
	byRef map[string][]lyrics.Line
	calls int
}

func (f *lyricFake) Lyrics(_ context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	f.calls++
	if lines, ok := f.byRef[ref.ExternalID]; ok {
		return lines, "测试歌词", nil
	}
	return nil, "", nil
}

func lyricFixture(t *testing.T) (*store.Store, *lyricFake, store.Song) {
	t.Helper()
	st := openTestStore(t)
	fake := &lyricFake{
		baseFake: &baseFake{id: "fake", caps: source.CapOfficialLyrics, logged: true},
		byRef: map[string][]lyrics.Line{
			"1": {{StartMS: 1000, Text: "自动来源"}},
			"2": {{StartMS: 2000, Text: "绑定来源"}},
		},
	}
	song := store.NormalizeSong(store.Song{Source: "fake", RemoteID: "1", Page: 1, Title: "晴天", Artist: "周杰伦", Duration: 200})
	if _, err := st.UpsertSong(song); err != nil {
		t.Fatal(err)
	}
	return st, fake, song
}

func TestLyricsUsesAutoSource(t *testing.T) {
	st, fake, song := lyricFixture(t)
	svc := New(source.NewRegistry(fake), st, nil)
	res := svc.Lyrics(context.Background(), song)
	if len(res.Lines) != 1 || res.Lines[0].Text != "自动来源" {
		t.Fatalf("应使用平台自动歌词: %+v", res)
	}
	if res.OffsetKey != store.BindingAuto || res.Bound || res.Degraded {
		t.Fatalf("自动来源状态不符: %+v", res)
	}
}

func TestLyricsFallsBackToLRCLIB(t *testing.T) {
	st, fake, song := lyricFixture(t)
	fake.byRef = map[string][]lyrics.Line{} // 平台没有歌词
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search" {
			t.Errorf("意外请求 %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id": 7, "trackName": "晴天", "artistName": "周杰伦", "duration": 200,
			"syncedLyrics": "[00:01.00]LRCLIB 兜底",
		}})
	}))
	defer srv.Close()
	svc := New(source.NewRegistry(fake), st, lrclib.NewWithBaseURL(srv.URL))
	res := svc.Lyrics(context.Background(), song)
	if len(res.Lines) != 1 || res.Lines[0].Text != "LRCLIB 兜底" || res.Source != "LRCLIB" {
		t.Fatalf("应回退到 LRCLIB: %+v", res)
	}
}

func TestLyricsPortableBindingWinsAndKeepsOwnOffset(t *testing.T) {
	st, fake, song := lyricFixture(t)
	binding := store.LyricBinding{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1, Title: "晴天"}
	if err := st.SaveLyricBinding(song.ID, binding); err != nil {
		t.Fatal(err)
	}
	if err := st.SetLyricOffset(song.ID, store.BindingPortable, 400); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	res := svc.Lyrics(context.Background(), song)
	if len(res.Lines) != 1 || res.Lines[0].Text != "绑定来源" {
		t.Fatalf("绑定应优先于自动来源: %+v", res)
	}
	if !res.Bound || res.OffsetKey != store.BindingPortable || res.OffsetMS != 400 {
		t.Fatalf("绑定状态/来源不符: %+v", res)
	}
	if !strings.HasPrefix(res.Source, "绑定 · ") {
		t.Fatalf("绑定来源标签不符: %q", res.Source)
	}
}

func TestLyricsLocalFileBindingWinsOverPortable(t *testing.T) {
	st, fake, song := lyricFixture(t)
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "x.lrc")
	if err := os.WriteFile(path, []byte("[00:01.00]本机歌词\n[00:02.00]第二句"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindLocalFile, Path: path}); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	res := svc.Lyrics(context.Background(), song)
	if len(res.Lines) != 2 || res.Lines[0].Text != "本机歌词" {
		t.Fatalf("本机绑定应优先: %+v", res)
	}
	if res.OffsetKey != store.BindingLocal || res.Source != "绑定 · 本地 LRC" {
		t.Fatalf("本机绑定来源不符: %+v", res)
	}
}

func TestLyricsBrokenBindingDegradesToAuto(t *testing.T) {
	st, fake, song := lyricFixture(t)
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindLocalFile, Path: "/no/such/file.lrc"}); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	res := svc.Lyrics(context.Background(), song)
	if !res.Degraded || res.Warning == "" {
		t.Fatalf("绑定失效应标记降级并给出提示: %+v", res)
	}
	if len(res.Lines) != 1 || res.Lines[0].Text != "自动来源" {
		t.Fatalf("降级后应使用自动来源: %+v", res)
	}
	if res.OffsetKey != store.BindingAuto {
		t.Fatalf("降级后 offset 应归 auto: %s", res.OffsetKey)
	}
	// 失效绑定不会被自动清除，用户修好文件后还能恢复。
	if _, scope, _ := st.LyricBinding(song.ID); scope != store.BindingLocal {
		t.Fatal("降级不应清除绑定")
	}
}

func TestLyricsLRCLIBBinding(t *testing.T) {
	st, fake, song := lyricFixture(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/get/9" {
			t.Errorf("意外请求 %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 9, "trackName": "晴天", "artistName": "周杰伦",
			"syncedLyrics": "[00:03.00]LRCLIB 绑定",
		})
	}))
	defer srv.Close()
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindLRCLIB, LRCLIBID: 9}); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, lrclib.NewWithBaseURL(srv.URL))
	res := svc.Lyrics(context.Background(), song)
	if len(res.Lines) != 1 || res.Lines[0].Text != "LRCLIB 绑定" || res.OffsetKey != store.BindingPortable {
		t.Fatalf("LRCLIB 绑定未生效: %+v", res)
	}
}

func TestPreviewLRCLIBRequiresTimeTags(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		synced := ""
		if r.URL.Path == "/api/get/2" {
			synced = "[00:00]时间轴"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"syncedLyrics": synced, "plainLyrics": "纯文本"})
	}))
	defer srv.Close()
	svc := New(nil, nil, lrclib.NewWithBaseURL(srv.URL))
	cand := LyricCandidate{Kind: store.BindingKindLRCLIB, LRCLIBID: 1}
	if _, err := svc.PreviewLyricBinding(t.Context(), store.Song{}, cand); err == nil {
		t.Fatal("纯文本不能通过绑定预览")
	}
	cand.LRCLIBID = 2
	if got, err := svc.PreviewLyricBinding(t.Context(), store.Song{}, cand); err != nil || got.Count != 1 || got.Lines[0].Text != "时间轴" {
		t.Fatalf("零时间戳应可绑定: %+v err=%v", got, err)
	}
}

func TestSaveLyricOffsetRoutesByScope(t *testing.T) {
	st, _, song := lyricFixture(t)
	binding := store.LyricBinding{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1}
	if err := st.SaveLyricBinding(song.ID, binding); err != nil {
		t.Fatal(err)
	}
	svc := New(nil, st, nil)
	svc.SaveLyricOffset(song.ID, store.BindingPortable, 500)
	if got, _ := st.PortableLyricBinding(song.ID); got.OffsetMS != 500 {
		t.Fatalf("portable offset 未写进绑定: %+v", got)
	}
	if got := st.LyricOffset(song.ID, store.BindingAuto); got != 0 {
		t.Fatalf("portable offset 不应写 auto: %d", got)
	}
	svc.SaveLyricOffset(song.ID, store.BindingAuto, -250)
	if got := st.LyricOffset(song.ID, store.BindingAuto); got != -250 {
		t.Fatalf("auto offset 不符: %d", got)
	}
}

func TestPreviewRejectsUntimedLyrics(t *testing.T) {
	st, fake, song := lyricFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.lrc")
	if err := os.WriteFile(path, []byte("没有时间轴的一行歌词\n第二行"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	cand := LyricCandidate{Kind: store.BindingKindLocalFile, Path: path}
	if _, err := svc.PreviewLyricBinding(context.Background(), song, cand); err == nil {
		t.Fatal("没有时间轴的歌词不应通过预览")
	}
	if _, _, err := svc.BindLyrics(context.Background(), song, cand); err == nil {
		t.Fatal("没有时间轴的歌词不应落库")
	}
	if _, scope, _ := st.LyricBinding(song.ID); scope != store.BindingAuto {
		t.Fatal("失败预览不应写入绑定")
	}
}

func TestBindLyricsPreviewsThenSaves(t *testing.T) {
	st, fake, song := lyricFixture(t)
	svc := New(source.NewRegistry(fake), st, nil)
	cand := LyricCandidate{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1, Title: "晴天", Artist: "周杰伦"}
	preview, err := svc.PreviewLyricBinding(context.Background(), song, cand)
	if err != nil {
		t.Fatalf("预览失败: %v", err)
	}
	if preview.Count != 1 || len(preview.Lines) != 1 {
		t.Fatalf("预览行数不符: %+v", preview)
	}
	binding, cleared, err := svc.BindLyrics(context.Background(), song, cand)
	if err != nil || cleared {
		t.Fatalf("绑定失败: %v cleared=%v", err, cleared)
	}
	if binding.Kind != store.BindingKindSource || binding.OffsetMS != 0 || binding.BoundAt == 0 {
		t.Fatalf("绑定字段不符: %+v", binding)
	}
	saved, scope, _ := st.LyricBinding(song.ID)
	if scope != store.BindingPortable || saved.ExternalID != "2" {
		t.Fatalf("绑定未落库: %+v scope=%s", saved, scope)
	}
}

func TestBindLyricsSameSongClears(t *testing.T) {
	st, fake, song := lyricFixture(t)
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1}); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	cand := LyricCandidate{Kind: store.BindingKindSource, Source: "fake", ExternalID: "1", Page: 1}
	_, cleared, err := svc.BindLyrics(context.Background(), song, cand)
	if err != nil || !cleared {
		t.Fatalf("绑定到自身应视为解除: %v cleared=%v", err, cleared)
	}
	if _, scope, _ := st.LyricBinding(song.ID); scope != store.BindingAuto {
		t.Fatalf("解除后应无绑定: %s", scope)
	}
}

func TestSearchLyricCandidatesMergesSources(t *testing.T) {
	st, fake, song := lyricFixture(t)
	fake.search = source.SearchPage{Candidates: []source.Candidate{
		{Track: source.Track{Source: "fake", ExternalID: "2", Page: 1, Title: "晴天", Artist: "周杰伦", Duration: 200}},
		{Track: source.Track{Source: "fake", ExternalID: "3", Page: 1, Title: "晴天（翻唱）", Artist: "别人", Duration: 240}},
	}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/search":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": 1, "trackName": "晴天", "artistName": "周杰伦", "duration": 200, "syncedLyrics": "[00:01.00]x"},
				{"id": 2, "trackName": "晴天", "artistName": "周杰伦", "duration": 201, "plainLyrics": "没有时间轴"},
			})
		default:
			t.Errorf("意外请求 %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	// 让 fake 也充当网易云来源，走同一个 Search。
	netease := &lyricFake{baseFake: &baseFake{id: source.NetEase, caps: source.CapSearch | source.CapOfficialLyrics, logged: true, search: fake.search}}
	svc := New(source.NewRegistry(netease), st, lrclib.NewWithBaseURL(srv.URL))
	cands, err := svc.SearchLyricCandidates(context.Background(), song, "晴天", "")
	if err != nil {
		t.Fatalf("搜索候选失败: %v", err)
	}
	var haveSource, haveLRCLIB bool
	for _, c := range cands {
		switch c.Kind {
		case store.BindingKindSource:
			haveSource = true
		case store.BindingKindLRCLIB:
			haveLRCLIB = true
			if c.LRCLIBID == 2 && (c.HasSynced || !c.Known) {
				t.Fatalf("无时间轴候选应标记 Known 且 HasSynced=false: %+v", c)
			}
		}
	}
	if !haveSource || !haveLRCLIB {
		t.Fatalf("两个来源都应出现在候选里: %+v", cands)
	}
	// 精确匹配（标题+歌手+时长）应排在翻唱前面。
	if cands[0].ExternalID != "2" {
		t.Fatalf("接近度排序不符: %+v", cands)
	}
	// 按来源过滤。
	only, err := svc.SearchLyricCandidates(context.Background(), song, "晴天", "lrclib")
	if err != nil {
		t.Fatalf("过滤搜索失败: %v", err)
	}
	for _, c := range only {
		if c.Kind != store.BindingKindLRCLIB {
			t.Fatalf("过滤后不应出现其它来源: %+v", only)
		}
	}
}

// standaloneFake 只实现歌词契约，不具备音源的账号、取流等能力。
type standaloneFake struct {
	info       lyrics.ProviderInfo
	candidates []lyrics.Candidate
	searchErr  error
	fetched    lyrics.Candidate
}

func (p *standaloneFake) Info() lyrics.ProviderInfo { return p.info }

func (p *standaloneFake) Search(context.Context, string) ([]lyrics.Candidate, error) {
	return p.candidates, p.searchErr
}

func (p *standaloneFake) Fetch(_ context.Context, c lyrics.Candidate) (lyrics.FetchResult, error) {
	p.fetched = c
	return lyrics.FetchResult{
		SourceLabel: p.info.Name,
		Lines:       []lyrics.Line{{StartMS: 100, Text: "独立歌词"}},
	}, nil
}

func TestLyricProvidersDiscoverySearchAndBinding(t *testing.T) {
	st, fake, song := lyricFixture(t)
	fake.caps |= source.CapSearch
	fake.search = source.SearchPage{Candidates: []source.Candidate{
		{Track: source.Track{ExternalID: "2", Page: 2, Title: song.Title, Artist: song.Artist, Duration: song.Duration}},
	}}
	sources := source.NewRegistry(
		&baseFake{id: "search-only", caps: source.CapSearch},
		fake,
		&baseFake{id: "lyrics-only", caps: source.CapOfficialLyrics},
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/search" || r.URL.Query().Get("q") != song.Title {
			t.Errorf("意外请求 %s", r.URL)
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 3, "trackName": song.Title, "syncedLyrics": "[00:01]x"}})
	}))
	defer srv.Close()
	client := lrclib.NewWithBaseURL(srv.URL)
	svc := New(sources, st, client)
	custom := &standaloneFake{
		info: lyrics.ProviderInfo{ID: "custom", Name: "独立来源", Mark: "XY", Kind: "plugin", SupportsSearch: true},
		candidates: []lyrics.Candidate{
			{ExternalID: "cover", Title: "晴天（翻唱）", Known: true, Mark: "cover"},
			{ExternalID: "best", Page: 4, Title: song.Title, Artist: song.Artist, Duration: song.Duration, Known: true, HasSynced: true},
		},
	}
	if err := svc.RegisterLyricProvider(custom); err != nil {
		t.Fatal(err)
	}
	want := []lyrics.ProviderInfo{
		{ID: "fake", Name: "fake", Mark: "fake", Kind: store.BindingKindSource, SupportsSearch: true},
		lrclib.NewProvider(client).Info(),
		custom.info,
	}
	if got := svc.LyricProviders(); !slices.Equal(got, want) {
		t.Fatalf("自动发现与独立来源不符: %+v", got)
	}
	if got := New(sources, st, client).LyricProviders(); !slices.Equal(got, want[:2]) {
		t.Fatalf("注册不应影响其他 Service: %+v", got)
	}
	for _, id := range []string{"FAKE", "LRCLIB"} {
		if err := svc.RegisterLyricProvider(&standaloneFake{info: lyrics.ProviderInfo{ID: id}}); err == nil {
			t.Fatalf("不应覆盖内置来源 %q", id)
		}
	}
	wantCandidates := []LyricCandidate{
		{Kind: store.BindingKindSource, Source: "fake", Mark: "fake", ExternalID: "2", Page: 2,
			Title: song.Title, Artist: song.Artist, Duration: song.Duration},
		{Kind: store.BindingKindLRCLIB, Mark: "lrclib", LRCLIBID: 3, Title: song.Title, Known: true, HasSynced: true},
		{Kind: store.BindingKindSource, Source: "custom", Mark: "XY", ExternalID: "best", Page: 4,
			Title: song.Title, Artist: song.Artist, Duration: song.Duration, Known: true, HasSynced: true},
		{Kind: store.BindingKindSource, Source: "custom", Mark: "cover", ExternalID: "cover", Title: "晴天（翻唱）", Known: true},
	}
	all, err := svc.SearchLyricCandidates(t.Context(), song, "", "")
	if err != nil || !slices.Equal(all, wantCandidates) {
		t.Fatalf("合并候选、排序或来源不符: %+v err=%v", all, err)
	}
	for _, filter := range []string{"custom", "CuStOm", "xy"} {
		got, err := svc.SearchLyricCandidates(t.Context(), song, "query", filter)
		if err != nil || !slices.Equal(got, all[2:]) {
			t.Fatalf("按 %q 过滤不符: %+v err=%v", filter, got, err)
		}
	}
	only, err := svc.SearchLyricCandidates(t.Context(), song, "query", "FAKE")
	if err != nil || !slices.Equal(only, all[:1]) {
		t.Fatalf("平台来源筛选不符: %+v err=%v", only, err)
	}
	if _, err := svc.PreviewLyricBinding(t.Context(), song, all[3]); err == nil {
		t.Fatal("无时间轴的独立歌词不能绑定")
	}
	binding, cleared, err := svc.BindLyrics(t.Context(), song, all[2])
	if err != nil || cleared || binding.Kind != store.BindingKindSource || binding.Source != custom.info.ID ||
		binding.ExternalID != "best" || binding.Page != 4 || !binding.Portable() {
		t.Fatalf("绑定不符: %+v cleared=%v err=%v", binding, cleared, err)
	}
	custom.fetched = lyrics.Candidate{}
	result := svc.Lyrics(t.Context(), song)
	if !result.Bound || result.Degraded || result.Source != "绑定 · 独立来源" || len(result.Lines) != 1 ||
		result.Lines[0].Text != "独立歌词" || custom.fetched.ExternalID != "best" || custom.fetched.Page != 4 ||
		custom.fetched.ProviderID != "custom" || custom.fetched.Kind != "plugin" {
		t.Fatalf("未通过独立来源读取已保存绑定: %+v fetched=%+v", result, custom.fetched)
	}
}

func TestConcurrentLyricProviderRegistration(t *testing.T) {
	svc := New(nil, nil, lrclib.New())
	const count = 8
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			id := "custom-" + strconv.Itoa(i)
			p := &standaloneFake{
				info:       lyrics.ProviderInfo{ID: id, Kind: "plugin", SupportsSearch: true},
				candidates: []lyrics.Candidate{{ExternalID: "1"}},
			}
			if err := svc.RegisterLyricProvider(p); err != nil {
				t.Error(err)
				return
			}
			got, err := svc.SearchLyricCandidates(t.Context(), store.Song{}, "query", id)
			if err != nil || len(got) != 1 || string(got[0].Source) != id {
				t.Errorf("注册后未找到来源 %s: %+v err=%v", id, got, err)
			}
		})
	}
	wg.Wait()
	if got := svc.LyricProviders(); len(got) != count+1 {
		t.Fatalf("并发注册后来源不完整: %+v", got)
	}
}

func TestLyricProviderSearchErrorsAndLimit(t *testing.T) {
	fake := &baseFake{id: "music", caps: source.CapSearch | source.CapOfficialLyrics, searchErr: errors.New("平台失败")}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "failed", http.StatusBadRequest)
	}))
	defer srv.Close()
	svc := New(source.NewRegistry(fake), nil, lrclib.NewWithBaseURL(srv.URL))
	p := &standaloneFake{
		info:      lyrics.ProviderInfo{ID: "custom", Name: "独立", Kind: "plugin", SupportsSearch: true},
		searchErr: errors.New("插件失败"),
	}
	if err := svc.RegisterLyricProvider(p); err != nil {
		t.Fatal(err)
	}
	song := store.Song{Title: "晴天"}
	got, err := svc.SearchLyricCandidates(t.Context(), song, "", "")
	if len(got) != 0 || err == nil || err.Error() != "搜索歌词失败：music：平台失败；LRCLIB：lrclib: 接口返回 400 Bad Request；独立：插件失败" {
		t.Fatalf("未按顺序汇总错误: %+v err=%v", got, err)
	}
	p.searchErr = nil
	p.candidates = make([]lyrics.Candidate, 41)
	p.candidates[40] = lyrics.Candidate{Title: song.Title, ExternalID: "best"}
	got, err = svc.SearchLyricCandidates(t.Context(), song, "", "")
	if err != nil || len(got) != 40 || got[0].ExternalID != "best" {
		t.Fatalf("部分失败应保留成功候选，先排序再截断: %+v err=%v", got, err)
	}
}

type videoLyricFake struct {
	*browseFake
	ref source.Ref
}

func (f *videoLyricFake) Lyrics(_ context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	f.ref = ref
	return []lyrics.Line{{StartMS: 1000, Text: "字幕"}}, "视频字幕", nil
}

func TestLyricProviderVideoPartReference(t *testing.T) {
	ref := source.BrowseRef{Source: "video", ID: "clip", Kind: source.BrowseVideoParts}
	src := &videoLyricFake{browseFake: &browseFake{
		baseFake: &baseFake{id: ref.Source, caps: source.CapSearch | source.CapOfficialLyrics | source.CapMultiPart, logged: true},
		pages: map[string]map[int]source.BrowsePage{
			ref.String(): {1: {Entries: []source.BrowseEntry{
				{Track: &source.Track{Page: 1, CID: 11}}, {Track: &source.Track{Page: 2, CID: 22}},
			}}},
		},
	}}
	svc := New(source.NewRegistry(src), nil, nil)
	cand := LyricCandidate{Kind: store.BindingKindSource, Source: ref.Source, ExternalID: ref.ID, Page: 2}
	if _, err := svc.PreviewLyricBinding(t.Context(), store.Song{}, cand); err != nil || src.ref.CID != 22 {
		t.Fatalf("未按所选分 P 取字幕: %+v err=%v", src.ref, err)
	}
	cand.CID = 33
	if _, err := svc.PreviewLyricBinding(t.Context(), store.Song{}, cand); err != nil || src.ref.CID != 33 || len(src.calls) != 1 {
		t.Fatalf("已有 CID 应直接复用: %+v calls=%v err=%v", src.ref, src.calls, err)
	}
}

func TestUsersNeverReportLocalSource(t *testing.T) {
	st, _, _ := lyricFixture(t)
	// 使用真实本地源：它不置 CapAccount，账号摘要与登录页都不该看到它。
	localSrc := localsource.New(st, lyrics.DefaultLocalConfig())
	svc := New(source.NewRegistry(localSrc), st, nil)
	users, expired := svc.Users(context.Background())
	if len(users) != 0 || len(expired) != 0 {
		t.Fatalf("本地源不应出现在账号摘要里: %+v %+v", users, expired)
	}
	if ids := source.NewRegistry(localSrc).AccountIDs(); len(ids) != 0 {
		t.Fatalf("AccountIDs 不应包含本地源: %v", ids)
	}
}

// 防止「测试夹具时间」相关字段被误用：BoundAt 必须是秒级时间戳。
func TestBindingBoundAtIsUnixSeconds(t *testing.T) {
	st, fake, song := lyricFixture(t)
	svc := New(source.NewRegistry(fake), st, nil)
	binding, _, err := svc.BindLyrics(context.Background(), song, LyricCandidate{
		Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if binding.BoundAt < time.Now().Add(-time.Minute).Unix() {
		t.Fatalf("BoundAt 应为秒级时间戳: %d", binding.BoundAt)
	}
}

// TestLyricsLocalSongBindingUsesTargetSidecar 验证 local_song 绑定读目标曲目的旁挂歌词。
func TestLyricsLocalSongBindingUsesTargetSidecar(t *testing.T) {
	st := openTestStore(t)
	dir := t.TempDir()
	folder, err := st.CreateFolderPlaylist("", dir)
	if err != nil {
		t.Fatal(err)
	}
	target := store.NormalizeSong(store.Song{Source: "local", RemoteID: "m:target", Page: 1, Title: "夜航星"})
	if err := os.WriteFile(filepath.Join(dir, "target.flac"), []byte("fake"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "target.lrc"), []byte("[00:01.00]目标曲目的歌词\n[00:02.00]第二句"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceLibraryItems(folder.ID, []store.LibraryItem{{
		Song: target, Path: filepath.Join(dir, "target.flac"), ContentHash: "h",
	}}); err != nil {
		t.Fatal(err)
	}
	platform := store.NormalizeSong(store.Song{Source: "fake", RemoteID: "1", Page: 1, Title: "晴天"})
	if _, err := st.UpsertSong(platform); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricBinding(platform.ID, store.LyricBinding{
		Kind: store.BindingKindLocalSong, SongID: target.ID, Title: "夜航星",
	}); err != nil {
		t.Fatal(err)
	}
	localSrc := localsource.New(st, lyrics.DefaultLocalConfig())
	svc := New(source.NewRegistry(localSrc), st, nil)
	res := svc.Lyrics(context.Background(), platform)
	if len(res.Lines) != 2 || res.Lines[0].Text != "目标曲目的歌词" {
		t.Fatalf("local_song 绑定未取到旁挂歌词: %+v", res)
	}
	if res.OffsetKey != store.BindingLocal || !res.Bound {
		t.Fatalf("local_song 绑定来源不符: %+v", res)
	}
}

// TestRelocateLocalBindingKeepsOffset 验证「重新定位」只换路径，不丢偏移。
func TestRelocateLocalBindingKeepsOffset(t *testing.T) {
	st, fake, song := lyricFixture(t)
	dir := t.TempDir()
	first := filepath.Join(dir, "a.lrc")
	second := filepath.Join(dir, "b.lrc")
	if err := os.WriteFile(first, []byte("[00:01.00]第一版"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, []byte("[00:01.00]重新定位后的歌词"), 0o644); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, nil)
	cand := LyricCandidate{Kind: store.BindingKindLocalFile, Path: first}
	if _, _, err := svc.BindLyrics(context.Background(), song, cand); err != nil {
		t.Fatal(err)
	}
	svc.SaveLyricOffset(song.ID, store.BindingLocal, 700)

	cand.Path = second
	if _, _, err := svc.BindLyrics(context.Background(), song, cand); err != nil {
		t.Fatalf("重新定位失败: %v", err)
	}
	saved, ok := st.LocalLyricBinding(song.ID)
	if !ok || saved.Path != second {
		t.Fatalf("路径未更新: %+v ok=%v", saved, ok)
	}
	if saved.OffsetMS != 700 {
		t.Fatalf("重新定位应保留 offset: %d", saved.OffsetMS)
	}
	// 换成另一个平台来源时仍然从 0 开始。
	if _, _, err := svc.BindLyrics(context.Background(), song, LyricCandidate{
		Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if portable, ok := st.PortableLyricBinding(song.ID); !ok || portable.OffsetMS != 0 {
		t.Fatalf("换源的新绑定应从 0 开始: %+v", portable)
	}
}

type namedLyricFake struct{ *lyricFake }

func (f namedLyricFake) LyricName() string { return "测试歌词" }

func TestOfficialLyricsCacheUpgrade(t *testing.T) {
	for _, tc := range []struct {
		name       string
		label      string
		official   bool
		words      bool
		wantHeader string
	}{
		{"逐字", "测试歌词", true, true, cachedYRCVersionHeader},
		{"普通 LRC 只升级一次", "测试歌词", true, false, cachedPlainLRCVersionHeader},
		{"保留其他来源缓存", "LRCLIB", true, false, ""},
		{"缺少平台歌词能力", "测试歌词", false, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, fake, song := lyricFixture(t)
			if !tc.official {
				fake.caps = 0
			}
			if tc.words {
				fake.byRef["1"][0].Words = []lyrics.Word{{StartMS: 1000, DurationMS: 200, Text: "自动来源"}}
			}
			svc := New(source.NewRegistry(namedLyricFake{fake}), st, nil)
			old := store.LyricCacheEntry{SongID: song.ID, Scope: string(store.BindingAuto), Source: tc.label, SyncedLRC: "[00:01]旧缓存"}
			if err := st.SaveLyricCache(old); err != nil {
				t.Fatal(err)
			}
			svc.Lyrics(t.Context(), song)
			got := svc.Lyrics(t.Context(), song)
			if tc.wantHeader == "" {
				if fake.calls != 0 || len(got.Lines) != 1 || got.Lines[0].Text != "旧缓存" {
					t.Fatalf("不应升级: calls=%d result=%+v", fake.calls, got)
				}
				return
			}
			entry, ok, err := st.GetLyricCache(song.ID)
			if err != nil || !ok || !strings.HasPrefix(entry.SyncedLRC, tc.wantHeader) || fake.calls != 1 ||
				len(got.Lines) != 1 || got.Lines[0].Text != "自动来源" || lyrics.HasWords(got.Lines) != tc.words {
				t.Fatalf("升级后应命中新缓存: calls=%d entry=%+v result=%+v err=%v", fake.calls, entry, got, err)
			}
		})
	}
}

func TestLyricsReadThroughCacheAndInvalidationOnBindClear(t *testing.T) {
	st, fake, song := lyricFixture(t)
	fake.byRef["1"] = []lyrics.Line{
		{StartMS: 1200, Text: "Hello World", Translation: "你好世界"},
		{StartMS: 3500, Text: "Second Line"},
	}
	svc := New(source.NewRegistry(fake), st, nil)

	// 首次调用：未命中缓存，请求远端并写入 lyric_cache
	first := svc.Lyrics(context.Background(), song)
	if fake.calls != 1 {
		t.Fatalf("首次调用应请求远端 1 次，实际 %d", fake.calls)
	}
	if len(first.Lines) != 2 || first.Lines[0].Text != "Hello World" || first.Lines[0].Translation != "你好世界" {
		t.Fatalf("首次结果不符: %+v", first)
	}
	cached, ok, err := st.GetLyricCache(song.ID)
	if err != nil || !ok || cached.Scope != string(store.BindingAuto) || !strings.Contains(cached.PlainText, "你好世界") {
		t.Fatalf("首次调用应写入 lyric_cache: cached=%+v ok=%v err=%v", cached, ok, err)
	}

	// 第二次调用：命中缓存，不再请求远端，且完整保留时间轴与译文
	second := svc.Lyrics(context.Background(), song)
	if fake.calls != 1 {
		t.Fatalf("二次调用应命中缓存不再请求远端，实际 calls=%d", fake.calls)
	}
	if len(second.Lines) != 2 || second.Lines[0].StartMS != 1200 || second.Lines[0].Text != "Hello World" || second.Lines[0].Translation != "你好世界" {
		t.Fatalf("缓存命中还原的歌词不符: %+v", second.Lines)
	}
	if second.Source != first.Source || second.OffsetKey != store.BindingAuto {
		t.Fatalf("缓存命中元信息不符: %+v", second)
	}

	// 换绑后旧缓存应自动失效；下一次 Lyrics 拉取新绑定并缓存
	cand := LyricCandidate{Kind: store.BindingKindSource, Source: "fake", ExternalID: "2", Page: 1, Title: "晴天"}
	if _, _, err := svc.BindLyrics(context.Background(), song, cand); err != nil {
		t.Fatalf("绑定失败: %v", err)
	}
	if _, ok, err := st.GetLyricCache(song.ID); err != nil || ok {
		t.Fatalf("BindLyrics 后旧缓存应失效: ok=%v err=%v", ok, err)
	}
	callsAfterBind := fake.calls // PreviewLyricBinding 调用过 1 次
	boundRes := svc.Lyrics(context.Background(), song)
	if fake.calls != callsAfterBind+1 {
		t.Fatalf("换绑后首次 Lyrics 应重新拉取: calls=%d want=%d", fake.calls, callsAfterBind+1)
	}
	if !boundRes.Bound || boundRes.OffsetKey != store.BindingPortable || len(boundRes.Lines) != 1 || boundRes.Lines[0].Text != "绑定来源" {
		t.Fatalf("换绑后结果不符: %+v", boundRes)
	}
	// 再次调用应命中绑定缓存
	boundCached := svc.Lyrics(context.Background(), song)
	if fake.calls != callsAfterBind+1 {
		t.Fatalf("换绑后二次 Lyrics 应命中缓存: calls=%d want=%d", fake.calls, callsAfterBind+1)
	}
	if !boundCached.Bound || boundCached.Binding == nil || boundCached.Lines[0].Text != "绑定来源" {
		t.Fatalf("换绑缓存命中结果不符: %+v", boundCached)
	}

	// 解绑后缓存应自动失效；下一次 Lyrics 重新拉取自动来源
	if err := svc.ClearLyricBinding(song.ID); err != nil {
		t.Fatalf("解绑失败: %v", err)
	}
	if _, ok, err := st.GetLyricCache(song.ID); err != nil || ok {
		t.Fatalf("ClearLyricBinding 后缓存应失效: ok=%v err=%v", ok, err)
	}
	callsAfterClear := fake.calls
	autoAgain := svc.Lyrics(context.Background(), song)
	if fake.calls != callsAfterClear+1 {
		t.Fatalf("解绑后首次 Lyrics 应重新拉取自动来源: calls=%d want=%d", fake.calls, callsAfterClear+1)
	}
	if autoAgain.Bound || autoAgain.OffsetKey != store.BindingAuto || len(autoAgain.Lines) != 2 {
		t.Fatalf("解绑后结果不符: %+v", autoAgain)
	}
}

func TestLyricsBindNoneSuppressesOfficialLRCLIBLocalAndCache(t *testing.T) {
	st, fake, song := lyricFixture(t)
	lrclibCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lrclibCalls++
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id": 7, "trackName": "晴天", "artistName": "周杰伦", "duration": 200,
			"syncedLyrics": "[00:01.00]LRCLIB 兜底",
		}})
	}))
	defer srv.Close()

	// 先制造本机绑定 + 歌词缓存，确保关闭歌词时会被一并清除并立即生效。
	dir := t.TempDir()
	localLRC := filepath.Join(dir, "local.lrc")
	if err := os.WriteFile(localLRC, []byte("[00:01.00]本地歌词"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveLyricBinding(song.ID, store.LyricBinding{Kind: store.BindingKindLocalFile, Path: localLRC}); err != nil {
		t.Fatal(err)
	}
	svc := New(source.NewRegistry(fake), st, lrclib.NewWithBaseURL(srv.URL))
	if before := svc.Lyrics(context.Background(), song); len(before.Lines) != 1 || before.Lines[0].Text != "本地歌词" {
		t.Fatalf("前置本地绑定未生效: %+v", before)
	}

	preview, err := svc.PreviewLyricBinding(context.Background(), song, LyricCandidate{Kind: store.BindingKindNone})
	if err != nil || preview.Label != "已关闭歌词" || preview.Binding.Kind != store.BindingKindNone {
		t.Fatalf("预览 BindingKindNone 失败: preview=%+v err=%v", preview, err)
	}
	binding, cleared, err := svc.BindLyrics(context.Background(), song, LyricCandidate{Kind: store.BindingKindNone})
	if err != nil || cleared || binding.Kind != store.BindingKindNone || binding.BoundAt == 0 {
		t.Fatalf("绑定 BindingKindNone 失败: binding=%+v cleared=%v err=%v", binding, cleared, err)
	}
	if _, hasLocal := st.LocalLyricBinding(song.ID); hasLocal {
		t.Fatal("绑定 none 应清除原有本机绑定")
	}

	// 即使存在残留缓存，也不应命中缓存、官方歌词或 LRCLIB。
	if err := st.SaveLyricCache(store.LyricCacheEntry{
		SongID:    song.ID,
		SyncedLRC: "[00:01.00]残留缓存",
		Source:    "测试歌词",
		Scope:     string(store.BindingPortable),
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	callsBefore := fake.calls
	for range 2 {
		res := svc.Lyrics(context.Background(), song)
		if len(res.Lines) != 0 || res.Source != "已关闭歌词" || !res.Bound || res.Degraded ||
			res.Binding == nil || res.Binding.Kind != store.BindingKindNone ||
			res.BindingKind != store.BindingPortable || res.OffsetKey != store.BindingPortable {
			t.Fatalf("关闭歌词后的结果不符: %+v", res)
		}
	}
	if fake.calls != callsBefore || lrclibCalls != 0 {
		t.Fatalf("关闭歌词后不应请求官方源或 LRCLIB: fakeCalls=%d/%d lrclibCalls=%d", fake.calls, callsBefore, lrclibCalls)
	}

	// 即使官方源没有歌词，也不应回退 LRCLIB。
	fake.byRef = map[string][]lyrics.Line{}
	if res := svc.Lyrics(context.Background(), song); len(res.Lines) != 0 || lrclibCalls != 0 {
		t.Fatalf("官方源为空时关闭歌词也不应触发 LRCLIB: res=%+v lrclibCalls=%d", res, lrclibCalls)
	}

	// ClearLyricBinding 恢复自动查找（此处官方源已清空，应回退到 LRCLIB）。
	if err := svc.ClearLyricBinding(song.ID); err != nil {
		t.Fatalf("解除关闭歌词失败: %v", err)
	}
	restored := svc.Lyrics(context.Background(), song)
	if restored.Bound || restored.OffsetKey != store.BindingAuto || len(restored.Lines) != 1 || restored.Lines[0].Text != "LRCLIB 兜底" {
		t.Fatalf("解除绑定后应恢复自动查找: %+v", restored)
	}
}

func TestPlainLyricsCachePreservesUntimedLines(t *testing.T) {
	lines := []lyrics.Line{{Text: "one", Translation: "一"}, {Text: "two", Translation: "二"}, {Text: "three"}}
	for _, official := range []bool{true, false} {
		raw := encodeCachedSynced(lines, official)
		got := parseCachedLyrics(store.LyricCacheEntry{SyncedLRC: raw})
		if len(got) != len(lines) {
			t.Fatal(raw, got)
		}
		for i, want := range lines {
			if got[i].Text != want.Text || got[i].Translation != want.Translation || got[i].StartMS != 0 {
				t.Fatal(got)
			}
		}
	}
}
