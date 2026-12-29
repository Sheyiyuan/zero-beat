package sync

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestActivitySnapshotSanitizeAndDeterministic(t *testing.T) {
	st := openTestStore(t)
	ts1 := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC).UnixMilli()
	ts2 := time.Date(2026, 12, 5, 10, 1, 0, 0, time.UTC).UnixMilli()

	events := []store.ActivityEvent{
		{
			ID:         "019b-0001",
			TS:         ts1,
			SessionID:  "s1",
			PlayID:     "p-local",
			DeviceID:   "devA",
			Client:     "tui",
			EventType:  "play_start",
			SongID:     "local:abc123:1",
			SongTitle:  "/home/alice/Music/secret-song.flac",
			SongArtist: "Local Artist",
			SongSource: "local",
			Payload:    `{"origin":"playlist","path":"/home/alice/Music/secret-song.flac","root_path":"/home/alice/Music","nested":{"file_path":"C:\\Users\\alice\\a.mp3","keep":"ok"}}`,
		},
		{
			ID:         "019b-0002",
			TS:         ts2,
			SessionID:  "s1",
			PlayID:     "p-local",
			DeviceID:   "devA",
			Client:     "tui",
			EventType:  "track_complete",
			SongID:     "local:abc123:1",
			SongTitle:  "secret-song.flac",
			SongArtist: "Local Artist",
			SongSource: "local",
			Payload:    `{"played_ms":60000,"reason":"natural_end"}`,
		},
	}
	if _, err := st.AppendActivityEvents(events); err != nil {
		t.Fatal(err)
	}

	snap1, err := BuildSnapshot(SnapshotInput{Store: st, Device: "devA", Now: time.UnixMilli(ts2)})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := snap1.Files[ActivityPath("2026-12")]
	if !ok {
		t.Fatalf("missing activity/2026-12.jsonl in snapshot")
	}
	text := string(raw)
	if strings.Contains(text, "/home/alice") || strings.Contains(text, `C:\\Users`) || strings.Contains(text, `root_path`) {
		t.Fatalf("local filesystem path leaked into synced jsonl:\n%s", text)
	}
	sanitizedEvents, err := parseActivityJSONL(raw)
	if err != nil || len(sanitizedEvents) != 2 {
		t.Fatalf("parseActivityJSONL failed: len=%d err=%v", len(sanitizedEvents), err)
	}
	if sanitizedEvents[0].SongID != "local:abc123:1" || sanitizedEvents[0].SongTitle != "secret-song.flac" || !strings.Contains(sanitizedEvents[0].Payload, `"keep":"ok"`) {
		t.Fatalf("expected non-path metadata preserved: %+v", sanitizedEvents[0])
	}

	// 写入仓库后再导出（且附带一条仓库里已有的其他设备事件）：验证只增合并与逐字节确定性。
	repo := filepath.Join(t.TempDir(), "repo")
	if err := WriteSnapshot(repo, snap1); err != nil {
		t.Fatal(err)
	}
	remoteOnly := store.ActivityEvent{
		ID:         "019b-0000",
		TS:         ts1 - 1000,
		SessionID:  "s-remote",
		PlayID:     "p-remote",
		DeviceID:   "devB",
		Client:     "mobile",
		EventType:  "play_start",
		SongID:     "netease:42:1",
		SongTitle:  "Remote Song",
		SongArtist: "Remote Artist",
		SongSource: "netease",
	}
	combined, _, err := mergeAndEncodeActivity(events, []store.ActivityEvent{remoteOnly})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, filepath.FromSlash(ActivityPath("2026-12"))), combined, 0o600); err != nil {
		t.Fatal(err)
	}

	snap2, err := BuildSnapshot(SnapshotInput{Store: st, Device: "devA", ExistingDir: repo, Now: time.UnixMilli(ts2)})
	if err != nil {
		t.Fatal(err)
	}
	snap3, err := BuildSnapshot(SnapshotInput{Store: st, Device: "devA", ExistingDir: repo, Now: time.UnixMilli(ts2)})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(snap2.Files[ActivityPath("2026-12")], snap3.Files[ActivityPath("2026-12")]) {
		t.Fatal("BuildSnapshot activity jsonl is not byte-deterministic")
	}
	parsed, err := parseActivityJSONL(snap2.Files[ActivityPath("2026-12")])
	if err != nil {
		t.Fatal(err)
	}
	if len(parsed) != 3 || parsed[0].ID != "019b-0000" || parsed[1].ID != "019b-0001" || parsed[2].ID != "019b-0002" {
		t.Fatalf("append-only merge lost remote event or wrong order: %+v", parsed)
	}
}

