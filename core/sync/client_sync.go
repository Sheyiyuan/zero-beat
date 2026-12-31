package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// InitOutcome 描述初始化结果。
type InitOutcome struct {
	Joined    bool // true 表示加入了已有仓库（远端已有 meta.json）
	ReusedKey bool // true 表示空远端复用了本机已有密钥，口令未更改
	Synced    Result
}

// Init 初始化或加入仓库；只有启用登录态同步时才需要口令。
func (c *Client) Init(ctx context.Context, remote, branch string, auto bool, passphrase string) (out InitOutcome, err error) {
	if err := c.acquire(ctx); err != nil {
		return InitOutcome{}, err
	}
	defer c.release()
	defer func() {
		if err != nil {
			state, _ := LoadState(c.statePath())
			cfg, _ := LoadConfig(c.opts.ConfigPath)
			c.recordError(&state, err, cfg)
		}
	}()
	if err := c.configure(remote, branch, auto); err != nil {
		return InitOutcome{}, err
	}

	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return InitOutcome{}, err
	}
	token, err := LoadToken(c.opts.TokenPath)
	if err != nil {
		return InitOutcome{}, err
	}
	g, err := c.prepareGit(ctx, cfg, token)
	if err != nil {
		return InitOutcome{}, err
	}
	if err := g.EnsureRepo(ctx); err != nil {
		return InitOutcome{}, err
	}
	if err := g.Recover(ctx); err != nil {
		return InitOutcome{}, err
	}
	fetchErr := g.Fetch(ctx)
	empty := errors.Is(fetchErr, errEmptyRemote)
	if fetchErr != nil && !empty {
		return InitOutcome{}, fetchErr
	}

	metaData, hasMeta := []byte(nil), false
	if !empty {
		if data, ok, err := g.showFile(ctx, "FETCH_HEAD", MetaFile); err != nil {
			return InitOutcome{}, err
		} else if ok {
			metaData, hasMeta = data, true
		}
	}

	warnDeprecated := strings.TrimSpace(passphrase) != ""
	if hasMeta {
		if _, err := DecodeMeta(metaData); err != nil {
			return InitOutcome{}, err
		}
		result, err := c.syncWithLock(ctx, cfg, nil, g, syncRunOptions{warnAccountsDeprecated: warnDeprecated})
		return InitOutcome{Joined: true, Synced: result}, err
	}

	if !empty {
		files, err := g.LsTree(ctx, "FETCH_HEAD")
		if err != nil {
			return InitOutcome{}, err
		}
		if len(files) > 0 {
			return InitOutcome{}, fmt.Errorf("%w: 远端仓库不是 zero-beat 同步仓库（缺少 meta.json）", ErrCorruptRepo)
		}
	}

	// 远端被清空/更换时，本地克隆可能仍有旧仓库的密文与 meta.json；
	// 仅在缺失时写入无密钥 v3 元数据，已有 meta.json 原样保留。
	metaPath := filepath.Join(c.repoPath(), MetaFile)
	if _, err := LoadMetaFile(c.repoPath()); os.IsNotExist(err) {
		meta := Meta{V: MetaVersion, CreatedAt: c.now().Unix()}
		data, err := meta.Encode()
		if err != nil {
			return InitOutcome{}, err
		}
		if err := writeFileAtomic(metaPath, data, 0o600); err != nil {
			return InitOutcome{}, err
		}
	} else if err != nil {
		return InitOutcome{}, err
	}
	result, err := c.syncWithLock(ctx, cfg, nil, g, syncRunOptions{skipRecover: true, warnAccountsDeprecated: warnDeprecated})
	return InitOutcome{Synced: result}, err
}

// Sync 执行一轮完整同步：取锁、拉取、合并、导入、推送与状态记录。
func (c *Client) Sync(ctx context.Context) (Result, error) {
	if err := c.acquire(ctx); err != nil {
		return Result{}, err
	}
	defer c.release()
	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return Result{}, err
	}
	if cfg.Remote == "" {
		return Result{}, ErrNotConfigured
	}
	key, err := c.loadSyncKey(cfg)
	if err != nil {
		return Result{}, err
	}
	token, err := LoadToken(c.opts.TokenPath)
	if err != nil {
		return Result{}, err
	}
	g, err := c.prepareGit(ctx, cfg, token)
	if err != nil {
		return Result{}, err
	}
	key, err = c.loadSyncKey(cfg)
	if err != nil {
		return Result{}, err
	}

	return c.syncWithLock(ctx, cfg, key, g, syncRunOptions{})
}

