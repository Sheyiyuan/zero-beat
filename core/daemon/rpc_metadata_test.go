package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type metadataRichSource struct {
	phase2ASource
	tracks  map[string]source.Track
	related []source.Candidate
}

func (s *metadataRichSource) Track(_ context.Context, ref source.Ref) (source.Track, error) {
	if t, ok := s.tracks[ref.Key()]; ok {
		return t, nil
	}
	return source.Track{}, store.ErrNotFound
}

func (s *metadataRichSource) Related(_ context.Context, _ source.Ref) ([]source.Candidate, error) {
	return append([]source.Candidate(nil), s.related...), nil
}

func TestRPCControlSongMetadataAndUnstoredTrackEnrichment(t *testing.T) {
	// 1. 直接验证 rpcSongInfo：别名、原标题、BVID 回退 RemoteID、分 P 与全部元数据字段。
	rawSong := store.Song{
		ID:          "bilibili:BV1meta01:2",
		Source:      string(source.Bilibili),
		BVID:        "BV1meta01", // RemoteID 为空，应回退 ExternalID()
		Page:        2,
		PartCount:   5,
		CID:         987654321,
		Title:       "【现场】晴天 P2",
		CustomTitle: "晴天（别名）",
		Artist:      "周杰伦",
		Album:       "叶惠美",
		Duration:    269,
		Cover:       "https://img.example/cover.jpg",
	}
	info := rpcSongInfo(rawSong)
	if info.ID != rawSong.ID ||
		info.Title != "晴天（别名）" ||
		info.CustomTitle != "晴天（别名）" ||
		info.OriginalTitle != "【现场】晴天 P2" ||
		info.RemoteID != "BV1meta01" ||
		info.Page != 2 ||
		info.CID != 987654321 ||
		info.Album != "叶惠美" ||
		info.Duration != 269 ||
		info.Cover != "https://img.example/cover.jpg" ||
		info.PartCount != 5 {
		t.Fatalf("rpcSongInfo 字段不符: %+v", info)
	}

	rawJSON, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal rpcControlSong: %v", err)
	}
	var gotMap map[string]any
	if err := json.Unmarshal(rawJSON, &gotMap); err != nil {
		t.Fatalf("unmarshal rpcControlSong: %v", err)
	}
	for k, want := range map[string]any{
		"id":             rawSong.ID,
		"title":          "晴天（别名）",
		"custom_title":   "晴天（别名）",
		"original_title": "【现场】晴天 P2",
		"artist":         "周杰伦",
		"album":          "叶惠美",
		"duration":       float64(269),
		"cover":          "https://img.example/cover.jpg",
		"source":         "bilibili",
		"remote_id":      "BV1meta01",
		"page":           float64(2),
		"cid":            float64(987654321),
		"part_count":     float64(5),
	} {
		if gotMap[k] != want {
			t.Fatalf("JSON 字段 %q = %#v, want %#v (raw=%s)", k, gotMap[k], want, rawJSON)
		}
	}

	// 空可选字段应被 omitempty 省略。
	minimalJSON, _ := json.Marshal(rpcSongInfo(store.Song{ID: "netease:1:1", Source: "netease"}))
	var minimalMap map[string]any
	_ = json.Unmarshal(minimalJSON, &minimalMap)
	for _, omitted := range []string{"custom_title", "original_title", "album", "duration", "cover", "remote_id", "page", "cid", "part_count"} {
		if _, exists := minimalMap[omitted]; exists {
			t.Fatalf("零值字段 %q 应被省略: %s", omitted, minimalJSON)
		}
	}

	// 2. 未入库曲目通过 track_ref 起播，应补齐完整元数据并在 player.play / player.state / player.queue 中返回。
	unstoredTrack := source.Track{
		Source:     source.Bilibili,
		ExternalID: "BV1unstored",
		Page:       3,
		PartCount:  7,
		CID:        55667788,
		Title:      "未入库多 P 原标题",
		Artist:     "野生UP",
		Album:      "合集标题",
		Duration:   312,
		Cover:      "https://img.example/unstored.jpg",
	}
	src := &metadataRichSource{
		phase2ASource: phase2ASource{
			fakeSource: fakeSource{id: source.Bilibili},
			caps:       source.CapSearch,
		},
		tracks: map[string]source.Track{
			unstoredTrack.Ref().Key(): unstoredTrack,
		},
	}
	d := newTestDaemon(t, src)

	playOut := invokeDirect(t, d, "player.play", map[string]any{
		"track_ref": map[string]any{
			"source":      "bilibili",
			"external_id": "BV1unstored",
			"page":        3,
		},
	})
	if playOut.Error != nil {
		t.Fatalf("player.play 未入库 track_ref 失败: %+v", playOut.Error)
	}
	acc := playOut.Result.(playerAccepted)
	if acc.Track == nil {
		t.Fatalf("player.play 缺少 track: %+v", acc)
	}
	if acc.Track.OriginalTitle != "未入库多 P 原标题" ||
		acc.Track.RemoteID != "BV1unstored" ||
		acc.Track.Page != 3 ||
		acc.Track.CID != 55667788 ||
		acc.Track.Album != "合集标题" ||
		acc.Track.Duration != 312 ||
		acc.Track.Cover != "https://img.example/unstored.jpg" ||
		acc.Track.PartCount != 7 {
		t.Fatalf("player.play 返回未入库曲目元数据不完整: %+v", acc.Track)
	}

	stateOut := invokeDirect(t, d, "player.state", nil)
	if stateOut.Error != nil {
		t.Fatalf("player.state 失败: %+v", stateOut.Error)
	}
	cur := stateOut.Result.(map[string]any)["current"].(*rpcControlSong)
	if cur == nil || cur.RemoteID != "BV1unstored" || cur.Page != 3 || cur.CID != 55667788 || cur.PartCount != 7 || cur.Cover != "https://img.example/unstored.jpg" || cur.Album != "合集标题" || cur.Duration != 312 {
		t.Fatalf("player.state.current 元数据不完整: %+v", cur)
	}

	queueOut := invokeDirect(t, d, "player.queue", map[string]any{"limit": 10})
	if queueOut.Error != nil {
		t.Fatalf("player.queue 失败: %+v", queueOut.Error)
	}
	qPage := queueOut.Result.(playerQueuePage)
	if len(qPage.Items) != 1 || qPage.Items[0].Track.PartCount != 7 || qPage.Items[0].Track.CID != 55667788 || qPage.Items[0].Track.Cover != "https://img.example/unstored.jpg" {
		t.Fatalf("player.queue 曲目元数据不完整: %+v", qPage.Items)
	}
}

