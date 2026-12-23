package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type phase2ASource struct {
	fakeSource
	caps       source.Capability
	pages      map[source.BrowseRef]source.BrowsePage
	fmTracks   []source.Track
	fmErr      error
	searchRes  source.SearchPage
	typedRes   source.TypedSearchResult
	typedErr   error
	searchKind source.SearchKind
}

func (s *phase2ASource) Caps() source.Capability { return s.caps }

func (s *phase2ASource) Search(context.Context, string, int) (source.SearchPage, error) {
	return s.searchRes, nil
}

func (s *phase2ASource) SearchTyped(_ context.Context, _ string, kind source.SearchKind, _ int) (source.TypedSearchResult, error) {
	s.searchKind = kind
	if s.typedErr != nil {
		return source.TypedSearchResult{}, s.typedErr
	}
	return s.typedRes, nil
}

func (s *phase2ASource) BrowseRoots() []source.BrowseEntry { return nil }
func (s *phase2ASource) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}

func (s *phase2ASource) Browse(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	if p, ok := s.pages[ref]; ok {
		if p.Page == 0 {
			p.Page = page
		}
		return p, nil
	}
	return source.BrowsePage{}, errors.New("未找到页面")
}

func (s *phase2ASource) PersonalFM(context.Context) ([]source.Track, error) {
	if s.fmErr != nil {
		return nil, s.fmErr
	}
	return append([]source.Track(nil), s.fmTracks...), nil
}

func newTestDaemon(t *testing.T, sources ...source.Source) *Daemon {
	t.Helper()
	sess, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Engine:  newFakeEngine(),
		Sources: source.NewRegistry(sources...),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	d := &Daemon{
		session: sess,
		events:  control.NewEventLog(),
		ctx:     t.Context(),
		tasks:   make(map[string]*rpcLibraryTask),
	}
	d.seedInitialSnapshot(sess.Snapshot())
	return d
}

func invokeDirect(t *testing.T, d *Daemon, method string, params any) control.Outcome {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
		raw = b
	}
	inv := control.Invocation{
		Context: t.Context(),
		Method:  method,
		Params:  raw,
		Reply:   make(chan control.Outcome, 1),
	}
	d.dispatchRPC(inv)
	return <-inv.Reply
}

func TestCheckedBrowseRef(t *testing.T) {
	valid := []*contentBrowseRef{
		{Source: source.NetEase, Kind: source.BrowseDaily},
		{Source: source.NetEase, Kind: source.BrowseRadar},
		{Source: source.NetEase, Kind: source.BrowseToplist},
		{Source: source.NetEase, Kind: source.BrowseFM},
		{Source: source.NetEase, Kind: source.BrowseRadioSub},
		{Source: source.NetEase, Kind: source.BrowseRadioRecommend},
		{Source: source.NetEase, Kind: source.BrowseRadioCategories},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: "12"},
		{Source: source.NetEase, Kind: source.BrowseRadioPrograms},
		{Source: source.Bilibili, Kind: source.BrowsePopular},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "0"},
		{Source: source.Bilibili, Kind: source.BrowseRegions},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"},
		{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"},
	}
	for _, in := range valid {
		if _, err := checkedBrowseRef(in); err != nil {
			t.Fatalf("期望合法引用 %+v，实际错误 %v", in, err)
		}
	}

	invalid := []*contentBrowseRef{
		nil,
		{Source: source.NetEase, Kind: source.BrowseDaily, ID: "1"},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: ""},
		{Source: source.Bilibili, Kind: source.BrowsePopular, ID: "1"},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "-1"},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "0"},
		{Source: source.ID("unknown"), Kind: source.BrowsePopular},
	}
	for _, in := range invalid {
		if _, err := checkedBrowseRef(in); err == nil || err.Code != -32602 {
			t.Fatalf("期望非法引用 %+v 返回 -32602，实际 %v", in, err)
		}
	}
}