func TestActivityTwoDevicesConcurrentMonthAutoMerge(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")

	// 初始化同步仓库（先由设备 A 建库，设备 B 加入）。
	if _, err := a.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatalf("A Init: %v", err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatalf("B Init: %v", err)
	}

	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC).UnixMilli()

	// 设备 A 在 2026-12 听了一首歌（时间点 t+10s, t+30s），先推送到远端。
	eventsA := []store.ActivityEvent{
		{ID: "019c-a1", TS: base + 10000, SessionID: "sa", PlayID: "play-a", DeviceID: "devA", Client: "daemon", EventType: "play_start", SongID: "bilibili:BV_A:1", DurationMS: 180000, SongTitle: "设备A的歌", SongArtist: "歌手A", SongSource: "bilibili", Payload: `{"origin":"playlist"}`},
		{ID: "019c-a2", TS: base + 30000, SessionID: "sa", PlayID: "play-a", DeviceID: "devA", Client: "daemon", EventType: "track_complete", SongID: "bilibili:BV_A:1", PositionMS: 180000, DurationMS: 180000, SongTitle: "设备A的歌", SongArtist: "歌手A", SongSource: "bilibili", Payload: `{"played_ms":20000,"reason":"natural_end"}`},
	}
	if _, err := a.store.AppendActivityEvents(eventsA); err != nil {
		t.Fatal(err)
	}
	if err := a.store.ReconcilePlayRunsFromEvents([]string{"play-a"}); err != nil {
		t.Fatal(err)
	}
	if res, err := a.client.Sync(ctx); err != nil || !res.Pushed {
		t.Fatalf("A sync push failed: res=%+v err=%v", res, err)
	}

	// 在设备 B 尚未拉取的情况下，设备 B 同时也在 2026-12 听歌（时间点交错：t+5s, t+25s），
	// 必然触发同一月份 activity/2026-12.jsonl 的 Git 合并冲突！
	eventsB := []store.ActivityEvent{
		{ID: "019c-b1", TS: base + 5000, SessionID: "sb", PlayID: "play-b", DeviceID: "devB", Client: "mobile", EventType: "play_start", SongID: "netease:9001:1", DurationMS: 210000, SongTitle: "设备B的歌", SongArtist: "歌手B", SongSource: "netease", Payload: `{"origin":"fm"}`},
		{ID: "019c-b2", TS: base + 25000, SessionID: "sb", PlayID: "play-b", DeviceID: "devB", Client: "mobile", EventType: "mode_change", SongID: "netease:9001:1", SongTitle: "设备B的歌", SongArtist: "歌手B", SongSource: "netease", Payload: `{"from":"list_loop","to":"repeat_one"}`},
		{ID: "019c-b3", TS: base + 40000, SessionID: "sb", PlayID: "play-b", DeviceID: "devB", Client: "mobile", EventType: "track_skip", SongID: "netease:9001:1", PositionMS: 35000, DurationMS: 210000, SongTitle: "设备B的歌", SongArtist: "歌手B", SongSource: "netease", Payload: `{"direction":"next","played_ms":35000}`},
	}
	if _, err := b.store.AppendActivityEvents(eventsB); err != nil {
		t.Fatal(err)
	}
	if err := b.store.ReconcilePlayRunsFromEvents([]string{"play-b"}); err != nil {
		t.Fatal(err)
	}

	// 设备 B 同步：应自动按 (ts, id) 排序无冲突合并并推送，绝不返回 ErrConflict！
	resB, err := b.client.Sync(ctx)
	if err != nil {
		t.Fatalf("B sync should auto-merge activity/2026-12.jsonl without conflict, got err=%v", err)
	}
	if !resB.Pushed {
		t.Fatalf("B sync should push merged result: %+v", resB)
	}
	if statusB := b.client.Status(); statusB.ConflictTx != "" || statusB.Conflicts != 0 {
		t.Fatalf("B should have no conflict transaction: %+v", statusB)
	}

	// 验证仓库中的 activity/2026-12.jsonl 已严格按 (ts ASC, id ASC) 交错排序。
	mergedRaw, err := os.ReadFile(filepath.Join(b.client.repoPath(), filepath.FromSlash(ActivityPath("2026-12"))))
	if err != nil {
		t.Fatal(err)
	}
	mergedEvents, err := parseActivityJSONL(mergedRaw)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"019c-b1", "019c-a1", "019c-b2", "019c-a2", "019c-b3"}
	if len(mergedEvents) != len(wantOrder) {
		t.Fatalf("want %d merged events, got %d: %+v", len(wantOrder), len(mergedEvents), mergedEvents)
	}
	for i, wantID := range wantOrder {
		if mergedEvents[i].ID != wantID {
			t.Fatalf("merged order mismatch at %d: got %s want %s", i, mergedEvents[i].ID, wantID)
		}
	}

	// 设备 A 再拉取一次，双方 SQLite 均完整看到彼此事件与 play_runs 统计！
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A second sync failed: %v", err)
	}

	for _, dev := range []*testDevice{a, b} {
		evs, err := dev.store.ListActivityEvents(store.ActivityQuery{Limit: 20})
		if err != nil {
			t.Fatalf("%s ListActivityEvents: %v", dev.name, err)
		}
		if len(evs) != 5 {
			t.Fatalf("%s want 5 events, got %d", dev.name, len(evs))
		}
		recent, err := dev.store.ListRecentPlays(10, 0, true)
		if err != nil {
			t.Fatalf("%s ListRecentPlays: %v", dev.name, err)
		}
		if len(recent) != 2 {
			t.Fatalf("%s want 2 recent plays, got %d: %+v", dev.name, len(recent), recent)
		}
		stats, err := dev.store.ListeningStats(0, 0, 10)
		if err != nil {
			t.Fatalf("%s ListeningStats: %v", dev.name, err)
		}
		if stats.TotalPlays != 2 || stats.TotalPlayedMS != 55000 || stats.CompletedCount != 1 || stats.SkippedCount != 1 || stats.RepeatOneSwitches != 1 {
			t.Fatalf("%s stats mismatch: %+v", dev.name, stats)
		}
	}
}
