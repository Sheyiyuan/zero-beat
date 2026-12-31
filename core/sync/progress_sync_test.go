package sync

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestPlaybackProgressSnapshotRoundTripLocalExclusionAndFormat(t *testing.T) {
	src := openTestStore(t)
	ts1 := int64(1700000100000)
	ts2 := int64(1700000200000)
	ts3 := int64(1700000300000)

	if err := src.BatchUpsertPlaybackProgress([]store.PlaybackProgress{
		{SongID: "netease:program:1001:1", PositionMS: 125_000, DurationMS: 900_000, UpdatedAt: ts1},
		{SongID: "bilibili:BV1long01:1", PositionMS: 0, DurationMS: 1_200_000, UpdatedAt: ts2}, // tombstone
	}); err != nil {
		t.Fatal(err)
	}
	// 单独通过 SavePlaybackProgress 写入一条 local: 曲目，验证导出时被严格排除。
	if err := src.SavePlaybackProgress("local:podcast:secret", 45_000, 800_000); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildSnapshot(SnapshotInput{Store: src, Now: time.UnixMilli(ts3)})
	if err != nil {
		t.Fatalf("BuildSnapshot: %v", err)
	}
	if snap.PlaybackProgress != 2 {
		t.Fatalf("snap.PlaybackProgress = %d, want 2", snap.PlaybackProgress)
	}
	raw, ok := snap.Files[ProgressFile]
	if !ok {
		t.Fatalf("missing %s in snapshot", ProgressFile)
	}
	if bytes.Contains(raw, []byte("local:")) {
		t.Fatalf("local song leaked into %s:\n%s", ProgressFile, raw)
	}

	// 验证逐字节确定性与 ExistingDir 幂等重导。
	repo := filepath.Join(t.TempDir(), "repo")
	if err := WriteSnapshot(repo, snap); err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}
	snap2, err := BuildSnapshot(SnapshotInput{Store: src, ExistingDir: repo, Now: time.UnixMilli(ts3)})
	if err != nil {
		t.Fatalf("second BuildSnapshot: %v", err)
	}
	if !bytes.Equal(snap.Files[ProgressFile], snap2.Files[ProgressFile]) {
		t.Fatalf("non-deterministic %s:\n1=%s\n2=%s", ProgressFile, snap.Files[ProgressFile], snap2.Files[ProgressFile])
	}

	// 注入恶意 local: 行，确认导入严格跳过。
	injected := append([]byte(nil), raw...)
	injected = append(injected, []byte(`{"song_id":"local:injected:1","position_ms":99000,"duration_ms":300000,"updated_at":1700000999000}`+"\n")...)
	writeRepoFile(t, repo, ProgressFile, injected)

	dst := openTestStore(t)
	imp, err := ImportSnapshot(ImportInput{Store: dst, Dir: repo, Now: time.UnixMilli(ts3)})
	if err != nil {
		t.Fatalf("ImportSnapshot: %v", err)
	}
	if imp.PlaybackProgress != 2 {
		t.Fatalf("imp.PlaybackProgress = %d, want 2 (warnings=%v)", imp.PlaybackProgress, imp.Warnings)
	}

	gotActive, ok, err := dst.GetPlaybackProgress("netease:program:1001:1")
	if err != nil || !ok || gotActive.PositionMS != 125_000 || gotActive.DurationMS != 900_000 || gotActive.UpdatedAt != ts1 {
		t.Fatalf("imported active progress mismatch: %+v ok=%v err=%v", gotActive, ok, err)
	}
	if _, ok, err := dst.GetPlaybackProgress("bilibili:BV1long01:1"); err != nil || ok {
		t.Fatalf("imported tombstone should not be returned by GetPlaybackProgress: ok=%v err=%v", ok, err)
	}
	rawBatch, err := dst.GetPlaybackProgressSyncBatch([]string{"bilibili:BV1long01:1", "local:injected:1"})
	if err != nil {
		t.Fatal(err)
	}
	if tb, ok := rawBatch["bilibili:BV1long01:1"]; !ok || tb.PositionMS != 0 || tb.UpdatedAt != ts2 {
		t.Fatalf("imported tombstone missing in raw table: %+v", rawBatch)
	}
	if _, leaked := rawBatch["local:injected:1"]; leaked {
		t.Fatal("local: progress should never be imported")
	}

	// 重复导入同一快照应幂等（0 条写入）。
	imp2, err := ImportSnapshot(ImportInput{Store: dst, Dir: repo, Now: time.UnixMilli(ts3)})
	if err != nil || imp2.PlaybackProgress != 0 {
		t.Fatalf("repeat import should apply 0 rows: %+v err=%v", imp2, err)
	}
}

