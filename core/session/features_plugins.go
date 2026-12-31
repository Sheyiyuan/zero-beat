package session

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
)

// A caller may reuse its registry for another session. Detach live plugins
// after feature operations drain, without changing their on-disk state.
func (s *Session) detachPlugins() {
	if s.plugins == nil {
		return
	}
	s.plugins.Close()
}

func (f *Features) Plugins(ctx context.Context) ([]plugin.PluginStatus, error) {
	if f.s.plugins == nil {
		return []plugin.PluginStatus{}, nil
	}
	return feature(f, ctx, func(context.Context) ([]plugin.PluginStatus, error) {
		list := f.s.plugins.List()
		if list == nil {
			list = []plugin.PluginStatus{}
		}
		return list, nil
	})
}

func (f *Features) changePlugin(ctx context.Context, fn func(context.Context, *plugin.Manager) (plugin.PluginStatus, error)) (plugin.PluginStatus, error) {
	if f.s.plugins == nil {
		return plugin.PluginStatus{}, ErrUnsupported
	}
	return feature(f, ctx, func(ctx context.Context) (plugin.PluginStatus, error) {
		// Serialize publication with the final QR generation check and save.
		f.loginMu.Lock()
		status, err := fn(ctx, f.s.plugins)
		id := source.ID(status.ID)
		if err == nil {
			if attempt := f.logins[status.ID]; attempt != nil {
				if _, gen := f.s.svc.Sources().Lookup(id); gen != attempt.generation {
					attempt.cancel()
					delete(f.logins, status.ID)
				}
			}
		}
		f.loginMu.Unlock()
		if err == nil {
			_ = f.s.call(f.s.root, func() error { f.s.invalidatePrefetch(id); return nil })
			// 插件仅保存在本机，刷新音源和歌词列表无需触发 Git 同步。
			f.invalidate("all.changed")
		}
		return status, err
	})
}

func (f *Features) InstallPluginBytes(ctx context.Context, filename string, code []byte, sourceURL string) (plugin.PluginStatus, error) {
	return f.changePlugin(ctx, func(ctx context.Context, m *plugin.Manager) (plugin.PluginStatus, error) {
		return m.InstallFromBytes(ctx, filename, code, sourceURL)
	})
}

func (f *Features) InstallPluginFile(ctx context.Context, path string) (plugin.PluginStatus, error) {
	return f.InstallPluginFileWithURL(ctx, path, "")
}

func (f *Features) InstallPluginFileWithURL(ctx context.Context, path, sourceURL string) (plugin.PluginStatus, error) {
	return f.changePlugin(ctx, func(ctx context.Context, m *plugin.Manager) (plugin.PluginStatus, error) {
		return InstallLocalPlugin(ctx, m, path, sourceURL)
	})
}

// InstallLocalPlugin keeps local installs within the manager's file size limit
// even when the script is too large for an inline RPC. Only the byte API can
// record a source URL, which is metadata and is never fetched.
func InstallLocalPlugin(ctx context.Context, m *plugin.Manager, path, sourceURL string) (plugin.PluginStatus, error) {
	if sourceURL == "" {
		return m.InstallFromFile(ctx, path)
	}
	const maxBytes = 2 << 20
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return plugin.PluginStatus{}, err
	}
	defer root.Close()
	name := filepath.Base(path)
	info, err := root.Lstat(name)
	if err != nil {
		return plugin.PluginStatus{}, err
	}
	if !info.Mode().IsRegular() {
		return plugin.PluginStatus{}, fmt.Errorf("%s is not a regular file", path)
	}
	file, err := root.Open(name)
	if err != nil {
		return plugin.PluginStatus{}, err
	}
	defer file.Close()
	code, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return plugin.PluginStatus{}, err
	}
	return m.InstallFromBytes(ctx, name, code, sourceURL)
}

func (f *Features) SetPluginEnabled(ctx context.Context, id string, enabled bool) (plugin.PluginStatus, error) {
	return f.changePlugin(ctx, func(ctx context.Context, m *plugin.Manager) (plugin.PluginStatus, error) {
		return m.SetEnabled(ctx, id, enabled)
	})
}

func (f *Features) ReloadPlugin(ctx context.Context, id string) (plugin.PluginStatus, error) {
	return f.changePlugin(ctx, func(ctx context.Context, m *plugin.Manager) (plugin.PluginStatus, error) {
		return m.Reload(ctx, id)
	})
}

func (f *Features) RemovePlugin(ctx context.Context, id string) error {
	_, err := f.changePlugin(ctx, func(ctx context.Context, m *plugin.Manager) (plugin.PluginStatus, error) {
		return plugin.PluginStatus{ID: id}, m.Remove(ctx, id)
	})
	return err
}
