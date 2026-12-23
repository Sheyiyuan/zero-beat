package sync

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func hasWarning(warnings []string, want string) bool {
	for _, w := range warnings {
		if w == want {
			return true
		}
	}
	return false
}

func newDefaultDevice(t *testing.T, backend Backend) *testDevice {
	t.Helper()
	d := newTestDevice(t, "default")
	// Exercise the actual missing-config default, not an explicit false setting.
	_ = os.Remove(d.client.opts.ConfigPath)
	d.client.opts.Backend = backend
	return d
}

func assertCleanDataOnlyResult(t *testing.T, d *testDevice, result Result, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if result.KeyIssue != nil || len(result.Warnings) != 0 || result.Accounts != 0 || len(result.AccountsApplied) != 0 {
		t.Fatalf("data-only sync leaked work/warnings: %+v", result)
	}
	status := d.client.Status()
	if status.SyncAccounts || status.KeyIssue != "" || len(status.Warnings) != 0 || !strings.Contains(status.Summary(), "成功") {
		t.Fatalf("unexpected data-only status: %+v", status)
	}
}

func assertDeprecatedDataOnlyResult(t *testing.T, d *testDevice, result Result, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if result.KeyIssue != nil || result.Accounts != 0 || len(result.AccountsApplied) != 0 {
		t.Fatalf("deprecated account sync leaked work: %+v", result)
	}
	if !hasWarning(result.Warnings, AccountsSyncDeprecatedWarning) {
		t.Fatalf("expected deprecation warning in result: %+v", result.Warnings)
	}
	status := d.client.Status()
	if status.SyncAccounts || status.KeyCached || status.KeyIssue != "" || !strings.Contains(status.Summary(), "成功") {
		t.Fatalf("unexpected status with legacy credentials: %+v", status)
	}
	if !hasWarning(status.Warnings, AccountsSyncDeprecatedWarning) {
		t.Fatalf("expected deprecation warning in status: %+v", status.Warnings)
	}
}