func TestPlaybackProgressLWWKeepLocalAndIndependentCap(t *testing.T) {
	tsOld := int64(1700000100000)
	tsNew := int64(1700000500000)

	entryA := store.PlaybackProgress{SongID: "netease:program:500:1", PositionMS: 111_000, DurationMS: 600_000, UpdatedAt: tsOld}
	entryB := store.PlaybackProgress{SongID: "netease:program:500:1", PositionMS: 222_000, DurationMS: 600_000, UpdatedAt: tsOld}
	entryNew := store.PlaybackProgress{SongID: "netease:program:500:1", PositionMS: 333_000, DurationMS: 600_000, UpdatedAt: tsNew}

	// 同时间戳 tie-break 必须满足交换律、逐字节一致。
	ab, n1, err := mergeAndEncodePlaybackProgress([]store.PlaybackProgress{entryA}, []store.PlaybackProgress{entryB})
	if err != nil || n1 != 1 {
		t.Fatalf("merge(A,B): n=%d err=%v", n1, err)
	}
	ba, n2, err := mergeAndEncodePlaybackProgress([]store.PlaybackProgress{entryB}, []store.PlaybackProgress{entryA})
	if err != nil || n2 != 1 {
		t.Fatalf("merge(B,A): n=%d err=%v", n2, err)
	}
	if !bytes.Equal(ab, ba) {
		t.Fatalf("equal-timestamp tie-break is not commutative:\nAB=%s\nBA=%s", ab, ba)
	}

	// 较新时间戳永远胜出。
	newerWin, _, err := mergeAndEncodePlaybackProgress([]store.PlaybackProgress{entryA}, []store.PlaybackProgress{entryNew})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parsePlaybackProgressJSONL(newerWin)
	if err != nil || len(parsed) != 1 || parsed[0].PositionMS != 333_000 {
		t.Fatalf("newer entry should win LWW: %+v err=%v", parsed, err)
	}

	// KeepLocal 首次加入：保留更新的本地记录，同时导入远端独有记录。
	repo := filepath.Join(t.TempDir(), "repo")
	remoteStore := openTestStore(t)
	if err := remoteStore.BatchUpsertPlaybackProgress([]store.PlaybackProgress{
		entryA,
		{SongID: "netease:program:501:1", PositionMS: 88_000, DurationMS: 500_000, UpdatedAt: tsOld},
	}); err != nil {
		t.Fatal(err)
	}
	remoteSnap, err := BuildSnapshot(SnapshotInput{Store: remoteStore, Now: time.UnixMilli(tsOld)})
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(repo, remoteSnap); err != nil {
		t.Fatal(err)
	}

	localStore := openTestStore(t)
	if err := localStore.BatchUpsertPlaybackProgress([]store.PlaybackProgress{entryNew}); err != nil {
		t.Fatal(err)
	}
	imp, err := ImportSnapshot(ImportInput{Store: localStore, Dir: repo, KeepLocal: true, Now: time.UnixMilli(tsNew)})
	if err != nil {
		t.Fatalf("KeepLocal import: %v", err)
	}
	if imp.PlaybackProgress != 1 {
		t.Fatalf("expected only remote-only progress imported (1), got %d", imp.PlaybackProgress)
	}
	got500, ok, err := localStore.GetPlaybackProgress("netease:program:500:1")
	if err != nil || !ok || got500.PositionMS != 333_000 {
		t.Fatalf("KeepLocal should preserve newer local progress: %+v ok=%v err=%v", got500, ok, err)
	}
	got501, ok, err := localStore.GetPlaybackProgress("netease:program:501:1")
	if err != nil || !ok || got501.PositionMS != 88_000 {
		t.Fatalf("KeepLocal should import remote-only progress: %+v ok=%v err=%v", got501, ok, err)
	}

	// 500 活跃 + 500 墓碑独立上限，墓碑时间再新也不挤占活跃槽位。
	var many []store.PlaybackProgress
	for i := 1; i <= 520; i++ {
		many = append(many, store.PlaybackProgress{
			SongID:     fmt.Sprintf("netease:a:%04d:1", i),
			PositionMS: int64(i * 1000),
			DurationMS: 600_000,
			UpdatedAt:  int64(1_000_000 + i),
		})
	}
	for i := 1; i <= 530; i++ {
		many = append(many, store.PlaybackProgress{
			SongID:     fmt.Sprintf("netease:t:%04d:1", i),
			PositionMS: 0,
			DurationMS: 600_000,
			UpdatedAt:  int64(9_000_000 + i),
		})
	}
	merged, err := mergePlaybackProgressLWW(many)
	if err != nil {
		t.Fatal(err)
	}
	activeCnt, tombCnt := 0, 0
	hasOldestActive := false
	hasKeptActive := false
	for _, item := range merged {
		if item.entry.PositionMS > 0 {
			activeCnt++
			if item.entry.SongID == "netease:a:0001:1" {
				hasOldestActive = true
			}
			if item.entry.SongID == "netease:a:0021:1" {
				hasKeptActive = true
			}
		} else {
			tombCnt++
		}
	}
	if activeCnt != maxSyncPlaybackProgressEntries || tombCnt != maxSyncPlaybackProgressEntries {
		t.Fatalf("cap mismatch: active=%d tomb=%d want %d/%d", activeCnt, tombCnt, maxSyncPlaybackProgressEntries, maxSyncPlaybackProgressEntries)
	}
	if hasOldestActive || !hasKeptActive {
		t.Fatalf("unexpected active eviction: oldest=%v kept21=%v", hasOldestActive, hasKeptActive)
	}
}

