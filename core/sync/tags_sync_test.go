package sync

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func syncBoolPtr(v bool) *bool { return &v }

func findTwoSongIDsInSameShard(t *testing.T) (string, string, string) {
	t.Helper()
	seen := make(map[string]string, 16)
	for i := 1; i <= 100; i++ {
		id := fmt.Sprintf("netease:%d:1", 10000+i)
		shard := TagShard(id)
		if first, ok := seen[shard]; ok {
			return first, id, shard
		}
		seen[shard] = id
	}
	t.Fatal("failed to find two song IDs in the same shard")
	return "", "", ""
}

func TestTrackTagsSnapshotRoundTripLocalExclusionAndFormat(t *testing.T) {
	src := openTestStore(t)
	s1, err := src.UpsertSong(store.Song{Source: "netease", RemoteID: "1001", Page: 1, Title: "晴天"})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := src.UpsertSong(store.Song{Source: "bilibili", RemoteID: "BV1tags01", BVID: "BV1tags01", Page: 1, Title: "钢琴曲"})
	if err != nil {
		t.Fatal(err)
	}
	sLocal, err := src.UpsertSong(store.Song{Source: "local", RemoteID: "m:secret", Page: 1, Title: "本机无损"})
	if err != nil {
		t.Fatal(err)
	}
	if err := src.SaveAnnotation(store.SongAnnotation{SongID: s1.ID, CustomTitle: "晴天别名", LyricOffsetMS: -100}); err != nil {
		t.Fatal(err)
	}

	ts1 := time.Unix(1700000100, 0)
	ts2 := time.Unix(1700000200, 0)
	if err := src.BatchSetTrackTags([]store.TrackTags{
		{SongID: s1.ID, Tags: []string{" 青春 ", "怀旧", "青春"}, Summary: "校园记忆", Instrumental: syncBoolPtr(false), Energy: "medium", UpdatedAt: ts1},
		{SongID: s2.ID, Tags: []string{"专注", "钢琴"}, Summary: "纯音乐", Instrumental: syncBoolPtr(true), Energy: "low", UpdatedAt: ts2},
		{SongID: sLocal.ID, Tags: []string{"本地私藏"}, Summary: "不应同步", Instrumental: syncBoolPtr(true), Energy: "low", UpdatedAt: ts2},
		{SongID: "local:orphan:1", Tags: []string{"孤儿"}, UpdatedAt: ts2},
	}); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildSnapshot(SnapshotInput{Store: src, Now: ts2})
	if err != nil {
		t.Fatalf("BuildSnapshot: %v", err)
	}
	if snap.TrackTags != 2 {
		t.Fatalf("snap.TrackTags = %d, want 2", snap.TrackTags)
	}

	// Verify shard paths are strictly tags/<0-f>.jsonl (Windows-safe, no colons) and empty shards are omitted.
	tagFiles := 0
	for path, data := range snap.Files {
		if strings.HasPrefix(path, TagsDir+"/") {
			tagFiles++
			if tagShardFromPath(path) == "" || strings.Contains(path, ":") {
				t.Fatalf("invalid tag shard path: %q", path)
			}
			if bytes.Contains(data, []byte("local:")) {
				t.Fatalf("local song leaked into %s:\n%s", path, data)
			}
		}
	}
	if tagFiles == 0 || tagFiles > 2 {
		t.Fatalf("expected 1 or 2 non-empty shard files, got %d", tagFiles)
	}

	// Verify annotations/*.json remains strictly untouched (no tags fields).
	annRaw, ok := snap.Files[AnnotationPath(s1.ID)]
	if !ok {
		t.Fatalf("missing annotation for %s", s1.ID)
	}
	var ann AnnotationFile
	if err := decodeJSONStrict(annRaw, &ann); err != nil {
		t.Fatalf("annotation strict decode failed: %v", err)
	}
	if bytes.Contains(annRaw, []byte("summary")) || bytes.Contains(annRaw, []byte("energy")) {
		t.Fatalf("annotation schema polluted with tag fields:\n%s", annRaw)
	}

	// Verify deterministic re-export.
	repo := filepath.Join(t.TempDir(), "repo")
	if err := WriteSnapshot(repo, snap); err != nil {
		t.Fatalf("WriteSnapshot: %v", err)
	}
	snap2, err := BuildSnapshot(SnapshotInput{Store: src, ExistingDir: repo, Now: ts2})
	if err != nil {
		t.Fatalf("second BuildSnapshot: %v", err)
	}
	for path, want := range snap.Files {
		if !bytes.Equal(snap2.Files[path], want) {
			t.Fatalf("non-deterministic snapshot for %s", path)
		}
	}

	// Inject a malicious local: entry into a shard file and ensure import skips it.
	shard0 := TagShardPath("0")
	injected := append([]byte(nil), snap.Files[shard0]...)
	injected = append(injected, []byte(`{"song_id":"local:injected:1","tags":["bad"],"summary":"skip","energy":"low","updated_at":1700000999}`+"\n")...)
	writeRepoFile(t, repo, shard0, injected)

	// Import into fresh store.
	dst := openTestStore(t)
	imp, err := ImportSnapshot(ImportInput{Store: dst, Dir: repo, Now: ts2})
	if err != nil {
		t.Fatalf("ImportSnapshot: %v", err)
	}
	if imp.TrackTags != 2 {
		t.Fatalf("imp.TrackTags = %d, want 2 (warnings=%v)", imp.TrackTags, imp.Warnings)
	}
	got1, ok1, err := dst.GetTrackTags(s1.ID)
	if err != nil || !ok1 || !slices.Equal(got1.Tags, []string{"青春", "怀旧"}) || got1.Summary != "校园记忆" ||
		got1.Instrumental == nil || *got1.Instrumental != false || got1.Energy != "medium" || got1.UpdatedAt.Unix() != ts1.Unix() {
		t.Fatalf("imported s1 tags mismatch: %+v ok=%v err=%v", got1, ok1, err)
	}
	got2, ok2, err := dst.GetTrackTags(s2.ID)
	if err != nil || !ok2 || got2.Instrumental == nil || !*got2.Instrumental || got2.UpdatedAt.Unix() != ts2.Unix() {
		t.Fatalf("imported s2 tags mismatch: %+v ok=%v err=%v", got2, ok2, err)
	}
	if _, okLocal, _ := dst.GetTrackTags("local:injected:1"); okLocal {
		t.Fatal("local: song tag should never be imported")
	}

	// Re-importing the exact same snapshot should be a zero-write no-op.
	imp2, err := ImportSnapshot(ImportInput{Store: dst, Dir: repo, Now: ts2})
	if err != nil || imp2.TrackTags != 0 {
		t.Fatalf("repeat import should apply 0 rows: %+v err=%v", imp2, err)
	}
}

