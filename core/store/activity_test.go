package store

import (
	"path/filepath"
	"testing"
	"time"
)

func openActivityTestStore(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "zero-beat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestActivityEventsAppendQueryAndMonths(t *testing.T) {
	st := openActivityTestStore(t)

	tsNov := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC).UnixMilli()
	tsDec1 := time.Date(2026, 12, 1, 0, 0, 1, 0, time.UTC).UnixMilli()
	tsDec2 := time.Date(2026, 12, 15, 8, 30, 0, 0, time.UTC).UnixMilli()

	events := []ActivityEvent{
		{ID: "e1", TS: tsNov, SessionID: "s1", PlayID: "p1", DeviceID: "devA", Client: "daemon", EventType: "play_start", SongID: "bilibili:BV1:1", SongTitle: "Song1", SongArtist: "ArtistA", SongSource: "bilibili", Payload: `{"origin":"playlist"}`},
		{ID: "e2", TS: tsDec1, SessionID: "s1", PlayID: "p1", DeviceID: "devA", Client: "daemon", EventType: "track_complete", SongID: "bilibili:BV1:1", SongTitle: "Song1", SongArtist: "ArtistA", SongSource: "bilibili", Payload: `{"played_ms":120000}`},
		{ID: "e3", TS: tsDec2, SessionID: "s2", PlayID: "p2", DeviceID: "devB", Client: "mobile", EventType: "play_start", SongID: "netease:100:1", SongTitle: "Song2", SongArtist: "ArtistB", SongSource: "netease"},
	}

	n, err := st.AppendActivityEvents(events)
	if err != nil {
		t.Fatalf("AppendActivityEvents: %v", err)
	}
	if n != 3 {
		t.Fatalf("want inserted=3, got %d", n)
	}

	// 幂等重复插入应返回 0。
	n2, err := st.AppendActivityEvents(events)
	if err != nil {
		t.Fatalf("repeat AppendActivityEvents: %v", err)
	}
	if n2 != 0 {
		t.Fatalf("repeat insert should be 0, got %d", n2)
	}

	// 过滤查询。
	got, err := st.ListActivityEvents(ActivityQuery{SongID: "bilibili:BV1:1", Limit: 10})
	if err != nil {
		t.Fatalf("ListActivityEvents: %v", err)
	}
	if len(got) != 2 || got[0].ID != "e2" || got[1].ID != "e1" {
		t.Fatalf("unexpected events for song: %+v", got)
	}

	gotByType, err := st.ListActivityEvents(ActivityQuery{EventType: "play_start", SinceMS: tsDec1})
	if err != nil {
		t.Fatalf("ListActivityEvents by type/since: %v", err)
	}
	if len(gotByType) != 1 || gotByType[0].ID != "e3" {
		t.Fatalf("unexpected filtered events: %+v", gotByType)
	}

	// 月份列表与按月查询。
	months, err := st.ListActivityMonths()
	if err != nil {
		t.Fatalf("ListActivityMonths: %v", err)
	}
	if len(months) != 2 || months[0] != "2026-11" || months[1] != "2026-12" {
		t.Fatalf("unexpected months: %v", months)
	}
	decEvents, err := st.ListActivityEventsByMonth("2026-12")
	if err != nil {
		t.Fatalf("ListActivityEventsByMonth: %v", err)
	}
	if len(decEvents) != 2 || decEvents[0].ID != "e2" || decEvents[1].ID != "e3" {
		t.Fatalf("unexpected dec events: %+v", decEvents)
	}
}