func TestSyncAccountsDeprecatedAndStatus(t *testing.T) {
	d := newDefaultDevice(t, BackendGoGit)
	for _, cfgText := range []string{"", "remote = \"/tmp/remote.git\"\nauto = true\n"} {
		if cfgText != "" {
			if err := os.WriteFile(d.client.opts.ConfigPath, []byte(cfgText), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		cfg, err := LoadConfig(d.client.opts.ConfigPath)
		if err != nil || cfg.SyncAccounts {
			t.Fatalf("must default off: %+v %v", cfg, err)
		}
	}
	issue := ErrKeyMissing.Error()
	if err := SaveState(d.client.statePath(), State{
		LastSyncAt: time.Now().Unix(),
		KeyIssue:   issue,
		CredentialWarnings: []string{
			issue,
			"远端登录态不可解密：bilibili",
			"本地 keymap.toml 无效，已跳过同步",
		},
	}); err != nil {
		t.Fatal(err)
	}
	status := d.client.Status()
	if status.KeyIssue != "" || len(status.Warnings) != 1 || !strings.HasPrefix(status.Warnings[0], "本地 keymap") || !strings.Contains(status.Summary(), "成功") {
		t.Fatalf("stale v0 warnings not filtered: %+v", status)
	}

	// Legacy sync.toml with sync_accounts = true must load without error,
	// report SyncAccounts=false, never report KeyIssue, and surface deprecation warning.
	legacyCfg := "remote = \"/tmp/remote.git\"\nbranch = \"main\"\nauto = true\nsync_accounts = true\n"
	if err := os.WriteFile(d.client.opts.ConfigPath, []byte(legacyCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	status = d.client.Status()
	if status.SyncAccounts || status.KeyIssue != "" || !strings.Contains(status.Summary(), "成功") {
		t.Fatalf("legacy sync_accounts=true must stay disabled in v1: %+v", status)
	}
	if !hasWarning(status.Warnings, AccountsSyncDeprecatedWarning) {
		t.Fatalf("legacy sync_accounts=true must show deprecation warning: %+v", status.Warnings)
	}

	// Enabling account sync or rotating passphrase must fail with ErrAccountsSyncDeprecated.
	if err := d.client.SetSyncAccounts(true); !errors.Is(err, ErrAccountsSyncDeprecated) {
		t.Fatalf("SetSyncAccounts(true) must return ErrAccountsSyncDeprecated, got %v", err)
	}
	if _, err := d.client.SetPassphrase(context.Background(), testPassphrase()); !errors.Is(err, ErrAccountsSyncDeprecated) {
		t.Fatalf("SetPassphrase must return ErrAccountsSyncDeprecated, got %v", err)
	}

	// Disabling clears the legacy flag in sync.toml.
	if err := d.client.SetSyncAccounts(false); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(d.client.opts.ConfigPath)
	if err != nil || cfg.SyncAccounts || !cfg.Auto {
		t.Fatalf("SetSyncAccounts(false) did not persist cleanly: %+v %v", cfg, err)
	}
}

func TestDataOnlyInitJoinWithoutPassphrase(t *testing.T) {
	for _, backend := range []Backend{BackendCLI, BackendGoGit} {
		t.Run(string(backend), func(t *testing.T) {
			ctx := context.Background()
			remote := embeddedRemote(t)
			a, b := newDefaultDevice(t, backend), newDefaultDevice(t, backend)
			pl, err := a.store.CreatePlaylist("default off")
			if err != nil {
				t.Fatal(err)
			}
			if err := a.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"local-a"}`), 100); err != nil {
				t.Fatal(err)
			}
			out, err := a.client.Init(ctx, remote, "main", true, "")
			assertCleanDataOnlyResult(t, a, out.Synced, err)
			if fileExists(a.client.opts.KeyPath) {
				t.Fatal("v1 init must not create sync-key")
			}
			meta, err := LoadMetaFile(a.client.repoPath())
			if err != nil || meta.V != 3 || meta.KeyVersion != 0 {
				t.Fatalf("invalid keyless meta: %+v %v", meta, err)
			}
			if fileExists(filepath.Join(a.client.repoPath(), AccountPath("bilibili"))) {
				t.Fatal("v1 init exported local credentials")
			}

			out, err = b.client.Init(ctx, remote, "main", true, "")
			assertCleanDataOnlyResult(t, b, out.Synced, err)
			if !out.Joined {
				t.Fatal("expected join")
			}
			if _, err := b.store.Playlist(pl.ID); err != nil {
				t.Fatal(err)
			}
			if _, _, err := b.store.LoadAccountAt("bilibili"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("v1 join must not import credentials: %v", err)
			}
			res, err := b.client.Sync(ctx)
			assertCleanDataOnlyResult(t, b, res, err)
			if res.Committed {
				t.Fatal("unchanged data-only sync should not commit")
			}

			// Passing a passphrase in v1 must still succeed without creating keys or exporting accounts,
			// while explicitly warning that account sync is deprecated.
			out, err = b.client.Init(ctx, remote, "main", true, testPassphrase())
			assertDeprecatedDataOnlyResult(t, b, out.Synced, err)
			if fileExists(b.client.opts.KeyPath) {
				t.Fatal("v1 init with passphrase must not create sync-key")
			}
			if fileExists(filepath.Join(b.client.repoPath(), AccountPath("bilibili"))) {
				t.Fatal("v1 init with passphrase must not write accounts/*.age")
			}
		})
	}
}

// seedLegacyV0Remote constructs a realistic v0 repository (either meta.v=2 or encrypted meta.v=3)
// with encrypted accounts/*.age, local & mixin playlists, annotations, and keymap.toml.
func seedLegacyV0Remote(t *testing.T, ctx context.Context, backend Backend, metaV int) (remote string, metaBytes []byte, ciphers map[string][]byte, localID, mixID string) {
	t.Helper()
	remote = embeddedRemote(t)
	now := time.Unix(1761980000, 0)

	st := openTestStore(t)
	local, err := st.CreatePlaylist("旧版歌单")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(local.ID, store.Song{
		Source: "bilibili", RemoteID: "BV1legacy", BVID: "BV1legacy", Page: 1, Title: "旧曲目", Duration: 180,
	}); err != nil {
		t.Fatal(err)
	}
	mix, err := st.CreateMixin("旧版混合", []string{local.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddSongToPlaylist(mix.ID, store.Song{
		Source: "netease", RemoteID: "999", Page: 1, Title: "混合曲目", Duration: 200,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAnnotation(store.SongAnnotation{
		SongID:        "bilibili:BV1legacy:1",
		LyricOffsetMS: -300,
		CompDB:        -1.0,
	}); err != nil {
		t.Fatal(err)
	}

	keymapPath := filepath.Join(t.TempDir(), "keymap.toml")
	if err := os.WriteFile(keymapPath, []byte("[keys]\nquit = [\"Q\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	snap, err := BuildSnapshot(SnapshotInput{Store: st, KeymapPath: keymapPath, Now: now})
	if err != nil {
		t.Fatal(err)
	}

	meta, key, err := NewMeta(testPassphrase(), now)
	if err != nil {
		t.Fatal(err)
	}
	meta.V = metaV
	metaBytes, err = meta.Encode()
	if err != nil {
		t.Fatal(err)
	}

	ciphers = map[string][]byte{}
	for source, session := range map[string]map[string]string{
		"bilibili": {"SESSDATA": "v0-bili-secret"},
		"netease":  {"MUSIC_U": "v0-netease-secret"},
	} {
		sealed, err := EncryptCredential(key.Key, source, key.KeyVersion, Credential{
			Source:    source,
			UpdatedAt: now.Unix(),
			Device:    "v0-dev",
			Session:   session,
		})
		if err != nil {
			t.Fatal(err)
		}
		ciphers[AccountPath(source)] = sealed
	}

	seedDir := filepath.Join(t.TempDir(), "seed-repo")
	g := NewGit(seedDir, remote, "main")
	g.Backend = backend
	if backend == BackendGoGit {
		g.repositoryBackend = &goGit{dir: g.Dir, remote: remote, branch: "main"}
	}
	if err := g.EnsureRepo(ctx); err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(seedDir, snap); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(filepath.Join(seedDir, MetaFile), metaBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	for rel, raw := range ciphers {
		if err := writeFileAtomic(filepath.Join(seedDir, filepath.FromSlash(rel)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := g.CommitAll(ctx, "seed legacy v0 repo"); err != nil {
		t.Fatal(err)
	}
	if err := g.Push(ctx); err != nil {
		t.Fatal(err)
	}
	return remote, metaBytes, ciphers, local.ID, mix.ID
}

func TestLegacyV2AndEncryptedV3ReposPreserveCiphertext(t *testing.T) {
	for _, metaV := range []int{2, 3} {
		for _, backend := range []Backend{BackendCLI, BackendGoGit} {
			name := "v" + string(rune('0'+metaV)) + "_" + string(backend)
			t.Run(name, func(t *testing.T) {
				ctx := context.Background()
				remote, metaBytes, ciphers, localID, mixID := seedLegacyV0Remote(t, ctx, backend, metaV)

				dev := newDefaultDevice(t, backend)
				// Simulate a v0->v1 upgraded device: legacy sync_accounts=true in sync.toml,
				// corrupt/missing sync-key, no passphrase, and its own local account.
				if err := SaveConfig(dev.client.opts.ConfigPath, Config{
					Remote:       remote,
					Branch:       "main",
					Auto:         true,
					SyncAccounts: true,
				}); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dev.client.opts.KeyPath, []byte("corrupt v0 key"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := dev.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"local-v1"}`), 50); err != nil {
					t.Fatal(err)
				}

				// 1. Pull/Join without passphrase succeeds and imports playlists/mixin/annotations/keymap.
				out, err := dev.client.Init(ctx, remote, "main", true, "")
				assertDeprecatedDataOnlyResult(t, dev, out.Synced, err)
				if !out.Joined {
					t.Fatal("expected to join existing legacy repo")
				}
				pl, err := dev.store.PlaylistSnapshot(localID)
				if err != nil || pl.Title != "旧版歌单" || len(pl.Songs) != 1 {
					t.Fatalf("local playlist not imported: %+v err=%v", pl, err)
				}
				mix, err := dev.store.PlaylistSnapshot(mixID)
				if err != nil || mix.Title != "旧版混合" || len(mix.Refs) != 1 || len(mix.Songs) != 1 {
					t.Fatalf("mixin playlist not imported: %+v err=%v", mix, err)
				}
				ann, err := dev.store.ListAnnotations()
				if err != nil || len(ann) != 1 || ann[0].LyricOffsetMS != -300 {
					t.Fatalf("annotation not imported: %+v err=%v", ann, err)
				}
				km, err := os.ReadFile(dev.client.opts.KeymapPath)
				if err != nil || !strings.Contains(string(km), `"Q"`) {
					t.Fatalf("keymap not imported: %q err=%v", km, err)
				}
				// Local SQLite accounts must remain untouched.
				payload, updated, err := dev.store.LoadAccountAt("bilibili")
				if err != nil || string(payload) != `{"SESSDATA":"local-v1"}` || updated != 50 {
					t.Fatalf("local account modified during pull: %s %d err=%v", payload, updated, err)
				}
				if _, _, err := dev.store.LoadAccountAt("netease"); !errors.Is(err, store.ErrNotFound) {
					t.Fatalf("remote netease credential should not be imported: %v", err)
				}

				// 2. Push changes to playlists, annotations, and keymap while also saving a local account.
				if err := dev.store.RenamePlaylist(localID, "v1 更新歌单"); err != nil {
					t.Fatal(err)
				}
				if err := dev.store.SaveAnnotation(store.SongAnnotation{
					SongID:        "bilibili:BV1legacy:1",
					LyricOffsetMS: 450,
					CompDB:        -2.0,
				}); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(dev.client.opts.KeymapPath, []byte("[keys]\nquit = [\"Z\"]\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := dev.store.SaveAccountAt("netease", []byte(`{"MUSIC_U":"local-v1-netease"}`), 999); err != nil {
					t.Fatal(err)
				}

				res, err := dev.client.Sync(ctx)
				assertDeprecatedDataOnlyResult(t, dev, res, err)
				if !res.Committed || !res.Pushed {
					t.Fatalf("expected v1 changes to commit and push: %+v", res)
				}

				// 3. Verify remote repo via a second fresh v1 device and raw git tree inspection.
				peer := newDefaultDevice(t, backend)
				peerOut, err := peer.client.Init(ctx, remote, "main", true, "")
				assertDeprecatedDataOnlyResult(t, peer, peerOut.Synced, err)
				gotPl, err := peer.store.Playlist(localID)
				if err != nil || gotPl.Title != "v1 更新歌单" {
					t.Fatalf("peer did not receive updated playlist: %+v err=%v", gotPl, err)
				}
				gotAnn, err := peer.store.ListAnnotations()
				if err != nil || len(gotAnn) != 1 || gotAnn[0].LyricOffsetMS != 450 {
					t.Fatalf("peer did not receive updated annotation: %+v err=%v", gotAnn, err)
				}
				gotKm, err := os.ReadFile(peer.client.opts.KeymapPath)
				if err != nil || !strings.Contains(string(gotKm), `"Z"`) {
					t.Fatalf("peer did not receive updated keymap: %q err=%v", gotKm, err)
				}

				// Byte-for-byte preservation check on meta.json and every legacy accounts/*.age file.
				for _, repoDir := range []string{dev.client.repoPath(), peer.client.repoPath()} {
					gotMeta, err := os.ReadFile(filepath.Join(repoDir, MetaFile))
					if err != nil || !bytes.Equal(gotMeta, metaBytes) {
						t.Fatalf("meta.json was altered in %s: err=%v", repoDir, err)
					}
					for rel, want := range ciphers {
						got, err := os.ReadFile(filepath.Join(repoDir, filepath.FromSlash(rel)))
						if err != nil || !bytes.Equal(got, want) {
							t.Fatalf("legacy ciphertext %s was altered or deleted in %s: err=%v", rel, repoDir, err)
						}
					}
				}

				// 4. Reusing managed clone against a fresh empty remote preserves legacy meta.json and ciphertext.
				out, err = dev.client.Init(ctx, embeddedRemote(t), "main", true, "")
				assertDeprecatedDataOnlyResult(t, dev, out.Synced, err)
				gotMeta, err := os.ReadFile(filepath.Join(dev.client.repoPath(), MetaFile))
				if err != nil || !bytes.Equal(gotMeta, metaBytes) {
					t.Fatalf("re-init against empty remote altered legacy meta.json: err=%v", err)
				}
				for rel, want := range ciphers {
					got, err := os.ReadFile(filepath.Join(dev.client.repoPath(), filepath.FromSlash(rel)))
					if err != nil || !bytes.Equal(got, want) {
						t.Fatalf("re-init against empty remote altered %s: err=%v", rel, err)
					}
				}
			})
		}
	}
}

func TestKeylessMetaValidation(t *testing.T) {
	valid := Meta{V: 3, CreatedAt: time.Now().Unix()}
	data, _ := valid.Encode()
	if _, err := DecodeMeta(data); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Meta){
		func(m *Meta) { m.V = 2 },
		func(m *Meta) { m.KeyVersion = -1 },
		func(m *Meta) { m.Salt = "unexpected" },
		func(m *Meta) { m.KDF = DefaultKDF() },
		func(m *Meta) { m.CreatedAt = 0 },
	} {
		bad := valid
		mutate(&bad)
		data, _ := bad.Encode()
		if _, err := DecodeMeta(data); err == nil {
			t.Fatalf("accepted malformed meta: %+v", bad)
		}
	}
}
