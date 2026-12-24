package sync

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestSyncSongAnnotationsAcrossBackends(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("v2 annotation filenames contain colons, which Windows cannot materialize")
	}
	for _, backend := range []Backend{BackendCLI, BackendGoGit} {
		t.Run(string(backend), func(t *testing.T) {
			if backend == BackendGoGit {
				t.Setenv("PATH", t.TempDir())
			}
			ctx := context.Background()
			remote := embeddedRemote(t)
			a, b := newTestDevice(t, "a"), newTestDevice(t, "b")
			a.client.opts.Backend, b.client.opts.Backend = backend, backend
			playlist, err := a.store.CreatePlaylist("annotations")
			if err != nil {
				t.Fatal(err)
			}
			for _, song := range []store.Song{
				{Source: "bilibili", RemoteID: "BV18GVQ6AExD", BVID: "BV18GVQ6AExD", Page: 1, Title: "A"},
				{Source: "netease", RemoteID: "42", Page: 1, Title: "B"},
			} {
				if err := a.store.AddSongToPlaylist(playlist.ID, song); err != nil {
					t.Fatal(err)
				}
				annotation := store.SongAnnotation{
					SongID:        store.SongID(song.Source, song.RemoteID, song.Page),
					LyricOffsetMS: -500, CompDB: -1.5, ClipStartMS: 1000, ClipEndMS: 2000,
				}
				if err := a.store.SaveAnnotation(annotation); err != nil {
					t.Fatal(err)
				}
			}
			const passphrase = "a sufficiently long passphrase"
			if _, err := a.client.Init(ctx, remote, "main", true, passphrase); err != nil {
				t.Fatalf("initialize annotations: %v", err)
			}
			if _, err := b.client.Init(ctx, remote, "main", true, passphrase); err != nil {
				t.Fatalf("join repository containing annotations: %v", err)
			}
			want, err := a.store.ListAnnotations()
			if err != nil {
				t.Fatal(err)
			}
			got, err := b.store.ListAnnotations()
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("annotations changed on import: got %+v, want %+v, err %v", got, want, err)
			}
			songID := "bilibili:BV18GVQ6AExD:1"
			if err := a.store.SetSongCompDB(songID, 3); err != nil {
				t.Fatal(err)
			}
			if err := b.store.SetSongCompDB(songID, -3); err != nil {
				t.Fatal(err)
			}
			if _, err := a.client.Sync(ctx); err != nil {
				t.Fatalf("push updated annotation: %v", err)
			}
			if _, err := b.client.Sync(ctx); !errors.Is(err, ErrConflict) {
				t.Fatalf("want annotation conflict, got %v", err)
			}
			index, err := b.client.Conflicts()
			if err != nil || len(index.Entities) != 1 {
				t.Fatalf("want one annotation conflict, got %+v, err %v", index, err)
			}
			entity := index.Entities[0]
			if entity.Kind != KindAnnotation || entity.Path != AnnotationPath(songID) {
				t.Fatalf("wrong annotation conflict: %+v", entity)
			}
			if _, err := b.client.Resolve(ctx, index.TxID, map[string]Choice{entity.Entity: KeepRemote}); err != nil {
				t.Fatalf("resolve annotation conflict: %v", err)
			}
			if got, err := b.store.SongCompDB(songID); err != nil || got != 3 {
				t.Fatalf("resolved compensation = %v, err %v", got, err)
			}
			if result, err := b.client.Sync(ctx); err != nil || result.Committed {
				t.Fatalf("repeat sync must be unchanged: %+v, err %v", result, err)
			}
		})
	}
}

func TestCleanRepoPathAnnotationCompatibility(t *testing.T) {
	annotation := "annotations/bilibili:BV18GVQ6AExD:1.json"
	if AnnotationPath("bilibili:BV18GVQ6AExD:1") != annotation {
		t.Fatal("existing v2 annotation filenames must remain stable")
	}
	for _, path := range []string{annotation, "annotations/netease:42:1.json", "annotations/bilibili%3ABV1%3A1.json"} {
		got, err := cleanRepoPath(path)
		if !filepath.IsLocal(filepath.FromSlash(path)) {
			if err == nil {
				t.Fatalf("accepted path unsupported on this platform: %q", path)
			}
			continue
		}
		if err != nil || got != path {
			t.Errorf("valid annotation path %q rejected or changed: %q, %v", path, got, err)
		}
	}
	for _, path := range []string{"", "/etc/passwd", "../secret", "annotations/../secret", `annotations\..\secret`, "C:/secret", "C:secret", ".git/config", ".GIT/config", "annotations/a\x00.json"} {
		if _, err := cleanRepoPath(path); !errors.Is(err, ErrCorruptRepo) {
			t.Errorf("unsafe path %q accepted: %v", path, err)
		}
	}
}

