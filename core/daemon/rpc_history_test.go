package daemon

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/core/sysmedia"
)

func TestDaemonHistoryRPCsAndQueryPermissions(t *testing.T) {
	d := newTestDaemon(t, &fakeSource{id: source.NetEase})
	rpc := control.NewRPC(d.dispatchRPC, d.events)

	st := d.Session().Store()
	s1 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "1001",
		Title:    "夜曲",
		Artist:   "周杰伦",
		Album:    "十一月的萧邦",
		Duration: 226,
		Cover:    "https://example.com/1.jpg",
	})
	s2 := store.NormalizeSong(store.Song{
		Source:    "bilibili",
		RemoteID:  "BV1hist00001",
		BVID:      "BV1hist00001",
		Page:      2,
		PartCount: 3,
		Title:     "晴天 Live",
		Artist:    "周杰伦",
		Duration:  250,
	})
	if _, err := st.UpsertSong(s1); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSong(s2); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle(s1.ID, "夜曲别名"); err != nil {
		t.Fatal(err)
	}

	base := int64(1700000000000)
	if err := st.UpsertPlayRun(store.PlayRun{
		PlayID:            "play-1",
		SessionID:         "sess-1",
		DeviceID:          "dev-daemon",
		SongID:            s1.ID,
		PlaylistID:        "pl-1",
		Origin:            "playlist",
		StartedAt:         base,
		EndedAt:           base + 220000,
		PlayedMS:          220000,
		DurationMS:        226000,
		EndReason:         "completed",
		PauseCount:        1,
		ReplayCount:       2,
		SwitchedRepeatOne: true,
		AfterRestart:      true,
		SongTitle:         s1.Title,
		SongArtist:        s1.Artist,
		SongSource:        s1.Source,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPlayRun(store.PlayRun{
		PlayID:     "play-2",
		SessionID:  "sess-1",
		DeviceID:   "dev-daemon",
		SongID:     s1.ID,
		Origin:     "search",
		StartedAt:  base + 300000,
		EndedAt:    base + 340000,
		PlayedMS:   40000,
		DurationMS: 226000,
		EndReason:  "skipped",
		SongTitle:  s1.Title,
		SongArtist: s1.Artist,
		SongSource: s1.Source,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertPlayRun(store.PlayRun{
		PlayID:     "play-3",
		SessionID:  "sess-1",
		DeviceID:   "dev-daemon",
		SongID:     s2.ID,
		Origin:     "queue",
		StartedAt:  base + 500000,
		EndedAt:    base + 750000,
		PlayedMS:   250000,
		DurationMS: 250000,
		EndReason:  "completed",
		SongTitle:  s2.Title,
		SongArtist: s2.Artist,
		SongSource: s2.Source,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := st.AppendActivityEvents([]store.ActivityEvent{
		{
			ID: "ev-1", TS: base, SessionID: "sess-1", PlayID: "play-1", DeviceID: "dev-daemon",
			Client: "daemon", EventType: "play_start", SongID: s1.ID, PlaylistID: "pl-1",
			DurationMS: 226000, SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"origin":"playlist","after_restart":true}`,
		},
		{
			ID: "ev-2", TS: base + 10000, SessionID: "sess-1", PlayID: "play-1", DeviceID: "dev-daemon",
			Client: "daemon", EventType: "replay", SongID: s1.ID, PositionMS: 10000,
			DurationMS: 226000, SongTitle: s1.Title, SongArtist: s1.Artist, SongSource: s1.Source,
			Payload: `{"from_ms":10000}`,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. 只读连接允许调用 history.recent / history.events / history.stats
	for i, method := range []string{"history.recent", "history.events", "history.stats"} {
		rawReq, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      i + 1,
			"method":  method,
			"params":  map[string]any{},
		})
		resp, _ := rpc.Handle(t.Context(), rawReq, control.AccessQuery)
		if resp.Error != nil {
			t.Fatalf("read-only connection failed on %s: %+v", method, resp.Error)
		}
	}

	// 2. history.recent (默认 dedupe=true)
	recentOut := invokeDirect(t, d, "history.recent", map[string]any{"limit": 10})
	if recentOut.Error != nil {
		t.Fatalf("history.recent failed: %+v", recentOut.Error)
	}
	recentBytes, _ := json.Marshal(recentOut.Result)
	var recentRes rpcHistoryRecentResult
	if err := json.Unmarshal(recentBytes, &recentRes); err != nil {
		t.Fatal(err)
	}
	if !recentRes.Dedupe || recentRes.Total != 2 || len(recentRes.Items) != 2 {
		t.Fatalf("unexpected deduped recent result: %+v", recentRes)
	}
	if recentRes.Items[0].PlayID != "play-3" || recentRes.Items[0].Song.Page != 2 || recentRes.Items[0].Song.PartCount != 3 {
		t.Fatalf("unexpected first recent item: %+v", recentRes.Items[0])
	}
	if recentRes.Items[1].PlayID != "play-2" || recentRes.Items[1].PlayCount != 2 || recentRes.Items[1].Song.Title != "夜曲别名" || recentRes.Items[1].Song.CustomTitle != "夜曲别名" {
		t.Fatalf("unexpected second recent item: %+v", recentRes.Items[1])
	}

	// 3. history.recent (dedupe=false)
	allOut := invokeDirect(t, d, "history.recent", map[string]any{"dedupe": false})
	if allOut.Error != nil {
		t.Fatalf("history.recent dedupe=false failed: %+v", allOut.Error)
	}
	allBytes, _ := json.Marshal(allOut.Result)
	var allRes rpcHistoryRecentResult
	if err := json.Unmarshal(allBytes, &allRes); err != nil {
		t.Fatal(err)
	}
	if allRes.Dedupe || allRes.Total != 3 || len(allRes.Items) != 3 {
		t.Fatalf("unexpected non-deduped recent result: %+v", allRes)
	}
	if !allRes.Items[2].SwitchedRepeatOne || !allRes.Items[2].AfterRestart || allRes.Items[2].ReplayCount != 2 || allRes.Items[2].PauseCount != 1 {
		t.Fatalf("unexpected play-1 behavior flags: %+v", allRes.Items[2])
	}

	// 4. history.events 过滤与 payload 对象解析
	evOut := invokeDirect(t, d, "history.events", map[string]any{
		"play_id":    "play-1",
		"event_type": "replay",
	})
	if evOut.Error != nil {
		t.Fatalf("history.events failed: %+v", evOut.Error)
	}
	evBytes, _ := json.Marshal(evOut.Result)
	var evRes rpcHistoryEventsResult
	if err := json.Unmarshal(evBytes, &evRes); err != nil {
		t.Fatal(err)
	}
	if evRes.Total != 1 || len(evRes.Items) != 1 || evRes.Items[0].ID != "ev-2" || evRes.Items[0].Client != "daemon" {
		t.Fatalf("unexpected history.events result: %+v", evRes)
	}
	if fromMS, ok := evRes.Items[0].Payload["from_ms"].(float64); !ok || int64(fromMS) != 10000 {
		t.Fatalf("unexpected parsed payload: %+v", evRes.Items[0].Payload)
	}

	// 5. history.stats
	statsOut := invokeDirect(t, d, "history.stats", map[string]any{
		"since_ms":  base,
		"until_ms":  base + 1000000,
		"top_limit": 5,
	})
	if statsOut.Error != nil {
		t.Fatalf("history.stats failed: %+v", statsOut.Error)
	}
	statsBytes, _ := json.Marshal(statsOut.Result)
	var statsRes rpcHistoryStatsResult
	if err := json.Unmarshal(statsBytes, &statsRes); err != nil {
		t.Fatal(err)
	}
	if statsRes.TotalPlays != 3 || statsRes.TotalPlayedMS != 510000 || statsRes.CompletedCount != 2 || statsRes.SkippedCount != 1 ||
		statsRes.ReplayCount != 2 || statsRes.RepeatOneSwitches != 1 || statsRes.UniqueSongs != 2 {
		t.Fatalf("unexpected history.stats summary: %+v", statsRes)
	}
	if len(statsRes.TopSongs) != 2 || statsRes.TopSongs[0].SongID != s1.ID || statsRes.TopSongs[0].PlayCount != 2 || statsRes.TopSongs[0].CompletedCount != 1 {
		t.Fatalf("unexpected top_songs: %+v", statsRes.TopSongs)
	}
	if len(statsRes.TopArtists) != 1 || statsRes.TopArtists[0].Artist != "周杰伦" || statsRes.TopArtists[0].PlayCount != 3 {
		t.Fatalf("unexpected top_artists: %+v", statsRes.TopArtists)
	}
	if statsRes.BySource["netease"] != 2 || statsRes.BySource["bilibili"] != 1 {
		t.Fatalf("unexpected by_source: %+v", statsRes.BySource)
	}
	if statsRes.ByEventType["replay"] < 1 {
		t.Fatalf("unexpected by_event_type: %+v", statsRes.ByEventType)
	}
}

func TestDaemonSysMediaRestartRecordsReplayEvent(t *testing.T) {
	src := &fakeSource{id: source.NetEase}
	d := newTestDaemon(t, src)
	st := d.Session().Store()
	s1 := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "2001",
		Title:    "稻香",
		Artist:   "周杰伦",
		Duration: 223,
	})
	if _, err := st.UpsertSong(s1); err != nil {
		t.Fatal(err)
	}

	playOut := invokeDirect(t, d, "player.play", map[string]any{
		"song_id":     s1.ID,
		"origin":      "history",
		"playlist_id": "pl-hist",
	})
	if playOut.Error != nil {
		t.Fatalf("player.play failed: %+v", playOut.Error)
	}
	// 等待后台解析完成
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snap := d.Session().Snapshot(); snap.PlaybackID != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	d.handleSysMediaCommand(sysmedia.Command{Kind: sysmedia.CommandRestart})

	evOut := invokeDirect(t, d, "history.events", map[string]any{"song_id": s1.ID, "limit": 20})
	if evOut.Error != nil {
		t.Fatalf("history.events failed: %+v", evOut.Error)
	}
	evBytes, _ := json.Marshal(evOut.Result)
	var evRes rpcHistoryEventsResult
	if err := json.Unmarshal(evBytes, &evRes); err != nil {
		t.Fatal(err)
	}
	var sawStart, sawReplay bool
	for _, ev := range evRes.Items {
		if ev.EventType == "play_start" && ev.Client == "daemon" && ev.PlaylistID == "pl-hist" {
			if origin, _ := ev.Payload["origin"].(string); origin == "history" {
				sawStart = true
			}
		}
		if ev.EventType == "replay" && ev.Client == "daemon" {
			sawReplay = true
		}
	}
	if !sawStart || !sawReplay {
		t.Fatalf("expected play_start(origin=history,playlist=pl-hist) and replay events, got %+v", evRes.Items)
	}
}