// prepareGit 创建受管克隆并配置认证。
func (c *Client) prepareGit(ctx context.Context, cfg Config, token string) (*Git, error) {
	_, selected, err := selectBackend(c.opts.Backend, cfg.Backend)
	if err != nil {
		return nil, err
	}
	if err := ValidateBranch(cfg.Branch); err != nil {
		return nil, err
	}
	if err := ValidateRemote(cfg.Remote); err != nil {
		return nil, err
	}
	state, err := LoadState(c.statePath())
	if err != nil {
		return nil, err
	}
	state.Backend = selected
	if err := SaveState(c.statePath(), state); err != nil {
		return nil, err
	}
	timeout := c.opts.GitTimeout
	if timeout == 0 {
		timeout = 2 * time.Minute
	}
	g := NewGit(c.repoPath(), cfg.Remote, cfg.Branch)
	g.Now = c.opts.Now
	g.Backend = selected
	if selected == BackendGoGit {
		g.repositoryBackend = &goGit{dir: g.Dir, remote: cfg.Remote, branch: cfg.Branch, token: token, sshKey: cfg.SSHKey, knownHosts: cfg.KnownHosts, timeout: timeout}
	} else {
		cli := g.repositoryBackend.(*cliGit)
		cli.Timeout = timeout
		if token != "" {
			askpass := filepath.Join(c.opts.Dir, "askpass.sh")
			if _, err := WriteAskPass(askpass); err != nil {
				return nil, err
			}
			cli.AskPass = askpass
			cli.TokenFile = c.opts.TokenPath
		}
	}
	if err := g.EnsureRepo(ctx); err != nil {
		return nil, err
	}
	if err := c.recoverRotation(ctx, g, cfg.Remote); err != nil {
		return nil, err
	}
	return g, nil
}

// syncRunOptions 控制一轮同步的内部行为。
type syncRunOptions struct {
	maxAttempts int
	// skipRecover 用于空远端初始化：工作区里有刚写入的 meta.json，不能被 Recover 清掉。
	skipRecover bool
	// warnAccountsDeprecated 在调用方仍传入登录态口令等旧参数时输出弃用提示。
	warnAccountsDeprecated bool
}

// syncWithLock 由持锁入口调用，并记录同步结果与错误状态。
func (c *Client) syncWithLock(ctx context.Context, cfg Config, key *KeyState, g *Git, opts syncRunOptions) (Result, error) {
	state, err := LoadState(c.statePath())
	if err != nil {
		return Result{}, err
	}
	state.Backend = g.Backend
	if err := SaveState(c.statePath(), state); err != nil {
		return Result{}, err
	}
	if state.ConflictTx != "" {
		if _, err := LoadConflictIndex(c.opts.Dir, state.ConflictTx); err != nil {
			if os.IsNotExist(err) {
				// 冲突目录被手工删掉：清掉过期状态，继续正常同步。
				state.ConflictTx = ""
				state.MergeHead = ""
				_ = SaveState(c.statePath(), state)
			} else {
				return Result{}, ErrConflict
			}
		} else {
			return Result{}, ErrConflict
		}
	}
	result, err := c.syncLocked(ctx, cfg, key, g, opts)
	if err != nil {
		// syncLocked 可能已经写入冲突事务/密钥状态，重新读取后再记录错误。
		if reloaded, loadErr := LoadState(c.statePath()); loadErr == nil {
			state = reloaded
		}
		c.recordError(&state, err, cfg)
		return result, err
	}
	if reloaded, loadErr := LoadState(c.statePath()); loadErr == nil {
		state = reloaded
	}
	state.LastSyncAt = c.now().Unix()
	state.Backend = g.Backend
	state.LastResult = "ok"
	state.LastError = ""
	state.MergeHead = ""
	state.KeyIssue = ""
	if result.KeyIssue != nil {
		state.KeyIssue = result.KeyIssue.Error()
	}
	state.CredentialWarnings = append([]string(nil), result.Warnings...)
	_ = SaveState(c.statePath(), state)
	return result, nil
}

