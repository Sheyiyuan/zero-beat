package sync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// accountSourceFromPath 从 accounts/<source>.age 提取音源；非法路径返回空字符串。
func accountSourceFromPath(path string) string {
	if !strings.HasPrefix(path, AccountsDir+"/") || !strings.HasSuffix(path, ".age") {
		return ""
	}
	source := strings.TrimSuffix(strings.TrimPrefix(path, AccountsDir+"/"), ".age")
	if source == "" || strings.ContainsAny(source, "/\\\x00") || len(source) > 64 {
		return ""
	}
	return source
}

// hasLegacyAccountFiles 检查工作区中是否包含旧 v0 仓库留下的加密凭证文件。
func hasLegacyAccountFiles(repoDir string) bool {
	if repoDir == "" {
		return false
	}
	entries, err := os.ReadDir(filepath.Join(repoDir, AccountsDir))
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if accountSourceFromPath(AccountsDir+"/"+entry.Name()) != "" {
			return true
		}
	}
	return false
}

// hasLegacyCredentials 判断受管克隆中是否存在旧版加密元数据或加密凭证文件。
func (c *Client) hasLegacyCredentials() bool {
	if hasLegacyAccountFiles(c.repoPath()) {
		return true
	}
	if meta, err := LoadMetaFile(c.repoPath()); err == nil && meta.KeyVersion > 0 {
		return true
	}
	return false
}

// resolveAccountConflicts 在 v1 中静默保留旧仓库的 accounts/*.age 冲突文件：
// 不解密也不删除，优先保留远端版本以避免覆盖仍在用 v0-main 的其他设备。
func (c *Client) resolveAccountConflicts(ctx context.Context, g *Git, paths []string, result *Result) ([]string, error) {
	var remaining []string
	resolvedAny := false
	for _, path := range paths {
		if accountSourceFromPath(path) == "" {
			remaining = append(remaining, path)
			continue
		}
		resolvedAny = true
		ours, hasOurs, err := g.conflictFile(ctx, "local", path)
		if err != nil {
			return nil, err
		}
		theirs, hasTheirs, err := g.conflictFile(ctx, "remote", path)
		if err != nil {
			return nil, err
		}
		var winner []byte
		switch {
		case hasTheirs:
			winner = theirs
		case hasOurs:
			winner = ours
		}
		full := filepath.Join(c.repoPath(), filepath.FromSlash(path))
		if winner != nil {
			if err := writeFileAtomic(full, winner, 0o600); err != nil {
				return nil, err
			}
		}
		if err := g.AddPath(ctx, path); err != nil {
			return nil, err
		}
	}
	if resolvedAny && result != nil {
		result.Warnings = appendUnique(result.Warnings, AccountsSyncDeprecatedWarning)
	}
	return remaining, nil
}
