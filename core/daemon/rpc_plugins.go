package daemon

import (
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
)

func (d *Daemon) handlePluginsRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	var p struct {
		ID        string `json:"id"`
		Enabled   *bool  `json:"enabled"`
		Path      string `json:"path"`
		Filename  string `json:"filename"`
		Code      string `json:"code"`
		SourceURL string `json:"source_url"`
	}
	if err := control.DecodeParams(req.Params, &p); err != nil {
		req.Respond(nil, err)
		return
	}
	f := d.session.Features()
	if f == nil {
		req.Respond(nil, control.Failed(session.ErrClosed))
		return
	}
	p.ID = strings.TrimSpace(p.ID)
	switch req.Method {
	case "plugins.list":
		list, err := f.Plugins(ctx)
		req.Respond(map[string]any{"plugins": list}, control.Failed(err))
	case "plugins.install":
		var status plugin.PluginStatus
		var err error
		switch {
		case p.Path != "":
			status, err = f.InstallPluginFileWithURL(ctx, p.Path, p.SourceURL)
		case p.Filename != "" && strings.TrimSpace(p.Code) != "":
			status, err = f.InstallPluginBytes(ctx, p.Filename, []byte(p.Code), p.SourceURL)
		default:
			req.Respond(nil, control.InvalidParams("需要 path 或 filename 和 code"))
			return
		}
		if errors.Is(err, plugin.ErrInvalidParams) {
			req.Respond(nil, control.InvalidParams(err.Error()))
			return
		}
		req.Respond(status, control.Failed(err))
	case "plugins.enable", "plugins.reload", "plugins.remove":
		if p.ID == "" {
			req.Respond(nil, control.InvalidParams("缺少 id"))
			return
		}
		switch req.Method {
		case "plugins.enable":
			if p.Enabled == nil {
				req.Respond(nil, control.InvalidParams("缺少 enabled"))
				return
			}
			status, err := f.SetPluginEnabled(ctx, p.ID, *p.Enabled)
			req.Respond(status, control.Failed(err))
		case "plugins.reload":
			status, err := f.ReloadPlugin(ctx, p.ID)
			req.Respond(status, control.Failed(err))
		case "plugins.remove":
			err := f.RemovePlugin(ctx, p.ID)
			req.Respond(map[string]any{"ok": true, "id": p.ID}, control.Failed(err))
		}
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}
