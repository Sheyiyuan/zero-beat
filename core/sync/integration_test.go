package sync

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/store"
)

type testDevice struct {
	name   string
	dir    string
	store  *store.Store
	client *Client
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		"LC_ALL=C",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newTestDevice(t *testing.T, name string) *testDevice {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "zero-beat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	opts := Options{
		Store:      st,
		Dir:        filepath.Join(dir, "sync"),
		ConfigPath: filepath.Join(dir, "sync.toml"),
		KeyPath:    filepath.Join(dir, "sync-key"),
		TokenPath:  filepath.Join(dir, "sync-token"),
		KeymapPath: filepath.Join(dir, "keymap.toml"),
	}
	client := NewClient(opts)
	return &testDevice{name: name, dir: dir, store: st, client: client}
}

func setupBareRemote(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "remote.git")
	gitRun(t, "", "init", "--bare", "-b", "main", dir)
	return dir
}

func TestSyncTwoDevices(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	pass := "a sufficiently long passphrase"

	local, err := a.store.CreatePlaylist("通勤")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.AddSongToPlaylist(local.ID, store.Song{Source: "bilibili", RemoteID: "BV1", BVID: "BV1", Page: 1, Title: "曲名", Duration: 200}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"aaa"}`), 1761980001); err != nil {
		t.Fatal(err)
	}

	out, err := a.client.Init(ctx, remote, "main", true, pass)
	if err != nil {
		t.Fatalf("A 初始化失败: %v", err)
	}
	if out.Joined {
		t.Fatal("A 应新建仓库而不是加入")
	}
	if !out.Synced.Pushed {
		t.Fatal("A 首次同步应推送成功")
	}

	joined, err := b.client.Init(ctx, remote, "main", true, pass)
	if err != nil {
		t.Fatalf("B 加入失败: %v", err)
	}
	if !joined.Joined {
		t.Fatal("B 应识别为加入已有仓库")
	}
	playlists, err := b.store.ListPlaylists()
	if err != nil {
		t.Fatal(err)
	}
	if len(playlists) != 1 || playlists[0].Title != "通勤" {
		t.Fatalf("B 应导入 A 的歌单，实际 %+v", playlists)
	}
	if _, _, err := b.store.LoadAccountAt("bilibili"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("v1 不应同步登录态，实际 err=%v", err)
	}
	if !hasWarning(out.Synced.Warnings, AccountsSyncDeprecatedWarning) || !hasWarning(joined.Synced.Warnings, AccountsSyncDeprecatedWarning) {
		t.Fatalf("传入口令时应提示登录凭证同步已弃用: a=%v b=%v", out.Synced.Warnings, joined.Synced.Warnings)
	}

	// A 增加曲目后推送，B 拉取。
	if err := a.store.AddSongToPlaylist(local.ID, store.Song{Source: "netease", RemoteID: "42", Page: 1, Title: "第二首", Duration: 100}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A 同步失败: %v", err)
	}
	if _, err := b.client.Sync(ctx); err != nil {
		t.Fatalf("B 同步失败: %v", err)
	}
	snap, err := b.store.PlaylistSnapshot(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Songs) != 2 {
		t.Fatalf("B 应拉到两首歌，实际 %+v", snap.Songs)
	}

	// 无改动重复同步不应产生提交。
	again, err := b.client.Sync(ctx)
	if err != nil {
		t.Fatalf("B 再次同步失败: %v", err)
	}
	if again.Committed {
		t.Fatal("没有改动时不应产生提交")
	}

	// 同一歌单两端都改：进入冲突，按实体选择远程。
	if err := a.store.RenamePlaylist(local.ID, "A 改名"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A 改名同步失败: %v", err)
	}
	if err := b.store.RenamePlaylist(local.ID, "B 改名"); err != nil {
		t.Fatal(err)
	}
	_, err = b.client.Sync(ctx)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("应返回冲突，实际 %v", err)
	}
	index, err := b.client.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Entities) != 1 || index.Entities[0].Entity != "playlist:"+local.ID {
		t.Fatalf("冲突实体不符: %+v", index.Entities)
	}
	choices := map[string]Choice{index.Entities[0].Entity: KeepRemote}
	if _, err := b.client.Resolve(ctx, index.TxID, choices); err != nil {
		t.Fatalf("解决冲突失败: %v", err)
	}
	p, err := b.store.Playlist(local.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Title != "A 改名" {
		t.Fatalf("选择远程后标题应为 A 改名，实际 %q", p.Title)
	}
	if _, err := b.client.Sync(ctx); err != nil {
		t.Fatalf("解决后同步失败: %v", err)
	}
	// A 拉到解决后的结果。
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatalf("A 拉取失败: %v", err)
	}
	if p, _ := a.store.Playlist(local.ID); p.Title != "A 改名" {
		t.Fatalf("A 应保持 A 改名，实际 %q", p.Title)
	}

	// v1 弃用登录凭证同步：SetPassphrase 明确返回弃用错误。
	if _, err := a.client.SetPassphrase(ctx, "a brand new passphrase"); !errors.Is(err, ErrAccountsSyncDeprecated) {
		t.Fatalf("SetPassphrase 应返回 ErrAccountsSyncDeprecated，实际 %v", err)
	}
}

func TestSyncConflictKeepBoth(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	pass := "another sufficiently long passphrase"

	local, _ := a.store.CreatePlaylist("共享")
	if _, err := a.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	// 两端各自加不同的歌，然后同时改名触发冲突。
	if err := a.store.AddSongToPlaylist(local.ID, store.Song{Source: "bilibili", RemoteID: "A1", BVID: "A1", Page: 1, Title: "A 的歌"}); err != nil {
		t.Fatal(err)
	}
	if err := a.store.RenamePlaylist(local.ID, "A 版"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.store.AddSongToPlaylist(local.ID, store.Song{Source: "bilibili", RemoteID: "B1", BVID: "B1", Page: 1, Title: "B 的歌"}); err != nil {
		t.Fatal(err)
	}
	if err := b.store.RenamePlaylist(local.ID, "B 版"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Sync(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("应冲突，实际 %v", err)
	}
	index, err := b.client.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	entity := index.Entities[0]
	if !entity.SupportsBoth() {
		t.Fatalf("歌单冲突应支持保留两者: %+v", entity)
	}
	choices := map[string]Choice{entity.Entity: KeepBoth}
	if _, err := b.client.Resolve(ctx, index.TxID, choices); err != nil {
		t.Fatalf("保留两者失败: %v", err)
	}
	playlists, err := b.store.ListPlaylists()
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, p := range playlists {
		titles = append(titles, p.Title)
	}
	joined := strings.Join(titles, "|")
	if !strings.Contains(joined, "B 版") || !strings.Contains(joined, "A 版（副本）") {
		t.Fatalf("应同时保留本地与远端副本，实际 %v", titles)
	}
}

func TestSyncPushRejectedRetries(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	// 用不可写的本地裸仓库模拟推送失败：应返回分类错误而不是 force push。
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	local, _ := a.store.CreatePlaylist("x")
	_ = local
	if _, err := a.client.Init(ctx, remote, "main", true, "yet another long passphrase"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(remote, 0o500); err != nil {
		t.Skip("无法修改仓库权限")
	}
	t.Cleanup(func() { _ = os.Chmod(remote, 0o700) })
	p, _ := a.store.CreatePlaylist("新歌单")
	_ = p
	_, err := a.client.Sync(ctx)
	if err == nil {
		t.Skip("当前环境仍可写入只读目录，跳过")
	}
	if !errors.Is(err, ErrPushRejected) && !errors.Is(err, ErrAuth) && !errors.Is(err, ErrNetwork) {
		t.Fatalf("推送失败应分类，实际 %v", err)
	}
}

func TestJoinKeepsLocalPlaylists(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	pass := "join keeps local passphrase"

	if _, err := a.store.CreatePlaylist("A 的歌单"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	// B 在启用同步前已经用过一段时间。
	if _, err := b.store.CreatePlaylist("B 的旧歌单"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatalf("B 加入失败: %v", err)
	}
	playlists, err := b.store.ListPlaylists()
	if err != nil {
		t.Fatal(err)
	}
	if len(playlists) != 2 {
		t.Fatalf("加入后应保留本地歌单并导入远端，实际 %+v", playlists)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	playlists, err = a.store.ListPlaylists()
	if err != nil {
		t.Fatal(err)
	}
	if len(playlists) != 2 {
		t.Fatalf("A 应拉到 B 的旧歌单，实际 %+v", playlists)
	}
}

func TestAccountChangesIgnoredInV1(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	if err := a.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"base"}`), 100); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatal(err)
	}
	// 两端各自更新本地登录态，不应互相覆盖也不应进入冲突。
	if err := a.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"from-a"}`), 200); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.store.SaveAccountAt("bilibili", []byte(`{"SESSDATA":"from-b"}`), 300); err != nil {
		t.Fatal(err)
	}
	res, err := b.client.Sync(ctx)
	if err != nil {
		t.Fatalf("本地登录态更新不应中断同步: %v", err)
	}
	if res.KeyIssue != nil || res.Accounts != 0 || len(res.AccountsApplied) != 0 {
		t.Fatalf("v1 不应处理登录态: %+v", res)
	}
	payload, updated, err := b.store.LoadAccountAt("bilibili")
	if err != nil || string(payload) != `{"SESSDATA":"from-b"}` || updated != 300 {
		t.Fatalf("B 本地登录态应保持不变: %s %d err=%v", payload, updated, err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	payload, updated, _ = a.store.LoadAccountAt("bilibili")
	if string(payload) != `{"SESSDATA":"from-a"}` || updated != 200 {
		t.Fatalf("A 本地登录态应保持不变: %s %d", payload, updated)
	}
}

func TestKeymapConflictResolveRemote(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	pass := "keymap conflict passphrase"
	writeKeymap := func(dev *testDevice, key string) {
		t.Helper()
		content := "[keys]\nquit = [\"" + key + "\"]\n"
		if err := os.WriteFile(dev.client.opts.KeymapPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeKeymap(a, "c")
	if _, err := a.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	// B 加入时导入了 A 的键位。
	data, err := os.ReadFile(b.client.opts.KeymapPath)
	if err != nil || !strings.Contains(string(data), `"c"`) {
		t.Fatalf("B 应导入 A 的键位: %q err=%v", data, err)
	}
	writeKeymap(a, "z")
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	writeKeymap(b, "x")
	if _, err := b.client.Sync(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("键位两端都改应冲突，实际 %v", err)
	}
	index, err := b.client.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Entities) != 1 || index.Entities[0].Kind != KindKeymap {
		t.Fatalf("应只有键位冲突: %+v", index.Entities)
	}
	if _, err := b.client.Resolve(ctx, index.TxID, map[string]Choice{index.Entities[0].Entity: KeepRemote}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(b.client.opts.KeymapPath)
	if err != nil || !strings.Contains(string(data), `"z"`) {
		t.Fatalf("选择远程后本地键位应更新: %q err=%v", data, err)
	}
}

func TestResolvePreservesLegacyAccountConflict(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	local, err := a.store.CreatePlaylist("共享")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, ""); err != nil {
		t.Fatal(err)
	}
	// 模拟旧 v0 仓库在两端遗留了冲突的 accounts/bilibili.age 以及歌单冲突。
	remoteCipher := []byte(`{"v":1,"source":"bilibili","key_version":1,"nonce":"r","ciphertext":"remote-v0"}`)
	localCipher := []byte(`{"v":1,"source":"bilibili","key_version":1,"nonce":"l","ciphertext":"local-v0"}`)
	if err := a.store.RenamePlaylist(local.ID, "A 版"); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, a.client.repoPath(), AccountPath("bilibili"), remoteCipher)
	gitRun(t, a.client.repoPath(), "add", AccountPath("bilibili"))
	gitRun(t, a.client.repoPath(), "commit", "-m", "v0 remote account")
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.store.RenamePlaylist(local.ID, "B 版"); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, b.client.repoPath(), AccountPath("bilibili"), localCipher)
	gitRun(t, b.client.repoPath(), "add", AccountPath("bilibili"))
	gitRun(t, b.client.repoPath(), "commit", "-m", "v0 local account")
	if _, err := b.client.Sync(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("歌单冲突应进入冲突页，实际 %v", err)
	}
	index, err := b.client.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Entities) != 1 || index.Entities[0].Kind != KindPlaylist {
		t.Fatalf("旧凭证冲突应自动保留，只剩歌单冲突: %+v", index.Entities)
	}
	res, err := b.client.Resolve(ctx, index.TxID, map[string]Choice{index.Entities[0].Entity: KeepRemote})
	if err != nil {
		t.Fatalf("解决冲突失败: %v", err)
	}
	if !hasWarning(res.Warnings, AccountsSyncDeprecatedWarning) {
		t.Fatalf("解决含旧凭证冲突时应提示已弃用: %+v", res.Warnings)
	}
	if p, _ := b.store.Playlist(local.ID); p.Title != "A 版" {
		t.Fatalf("应保留远端歌单标题，实际 %q", p.Title)
	}
	gotCipher, err := os.ReadFile(filepath.Join(b.client.repoPath(), filepath.FromSlash(AccountPath("bilibili"))))
	if err != nil || string(gotCipher) != string(remoteCipher) {
		t.Fatalf("旧凭证冲突应优先保留远端密文: got=%q err=%v", gotCipher, err)
	}
}

func TestDeleteVersusModifyConflict(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("没有 git")
	}
	ctx := context.Background()
	remote := setupBareRemote(t)
	a := newTestDevice(t, "A")
	b := newTestDevice(t, "B")
	pass := "delete modify passphrase"
	local, err := a.store.CreatePlaylist("会被删除")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Init(ctx, remote, "main", true, pass); err != nil {
		t.Fatal(err)
	}
	// A 删除；B 改名。
	if err := a.store.DeletePlaylist(local.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.client.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.store.RenamePlaylist(local.ID, "B 改过"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.client.Sync(ctx); !errors.Is(err, ErrConflict) {
		t.Fatalf("删除 vs 修改应冲突，实际 %v", err)
	}
	index, err := b.client.Conflicts()
	if err != nil {
		t.Fatal(err)
	}
	if len(index.Entities) != 1 {
		t.Fatalf("应有一项冲突: %+v", index.Entities)
	}
	entity := index.Entities[0]
	if !entity.DeletedRemote || entity.Remote {
		t.Fatalf("远端应为删除状态: %+v", entity)
	}
	if entity.SupportsBoth() {
		t.Fatal("一侧删除时不应提供保留两者")
	}
	if _, err := b.client.Resolve(ctx, index.TxID, map[string]Choice{entity.Entity: KeepRemote}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.store.Playlist(local.ID); err == nil {
		t.Fatal("选择远程删除后本地歌单应被移除")
	}
	archived, _ := filepath.Glob(filepath.Join(b.dir, "sync", "archive", "*", "deleted-playlists", "*.json"))
	if len(archived) != 1 {
		t.Fatalf("删除前应归档本地版本，实际 %v", archived)
	}
}
