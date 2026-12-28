package daemon

import (
	"github.com/sheyiyuan/zero-beat/core/control"
)

type rpcAuthAccount struct {
	Source   string `json:"source"`
	Name     string `json:"name"`
	LoggedIn bool   `json:"logged_in"`
	UserID   string `json:"user_id,omitempty"`
	Username string `json:"username,omitempty"`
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
	switch req.Method {
	case control.MethodAuthReload:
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
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}
