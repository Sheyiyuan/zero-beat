package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type wirePluginStatus struct {
	plugin.PluginStatus
	InstalledAt *wire.Timestamp `json:"installed_at"`
}

func projectPlugin(p plugin.PluginStatus) wirePluginStatus {
	out := wirePluginStatus{PluginStatus: p}
	if !p.InstalledAt.IsZero() {
		t := wire.Timestamp(p.InstalledAt.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z"))
		out.InstalledAt = &t
	}
	return out
}

// Successful changes invalidate the session once. Server.forwardFeatures sends
// that all.changed notification to the active client, including after reconnect.
func handlePluginFeature(ctx context.Context, method string, raw json.RawMessage, f *session.Features) (any, error) {
	var p struct {
		ID        string `json:"id"`
		Enabled   *bool  `json:"enabled"`
		Path      string `json:"path"`
		Filename  string `json:"filename"`
		Code      string `json:"code"`
		SourceURL string `json:"source_url"`
	}
	if err := decodeParams(raw, &p); err != nil {
		return nil, errParams
	}
	p.ID = strings.TrimSpace(p.ID)
	var status plugin.PluginStatus
	var err error
	switch method {
	case "plugins.list":
		list, err := f.Plugins(ctx)
		if err != nil {
			return nil, featureError{err}
		}
		return map[string]any{"plugins": projectList(list, projectPlugin)}, nil
	case "plugins.install":
		switch {
		case p.Path != "":
			status, err = f.InstallPluginFileWithURL(ctx, p.Path, p.SourceURL)
		case p.Filename != "" && strings.TrimSpace(p.Code) != "":
			status, err = f.InstallPluginBytes(ctx, p.Filename, []byte(p.Code), p.SourceURL)
		default:
			return nil, errParams
		}
	case "plugins.enable":
		if p.ID == "" || p.Enabled == nil {
			return nil, errParams
		}
		status, err = f.SetPluginEnabled(ctx, p.ID, *p.Enabled)
	case "plugins.reload":
		if p.ID == "" {
			return nil, errParams
		}
		status, err = f.ReloadPlugin(ctx, p.ID)
	case "plugins.remove":
		if p.ID == "" {
			return nil, errParams
		}
		if err := f.RemovePlugin(ctx, p.ID); err != nil {
			return nil, featureError{err}
		}
		return map[string]any{"ok": true, "id": p.ID}, nil
	default:
		return nil, errMethod
	}
	if errors.Is(err, plugin.ErrInvalidParams) {
		return nil, errParams
	}
	if err != nil {
		return nil, featureError{err}
	}
	return projectPlugin(status), nil
}
