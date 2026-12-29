package app

import (
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// libraryRevision 是进程内「歌单/登录态被修改」的计数器。
//
// 它刻意放在包级而不是 Service 字段里：tui 每个 tea.Cmd 都会新建一个
// app.Service，字段级计数器无法跨命令比较。同步管理器只需要一个单调递增的
// 信号来判断「本轮期间用户是否改过库」，不需要精确值。
var libraryRevision atomic.Uint64

// LibraryRevision 返回当前修改计数；同步在导出前记录、导入前比较。
func LibraryRevision() uint64 { return libraryRevision.Load() }

func bumpLibraryRevision() { libraryRevision.Add(1) }

// ApplyStoredSessions 把数据库里的登录态回填到各音源。
// 同步拉取到较新的登录态后调用；返回实际回填的音源。
func (s *Service) ApplyStoredSessions() []source.ID {
	if s.sources == nil || s.store == nil {
		return nil
	}
	var out []source.ID
	for _, src := range s.sources.All() {
		payload, _, err := s.store.LoadAccountAt(string(src.ID()))
		if err != nil || len(payload) == 0 {
			continue
		}
		var session map[string]string
		if err := json.Unmarshal(payload, &session); err != nil || len(session) == 0 {
			continue
		}
		// 内容没变就不要 SetSession。网易云的协议层用进程级 cookie jar，
		// 重复写入会把它整个换掉。
		if sameSession(src.Session(), session) {
			continue
		}
		src.SetSession(session)
		s.InvalidateLikedCache(src.ID())
		out = append(out, src.ID())
	}
	return out
}

// ReloadSessions 从数据库重新加载全部账号音源的登录态。
// 与 ApplyStoredSessions 不同，它还会清除数据库中已被删除或清空的音源登录态，
// 供后台守护进程在外部 CLI/TUI 登录或退出后热重载，无需重启进程。
func (s *Service) ReloadSessions() []source.ID {
	if s.sources == nil || s.store == nil {
		return nil
	}
	var out []source.ID
	for _, src := range s.sources.AccountSources() {
		payload, _, err := s.store.LoadAccountAt(string(src.ID()))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) && src.LoggedIn() {
				src.Logout()
				s.InvalidateLikedCache(src.ID())
				out = append(out, src.ID())
			}
			continue
		}
		if len(payload) == 0 {
			if src.LoggedIn() {
				src.Logout()
				s.InvalidateLikedCache(src.ID())
				out = append(out, src.ID())
			}
			continue
		}
		var cookies map[string]string
		if err := json.Unmarshal(payload, &cookies); err != nil {
			continue
		}
		if len(cookies) == 0 {
			if src.LoggedIn() {
				src.Logout()
				s.InvalidateLikedCache(src.ID())
				out = append(out, src.ID())
			}
			continue
		}
		if sameSession(src.Session(), cookies) {
			continue
		}
		src.SetSession(cookies)
		s.InvalidateLikedCache(src.ID())
		out = append(out, src.ID())
	}
	return out
}

func sameSession(current, stored map[string]string) bool {
	if len(current) != len(stored) {
		return false
	}
	for key, value := range current {
		if stored[key] != value {
			return false
		}
	}
	return true
}
