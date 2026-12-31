package daemon

import (
	"context"
	"errors"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type rpcAuthAccount struct {
	Source       string `json:"source"`
	Name         string `json:"name"`
	Mark         string `json:"mark,omitempty"`
	LoginAppName string `json:"login_app_name,omitempty"`
	LoggedIn     bool   `json:"logged_in"`
	UserID       string `json:"user_id,omitempty"`
	Username     string `json:"username,omitempty"`
	Avatar       string `json:"avatar,omitempty"`
}

type rpcAuthSourceInfo struct {
	ID                        string                 `json:"id"`
	Name                      string                 `json:"name"`
	Mark                      string                 `json:"mark"`
	Caps                      []string               `json:"caps"`
	CapsMask                  uint32                 `json:"caps_mask"`
	SupportsLogin             bool                   `json:"supports_login"`
	SupportsTypedSearch       bool                   `json:"supports_typed_search,omitempty"`
	LoggedIn                  bool                   `json:"logged_in"`
	UserID                    string                 `json:"user_id,omitempty"`
	Username                  string                 `json:"username,omitempty"`
	LoginAppName              string                 `json:"login_app_name,omitempty"`
	LyricName                 string                 `json:"lyric_name,omitempty"`
	Aliases                   []string               `json:"aliases,omitempty"`
	Brand                     source.BrandMeta       `json:"brand"`
	WebLogin                  *source.WebLoginPolicy `json:"web_login,omitempty"`
	URLHints                  []string               `json:"url_hints,omitempty"`
	SupportsFM                bool                   `json:"supports_fm"`
	SupportsLike              bool                   `json:"supports_like"`
	SupportsFMTrash           bool                   `json:"supports_fm_trash"`
	SupportsPlaylistManage    bool                   `json:"supports_playlist_manage"`
	SupportsMultiPart         bool                   `json:"supports_multi_part"`
	SupportsOfficialLyrics    bool                   `json:"supports_official_lyrics"`
	NonWritableRemotePrefixes []string               `json:"non_writable_remote_prefixes,omitempty"`
}

type rpcAuthReloadResult struct {
	Reloaded []string         `json:"reloaded"`
	Accounts []rpcAuthAccount `json:"accounts"`
}

func (d *Daemon) handleAuthRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	features := d.session.Features()
	if features == nil {
		req.Respond(nil, control.Failed(session.ErrClosed))
		return
	}

	switch req.Method {
	case control.MethodAuthReload:
		d.handleAuthReload(ctx, req)
	case "auth.sources":
		d.handleAuthSources(ctx, req, features)
	case "auth.accounts":
		d.handleAuthAccounts(ctx, req, features)
	case "auth.login.start":
		d.handleAuthLoginStart(ctx, req, features)
	case "auth.login.poll":
		d.handleAuthLoginPoll(ctx, req, features)
	case "auth.login.cancel":
		d.handleAuthLoginCancel(ctx, req, features)
	case "auth.logout":
		d.handleAuthLogout(ctx, req, features)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleAuthReload(ctx context.Context, req control.Invocation) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	res, err := d.session.ReloadAuth(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	reloaded := make([]string, 0, len(res.Reloaded))
	for _, id := range res.Reloaded {
		reloaded = append(reloaded, string(id))
	}
	accounts := make([]rpcAuthAccount, 0, len(res.Accounts))
	for _, acc := range res.Accounts {
		accounts = append(accounts, rpcAuthAccount{
			Source:   string(acc.Source),
			Name:     acc.Name,
			LoggedIn: acc.LoggedIn,
			UserID:   acc.UserID,
			Username: acc.Username,
		})
	}
	req.Respond(rpcAuthReloadResult{
		Reloaded: reloaded,
		Accounts: accounts,
	}, nil)
}

func (d *Daemon) handleAuthSources(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	sources, err := features.SourceInfos(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	var reg *source.Registry
	if svc := d.session.Service(); svc != nil {
		reg = svc.Sources()
	}
	items := make([]rpcAuthSourceInfo, 0, len(sources))
	for _, src := range sources {
		user := src.User()
		var m source.SourceManifest
		if reg != nil {
			m = reg.Manifest(src.ID())
		} else {
			m = source.DefaultManifest(src)
		}
		items = append(items, rpcAuthSourceInfo{
			ID:                        string(m.ID),
			Name:                      m.Name,
			Mark:                      m.Mark,
			Caps:                      m.CapNames,
			CapsMask:                  uint32(m.Caps),
			SupportsLogin:             m.Caps.Has(source.CapAccount),
			SupportsTypedSearch:       m.SupportsTypedSearch,
			LoggedIn:                  src.LoggedIn() || user.LoggedIn,
			UserID:                    user.ID,
			Username:                  user.Name,
			LoginAppName:              m.LoginAppName,
			LyricName:                 m.LyricName,
			Aliases:                   m.Aliases,
			Brand:                     m.Brand,
			WebLogin:                  m.WebLogin,
			URLHints:                  m.URLHints,
			SupportsFM:                m.SupportsFM,
			SupportsLike:              m.SupportsLike,
			SupportsFMTrash:           m.SupportsFMTrash,
			SupportsPlaylistManage:    m.SupportsPlaylistManage,
			SupportsMultiPart:         m.SupportsMultiPart,
			SupportsOfficialLyrics:    m.SupportsOfficialLyrics,
			NonWritableRemotePrefixes: m.NonWritableRemotePrefixes,
		})
	}
	req.Respond(map[string]any{"sources": items}, nil)
}

func (d *Daemon) handleAuthAccounts(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Refresh bool `json:"refresh"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	users, err := features.Accounts(ctx, params.Refresh)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	var reg *source.Registry
	var acctSources []source.Source
	if svc := d.session.Service(); svc != nil && svc.Sources() != nil {
		reg = svc.Sources()
		acctSources = reg.AccountSources()
	}
	accounts := make([]rpcAuthAccount, 0, len(acctSources))
	for i, src := range acctSources {
		var user source.User
		if i < len(users) {
			user = users[i]
		} else {
			user = src.User()
		}
		accounts = append(accounts, rpcAuthAccount{
			Source:       string(src.ID()),
			Name:         src.Name(),
			Mark:         src.Mark(),
			LoginAppName: reg.LoginAppName(src.ID()),
			LoggedIn:     src.LoggedIn() || user.LoggedIn,
			UserID:       user.ID,
			Username:     user.Name,
			Avatar:       user.Avatar,
		})
	}
	req.Respond(map[string]any{"accounts": accounts}, nil)
}

func (d *Daemon) handleAuthLoginStart(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Source string `json:"source"`
		Method string `json:"method"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	srcID := strings.TrimSpace(params.Source)
	if srcID == "" {
		req.Respond(nil, control.InvalidParams("缺少 source"))
		return
	}
	method := strings.ToLower(strings.TrimSpace(params.Method))
	if method != "" && method != "qr" {
		req.Respond(nil, control.InvalidParams("目前仅支持 qr 登录方式"))
		return
	}
	qr, err := features.StartLogin(ctx, srcID)
	if err != nil {
		req.Respond(nil, authRPCError(err))
		return
	}
	res := map[string]any{
		"source": srcID,
		"method": "qr",
		"key":    qr.Key,
		"url":    qr.URL,
		"state":  "pending",
	}
	if svc := d.session.Service(); svc != nil && svc.Sources() != nil {
		res["login_app_name"] = svc.Sources().LoginAppName(source.ID(srcID))
	}
	req.Respond(res, nil)
}

func (d *Daemon) handleAuthLoginPoll(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Source string `json:"source"`
		Key    string `json:"key"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	srcID := strings.TrimSpace(params.Source)
	key := strings.TrimSpace(params.Key)
	if srcID == "" || key == "" {
		req.Respond(nil, control.InvalidParams("缺少 source 或 key"))
		return
	}
	status, err := features.PollLogin(ctx, srcID, key)
	if err != nil {
		req.Respond(nil, authRPCError(err))
		return
	}
	state := "pending"
	if status.LoggedIn {
		state = "logged_in"
	} else if status.Expired {
		state = "expired"
	}
	res := map[string]any{
		"source":    srcID,
		"code":      status.Code,
		"message":   status.Message,
		"logged_in": status.LoggedIn,
		"expired":   status.Expired,
		"state":     state,
	}
	if status.LoggedIn {
		if svc := d.session.Service(); svc != nil && svc.Sources() != nil {
			if src := svc.Sources().GetString(srcID); src != nil {
				u := src.User()
				res["account"] = rpcAuthAccount{
					Source:       string(src.ID()),
					Name:         src.Name(),
					Mark:         src.Mark(),
					LoginAppName: svc.Sources().LoginAppName(src.ID()),
					LoggedIn:     src.LoggedIn() || u.LoggedIn,
					UserID:       u.ID,
					Username:     u.Name,
					Avatar:       u.Avatar,
				}
			}
		}
	}
	req.Respond(res, nil)
}

func (d *Daemon) handleAuthLoginCancel(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Source string `json:"source"`
		Key    string `json:"key"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	srcID := strings.TrimSpace(params.Source)
	if srcID == "" {
		req.Respond(nil, control.InvalidParams("缺少 source"))
		return
	}
	if err := features.CancelLogin(ctx, srcID, strings.TrimSpace(params.Key)); err != nil {
		req.Respond(nil, authRPCError(err))
		return
	}
	req.Respond(map[string]any{
		"source":    srcID,
		"cancelled": true,
	}, nil)
}

func (d *Daemon) handleAuthLogout(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Source string `json:"source"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	srcID := strings.TrimSpace(params.Source)
	if srcID == "" {
		req.Respond(nil, control.InvalidParams("缺少 source"))
		return
	}
	if err := features.Logout(ctx, srcID); err != nil {
		req.Respond(nil, authRPCError(err))
		return
	}
	req.Respond(map[string]any{
		"source":     srcID,
		"logged_out": true,
	}, nil)
}

func authRPCError(err error) *control.RPCError {
	if err == nil {
		return nil
	}
	if errors.Is(err, session.ErrUnsupported) {
		return control.InvalidParams("指定音源不支持登录操作")
	}
	return control.Failed(err)
}