func TestBrowsePageImportableAndCover(t *testing.T) {
	popularRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}
	regionsRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegions}
	track := source.Track{Source: source.Bilibili, ExternalID: "BV111", Page: 1, Title: "热门曲", Artist: "UP"}
	src := &phase2ASource{
		fakeSource: fakeSource{id: source.Bilibili},
		caps:       source.CapBrowse,
		pages: map[source.BrowseRef]source.BrowsePage{
			popularRef: {
				Title:       "综合热门",
				Description: "实时热门",
				Cover:       "https://img/page-cover.jpg",
				Entries: []source.BrowseEntry{
					{Title: "热门曲", Subtitle: "UP", Cover: "https://img/entry-cover.jpg", Track: &track},
				},
				Page:    1,
				HasMore: true,
			},
			regionsRef: {
				Title: "全部分区",
				Entries: []source.BrowseEntry{
					{
						Title: "音乐区",
						Cover: "https://img/music-region.jpg",
						Ref:   source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"},
					},
				},
				Page: 1,
			},
		},
	}
	d := newTestDaemon(t, src)
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	callPage := func(ref source.BrowseRef) map[string]any {
		t.Helper()
		reqBytes, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "browse.page",
			"params":  map[string]any{"browse_ref": ref},
		})
		if err != nil {
			t.Fatal(err)
		}
		resp, _ := rpc.Handle(t.Context(), reqBytes, control.AccessQuery)
		if resp.Error != nil {
			t.Fatalf("browse.page %+v: %v", ref, resp.Error)
		}
		body, _ := json.Marshal(resp.Result)
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	pop := callPage(popularRef)
	if pop["importable"] != true {
		t.Fatalf("bilibili:popular 应可导入: %+v", pop)
	}
	if pop["cover"] != "https://img/page-cover.jpg" {
		t.Fatalf("缺少页面 cover: %+v", pop)
	}
	entries := pop["entries"].([]any)
	first := entries[0].(map[string]any)
	if first["cover"] != "https://img/entry-cover.jpg" {
		t.Fatalf("缺少条目 cover: %+v", first)
	}

	reg := callPage(regionsRef)
	if reg["importable"] != false {
		t.Fatalf("bilibili:regions 不应可导入: %+v", reg)
	}
	regEntries := reg["entries"].([]any)
	regFirst := regEntries[0].(map[string]any)
	if regFirst["cover"] != "https://img/music-region.jpg" {
		t.Fatalf("分区条目 cover 丢失: %+v", regFirst)
	}
}

