package daemon

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
	"github.com/sheyiyuan/zero-beat/core/tray"
)

type spySysMedia struct {
	mu    sync.Mutex
	snaps []sysmedia.Snapshot
	cmds  chan sysmedia.Command
}

func newSpySysMedia() *spySysMedia {
	return &spySysMedia{cmds: make(chan sysmedia.Command)}
}

func (s *spySysMedia) Publish(snap sysmedia.Snapshot) {
	s.mu.Lock()
	s.snaps = append(s.snaps, snap)
	s.mu.Unlock()
}

func (s *spySysMedia) Commands() <-chan sysmedia.Command { return s.cmds }
func (s *spySysMedia) Close()                            {}

func (s *spySysMedia) last() (sysmedia.Snapshot, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.snaps) == 0 {
		return sysmedia.Snapshot{}, false
	}
	return s.snaps[len(s.snaps)-1], true
}

func TestDaemonAliasRPCDisplayAndMPRISTray(t *testing.T) {
	src := &fakeSource{id: source.Bilibili}
	sm := newSpySysMedia()
	d := newTestDaemon(t, src)
	d.sysMedia = sm
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	song := store.NormalizeSong(store.Song{
		Source:   string(source.Bilibili),
		RemoteID: "BV1rpc1",
		BVID:     "BV1rpc1",
		Page:     1,
		Title:    "【Hi-Res】稻香 - 周杰伦 (搬运版)",
		Artist:   "音乐UP",
		Album:    "魔杰座",
		Duration: 223,
	})
	st := d.Session().Store()
	pl, err := st.CreatePlaylist("测试歌单")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(pl.ID, song); err != nil {
		t.Fatal(err)
	}

	// 权限校验：只读连接拒绝 library.alias.set，允许 library.alias.get。
	setReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "library.alias.set",
		"params": map[string]any{"song_id": song.ID, "custom_title": "稻香"},
	})
	denied, _ := rpc.Handle(t.Context(), setReq, control.AccessQuery)
	if denied.Error == nil || denied.Error.Code != -32001 {
		t.Fatalf("只读连接应拒绝 library.alias.set: %+v", denied)
	}
	getReq, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "library.alias.get",
		"params": map[string]any{"song_id": song.ID},
	})
	gotEmpty, _ := rpc.Handle(t.Context(), getReq, control.AccessQuery)
	if gotEmpty.Error != nil {
		t.Fatalf("只读连接应允许 library.alias.get: %+v", gotEmpty)
	}

	// 参数校验：空 song_id 返回 -32602。
	badSet := invokeDirect(t, d, "library.alias.set", map[string]any{"song_id": "  ", "custom_title": "稻香"})
	if badSet.Error == nil || badSet.Error.Code != -32602 {
		t.Fatalf("空 song_id 应返回 -32602: %+v", badSet)
	}

	// 无别名时 libraryTrack JSON 不含 custom_title / original_title。
	rawNoAlias, _ := json.Marshal(libraryTrack(song))
	var mapNoAlias map[string]any
	_ = json.Unmarshal(rawNoAlias, &mapNoAlias)
	if _, ok := mapNoAlias["custom_title"]; ok {
		t.Fatalf("无别名不应输出 custom_title: %s", rawNoAlias)
	}
	if _, ok := mapNoAlias["original_title"]; ok {
		t.Fatalf("无别名不应输出 original_title: %s", rawNoAlias)
	}

	// 起播歌曲，然后通过 library.alias.set 设置别名。
	playOut := invokeDirect(t, d, "player.play", map[string]any{"song_id": song.ID})
	if playOut.Error != nil {
		t.Fatalf("player.play 失败: %+v", playOut.Error)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur := d.Session().Snapshot().Player.Current; cur != nil && cur.ID == song.ID {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	setOut := invokeDirect(t, d, "library.alias.set", map[string]any{
		"song_id":      song.ID,
		"custom_title": "  稻香  ",
	})
	if setOut.Error != nil {
		t.Fatalf("library.alias.set 失败: %+v", setOut.Error)
	}
	setRes := setOut.Result.(rpcAliasResult)
	if setRes.CustomTitle != "稻香" || setRes.DisplayTitle != "稻香" || setRes.OriginalTitle != song.Title {
		t.Fatalf("library.alias.set 返回不符: %+v", setRes)
	}

	// library.alias.get 省略 song_id 默认查当前播放曲目。
	getCur := invokeDirect(t, d, "library.alias.get", map[string]any{})
	if getCur.Error != nil {
		t.Fatalf("library.alias.get(current) 失败: %+v", getCur.Error)
	}
	if res := getCur.Result.(rpcAliasResult); res.SongID != song.ID || res.CustomTitle != "稻香" {
		t.Fatalf("library.alias.get(current) 返回不符: %+v", res)
	}

	// library.songs (普通模式 & compact 模式) 返回 DisplayTitle，普通模式附带 custom_title 与 original_title。
	songsOut := invokeDirect(t, d, "library.songs", map[string]any{"playlist_id": pl.ID})
	if songsOut.Error != nil {
		t.Fatalf("library.songs 失败: %+v", songsOut.Error)
	}
	songsPage := songsOut.Result.(map[string]any)
	tracks := songsPage["songs"].([]rpcLibraryTrack)
	if len(tracks) != 1 || tracks[0].Title != "稻香" || tracks[0].CustomTitle != "稻香" || tracks[0].OriginalTitle != song.Title {
		t.Fatalf("library.songs 别名展示不符: %+v", tracks)
	}

	compactOut := invokeDirect(t, d, "library.songs", map[string]any{"playlist_id": pl.ID, "compact": true})
	if compactOut.Error != nil {
		t.Fatalf("library.songs(compact) 失败: %+v", compactOut.Error)
	}
	compactTracks := compactOut.Result.(map[string]any)["songs"].([]rpcCompactLibraryTrack)
	if len(compactTracks) != 1 || compactTracks[0].Title != "稻香" {
		t.Fatalf("compactLibraryTrack 应返回 DisplayTitle: %+v", compactTracks)
	}

	// search.local（全库 & 歌单内过滤）命中别名。
	for _, params := range []map[string]any{
		{"query": "稻香"},
		{"playlist_id": pl.ID, "query": "稻香"},
	} {
		out := invokeDirect(t, d, "search.local", params)
		if out.Error != nil {
			t.Fatalf("search.local(%v) 失败: %+v", params, out.Error)
		}
		hits := out.Result.(map[string]any)["songs"].([]rpcLibraryTrack)
		if len(hits) != 1 || hits[0].ID != song.ID || hits[0].Title != "稻香" || hits[0].CustomTitle != "稻香" {
			t.Fatalf("search.local(%v) 未命中别名: %+v", params, hits)
		}
	}

	// search.semantic 命中别名并返回 DisplayTitle。
	semOut := invokeDirect(t, d, "search.semantic", map[string]any{"query": "稻香"})
	if semOut.Error != nil {
		t.Fatalf("search.semantic 失败: %+v", semOut.Error)
	}
	semHits := semOut.Result.(map[string]any)["items"].([]rpcSemanticSearchHit)
	if len(semHits) != 1 || semHits[0].Song.Title != "稻香" || semHits[0].Song.CustomTitle != "稻香" {
		t.Fatalf("search.semantic 别名命中不符: %+v", semHits)
	}

	// player.state 与 player.queue 返回 DisplayTitle 与 custom_title。
	stateOut := invokeDirect(t, d, "player.state", nil)
	if stateOut.Error != nil {
		t.Fatalf("player.state 失败: %+v", stateOut.Error)
	}
	curInfo := stateOut.Result.(map[string]any)["current"].(*rpcControlSong)
	if curInfo == nil || curInfo.Title != "稻香" || curInfo.CustomTitle != "稻香" {
		t.Fatalf("player.state 别名展示不符: %+v", curInfo)
	}
	queueOut := invokeDirect(t, d, "player.queue", map[string]any{"limit": 10})
	if queueOut.Error != nil {
		t.Fatalf("player.queue 失败: %+v", queueOut.Error)
	}
	qPage := queueOut.Result.(playerQueuePage)
	if len(qPage.Items) == 0 || qPage.Items[0].Track.Title != "稻香" || qPage.Items[0].Track.CustomTitle != "稻香" {
		t.Fatalf("player.queue 别名展示不符: %+v", qPage.Items)
	}

	// MPRIS（sysmedia）与托盘标题使用 DisplayTitle。
	if lastSM, ok := sm.last(); !ok || lastSM.Title != "稻香" {
		t.Fatalf("MPRIS 应使用 DisplayTitle: ok=%v snap=%+v", ok, lastSM)
	}
	aliasedSong := song
	aliasedSong.CustomTitle = "稻香"
	ps := player.State{Current: &aliasedSong}
	if got := toSysMediaSnapshot(ps).Title; got != "稻香" {
		t.Fatalf("toSysMediaSnapshot Title = %q, want 稻香", got)
	}
	if got := toTrayState(ps); got.Title != "稻香" || got.Playback != tray.PlaybackStopped {
		t.Fatalf("toTrayState = %+v, want Title=稻香", got)
	}

	// 空串清除别名，MPRIS 与 player.state 恢复原标题且 custom_title 被 omit。
	clearOut := invokeDirect(t, d, "library.alias.set", map[string]any{
		"song_id":      song.ID,
		"custom_title": "",
	})
	if clearOut.Error != nil {
		t.Fatalf("清除别名失败: %+v", clearOut.Error)
	}
	if res := clearOut.Result.(rpcAliasResult); res.CustomTitle != "" || res.DisplayTitle != song.Title {
		t.Fatalf("清除后返回不符: %+v", res)
	}
	if lastSM, ok := sm.last(); !ok || lastSM.Title != song.Title {
		t.Fatalf("清除别名后 MPRIS 应恢复原标题: ok=%v snap=%+v", ok, lastSM)
	}
	rawCur, _ := json.Marshal(rpcSongInfo(*d.Session().Snapshot().Player.Current))
	var curMap map[string]any
	_ = json.Unmarshal(rawCur, &curMap)
	if _, hasCustom := curMap["custom_title"]; hasCustom {
		t.Fatalf("无别名时 rpcControlSong 不应包含 custom_title: %s", rawCur)
	}
}