func TestPlaybackProgressTombstonePropagationNoResurrection(t *testing.T) {
	ctx := context.Background()
	remote := embeddedRemote(t)
	a, b := newTestDevice(t, "A"), newTestDevice(t, "B")
	a.client.opts.Backend, b.client.opts.Backend = BackendGoGit, BackendGoGit

	if _, err := a.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatalf("A Init: %v", err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatalf("B Init: %v", err)
	}

	songID := "netease:program:777:1"
	// Device A listens halfway and syncs.
	if err := a.store.SavePlaybackProgress(songID, 300_000, 900_000); err != nil {
		t.Fatal(err)
	}
	if res, err := a.client.Sync(ctx); err != nil || !res.Pushed {
		t.Fatalf("A push failed: res=%+v err=%v", res, err)
	}

	// Device B pulls -> sees 300s progress.
	if _, err := b.client.Sync(ctx); err != nil {
		t.Fatalf("B pull failed: %v", err)
	}
	gotB, okB, err := b.store.GetPlaybackProgress(songID)
	if err != nil || !okB || gotB.PositionMS != 300_000 {
		t.Fatalf("B should receive A's progress: %+v ok=%v err=%v", gotB, okB, err)
	}

	// Device B finishes the episode (ClearPlaybackProgress -> tombstone) and syncs.
	cleared, err := b.store.ClearPlaybackProgressTracked(songID)
	if err != nil || !cleared {
		t.Fatalf("B clear failed: cleared=%v err=%v", cleared, err)
	}
	if res, err := b.client.Sync(ctx); err != nil || !res.Pushed {
		t.Fatalf("B push tombstone failed: res=%+v err=%v", res, err)
	}

	// Device A pulls -> progress must be cleared (ok=false), and re-syncing must NOT resurrect it!
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A pull tombstone failed: %v", err)
	}
	if _, okA, err := a.store.GetPlaybackProgress(songID); err != nil || okA {
		t.Fatalf("A progress should be cleared after pulling tombstone: ok=%v err=%v", okA, err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A re-sync failed: %v", err)
	}
	if _, err := b.client.Sync(ctx); err != nil {
		t.Fatalf("B re-sync failed: %v", err)
	}
	if _, okA, _ := a.store.GetPlaybackProgress(songID); okA {
		t.Fatal("cleared progress resurrected on A")
	}
	if _, okB, _ := b.store.GetPlaybackProgress(songID); okB {
		t.Fatal("cleared progress resurrected on B")
	}
}