func TestLibraryImportBrowseAndReadOnlyGuards(t *testing.T) {
	popularRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}
	t1 := source.Track{Source: source.Bilibili, ExternalID: "BV1", Page: 1, Title: "曲1", Artist: "甲", Duration: 100}
	t2 := source.Track{Source: source.Bilibili, ExternalID: "BV2", Page: 1, Title: "曲2", Artist: "乙", Duration: 120}
	src := &phase2ASource{
		fakeSource: fakeSource{id: source.Bilibili},
		caps:       source.CapBrowse | source.CapRemotePlaylists | source.CapPlaylistWrite,
		pages: map[source.BrowseRef]source.BrowsePage{
			popularRef: {
				Title: "综合热门",
				Entries: []source.BrowseEntry{
					{Title: "曲1", Track: &t1},
					{Title: "曲2", Track: &t2},
				},
				Page: 1,
			},
		},
	}
	d := newTestDaemon(t, src)

	// 不可导入的浏览页被拒绝。
	bad := invokeDirect(t, d, "library.import_browse", map[string]any{
		"browse_ref": map[string]any{"source": "bilibili", "kind": "regions"},
	})
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("不可导入页面应返回 -32602，实际 %+v", bad)
	}

	initialBatch, _ := d.events.Read("")

	// 可导入的浏览页成功入库并同步曲目、记录 library.changed 事件。
	ok := invokeDirect(t, d, "library.import_browse", map[string]any{
		"browse_ref": map[string]any{"source": "bilibili", "kind": "popular"},
		"title":      "我的热门",
	})
	if ok.Error != nil {
		t.Fatalf("library.import_browse 失败: %v", ok.Error)
	}
	pl, isPl := ok.Result.(rpcLibraryPlaylist)
	if !isPl || pl.Title != "我的热门" || pl.Count != 2 || pl.RemoteID != "browse:popular" {
		t.Fatalf("返回歌单异常: %+v", ok.Result)
	}
	batch, _ := d.events.Read(initialBatch.Cursor)
	foundCreated := false
	for _, ev := range batch.Events {
		if ev.Type == "library.changed" {
			var data map[string]any
			if json.Unmarshal(ev.Data, &data) == nil && data["action"] == "created" && data["playlist_id"] == pl.ID {
				foundCreated = true
			}
		}
	}
	if !foundCreated {
		t.Fatalf("应记录 library.changed(created) 事件，实际 %+v", batch.Events)
	}

	// library.import_remote 拒绝 browse:* 与 daily 只读远端歌单。
	for _, rid := range []string{"daily", "browse:popular"} {
		res := invokeDirect(t, d, "library.import_remote", map[string]any{
			"remote": map[string]any{
				"id":        "test-" + rid,
				"source":    "bilibili",
				"remote_id": rid,
				"title":     "只读",
			},
		})
		if res.Error == nil {
			t.Fatalf("library.import_remote 应拒绝只读 remote_id=%q", rid)
		}
	}

	// batchRemoteWrite 拒绝 browse:* 与 daily。
	song := store.Song{Source: string(source.Bilibili), RemoteID: "BV9", Page: 1, Title: "新曲"}
	for _, rid := range []string{"daily", "browse:popular"} {
		if err := batchRemoteWrite(t.Context(), d.session.Service(), source.Bilibili, rid, song); err == nil {
			t.Fatalf("batchRemoteWrite 应拒绝只读 remote_id=%q", rid)
		}
	}
}

func TestPlayerFMRPC(t *testing.T) {
	src := &phase2ASource{
		fakeSource: fakeSource{id: source.NetEase},
		caps:       source.CapSearch,
		fmTracks: []source.Track{
			{Source: source.NetEase, ExternalID: "1001", Page: 1, Title: "漫游1", Artist: "歌手A", Duration: 180},
			{Source: source.NetEase, ExternalID: "1002", Page: 1, Title: "漫游2", Artist: "歌手B", Duration: 190},
			{Source: source.NetEase, ExternalID: "1003", Page: 1, Title: "漫游3", Artist: "歌手C", Duration: 200},
		},
	}
	d := newTestDaemon(t, src)

	out := invokeDirect(t, d, "player.fm", map[string]any{"source": "netease"})
	if out.Error != nil {
		t.Fatalf("player.fm 失败: %v", out.Error)
	}
	acc, ok := out.Result.(playerAccepted)
	if !ok || !acc.Started || acc.RequestID == 0 || acc.Track == nil || acc.Track.Title != "漫游1" {
		t.Fatalf("player.fm 响应异常: %+v", out.Result)
	}
	if len(d.session.Snapshot().Player.Queue) != 3 {
		t.Fatalf("player.fm 后队列长度应为 3，实际 %d", len(d.session.Snapshot().Player.Queue))
	}

	// 不存在的音源应返回错误。
	bad := invokeDirect(t, d, "player.fm", map[string]any{"source": "missing"})
	if bad.Error == nil {
		t.Fatal("不存在的音源应返回错误")
	}
}