func TestRPCLibraryTrackPartCountPassThrough(t *testing.T) {
	popularRef := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}
	searchTrack := source.Track{Source: source.Bilibili, ExternalID: "BV1search", Page: 1, PartCount: 4, Title: "搜索多P", Artist: "UP1", Duration: 180}
	browseTrack := source.Track{Source: source.Bilibili, ExternalID: "BV1browse", Page: 1, PartCount: 6, Title: "浏览多P", Artist: "UP2", Duration: 200}
	relatedTrack := source.Track{Source: source.Bilibili, ExternalID: "BV1rel", Page: 1, PartCount: 9, Title: "相关多P", Artist: "UP3", Duration: 220}

	src := &metadataRichSource{
		phase2ASource: phase2ASource{
			fakeSource: fakeSource{id: source.Bilibili},
			caps:       source.CapSearch | source.CapBrowse | source.CapRelated,
			searchRes: source.SearchPage{
				Candidates: []source.Candidate{{Track: searchTrack}},
				Page:       1,
				Pages:      1,
			},
			pages: map[source.BrowseRef]source.BrowsePage{
				popularRef: {
					Title:   "综合热门",
					Entries: []source.BrowseEntry{{Title: "浏览多P", Track: &browseTrack}},
					Page:    1,
				},
			},
		},
		related: []source.Candidate{{Track: relatedTrack, Play: 1234}},
	}
	d := newTestDaemon(t, src)

	st := d.Session().Store()
	pl, err := st.CreatePlaylist("多P歌单")
	if err != nil {
		t.Fatal(err)
	}
	storedMulti := store.NormalizeSong(store.Song{
		Source:    string(source.Bilibili),
		RemoteID:  "BV1stored",
		Page:      1,
		PartCount: 3,
		Title:     "已入库多P",
		Artist:    "UP0",
		Duration:  150,
	})
	storedSingle := store.NormalizeSong(store.Song{
		Source:    string(source.Bilibili),
		RemoteID:  "BV1single",
		Page:      1,
		PartCount: 0,
		Title:     "单P曲目",
		Artist:    "UP0",
		Duration:  120,
	})
	if err := st.AddSongToPlaylist(pl.ID, storedMulti); err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl.ID, storedSingle); err != nil {
		t.Fatal(err)
	}

	// 1. library.songs
	songsOut := invokeDirect(t, d, "library.songs", map[string]any{"playlist_id": pl.ID})
	if songsOut.Error != nil {
		t.Fatalf("library.songs 失败: %+v", songsOut.Error)
	}
	libTracks := songsOut.Result.(map[string]any)["songs"].([]rpcLibraryTrack)
	if len(libTracks) != 2 || libTracks[0].PartCount != 3 || libTracks[1].PartCount != 0 {
		t.Fatalf("library.songs part_count 不符: %+v", libTracks)
	}
	singleJSON, _ := json.Marshal(libTracks[1])
	var singleMap map[string]any
	_ = json.Unmarshal(singleJSON, &singleMap)
	if _, exists := singleMap["part_count"]; exists {
		t.Fatalf("part_count=0 应被省略: %s", singleJSON)
	}

	// 2. search.query
	searchOut := invokeDirect(t, d, "search.query", map[string]any{"query": "搜索多P", "page": 1})
	if searchOut.Error != nil {
		t.Fatalf("search.query 失败: %+v", searchOut.Error)
	}
	searchBytes, _ := json.Marshal(searchOut.Result)
	var searchResp struct {
		Candidates []struct {
			Track rpcLibraryTrack `json:"track"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(searchBytes, &searchResp); err != nil || len(searchResp.Candidates) != 1 || searchResp.Candidates[0].Track.PartCount != 4 {
		t.Fatalf("search.query 未透传 part_count=4: %s err=%v", searchBytes, err)
	}

	// 3. browse.page
	browseOut := invokeDirect(t, d, "browse.page", map[string]any{"browse_ref": popularRef})
	if browseOut.Error != nil {
		t.Fatalf("browse.page 失败: %+v", browseOut.Error)
	}
	browseBytes, _ := json.Marshal(browseOut.Result)
	var browseResp struct {
		Entries []struct {
			Track *rpcLibraryTrack `json:"track"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(browseBytes, &browseResp); err != nil || len(browseResp.Entries) != 1 || browseResp.Entries[0].Track == nil || browseResp.Entries[0].Track.PartCount != 6 {
		t.Fatalf("browse.page 未透传 part_count=6: %s err=%v", browseBytes, err)
	}

	// 4. content.related
	relOut := invokeDirect(t, d, "content.related", map[string]any{
		"track_ref": map[string]any{"source": "bilibili", "external_id": "BV1stored", "page": 1},
	})
	if relOut.Error != nil {
		t.Fatalf("content.related 失败: %+v", relOut.Error)
	}
	relBytes, _ := json.Marshal(relOut.Result)
	var relResp struct {
		Candidates []struct {
			Track rpcLibraryTrack `json:"track"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(relBytes, &relResp); err != nil || len(relResp.Candidates) != 1 || relResp.Candidates[0].Track.PartCount != 9 {
		t.Fatalf("content.related 未透传 part_count=9: %s err=%v", relBytes, err)
	}
}

func TestSettingsGetAutoGainSupported(t *testing.T) {
	for _, supported := range []bool{true, false} {
		t.Run(fmt.Sprintf("supported=%v", supported), func(t *testing.T) {
			eng := newFakeEngine()
			eng.autoGainSup = supported
			sess, err := session.Open(t.Context(), session.OpenOptions{
				DataDir: t.TempDir(),
				Engine:  eng,
				Sources: source.NewRegistry(&fakeSource{id: source.NetEase}),
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = sess.Close() })
			d := &Daemon{
				opts:    Options{Engine: eng},
				session: sess,
				events:  control.NewEventLog(),
				ctx:     t.Context(),
				tasks:   make(map[string]*rpcLibraryTask),
			}
			d.seedInitialSnapshot(sess.Snapshot())

			out := invokeDirect(t, d, "settings.get", nil)
			if out.Error != nil {
				t.Fatalf("settings.get 失败: %+v", out.Error)
			}
			fields := out.Result.(map[string]any)
			got, ok := fields["auto_gain_supported"].(bool)
			if !ok || got != supported {
				t.Fatalf("auto_gain_supported = %#v, want %v", fields["auto_gain_supported"], supported)
			}
		})
	}
}

func TestLibraryBatchPlayRandomStartFlag(t *testing.T) {
	d := newTestDaemon(t, &fakeSource{id: source.NetEase})
	st := d.Session().Store()
	pl, err := st.CreatePlaylist("随机起播测试")
	if err != nil {
		t.Fatal(err)
	}
	songs := make([]store.Song, 0, 20)
	for i := range 20 {
		s := store.NormalizeSong(store.Song{
			Source:   string(source.NetEase),
			RemoteID: fmt.Sprintf("rnd-%02d", i),
			Title:    fmt.Sprintf("Track %02d", i),
			Artist:   "Tester",
			Duration: 180,
		})
		if err := st.AddSongToPlaylist(pl.ID, s); err != nil {
			t.Fatal(err)
		}
		songs = append(songs, s)
	}

	// 切到随机模式。
	if modeOut := invokeDirect(t, d, "player.mode", map[string]any{"mode": "shuffle"}); modeOut.Error != nil {
		t.Fatalf("player.mode shuffle 失败: %+v", modeOut.Error)
	}
	if d.Session().Snapshot().Player.Mode != player.ModeShuffle {
		t.Fatalf("未切换到 shuffle 模式")
	}

	waitCurrent := func() string {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			if cur := d.Session().Snapshot().Player.Current; cur != nil {
				return cur.ID
			}
			time.Sleep(5 * time.Millisecond)
		}
		return ""
	}

	// 1. 显式 random_start: false 时，即使传入 playlist_id 且处于随机模式，也必须稳定从第 0 首起播。
	for i := range 15 {
		out := invokeDirect(t, d, "library.batch", map[string]any{
			"action":       "play",
			"playlist_id":  pl.ID,
			"random_start": false,
		})
		if out.Error != nil {
			t.Fatalf("iter %d library.batch(random_start=false) 失败: %+v", i, out.Error)
		}
		if gotID := waitCurrent(); gotID != songs[0].ID {
			t.Fatalf("iter %d random_start=false 应起播第 0 首 %s，实际 %s", i, songs[0].ID, gotID)
		}
	}

	// 2. 传入 songs（含未入库元数据时）+ random_start: false 同样稳定起播第 0 首并保留 PartCount/Cover。
	out := invokeDirect(t, d, "library.batch", map[string]any{
		"action":       "play",
		"random_start": false,
		"songs": []map[string]any{
			{
				"source":      "netease",
				"external_id": "unstored-first",
				"page":        1,
				"part_count":  3,
				"title":       "搜索第0首",
				"artist":      "歌手",
				"cover":       "https://img.example/first.jpg",
				"duration_ms": 200000,
			},
			{
				"source":      "netease",
				"external_id": "unstored-second",
				"page":        1,
				"title":       "搜索第1首",
				"artist":      "歌手",
				"duration_ms": 200000,
			},
		},
	})
	if out.Error != nil {
		t.Fatalf("library.batch(songs, random_start=false) 失败: %+v", out.Error)
	}
	cur := d.Session().Snapshot().Player.Current
	if cur == nil || cur.ID != "netease:unstored-first:1" || cur.PartCount != 3 || cur.Cover != "https://img.example/first.jpg" {
		t.Fatalf("library.batch 未入库第 0 首元数据异常: %+v", cur)
	}

	// 3. 省略 random_start 且传入 playlist_id 时保持原有默认行为（随机模式下参与洗牌）。
	sawNonFirst := false
	for i := range 25 {
		res := invokeDirect(t, d, "library.batch", map[string]any{
			"action":      "play",
			"playlist_id": pl.ID,
		})
		if res.Error != nil {
			t.Fatalf("iter %d library.batch(default) 失败: %+v", i, res.Error)
		}
		if cur := d.Session().Snapshot().Player.Current; cur != nil && cur.ID != songs[0].ID {
			sawNonFirst = true
			break
		}
	}
	if !sawNonFirst {
		t.Fatalf("省略 random_start 且传入 playlist_id 时在随机模式下应保持随机起播默认行为")
	}
}