func TestPlaybackProgressTwoDevicesConcurrentAutoMergeAcrossBackends(t *testing.T) {
	ts1 := int64(1700001000000)
	ts2 := int64(1700002000000)
	tsTie := int64(1700003000000)

	for _, backend := range []Backend{BackendCLI, BackendGoGit} {
		t.Run(string(backend), func(t *testing.T) {
			if backend == BackendCLI {
				if _, err := exec.LookPath("git"); err != nil {
					t.Skip("没有 git")
				}
			} else {
				t.Setenv("PATH", t.TempDir())
			}

			ctx := context.Background()
			remote := embeddedRemote(t)
			a, b := newTestDevice(t, "A"), newTestDevice(t, "B")
			a.client.opts.Backend, b.client.opts.Backend = backend, backend

			if _, err := a.client.Init(ctx, remote, "main", true, ""); err != nil {
				t.Fatalf("A Init: %v", err)
			}
			if _, err := b.client.Init(ctx, remote, "main", true, ""); err != nil {
				t.Fatalf("B Init: %v", err)
			}

			// Device A writes progress and pushes.
			if err := a.store.BatchUpsertPlaybackProgress([]store.PlaybackProgress{
				{SongID: "netease:program:onlyA:1", PositionMS: 60_000, DurationMS: 600_000, UpdatedAt: ts1},
				{SongID: "netease:program:shared:1", PositionMS: 100_000, DurationMS: 600_000, UpdatedAt: ts1},
				{SongID: "netease:program:finished:1", PositionMS: 200_000, DurationMS: 600_000, UpdatedAt: ts1},
				{SongID: "netease:program:tie:1", PositionMS: 111_000, DurationMS: 600_000, UpdatedAt: tsTie},
			}); err != nil {
				t.Fatal(err)
			}
			if res, err := a.client.Sync(ctx); err != nil || !res.Pushed {
				t.Fatalf("A push failed: res=%+v err=%v", res, err)
			}

			// Device B concurrently writes conflicting progress.jsonl before pulling A.
			if err := b.store.BatchUpsertPlaybackProgress([]store.PlaybackProgress{
				{SongID: "netease:program:onlyB:1", PositionMS: 75_000, DurationMS: 600_000, UpdatedAt: ts2},
				{SongID: "netease:program:shared:1", PositionMS: 450_000, DurationMS: 600_000, UpdatedAt: ts2},
				{SongID: "netease:program:finished:1", PositionMS: 0, DurationMS: 600_000, UpdatedAt: ts2}, // newer tombstone beats A's active
				{SongID: "netease:program:tie:1", PositionMS: 222_000, DurationMS: 600_000, UpdatedAt: tsTie},
			}); err != nil {
				t.Fatal(err)
			}

			// B syncs: must auto-merge progress.jsonl without triggering manual conflict.
			resB, err := b.client.Sync(ctx)
			if err != nil {
				t.Fatalf("B sync should auto-merge progress.jsonl without error, got %v", err)
			}
			if !resB.Pushed {
				t.Fatalf("B sync should push merged result: %+v", resB)
			}
			if stB := b.client.Status(); stB.ConflictTx != "" || stB.Conflicts != 0 {
				t.Fatalf("B should have no conflict tx: %+v", stB)
			}

			// A syncs again: both devices converge byte-for-byte.
			if _, err := a.client.Sync(ctx); err != nil {
				t.Fatalf("A second sync failed: %v", err)
			}

			rawA, err := os.ReadFile(filepath.Join(a.client.repoPath(), ProgressFile))
			if err != nil {
				t.Fatal(err)
			}
			rawB, err := os.ReadFile(filepath.Join(b.client.repoPath(), ProgressFile))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(rawA, rawB) {
				t.Fatalf("%s diverged:\nA=%s\nB=%s", ProgressFile, rawA, rawB)
			}

			for _, dev := range []*testDevice{a, b} {
				pA, okA, _ := dev.store.GetPlaybackProgress("netease:program:onlyA:1")
				if !okA || pA.PositionMS != 60_000 {
					t.Fatalf("%s missing onlyA: %+v ok=%v", dev.name, pA, okA)
				}
				pB, okB, _ := dev.store.GetPlaybackProgress("netease:program:onlyB:1")
				if !okB || pB.PositionMS != 75_000 {
					t.Fatalf("%s missing onlyB: %+v ok=%v", dev.name, pB, okB)
				}
				pShared, okS, _ := dev.store.GetPlaybackProgress("netease:program:shared:1")
				if !okS || pShared.PositionMS != 450_000 {
					t.Fatalf("%s expected newer B version for shared: %+v ok=%v", dev.name, pShared, okS)
				}
				if _, okF, _ := dev.store.GetPlaybackProgress("netease:program:finished:1"); okF {
					t.Fatalf("%s finished episode should remain cleared (tombstone won)", dev.name)
				}
			}

			tieA, okA, _ := a.store.GetPlaybackProgress("netease:program:tie:1")
			tieB, okB, _ := b.store.GetPlaybackProgress("netease:program:tie:1")
			if !okA || !okB {
				t.Fatalf("missing tie progress: okA=%v okB=%v", okA, okB)
			}
			ja, _ := json.Marshal(recordFromPlaybackProgress(tieA))
			jb, _ := json.Marshal(recordFromPlaybackProgress(tieB))
			if !bytes.Equal(ja, jb) {
				t.Fatalf("equal-timestamp tie did not converge: A=%s B=%s", ja, jb)
			}
		})
	}
}