func (c *Client) recordError(state *State, err error, cfg Config) {
	state.LastError = SanitizeRemote(err.Error())
	state.LastResult = "error"
	state.CredentialWarnings = nil
	_ = SaveState(c.statePath(), *state)
}

// syncLocked 是同步主体；调用方必须已持有进程锁。
func (c *Client) syncLocked(ctx context.Context, cfg Config, key *KeyState, g *Git, opts syncRunOptions) (Result, error) {
	result := Result{}
	state, err := LoadState(c.statePath())
	if err != nil {
		return result, err
	}
	if err := c.recoverTransaction(ctx, g, cfg); err != nil {
		return result, err
	}
	if !opts.skipRecover {
		if err := g.Recover(ctx); err != nil {
			return result, err
		}
	}
	// 推送被拒后重试整轮，绝不做 force push。
	attempts := opts.maxAttempts
	if attempts == 0 {
		attempts = 3
	}
	for attempt := 0; attempt < attempts; attempt++ {
		err := c.round(ctx, g, cfg, &state, key, &result, opts)
		if err == nil {
			return result, nil
		}
		if errors.Is(err, ErrPushRejected) && attempt < attempts-1 {
			continue
		}
		return result, err
	}
	return result, ErrPushRejected
}

func (c *Client) round(ctx context.Context, g *Git, cfg Config, state *State, key *KeyState, result *Result, opts syncRunOptions) error {
	fetchErr := g.Fetch(ctx)
	empty := errors.Is(fetchErr, errEmptyRemote)
	if fetchErr != nil && !empty {
		return fetchErr
	}
	hasRemote := false
	if !empty {
		if _, ok, err := g.RevParse(ctx, "FETCH_HEAD"); err != nil {
			return err
		} else if ok {
			hasRemote = true
		}
	}

	localHead, _, err := g.RevParse(ctx, "HEAD")
	if err != nil {
		return err
	}
	if err = c.validateTree(ctx, g, localHead, key); err != nil {
		return err
	}
	if hasRemote {
		remoteHead, _, err := g.RevParse(ctx, "FETCH_HEAD")
		if err != nil {
			return err
		}
		if err = c.validateTree(ctx, g, remoteHead, key); err != nil {
			return err
		}
	}
	var remoteMeta Meta
	hasMeta := false
	if hasRemote {
		data, ok, err := g.showFile(ctx, "FETCH_HEAD", MetaFile)
		if err != nil {
			return err
		}
		if ok {
			remoteMeta, err = DecodeMeta(data)
			if err != nil {
				return err
			}
			hasMeta = true
		} else {
			files, err := g.LsTree(ctx, "FETCH_HEAD")
			if err != nil {
				return err
			}
			if len(files) > 0 {
				return fmt.Errorf("%w: 远端仓库缺少 meta.json", ErrCorruptRepo)
			}
			hasRemote = false
		}
	}

	// v1 弃用登录凭证同步，不再使用本地密钥。
	result.KeyIssue = nil
	if !hasRemote {
		if _, metaErr := LoadMetaFile(c.repoPath()); metaErr != nil {
			return fmt.Errorf("%w: 远端为空，请先完成初始化", ErrNotConfigured)
		}
	}

	// 新设备首次同步：先把远端快照导入本地库，避免空库导出把远端歌单删光。
	if hasRemote && !g.HasHead(ctx) {
		remoteHead, _, err := g.RevParse(ctx, "FETCH_HEAD")
		if err != nil {
			return err
		}
		if err := c.saveTransaction(transaction{Phase: "joining", Candidate: remoteHead, Backend: g.Backend}); err != nil {
			return err
		}
		if err := g.ResetHardTo(ctx, "FETCH_HEAD"); err != nil {
			return err
		}
		imp, err := ImportSnapshot(ImportInput{
			Store:      c.opts.Store,
			Dir:        c.repoPath(),
			KeymapPath: c.opts.KeymapPath,
			ArchiveDir: c.opts.Dir,
			KeepLocal:  true,
			Now:        c.now(),
		})
		if err != nil {
			return err
		}
		result.Warnings = append(result.Warnings, imp.Warnings...)
		if err := c.clearTransaction(); err != nil {
			return err
		}
	}

	revBefore := c.revision()
	inputDigest, err := c.inputDigest()
	if err != nil {
		return err
	}
	snap, err := BuildSnapshot(SnapshotInput{
		Store:       c.opts.Store,
		KeymapPath:  c.opts.KeymapPath,
		Device:      state.Device,
		ExistingDir: c.repoPath(),
		Now:         c.now(),
	})
	if err != nil {
		return err
	}
	result.Warnings = append(result.Warnings, snap.Warnings...)
	result.Accounts = 0
	if err := WriteSnapshot(c.repoPath(), snap); err != nil {
		return err
	}
	// 防御：远端有 meta 而本地区缺失时先取回来，避免合并把远端 meta 当成「本地删除」。
	if hasMeta && !fileExists(filepath.Join(c.repoPath(), MetaFile)) {
		if err := g.CheckoutFrom(ctx, "FETCH_HEAD", MetaFile); err != nil {
			return err
		}
	}
	// v1 仓库在成功同步的这一轮原地升到 v2：提交后旧客户端读到的是版本不匹配，
	// 而不是带着不认识的字段继续导出。升级不可回退。
	upgraded, err := c.upgradeMeta()
	if err != nil {
		return err
	}
	if upgraded {
		result.MetaUpgraded = true
		result.Warnings = append(result.Warnings,
			"仓库已升级到 v2，旧版本客户端将无法同步；请先升级所有设备")
	}
	committed, err := g.CommitAll(ctx, c.commitMessage(state.Device))
	if err != nil {
		return err
	}
	result.Committed = committed
	preMergeHead, err := g.Head(ctx)
	if err != nil {
		return err
	}
	tx := transaction{Phase: "merging", Before: preMergeHead, Input: inputDigest, Backend: g.Backend}
	if hasRemote {
		tx.Remote, _, err = g.RevParse(ctx, "FETCH_HEAD")
		if err != nil {
			return err
		}
		bases, err := g.MergeBases(ctx, preMergeHead, tx.Remote)
		if err != nil {
			return err
		}
		if len(bases) != 1 {
			return fmt.Errorf("%w: 需要唯一共同祖先，找到 %d 个", ErrUnsupportedHistory, len(bases))
		}
		tx.Base = bases[0]
	}
	if err := c.saveTransaction(tx); err != nil {
		return err
	}
	g.BeforeUpdate = func(old, next string) error { tx.Candidate = next; return c.saveTransaction(tx) }
	defer func() { g.BeforeUpdate = nil }()

	if hasRemote {
		conflicts, err := g.Merge(ctx, "FETCH_HEAD")
		if err != nil {
			return err
		}
		if len(conflicts) > 0 {
			for _, path := range conflicts {
				if path == MetaFile {
					_ = g.AbortMerge(ctx)
					return fmt.Errorf("%w: meta.json 冲突，需要人工处理新密钥", ErrKeyMismatch)
				}
			}
			remaining, err := c.resolveAccountConflicts(ctx, g, conflicts, result)
			if err != nil {
				return err
			}
			remaining, err = c.resolveActivityConflicts(ctx, g, remaining, result)
			if err != nil {
				return err
			}
			remaining, err = c.resolveTrackTagsConflicts(ctx, g, remaining, result)
			if err != nil {
				return err
			}
			remaining, err = c.resolvePlaybackProgressConflicts(ctx, g, remaining, result)
			if err != nil {
				return err
			}
			if len(remaining) > 0 {
				mergeHead := g.MergeHead(ctx)
				if mergeHead == "" {
					if rev, ok, err := g.RevParse(ctx, "FETCH_HEAD"); err == nil && ok {
						mergeHead = rev
					}
				}
				index, err := collectConflicts(ctx, g, c.opts.Dir, remaining, mergeHead, c.now())
				if err != nil {
					return err
				}
				_ = g.AbortMerge(ctx)
				index.LocalDigest = inputDigest
				index.Revision = revBefore
				if err := saveConflictIndex(c.opts.Dir, index); err != nil {
					return err
				}
				state.ConflictTx = index.TxID
				state.MergeHead = index.MergeHead
				_ = SaveState(c.statePath(), *state)
				if err := c.clearTransaction(); err != nil {
					return err
				}
				return ErrConflict
			}
			if err := g.CommitMerge(ctx, c.commitMessage(state.Device)); err != nil {
				return err
			}
			result.Committed = true
		}
	}

	// 合并后、导入前再检查一次：本轮期间用户改过库就丢弃这次合并，下一轮重做，
	// 避免把用户刚改的内容用旧快照覆盖掉。
	currentDigest, digestErr := c.inputDigest()
	if digestErr != nil {
		return digestErr
	}
	if c.revision() != revBefore || currentDigest != inputDigest {
		if preMergeHead != "" {
			head, err := g.Head(ctx)
			if err != nil {
				return err
			}
			if err = g.UpdateHead(ctx, head, preMergeHead); err != nil {
				return err
			}
			if err = g.ResetHard(ctx); err != nil {
				return err
			}
		}
		return ErrRevision
	}

	tx.Candidate, err = g.Head(ctx)
	if err != nil {
		return err
	}
	tx.Phase = "prepared"
	if err = c.saveTransaction(tx); err != nil {
		return err
	}
	imp, err := ImportSnapshot(ImportInput{
		Store:      c.opts.Store,
		Dir:        c.repoPath(),
		KeymapPath: c.opts.KeymapPath,
		ArchiveDir: c.opts.Dir,
		Now:        c.now(),
	})
	if err != nil {
		return err
	}
	result.Playlists = imp.Playlists
	result.Annotations = imp.Annotations
	result.ActivityEvents = imp.ActivityEvents
	result.TrackTags = imp.TrackTags
	result.PlaybackProgress = imp.PlaybackProgress
	result.Deleted = append(result.Deleted, imp.Deleted...)
	result.KeymapUpdated = result.KeymapUpdated || imp.KeymapUpdate
	result.Warnings = append(result.Warnings, imp.Warnings...)
	if cfg.SyncAccounts || opts.warnAccountsDeprecated || (hasMeta && remoteMeta.KeyVersion > 0) || c.hasLegacyCredentials() {
		result.Warnings = appendUnique(result.Warnings, AccountsSyncDeprecatedWarning)
	}

	tx.Phase = "imported"
	if err := c.saveTransaction(tx); err != nil {
		return err
	}
	if err := g.Push(ctx); err != nil {
		return err
	}
	tx.Phase = "pushed"
	if err := c.saveTransaction(tx); err != nil {
		return err
	}
	if err := c.clearTransaction(); err != nil {
		return err
	}
	result.Pushed = true

	state.LastSyncAt = c.now().Unix()
	state.Backend = g.Backend
	state.LastResult = "ok"
	state.LastError = ""
	state.MergeHead = ""
	state.KeyIssue = ""
	if result.KeyIssue != nil {
		state.KeyIssue = result.KeyIssue.Error()
	}
	state.CredentialWarnings = append([]string(nil), result.Warnings...)
	if err := SaveState(c.statePath(), *state); err != nil {
		return err
	}
	return nil
}

// upgradeMeta 把旧元数据升到导出歌单所需的最低版本；v2/v3 保持不变。
// 只改版本号，不重新派生密钥，所以升级对其它设备是纯格式变更。
func (c *Client) upgradeMeta() (bool, error) {
	path := filepath.Join(c.repoPath(), MetaFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	meta, err := DecodeMeta(data)
	if err != nil {
		return false, err
	}
	if meta.V >= LibraryMetaVersion {
		return false, nil
	}
	meta.V = LibraryMetaVersion
	encoded, err := meta.Encode()
	if err != nil {
		return false, err
	}
	if err := writeFileAtomic(path, encoded, 0o600); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Client) commitMessage(device string) string {
	return fmt.Sprintf("sync: %s %s", device, c.now().Format("2006-01-02 15:04:05"))
}

func appendUnique(dst []string, items ...string) []string {
	seen := make(map[string]bool, len(dst))
	for _, item := range dst {
		seen[item] = true
	}
	for _, item := range items {
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		dst = append(dst, item)
	}
	return dst
}