func TestTrackTagsLWWAndKeepLocalJoin(t *testing.T) {
	tsOld := time.Unix(1700000100, 0)
	tsNew := time.Unix(1700000500, 0)

	entryA := store.TrackTags{SongID: "netease:500:1", Tags: []string{"深夜"}, Summary: "版本A", Instrumental: syncBoolPtr(false), Energy: "low", UpdatedAt: tsOld}
	entryB := store.TrackTags{SongID: "netease:500:1", Tags: []string{"清晨"}, Summary: "版本B", Instrumental: syncBoolPtr(true), Energy: "high", UpdatedAt: tsOld}
	entryNew := store.TrackTags{SongID: "netease:500:1", Tags: []string{"最新"}, Summary: "新版本", Instrumental: syncBoolPtr(false), Energy: "medium", UpdatedAt: tsNew}

	// Equal timestamp tie-break must be commutative and byte-identical.
	ab, n1, err := mergeAndEncodeTrackTags([]store.TrackTags{entryA}, []store.TrackTags{entryB})
	if err != nil || n1 != 1 {
		t.Fatalf("merge(A,B): n=%d err=%v", n1, err)
	}
	ba, n2, err := mergeAndEncodeTrackTags([]store.TrackTags{entryB}, []store.TrackTags{entryA})
	if err != nil || n2 != 1 {
		t.Fatalf("merge(B,A): n=%d err=%v", n2, err)
	}
	if !bytes.Equal(ab, ba) {
		t.Fatalf("equal-timestamp tie-break is not commutative:\nAB=%s\nBA=%s", ab, ba)
	}

	// Newer timestamp always wins.
	newerWin, _, err := mergeAndEncodeTrackTags([]store.TrackTags{entryA}, []store.TrackTags{entryNew})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseTrackTagsJSONL(newerWin)
	if err != nil || len(parsed) != 1 || parsed[0].Summary != "新版本" {
		t.Fatalf("newer entry should win LWW: %+v err=%v", parsed, err)
	}

	// KeepLocal join preserves newer local rows and imports remote-only rows.
	repo := filepath.Join(t.TempDir(), "repo")
	remoteStore := openTestStore(t)
	if err := remoteStore.BatchSetTrackTags([]store.TrackTags{
		entryA,
		{SongID: "netease:501:1", Tags: []string{"远端独有"}, Summary: "远端摘要", Energy: "low", UpdatedAt: tsOld},
	}); err != nil {
		t.Fatal(err)
	}
	remoteSnap, err := BuildSnapshot(SnapshotInput{Store: remoteStore, Now: tsOld})
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(repo, remoteSnap); err != nil {
		t.Fatal(err)
	}

	localStore := openTestStore(t)
	if err := localStore.SetTrackTags(entryNew); err != nil {
		t.Fatal(err)
	}
	imp, err := ImportSnapshot(ImportInput{Store: localStore, Dir: repo, KeepLocal: true, Now: tsNew})
	if err != nil {
		t.Fatalf("KeepLocal import: %v", err)
	}
	if imp.TrackTags != 1 {
		t.Fatalf("expected only remote-only tag imported (1), got %d", imp.TrackTags)
	}
	got500, ok, err := localStore.GetTrackTags("netease:500:1")
	if err != nil || !ok || got500.Summary != "新版本" {
		t.Fatalf("KeepLocal should preserve newer local tag: %+v ok=%v err=%v", got500, ok, err)
	}
	got501, ok, err := localStore.GetTrackTags("netease:501:1")
	if err != nil || !ok || got501.Summary != "远端摘要" {
		t.Fatalf("KeepLocal should import remote-only tag: %+v ok=%v err=%v", got501, ok, err)
	}

	// Subsequent BuildSnapshot with ExistingDir merges both without dropping either.
	mergedSnap, err := BuildSnapshot(SnapshotInput{Store: localStore, ExistingDir: repo, Now: tsNew})
	if err != nil {
		t.Fatal(err)
	}
	if mergedSnap.TrackTags != 2 {
		t.Fatalf("expected 2 merged tags in snapshot, got %d", mergedSnap.TrackTags)
	}
}