func TestInputDigestIgnoresPlaybackProgressMutations(t *testing.T) {
	dev := newTestDevice(t, "A")
	d1, err := dev.client.inputDigest()
	if err != nil {
		t.Fatalf("inputDigest before: %v", err)
	}
	if err := dev.store.SavePlaybackProgress("netease:program:tick:1", 45_000, 900_000); err != nil {
		t.Fatal(err)
	}
	d2, err := dev.client.inputDigest()
	if err != nil {
		t.Fatalf("inputDigest after save: %v", err)
	}
	if d1 != d2 {
		t.Fatalf("inputDigest changed after playback_progress save: %s != %s", d1, d2)
	}
	if err := dev.store.ClearPlaybackProgress("netease:program:tick:1"); err != nil {
		t.Fatal(err)
	}
	d3, err := dev.client.inputDigest()
	if err != nil {
		t.Fatalf("inputDigest after clear: %v", err)
	}
	if d1 != d3 {
		t.Fatalf("inputDigest changed after playback_progress clear: %s != %s", d1, d3)
	}
}

func TestValidateTreeRejectsCorruptedProgressJSONL(t *testing.T) {
	for _, backend := range []Backend{BackendCLI, BackendGoGit} {
		t.Run(string(backend), func(t *testing.T) {
			g := testBackend(t, backend)
			ctx := context.Background()
			validMeta, _ := (Meta{V: MetaVersion, CreatedAt: g.now().Unix()}).Encode()
			if err := g.writeFile(MetaFile, validMeta, true); err != nil {
				t.Fatal(err)
			}

			badCases := map[string]string{
				"invalid_json":      `{not-json` + "\n",
				"missing_song_id":   `{"song_id":"","position_ms":1000,"duration_ms":60000,"updated_at":1700000000000}` + "\n",
				"negative_position": `{"song_id":"netease:program:1:1","position_ms":-1,"duration_ms":60000,"updated_at":1700000000000}` + "\n",
				"negative_duration": `{"song_id":"netease:program:1:1","position_ms":1000,"duration_ms":-5,"updated_at":1700000000000}` + "\n",
				"negative_updated":  `{"song_id":"netease:program:1:1","position_ms":1000,"duration_ms":60000,"updated_at":-1}` + "\n",
			}
			for name, content := range badCases {
				if err := g.writeFile(ProgressFile, []byte(content), true); err != nil {
					t.Fatal(err)
				}
				h, err := g.WriteCommit(ctx, nil, "bad progress "+name, g.now())
				if err != nil {
					t.Fatal(err)
				}
				if err := (&Client{}).validateTree(ctx, g, h, nil); !errors.Is(err, ErrCorruptRepo) {
					t.Fatalf("%s: expected ErrCorruptRepo, got %v", name, err)
				}
			}

			// 合法 progress.jsonl 应通过校验。
			validLine := `{"song_id":"netease:program:1:1","position_ms":60000,"duration_ms":600000,"updated_at":1700000000000}` + "\n"
			if err := g.writeFile(ProgressFile, []byte(validLine), true); err != nil {
				t.Fatal(err)
			}
			h, err := g.WriteCommit(ctx, nil, "valid progress", g.now())
			if err != nil {
				t.Fatal(err)
			}
			if err := (&Client{}).validateTree(ctx, g, h, nil); err != nil {
				t.Fatalf("valid progress.jsonl should pass validateTree: %v", err)
			}
		})
	}
}
