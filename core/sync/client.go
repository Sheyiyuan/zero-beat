package sync

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// ErrRevision 表示导入期间本地库又被修改；本轮放弃导入，下一轮重试。
var ErrRevision = errors.New("本地库在同步期间被修改")

// Options 是同步客户端的全部外部依赖；测试用临时目录替换默认路径。
type Options struct {
	Backend    Backend // Per-invocation override; empty respects environment/config.
	Store      *store.Store
	Dir        string // ~/.config/zero-beat/sync
	ConfigPath string // sync.toml
	KeyPath    string // sync-key
	TokenPath  string // sync-token
	KeymapPath string // 本地 keymap.toml
	Revision   func() uint64
	Now        func() time.Time
	GitTimeout time.Duration
}

// Client 是同步操作的入口；同一时刻只允许一个操作。
type Client struct {
	opts Options
	mu   chan struct{}
	lock *lockHandle
}

// NewClient 构造客户端；Dir 为空时使用系统临时目录下的 zero-beat-sync。
func NewClient(opts Options) *Client {
	if opts.Dir == "" {
		dir, err := os.MkdirTemp("", "zero-beat-sync")
		if err == nil {
			opts.Dir = dir
		}
	}
	c := &Client{opts: opts, mu: make(chan struct{}, 1)}
	c.mu <- struct{}{}
	return c
}

func (c *Client) now() time.Time {
	if c.opts.Now != nil {
		return c.opts.Now()
	}
	return time.Now()
}

func (c *Client) revision() uint64 {
	if c.opts.Revision == nil {
		return 0
	}
	return c.opts.Revision()
}

func (c *Client) statePath() string { return filepath.Join(c.opts.Dir, "state.json") }
func (c *Client) repoPath() string  { return filepath.Join(c.opts.Dir, "repo") }

// acquire 串行化同一进程内的同步操作。
func (c *Client) acquire(ctx context.Context) error {
	select {
	case <-c.mu:
		lock, err := AcquireLock(filepath.Join(c.opts.Dir, "lock"))
		if err != nil {
			c.mu <- struct{}{}
			return err
		}
		c.lock = lock
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) release() { c.lock.Release(); c.lock = nil; c.mu <- struct{}{} }

// Result 描述一次成功同步。
type Result struct {
	Committed        bool
	Pushed           bool
	Playlists        int
	Annotations      int
	Accounts         int
	ActivityEvents   int
	TrackTags        int
	PlaybackProgress int
	Deleted          []string
	KeymapUpdated    bool
	Warnings         []string
	AccountsApplied  []string
	KeyIssue         error
	// MetaUpgraded 表示本轮把仓库格式从 v1 升到了 v2；旧客户端从此刻起无法同步。
	MetaUpgraded bool
}

// Status 返回当前配置与上次同步结果。
func (c *Client) Status() Status {
	cfg, _ := LoadConfig(c.opts.ConfigPath)
	st, _ := LoadState(c.statePath())
	token, _ := LoadToken(c.opts.TokenPath)
	requested := c.opts.Backend
	if requested == "" {
		requested = Backend(os.Getenv("ZERO_SYNC_BACKEND"))
	}
	if requested == "" {
		requested = cfg.Backend
	}
	if requested == "" {
		requested = BackendAuto
	}
	status := Status{
		RequestedBackend: requested,
		ActualBackend:    st.Backend,
		Configured:       cfg.Remote != "",
		Remote:           SanitizeRemote(cfg.Remote),
		Branch:           cfg.Branch,
		Auth:             AuthLabel(cfg.Remote, token != ""),
		Auto:             cfg.Auto,
		SyncAccounts:     false,
		KeyCached:        false,
		LastResult:       st.LastResult,
		LastError:        st.LastError,
		KeyIssue:         "",
		ConflictTx:       st.ConflictTx,
		Warnings:         withoutAccountWarnings(st.CredentialWarnings, st.KeyIssue),
	}
	if cfg.SyncAccounts || c.hasLegacyCredentials() {
		status.Warnings = appendUnique(status.Warnings, AccountsSyncDeprecatedWarning)
	}
	capabilityBackend := requested
	if capabilityBackend == BackendAuto {
		capabilityBackend = st.Backend
	}
	if capabilityBackend == BackendGoGit {
		switch RemoteMode(cfg.Remote) {
		case ModeHTTPS:
			if token == "" {
				status.Auth = "HTTPS（匿名）"
			}
			status.AuthHint = "go-git 不读取 Git credential helper；私有仓库需配置 HTTPS 令牌。"
		case ModeSSH:
			status.Auth = "SSH（agent/私钥）"
			status.AuthHint = "go-git 校验 known_hosts，不执行 GIT_SSH_COMMAND。"
		}
	} else if capabilityBackend == "" && RemoteMode(cfg.Remote) == ModeHTTPS && token == "" {
		status.Auth = "HTTPS（CLI 系统凭据 / go-git 匿名）"
	}
	if st.LastSyncAt > 0 {
		status.LastSyncAt = time.Unix(st.LastSyncAt, 0)
	}
	if st.ConflictTx != "" {
		if index, err := LoadConflictIndex(c.opts.Dir, st.ConflictTx); err == nil {
			status.Conflicts = len(index.Entities)
		}
	}
	return status
}

// Probe 检查远端是否已有 meta.json；用于初始化前决定「新建」还是「加入」。
func (c *Client) Probe(ctx context.Context) (bool, error) {
	meta, err := c.ProbeMeta(ctx)
	return meta != nil, err
}

// ProbeMeta 返回远端元数据；空仓库返回 nil。KeyVersion=0 表示尚未设置登录态口令。
func (c *Client) ProbeMeta(ctx context.Context) (*Meta, error) {
	if err := c.acquire(ctx); err != nil {
		return nil, err
	}
	defer c.release()
	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	if cfg.Remote == "" {
		return nil, ErrNotConfigured
	}
	token, err := LoadToken(c.opts.TokenPath)
	if err != nil {
		return nil, err
	}
	g, err := c.prepareGit(ctx, cfg, token)
	if err != nil {
		return nil, err
	}
	if err := g.Fetch(ctx); err != nil {
		if errors.Is(err, errEmptyRemote) {
			return nil, nil
		}
		return nil, err
	}
	if data, ok, err := g.showFile(ctx, "FETCH_HEAD", MetaFile); err != nil {
		return nil, err
	} else if ok {
		meta, err := DecodeMeta(data)
		return &meta, err
	}
	files, err := g.LsTree(ctx, "FETCH_HEAD")
	if err != nil {
		return nil, err
	}
	if len(files) > 0 {
		return nil, fmt.Errorf("%w: 远端仓库不是 zero-beat 同步仓库（缺少 meta.json）", ErrCorruptRepo)
	}
	return nil, nil
}