func TestReconcilePlayRunsRecentAndStats(t *testing.T) {
	st := openActivityTestStore(t)

	// 仅把 song1 写入 songs 表，并给 song1 设置歌名别名；song2 不入库，验证快照回退。
	if _, err := st.UpsertSong(Song{
		Source:   "bilibili",
		RemoteID: "BV1",
		Page:     1,
		Title:    "原始歌名1",
		Artist:   "歌手甲",
		Duration: 180,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCustomTitle("bilibili:BV1:1", "自定义别名1"); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).UnixMilli()
	events := []ActivityEvent{
		// play-1: 播完，含暂停、重播、seek、切单曲循环、重启续播
		{ID: "01", TS: base, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "play_start", SongID: "bilibili:BV1:1", DurationMS: 180000, SongTitle: "快照1", SongArtist: "歌手甲", SongSource: "bilibili", Payload: `{"origin":"playlist","after_restart":true}`},
		{ID: "02", TS: base + 10000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "pause", SongID: "bilibili:BV1:1", PositionMS: 10000, Payload: `{"played_ms":10000}`},
		{ID: "03", TS: base + 40000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "resume", SongID: "bilibili:BV1:1", PositionMS: 10000},
		{ID: "04", TS: base + 45000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "seek", SongID: "bilibili:BV1:1", PositionMS: 90000, Payload: `{"from_ms":15000,"to_ms":90000}`},
		{ID: "05", TS: base + 50000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "replay", SongID: "bilibili:BV1:1", PositionMS: 0},
		{ID: "06", TS: base + 52000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "mode_change", SongID: "bilibili:BV1:1", Payload: `{"from":"list_loop","to":"repeat_one"}`},
		{ID: "07", TS: base + 60000, SessionID: "s1", PlayID: "play-1", DeviceID: "devA", EventType: "track_complete", SongID: "bilibili:BV1:1", PositionMS: 180000, Payload: `{"reason":"natural_end","played_ms":30000}`},

		// play-2: 同一首歌跳过
		{ID: "08", TS: base + 70000, SessionID: "s1", PlayID: "play-2", DeviceID: "devA", EventType: "play_start", SongID: "bilibili:BV1:1", DurationMS: 180000, SongTitle: "快照1", SongArtist: "歌手甲", SongSource: "bilibili", Payload: `{"origin":"queue"}`},
		{ID: "09", TS: base + 75000, SessionID: "s1", PlayID: "play-2", DeviceID: "devA", EventType: "track_skip", SongID: "bilibili:BV1:1", PositionMS: 5000, Payload: `{"direction":"next","played_ms":5000}`},

		// play-3: 未入库的跨设备歌曲，硬退出中断
		{ID: "10", TS: base + 80000, SessionID: "s2", PlayID: "play-3", DeviceID: "devB", EventType: "play_start", SongID: "netease:999:1", DurationMS: 200000, SongTitle: "远端未入库曲目", SongArtist: "歌手乙", SongSource: "netease", Payload: `{"origin":"search"}`},
		{ID: "11", TS: base + 92000, SessionID: "s2", PlayID: "play-3", DeviceID: "devB", EventType: "session_interrupted", SongID: "netease:999:1", PositionMS: 12000, Payload: `{"reason":"hard_exit","played_ms":12000}`},
	}

	inserted, playIDs, err := st.AppendActivityEventsTracked(events)
	if err != nil {
		t.Fatalf("AppendActivityEventsTracked: %v", err)
	}
	if inserted != len(events) || len(playIDs) != 3 {
		t.Fatalf("inserted=%d playIDs=%v", inserted, playIDs)
	}
	if err := st.ReconcilePlayRunsFromEvents(playIDs); err != nil {
		t.Fatalf("ReconcilePlayRunsFromEvents: %v", err)
	}

	// 去重最近播放：应返回 2 首，顺序 play-3(netease:999:1) 在前，play-2(bilibili:BV1:1) 在后且 PlayCount=2。
	deduped, err := st.ListRecentPlays(10, 0, true)
	if err != nil {
		t.Fatalf("ListRecentPlays dedupe=true: %v", err)
	}
	if len(deduped) != 2 {
		t.Fatalf("want 2 deduped entries, got %d", len(deduped))
	}
	if deduped[0].SongID != "netease:999:1" || deduped[0].Song.Title != "远端未入库曲目" || deduped[0].PlayCount != 1 {
		t.Fatalf("unexpected first deduped entry: %+v", deduped[0])
	}
	if deduped[1].SongID != "bilibili:BV1:1" || deduped[1].CustomTitle != "自定义别名1" || deduped[1].Song.DisplayTitle() != "自定义别名1" || deduped[1].PlayCount != 2 {
		t.Fatalf("unexpected second deduped entry: %+v", deduped[1])
	}

	// 不去重最近播放：应返回 3 条流水，验证 play-1 详情字段。
	allRuns, err := st.ListRecentPlays(10, 0, false)
	if err != nil {
		t.Fatalf("ListRecentPlays dedupe=false: %v", err)
	}
	if len(allRuns) != 3 {
		t.Fatalf("want 3 runs, got %d", len(allRuns))
	}
	run1 := allRuns[2]
	if run1.PlayID != "play-1" || run1.PlayedMS != 30000 || run1.PauseCount != 1 || run1.ReplayCount != 1 ||
		run1.SeekCount != 1 || !run1.SwitchedRepeatOne || !run1.AfterRestart || run1.EndReason != "completed" {
		t.Fatalf("reconciled play-1 mismatch: %+v", run1)
	}

	// 汇总统计校验。
	stats, err := st.ListeningStats(0, 0, 5)
	if err != nil {
		t.Fatalf("ListeningStats: %v", err)
	}
	if stats.TotalPlays != 3 || stats.TotalPlayedMS != 47000 || stats.CompletedCount != 1 ||
		stats.SkippedCount != 1 || stats.InterruptedCount != 1 || stats.ReplayCount != 1 ||
		stats.RepeatOneSwitches != 1 || stats.UniqueSongs != 2 {
		t.Fatalf("unexpected stats summary: %+v", stats)
	}
	if len(stats.TopSongs) != 2 || stats.TopSongs[0].SongID != "bilibili:BV1:1" || stats.TopSongs[0].CustomTitle != "自定义别名1" || stats.TopSongs[0].PlayCount != 2 {
		t.Fatalf("unexpected TopSongs: %+v", stats.TopSongs)
	}
	if len(stats.TopArtists) != 2 || stats.TopArtists[0].Artist != "歌手甲" || stats.TopArtists[0].PlayCount != 2 {
		t.Fatalf("unexpected TopArtists: %+v", stats.TopArtists)
	}
	if stats.BySource["bilibili"] != 2 || stats.BySource["netease"] != 1 {
		t.Fatalf("unexpected BySource: %+v", stats.BySource)
	}
	if stats.ByEventType["play_start"] != 3 || stats.ByEventType["session_interrupted"] != 1 {
		t.Fatalf("unexpected ByEventType: %+v", stats.ByEventType)
	}
}

func TestSessionCheckpointSaveAndLoad(t *testing.T) {
	st := openActivityTestStore(t)

	if _, ok, err := st.LoadSessionCheckpoint(); err != nil || ok {
		t.Fatalf("empty db checkpoint should not exist: ok=%v err=%v", ok, err)
	}
	cp := SessionCheckpoint{
		SessionID:     "sess-1",
		PlayID:        "play-1",
		SongID:        "bilibili:BV1:1",
		PlaylistID:    "local-1",
		State:         "playing",
		PositionMS:    42000,
		DurationMS:    180000,
		PlayedMS:      38000,
		UpdatedAt:     1760000000000,
		CleanShutdown: false,
		SongTitle:     "测试曲",
		SongArtist:    "UP",
		SongSource:    "bilibili",
	}
	if err := st.SaveSessionCheckpoint(cp); err != nil {
		t.Fatalf("SaveSessionCheckpoint: %v", err)
	}
	got, ok, err := st.LoadSessionCheckpoint()
	if err != nil || !ok {
		t.Fatalf("LoadSessionCheckpoint: ok=%v err=%v", ok, err)
	}
	if got != cp {
		t.Fatalf("checkpoint mismatch:\ngot:  %+v\nwant: %+v", got, cp)
	}
}