func TestTrackTagsTwoDevicesConcurrentAutoMergeAcrossBackends(t *testing.T) {
	songSame1, songSame2, sharedShard := findTwoSongIDsInSameShard(t)
	ts1 := time.Unix(1700001000, 0)
	ts2 := time.Unix(1700002000, 0)
	tsTie := time.Unix(1700003000, 0)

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

			// Verify meta.json version remains MetaVersion (not bumped).
			meta, err := LoadMetaFile(a.client.repoPath())
			if err != nil || meta.V != MetaVersion {
				t.Fatalf("unexpected meta.json after init: %+v err=%v", meta, err)
			}

			// Device A tags songSame1 (and sets older tag on songSame2 + tie song).
			if err := a.store.BatchSetTrackTags([]store.TrackTags{
				{SongID: songSame1, Tags: []string{"设备A"}, Summary: "A独有", Instrumental: syncBoolPtr(false), Energy: "low", UpdatedAt: ts1},
				{SongID: songSame2, Tags: []string{"旧版本"}, Summary: "A旧版", Instrumental: syncBoolPtr(false), Energy: "low", UpdatedAt: ts1},
				{SongID: "netease:tie:1", Tags: []string{"并列A"}, Summary: "同时间戳A", Energy: "low", UpdatedAt: tsTie},
			}); err != nil {
				t.Fatal(err)
			}
			if res, err := a.client.Sync(ctx); err != nil || !res.Pushed {
				t.Fatalf("A push failed: res=%+v err=%v", res, err)
			}

			// Device B concurrently modifies the SAME shard (newer songSame2 + tie song with same timestamp).
			if err := b.store.BatchSetTrackTags([]store.TrackTags{
				{SongID: songSame2, Tags: []string{"新版本"}, Summary: "B新版", Instrumental: syncBoolPtr(true), Energy: "high", UpdatedAt: ts2},
				{SongID: "netease:tie:1", Tags: []string{"并列B"}, Summary: "同时间戳B", Energy: "medium", UpdatedAt: tsTie},
			}); err != nil {
				t.Fatal(err)
			}

			// B syncs: must auto-merge tags/<sharedShard>.jsonl without triggering manual conflict!
			resB, err := b.client.Sync(ctx)
			if err != nil {
				t.Fatalf("B sync should auto-merge tags conflict without error, got %v", err)
			}
			if !resB.Pushed {
				t.Fatalf("B sync should push merged result: %+v", resB)
			}
			if stB := b.client.Status(); stB.ConflictTx != "" || stB.Conflicts != 0 {
				t.Fatalf("B should have no conflict tx: %+v", stB)
			}

			// A syncs again: both devices must converge identically.
			if _, err := a.client.Sync(ctx); err != nil {
				t.Fatalf("A second sync failed: %v", err)
			}

			// Verify shard file bytes are identical on both devices.
			shardPath := filepath.FromSlash(TagShardPath(sharedShard))
			rawA, err := os.ReadFile(filepath.Join(a.client.repoPath(), shardPath))
			if err != nil {
				t.Fatal(err)
			}
			rawB, err := os.ReadFile(filepath.Join(b.client.repoPath(), shardPath))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(rawA, rawB) {
				t.Fatalf("shared shard diverged:\nA=%s\nB=%s", rawA, rawB)
			}

			// Verify SQLite state matches on both devices.
			for _, dev := range []*testDevice{a, b} {
				g1, ok1, _ := dev.store.GetTrackTags(songSame1)
				if !ok1 || g1.Summary != "A独有" {
					t.Fatalf("%s missing songSame1: %+v ok=%v", dev.name, g1, ok1)
				}
				g2, ok2, _ := dev.store.GetTrackTags(songSame2)
				if !ok2 || g2.Summary != "B新版" || g2.Instrumental == nil || !*g2.Instrumental || g2.Energy != "high" {
					t.Fatalf("%s expected newer B version for songSame2: %+v ok=%v", dev.name, g2, ok2)
				}
			}
			tieA, okA, _ := a.store.GetTrackTags("netease:tie:1")
			tieB, okB, _ := b.store.GetTrackTags("netease:tie:1")
			if !okA || !okB {
				t.Fatalf("missing tie song tags: okA=%v okB=%v", okA, okB)
			}
			ja, _ := json.Marshal(recordFromTrackTags(tieA))
			jb, _ := json.Marshal(recordFromTrackTags(tieB))
			if !bytes.Equal(ja, jb) {
				t.Fatalf("equal-timestamp tie song did not converge: A=%s B=%s", ja, jb)
			}

			// Verify meta.json version is still unchanged.
			metaAfter, err := LoadMetaFile(b.client.repoPath())
			if err != nil || metaAfter.V != MetaVersion {
				t.Fatalf("meta.json version unexpectedly changed: %+v err=%v", metaAfter, err)
			}
		})
	}
}