func TestSearchQueryTypedAndTrackRPC(t *testing.T) {
	trackHit := source.Track{Source: source.NetEase, ExternalID: "555", Page: 1, Title: "晴天", Artist: "周杰伦", Duration: 269}
	progTrack := source.Track{Source: source.NetEase, ExternalID: "program:888", Page: 1, Title: "单集1", Artist: "播客主", Duration: 600}

	okSrc := &phase2ASource{
		fakeSource: fakeSource{id: source.NetEase},
		caps:       source.CapSearch,
		searchRes: source.SearchPage{
			Candidates: []source.Candidate{{Track: trackHit, VIP: true}},
			Page:       1,
			Pages:      3,
		},
		typedRes: source.TypedSearchResult{
			Entries: []source.BrowseEntry{
				{
					Title:    "深夜播客",
					Subtitle: "主播X",
					Cover:    "https://img/podcast.jpg",
					Ref:      source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "999"},
				},
				{
					Title: "单集1",
					Cover: "https://img/ep1.jpg",
					Track: &progTrack,
				},
			},
			HasMore: true,
		},
	}
	badTypedSrc := &phase2ASource{
		fakeSource: fakeSource{id: source.Bilibili},
		caps:       0, // 不参与常规歌曲搜索，仅触发 TypedSearcher 部分失败告警
		typedErr:   errors.New("上游超时"),
	}

	d := newTestDaemon(t, okSrc, badTypedSrc)
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	callSearch := func(params map[string]any) map[string]any {
		t.Helper()
		reqBytes, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "search.query",
			"params":  params,
		})
		if err != nil {
			t.Fatal(err)
		}
		resp, _ := rpc.Handle(t.Context(), reqBytes, control.AccessQuery)
		if resp.Error != nil {
			t.Fatalf("search.query %+v: %v", params, resp.Error)
		}
		body, _ := json.Marshal(resp.Result)
		var out map[string]any
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. kind="radio" 走 SearchTyped，含 cover 与部分源失败 warning。
	radio := callSearch(map[string]any{"query": "深夜", "kind": "radio", "page": 1})
	if radio["kind"] != "radio" || radio["has_more"] != true || radio["warning"] != "部分音源搜索失败" {
		t.Fatalf("radio 搜索结果异常: %+v", radio)
	}
	if _, hasCandidates := radio["candidates"]; hasCandidates {
		t.Fatalf("typed 搜索不应包含 candidates 字段: %+v", radio)
	}
	entries := radio["entries"].([]any)
	if len(entries) != 2 || entries[0].(map[string]any)["cover"] != "https://img/podcast.jpg" {
		t.Fatalf("radio 条目异常: %+v", entries)
	}
	if okSrc.searchKind != source.SearchRadios {
		t.Fatalf("期望传入 SearchRadios，实际 %q", okSrc.searchKind)
	}

	// 2. kind="program" 指定单源时无 warning。
	prog := callSearch(map[string]any{"query": "单集", "kind": "program", "source": "netease"})
	if prog["kind"] != "program" || prog["has_more"] != true {
		t.Fatalf("program 搜索结果异常: %+v", prog)
	}
	if _, hasWarn := prog["warning"]; hasWarn {
		t.Fatalf("单源成功不应有 warning: %+v", prog)
	}
	if okSrc.searchKind != source.SearchPrograms {
		t.Fatalf("期望传入 SearchPrograms，实际 %q", okSrc.searchKind)
	}

	// 3. 空 kind 与 kind="track" 保持原有歌曲搜索响应结构完全不变。
	for _, k := range []string{"", "track"} {
		params := map[string]any{"query": "晴天", "page": 1}
		if k != "" {
			params["kind"] = k
		}
		tracks := callSearch(params)
		if _, hasEntries := tracks["entries"]; hasEntries {
			t.Fatalf("track 搜索不应包含 entries: %+v", tracks)
		}
		cands := tracks["candidates"].([]any)
		if len(cands) != 1 || tracks["pages"].(float64) != 3 || tracks["page"].(float64) != 1 {
			t.Fatalf("track 搜索响应异常 (kind=%q): %+v", k, tracks)
		}
	}
}