func TestSyncCustomTitleAnnotationsAcrossBackends(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("v2 annotation filenames contain colons, which Windows cannot materialize")
	}
	for _, backend := range []Backend{BackendCLI, BackendGoGit} {
		t.Run(string(backend), func(t *testing.T) {
			if backend == BackendGoGit {
				t.Setenv("PATH", t.TempDir())
			}
			ctx := context.Background()
			remote := embeddedRemote(t)
			a, b := newTestDevice(t, "a"), newTestDevice(t, "b")
			a.client.opts.Backend, b.client.opts.Backend = backend, backend

			playlist, err := a.store.CreatePlaylist("aliases")
			if err != nil {
				t.Fatal(err)
			}
			songAliasOnly := store.Song{Source: "bilibili", RemoteID: "BV1onlyalias", BVID: "BV1onlyalias", Page: 1, Title: "【搬运】原始长标题1"}
			songMixed := store.Song{Source: "netease", RemoteID: "9901", Page: 1, Title: "原始标题2"}
			for _, song := range []store.Song{songAliasOnly, songMixed} {
				if err := a.store.AddSongToPlaylist(playlist.ID, song); err != nil {
					t.Fatal(err)
				}
			}
			idAliasOnly := store.SongID("bilibili", "BV1onlyalias", 1)
			idMixed := store.SongID("netease", "9901", 1)

			if err := a.store.SetCustomTitle(idAliasOnly, "纯粹别名"); err != nil {
				t.Fatal(err)
			}
			if err := a.store.SaveAnnotation(store.SongAnnotation{
				SongID:        idMixed,
				CustomTitle:   "混合别名",
				LyricOffsetMS: -200,
			}); err != nil {
				t.Fatal(err)
			}

			const passphrase = "a sufficiently long passphrase"
			if _, err := a.client.Init(ctx, remote, "main", true, passphrase); err != nil {
				t.Fatalf("init a: %v", err)
			}
			if _, err := b.client.Init(ctx, remote, "main", true, passphrase); err != nil {
				t.Fatalf("init b: %v", err)
			}

			if got := b.store.CustomTitle(idAliasOnly); got != "纯粹别名" {
				t.Fatalf("b 端未导入纯别名注释: got %q", got)
			}
			if got := b.store.CustomTitle(idMixed); got != "混合别名" {
				t.Fatalf("b 端未导入混合别名注释: got %q", got)
			}
			if s, err := b.store.Song(idAliasOnly); err != nil || s.Title != "【搬运】原始长标题1" || s.DisplayTitle() != "纯粹别名" {
				t.Fatalf("b 端歌曲原标题与展示名不符: %+v %v", s, err)
			}

			// 清除纯别名（整条注释消失）+ 清除混合注释中的别名（保留 lyric_offset_ms）并同步到 b。
			if err := a.store.SetCustomTitle(idAliasOnly, ""); err != nil {
				t.Fatal(err)
			}
			if err := a.store.SetCustomTitle(idMixed, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := a.client.Sync(ctx); err != nil {
				t.Fatalf("sync clear from a: %v", err)
			}
			if _, err := b.client.Sync(ctx); err != nil {
				t.Fatalf("sync clear to b: %v", err)
			}

			if got := b.store.CustomTitle(idAliasOnly); got != "" {
				t.Fatalf("纯别名清除未同步到 b: got %q", got)
			}
			if got := b.store.CustomTitle(idMixed); got != "" {
				t.Fatalf("混合注释别名清除未同步到 b: got %q", got)
			}
			if off := b.store.LyricOffset(idMixed, store.BindingAuto); off != -200 {
				t.Fatalf("清除别名不应破坏其他注释字段: offset=%d", off)
			}
		})
	}
}

func TestAnnotationCustomTitleBackwardCompatibility(t *testing.T) {
	// 1. 不含别名的注释导出后，JSON 中不得包含 custom_title 字段。
	st := openTestStore(t)
	songID := "bilibili:BV1compat:1"
	if err := st.SaveAnnotation(store.SongAnnotation{
		SongID:        songID,
		LyricOffsetMS: 250,
		CompDB:        -1.0,
	}); err != nil {
		t.Fatal(err)
	}
	snap, err := BuildSnapshot(SnapshotInput{Store: st})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := snap.Files[AnnotationPath(songID)]
	if !ok {
		t.Fatalf("缺少注释文件 %s", AnnotationPath(songID))
	}
	if bytes.Contains(raw, []byte("custom_title")) {
		t.Fatalf("无别名注释不应写出 custom_title 字段:\n%s", raw)
	}

	// 2. 旧版本注释文件（无 custom_title 字段）可以正常导入，且若目标库原本有别名则被置空。
	dst := openTestStore(t)
	if err := dst.SetCustomTitle(songID, "旧本地别名"); err != nil {
		t.Fatal(err)
	}
	repoDir := t.TempDir()
	annDir := filepath.Join(repoDir, AnnotationsDir)
	if err := os.MkdirAll(annDir, 0o700); err != nil {
		t.Fatal(err)
	}
	legacyJSON := []byte("{\n  \"song_id\": \"bilibili:BV1compat:1\",\n  \"lyric_offset_ms\": 400,\n  \"comp_db\": 1.5\n}\n")
	if err := os.WriteFile(filepath.Join(repoDir, filepath.FromSlash(AnnotationPath(songID))), legacyJSON, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ImportSnapshot(ImportInput{Store: dst, Dir: repoDir})
	if err != nil {
		t.Fatal(err)
	}
	if res.Annotations != 1 || len(res.Warnings) != 0 {
		t.Fatalf("旧注释文件导入异常: %+v", res)
	}
	if off := dst.LyricOffset(songID, store.BindingAuto); off != 400 {
		t.Fatalf("旧注释 lyric_offset_ms 未导入: %d", off)
	}
	if got := dst.CustomTitle(songID); got != "" {
		t.Fatalf("导入不含 custom_title 的旧注释应清除别名，实际 %q", got)
	}
}
