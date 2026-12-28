package sync

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
)

// Configure 保存仓库地址、分支与自动同步开关；remote 为空时拒绝。
func (c *Client) Configure(remote, branch string, auto bool) error {
	if err := c.acquire(context.Background()); err != nil {
		return err
	}
	defer c.release()
	return c.configure(remote, branch, auto)
}

func (c *Client) configure(remote, branch string, auto bool) error {
	remote = strings.TrimSpace(remote)
	if err := ValidateRemote(remote); err != nil {
		return err
	}
	if branch == "" {
		branch = "main"
	}
	if err := ValidateBranch(branch); err != nil {
		return err
	}
	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return err
	}
	changed := RemoteHash(cfg.Remote) != RemoteHash(remote) || cfg.Branch != branch
	cfg.Remote = remote
	cfg.Branch = branch
	cfg.Auto = auto
	if err := SaveConfig(c.opts.ConfigPath, cfg); err != nil {
		return err
	}
	if changed {
		st, err := LoadState(c.statePath())
		if err != nil {
			return err
		}
		st.LastSyncAt, st.LastResult, st.LastError, st.KeyIssue = 0, "", "", ""
		st.CredentialWarnings = nil
		return SaveState(c.statePath(), st)
	}
	return nil
}

// SetAuto 修改自动同步开关。
func (c *Client) SetAuto(auto bool) error {
	if err := c.acquire(context.Background()); err != nil {
		return err
	}
	defer c.release()
	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return err
	}
	if cfg.Remote == "" {
		return ErrNotConfigured
	}
	cfg.Auto = auto
	return SaveConfig(c.opts.ConfigPath, cfg)
}

// SetSyncAccounts 在 v1 中已弃用：启用返回 ErrAccountsSyncDeprecated，关闭则清理旧配置中的开关。
func (c *Client) SetSyncAccounts(enabled bool) error {
	if enabled {
		return ErrAccountsSyncDeprecated
	}
	if err := c.acquire(context.Background()); err != nil {
		return err
	}
	defer c.release()
	cfg, err := LoadConfig(c.opts.ConfigPath)
	if err != nil {
		return err
	}
	cfg.SyncAccounts = false
	return SaveConfig(c.opts.ConfigPath, cfg)
}

// SetToken 保存可选的 HTTPS 令牌兜底（0600）；空字符串表示删除。
func (c *Client) SetToken(token string) error {
	if err := c.acquire(context.Background()); err != nil {
		return err
	}
	defer c.release()
	return SaveToken(c.opts.TokenPath, token)
}

// ForgetKey 删除本机缓存的派生密钥；远端密文与登录态保持不变。
func (c *Client) ForgetKey() error {
	if err := c.acquire(context.Background()); err != nil {
		return err
	}
	defer c.release()
	if err := os.Remove(c.opts.KeyPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除本机同步密钥: %w", err)
	}
	return nil
}

// SetPassphrase 在 v1 中已弃用：不再轮换同步口令或重加密登录凭证。
func (c *Client) SetPassphrase(ctx context.Context, newPassphrase string) (Result, error) {
	return Result{}, ErrAccountsSyncDeprecated
}

// loadSyncKey 在 v1 始终返回 nil：v1 已弃用登录凭证同步，不读取本地密钥文件。
func (c *Client) loadSyncKey(cfg Config) (*KeyState, error) {
	return nil, nil
}

var branchRe = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

// ValidateBranch 拒绝会破坏 refspec 的分支名。
func ValidateBranch(branch string) error {
	if branch == "" || len(branch) > 200 || !branchRe.MatchString(branch) ||
		strings.HasPrefix(branch, "-") || strings.Contains(branch, "..") ||
		strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".lock") {
		return fmt.Errorf("分支名无效：%q", branch)
	}
	return plumbing.NewBranchReferenceName(branch).Validate()
}

// ValidateRemote 做最低限度的安全检查：拒绝换行、首字符 - 与超长 URL；
// HTTPS URL 里不允许带用户名/口令，token 必须交给 credential helper 或 0600 文件。
func ValidateRemote(remote string) error {
	if remote == "" {
		return fmt.Errorf("仓库地址不能为空")
	}
	if len(remote) > 2048 {
		return fmt.Errorf("仓库地址过长")
	}
	if strings.ContainsAny(remote, "\n\r\x00") || strings.HasPrefix(remote, "-") {
		return fmt.Errorf("仓库地址无效")
	}
	if strings.HasPrefix(remote, "http://") || strings.HasPrefix(remote, "https://") {
		u, err := url.Parse(remote)
		if err != nil || u.Host == "" {
			return fmt.Errorf("仓库地址无效")
		}
		if u.User != nil {
			return fmt.Errorf("不要把 token 写进仓库地址，请用 credential helper 或同步页的令牌")
		}
	}
	return nil
}

// remoteCredentialsRe 只匹配 http(s) URL 里的 userinfo；SSH 的 git@host 不是秘密，
// 也不能被抹掉，否则界面上的 ssh:// 地址会无法编辑/切换。
var remoteCredentialsRe = regexp.MustCompile(`(?i)(https?://)[^/@\s]+@`)

// SanitizeRemote 去掉 HTTPS URL 里的用户名/口令，避免写进日志或状态。
func SanitizeRemote(remote string) string {
	return remoteCredentialsRe.ReplaceAllString(remote, "${1}***@")
}
