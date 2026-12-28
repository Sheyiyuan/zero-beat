package session

import (
	"context"
	"fmt"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func (f *Features) Accounts(ctx context.Context, refresh bool) ([]source.User, error) {
	return feature(f, ctx, func(ctx context.Context) ([]source.User, error) {
		if refresh {
			f.authMu.Lock()
			f.validateAccounts(ctx)
			f.authMu.Unlock()
			f.changed("auth.changed")
			f.changed("library.changed")
		}
		users := []source.User{}
		for _, src := range f.s.svc.Sources().AccountSources() {
			users = append(users, src.User())
		}
		return users, nil
	})
}

type loginAttempt struct {
	ctx    context.Context
	cancel context.CancelFunc
	key    string
}

func (f *Features) CancelLogin(ctx context.Context, id, key string) error {
	_, err := feature(f, ctx, func(context.Context) (bool, error) {
		f.loginMu.Lock()
		defer f.loginMu.Unlock()
		if attempt := f.logins[id]; attempt != nil && (key == "" || attempt.key == key) {
			attempt.cancel()
			delete(f.logins, id)
		}
		return true, nil
	})
	return err
}

func (f *Features) StartLogin(ctx context.Context, id string) (source.QRCode, error) {
	return feature(f, ctx, func(ctx context.Context) (source.QRCode, error) {
		src := f.s.svc.Sources().GetString(id)
		if src == nil || !src.Caps().Has(source.CapAccount) {
			return source.QRCode{}, ErrUnsupported
		}
		f.loginMu.Lock()
		if f.logins == nil {
			f.logins = map[string]*loginAttempt{}
		}
		if old := f.logins[id]; old != nil {
			old.cancel()
		}
		local, cancel := context.WithCancel(f.s.root)
		attempt := &loginAttempt{ctx: local, cancel: cancel}
		f.logins[id] = attempt
		f.loginMu.Unlock()
		stop := context.AfterFunc(ctx, cancel)
		qr, err := f.s.svc.StartLogin(local, src.ID())
		stop()
		f.loginMu.Lock()
		defer f.loginMu.Unlock()
		if f.logins[id] != attempt || local.Err() != nil {
			return source.QRCode{}, context.Canceled
		}
		if err != nil {
			cancel()
			delete(f.logins, id)
			return qr, err
		}
		attempt.key = qr.Key
		return qr, nil
	})
}

func (f *Features) PollLogin(ctx context.Context, id, key string) (source.LoginStatus, error) {
	return feature(f, ctx, func(ctx context.Context) (source.LoginStatus, error) {
		src := f.s.svc.Sources().GetString(id)
		if src == nil || !src.Caps().Has(source.CapAccount) {
			return source.LoginStatus{}, ErrUnsupported
		}
		f.authMu.Lock()
		defer f.authMu.Unlock()
		f.loginMu.Lock()
		attempt := f.logins[id]
		valid := attempt != nil && attempt.key == key && key != ""
		f.loginMu.Unlock()
		if !valid {
			return source.LoginStatus{}, fmt.Errorf("二维码已失效，请刷新")
		}
		local, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(attempt.ctx, cancel)
		defer stop()
		previous := src.Session()
		status, err := f.s.svc.PollLogin(local, src, key)
		f.loginMu.Lock()
		defer f.loginMu.Unlock()
		if f.logins[id] != attempt || local.Err() != nil {
			// Providers may update cookies before returning; cancelled polls cannot commit them.
			src.SetSession(previous)
			return source.LoginStatus{}, context.Canceled
		}
		if err == nil && status.LoggedIn {
			err = f.s.svc.SaveAccount(src.ID(), src.Session())
			f.changed("auth.changed")
			f.changed("library.changed")
			attempt.cancel()
			delete(f.logins, id)
		}
		return status, err
	})
}

func (f *Features) Logout(ctx context.Context, id string) error {
	_, err := feature(f, ctx, func(context.Context) (bool, error) {
		src := f.s.svc.Sources().GetString(id)
		if src == nil || !src.Caps().Has(source.CapAccount) {
			return false, ErrUnsupported
		}
		f.loginMu.Lock()
		if pending := f.logins[id]; pending != nil {
			pending.cancel()
			delete(f.logins, id)
		}
		f.loginMu.Unlock()
		f.authMu.Lock()
		f.s.svc.Logout(src.ID())
		f.authMu.Unlock()
		f.changed("auth.changed")
		f.changed("library.changed")
		return true, nil
	})
	return err
}

// ReloadAuth 从本地数据库重新加载所有账号音源的登录态（包含登录、更新与登出清理），
// 并返回本次实际变更的音源列表与最新的账号摘要。
func (f *Features) ReloadAuth(ctx context.Context) (AuthReloadResult, error) {
	return feature(f, ctx, func(context.Context) (AuthReloadResult, error) {
		f.authMu.Lock()
		reloaded := f.s.svc.ReloadSessions()
		sources := f.s.svc.Sources().AccountSources()
		accounts := make([]AuthAccountSummary, 0, len(sources))
		for _, src := range sources {
			user := src.User()
			loggedIn := src.LoggedIn() || user.LoggedIn
			accounts = append(accounts, AuthAccountSummary{
				Source:   src.ID(),
				Name:     src.Name(),
				LoggedIn: loggedIn,
				UserID:   user.ID,
				Username: user.Name,
			})
		}
		f.authMu.Unlock()

		if len(reloaded) > 0 {
			f.changed("auth.changed")
			f.changed("library.changed")
		}
		return AuthReloadResult{
			Reloaded: reloaded,
			Accounts: accounts,
		}, nil
	})
}

// ReloadAuth 从本地数据库热重载各音源账号会话，无需重启会话或守护进程。
func (s *Session) ReloadAuth(ctx context.Context) (AuthReloadResult, error) {
	if s == nil || s.features == nil {
		return AuthReloadResult{}, ErrClosed
	}
	return s.features.ReloadAuth(ctx)
}

func (f *Features) maintainAccounts() {
	refresh := time.NewTicker(12 * time.Hour)
	check := time.NewTicker(15 * time.Minute)
	defer refresh.Stop()
	defer check.Stop()
	renew := func() {
		_, _ = feature(f, f.s.root, func(ctx context.Context) (bool, error) {
			f.authMu.Lock()
			f.s.svc.RefreshSessions(ctx)
			f.validateAccounts(ctx)
			f.authMu.Unlock()
			f.changed("auth.changed")
			f.changed("library.changed")
			return true, nil
		})
	}
	renew()
	for {
		select {
		case <-f.s.root.Done():
			return
		case <-refresh.C:
			renew()
		case <-check.C:
			_, _ = f.Accounts(f.s.root, true)
		}
	}
}

func (f *Features) validateAccounts(ctx context.Context) {
	_, expired := f.s.svc.Users(ctx)
	for _, id := range expired {
		f.s.svc.Logout(id)
	}
}
