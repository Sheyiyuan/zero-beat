package rpc

import (
	"encoding/json"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestMobileRPCHistoryQueriesAndPlayOrigin(t *testing.T) {
	sess, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Client:  "mobile",
		Sources: source.NewRegistry(&manageTestSource{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()

	st := sess.Store()
	s1 := store.NormalizeSong(store.Song{
		Source:    "bilibili",
		RemoteID:  "BV1mobhist01",
		BVID:      "BV1mobhist01",
		Page:      1,
		PartCount: 2,
		CID:       101,
		Title:     "移动端测试曲",
		Artist:    "测试歌手",
		Album:     "测试专辑",
		Duration:  210,
	})
	if _, err := st.UpsertSong(s1); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(s1.ID, "移动端别名"); err != nil {
		t.Fatal(err)
	}

	base := int64(1700000000000)
	if err := st.UpsertPlayRun(store.PlayRun{
		PlayID:            "mob-play-1",
		SessionID:         "mob-sess-1",
		DeviceID:          "android-dev-1",
		SongID:            s1.ID,
		PlaylistID:        "pl-mob",
		Origin:            "playlist",
		StartedAt:         base,
		EndedAt:           base + 210000,
		PlayedMS:          210000,
		DurationMS:        210000,
		EndReason:         "completed",
		PauseCount:        2,
		ReplayCount:       1,
		SwitchedRepeatOne: true,
		AfterRestart:      false,
		SongTitle:         s1.Title,
		SongArtist:        s1.Artist,
		SongSource:        s1.Source,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPlayRun(store.PlayRun{
		PlayID:     "mob-play-2",
		SessionID:  "mob-sess-1",
		DeviceID:   "android-dev-1",
		SongID:     "netease:9999:1",
		Origin:     "search",
		StartedAt:  base + 300000,
		EndedAt:    base + 350000,
		PlayedMS:   50000,
		DurationMS: 180000,
		EndReason:  "skipped",
		SongTitle:  "已删除曲目快照",
		SongArtist: "另一位歌手",
		SongSource: "netease",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendActivityEvents([]store.ActivityEvent{
		{
			ID: "mob-ev-1", TS: base, SessionID: "mob-sess-1", PlayID: "mob-play-1",
			DeviceID: "android-dev-1", Client: "mobile", EventType: "play_start",
			SongID: s1.ID, PlaylistID: "pl-mob", DurationMS: 210000,
			SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"origin":"playlist"}`,
		},
	}); err != nil {
		t.Fatal(err)
	}

	c := &clientConn{srv: &Server{sess: sess}}
	call := func(method string, params any) []byte {
		t.Helper()
		raw, _ := json.Marshal(params)
		res, err := c.dispatch(t.Context(), method, raw)
		if err != nil {
			t.Fatalf("%s failed: %v", method, err)
		}
		out, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 1. history.recent 返回标准 wire.Song（含 custom_title、cid 字符串、duration_ms）与回退快照
	recentBytes := call(MethodHistoryRecent, map[string]any{"limit": 10})
	var recent wireHistoryRecentResult
	if err := json.Unmarshal(recentBytes, &recent); err != nil {
		t.Fatal(err)
	}
	if !recent.Dedupe || recent.Total != 2 || len(recent.Items) != 2 {
		t.Fatalf("unexpected recent result: %+v", recent)
	}
	if recent.Items[0].PlayID != "mob-play-2" || recent.Items[0].Song.Title != "已删除曲目快照" || recent.Items[0].Song.DurationMS != 180000 {
		t.Fatalf("unexpected fallback song projection: %+v", recent.Items[0])
	}
	if recent.Items[1].PlayID != "mob-play-1" || recent.Items[1].Song.CustomTitle != "移动端别名" || recent.Items[1].Song.CID != "101" || recent.Items[1].Song.PartCount != 2 {
		t.Fatalf("unexpected wire.Song projection: %+v", recent.Items[1])
	}

	// 2. history.events
	eventsBytes := call(MethodHistoryEvents, map[string]any{"play_id": "mob-play-1", "event_type": "play_start"})
	var events wireHistoryEventsResult
	if err := json.Unmarshal(eventsBytes, &events); err != nil {
		t.Fatal(err)
	}
	if events.Total != 1 || len(events.Items) != 1 || events.Items[0].Client != "mobile" {
		t.Fatalf("unexpected history.events: %+v", events)
	}
	if origin, _ := events.Items[0].Payload["origin"].(string); origin != "playlist" {
		t.Fatalf("unexpected event payload: %+v", events.Items[0].Payload)
	}

	// 3. history.stats
	statsBytes := call(MethodHistoryStats, map[string]any{"since_ms": base, "until_ms": base + 500000, "top_limit": 5})
	var stats wireListeningStats
	if err := json.Unmarshal(statsBytes, &stats); err != nil {
		t.Fatal(err)
	}
	if stats.TotalPlays != 2 || stats.TotalPlayedMS != 260000 || stats.CompletedCount != 1 || stats.SkippedCount != 1 ||
		stats.ReplayCount != 1 || stats.RepeatOneSwitches != 1 || stats.UniqueSongs != 2 {
		t.Fatalf("unexpected history.stats: %+v", stats)
	}
	if len(stats.TopSongs) != 2 || len(stats.TopArtists) != 2 || stats.BySource["bilibili"] != 1 || stats.BySource["netease"] != 1 {
		t.Fatalf("unexpected stats breakdown: %+v", stats)
	}

	// 4. player.play 透传 origin / playlist_id 与 player.restart 记录 replay 事件（client=mobile）
	call(MethodPlay, map[string]any{
		"song_id":     s1.ID,
		"origin":      "history",
		"playlist_id": "pl-mob",
	})
	call("player.restart", map[string]any{})

	liveEvBytes := call(MethodHistoryEvents, map[string]any{"song_id": s1.ID, "limit": 20})
	var liveEv wireHistoryEventsResult
	if err := json.Unmarshal(liveEvBytes, &liveEv); err != nil {
		t.Fatal(err)
	}
	var sawHistoryPlay, sawReplay bool
	for _, ev := range liveEv.Items {
		if ev.EventType == "play_start" && ev.Client == "mobile" && ev.PlaylistID == "pl-mob" {
			if origin, _ := ev.Payload["origin"].(string); origin == "history" {
				sawHistoryPlay = true
			}
		}
		if ev.EventType == "replay" && ev.Client == "mobile" {
			sawReplay = true
		}
	}
	if !sawHistoryPlay || !sawReplay {
		t.Fatalf("expected mobile play_start(origin=history) and replay events, got %+v", liveEv.Items)
	}
}
