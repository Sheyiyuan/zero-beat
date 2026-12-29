package tui

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
)

// qrCacheTTL 是登录二维码的本地缓存时间；到期或轮询返回失效时再重新申请。
const qrCacheTTL = 150 * time.Second

// sessionCheckInterval 是后台校验登录态的间隔；平台侧过期后无需等用户操作，
// 下一轮检查就会自动登出并冻结该音源的远端歌单。
const sessionCheckInterval = 15 * time.Minute

// sessionRefreshInterval 是主动续期登录态的间隔。网易云官方客户端在启动和
// 长时间在线时会换发 token；一天两次足够，过频反而容易被风控。
const sessionRefreshInterval = 12 * time.Hour

type qrCacheEntry struct {
	qr           *source.QRCode
	ascii        string
	asciiCompact string
	path         string
	status       string
	expiresAt    time.Time
	fetching     bool
}

func (m *Model) qrKey() string {
	if m.qr == nil {
		return ""
	}
	return m.qr.Key
}

// buildQRArt 生成终端二维码与图片路径，不修改 Model，便于按音源缓存。
func buildQRArt(rawURL string, srcID source.ID) (ascii, compact, path string) {
	ascii = renderQR(rawURL)
	path = writeQRCodePNG(rawURL, srcID)
	if compactURL := stripTracking(rawURL); compactURL != rawURL {
		compact = renderQR(compactURL)
	}
	return ascii, compact, path
}

// setQRCode 同时生成完整与精简两份二维码，供不同终端高度使用。
func (m *Model) setQRCode(rawURL string) {
	m.qrASCII, m.qrASCIICompact, m.qrPath = buildQRArt(rawURL, m.loginSource)
}

func (m *Model) applyQREntry(srcID source.ID, entry *qrCacheEntry) {
	m.loginSource = srcID
	m.qrSource = srcID
	m.qr = entry.qr
	m.qrASCII = entry.ascii
	m.qrASCIICompact = entry.asciiCompact
	m.qrPath = entry.path
	m.qrStatus = entry.status
}

func (m *Model) ensureLoginQR() tea.Cmd {
	if m.sources == nil {
		m.setNotice("没有可用的登录源", true)
		return nil
	}
	src := m.sources.Get(m.loginSource)
	if src == nil {
		m.setNotice("未知登录源", true)
		return nil
	}
	if _, ok := m.userFor(m.loginSource); ok {
		if m.qrCache != nil {
			delete(m.qrCache, m.loginSource)
		}
		m.qrSource = m.loginSource
		m.qr = nil
		m.qrASCII = ""
		m.qrASCIICompact = ""
		m.qrPath = ""
		m.qrStatus = "已登录"
		if _, known := m.users[m.loginSource]; !known {
			return m.loadUsersCmd()
		}
		return nil
	}
	if m.qrCache == nil {
		m.qrCache = map[source.ID]*qrCacheEntry{}
	}
	entry := m.qrCache[m.loginSource]
	if entry != nil && entry.qr != nil && time.Now().Before(entry.expiresAt) {
		same := m.qrSource == m.loginSource && m.qr != nil
		m.applyQREntry(m.loginSource, entry)
		if same {
			return nil
		}
		return pollLoginCmd(src, entry.qr.Key)
	}
	if entry != nil && entry.fetching {
		m.qrSource = m.loginSource
		m.qr = nil
		m.qrASCII = ""
		m.qrASCIICompact = ""
		m.qrPath = ""
		m.qrStatus = "正在获取二维码…"
		return nil
	}
	if entry == nil {
		entry = &qrCacheEntry{}
		m.qrCache[m.loginSource] = entry
	}
	entry.fetching = true
	entry.status = "正在获取二维码…"
	m.qrSource = m.loginSource
	m.qr = nil
	m.qrASCII = ""
	m.qrASCIICompact = ""
	m.qrPath = ""
	m.qrStatus = entry.status
	return m.startLoginCmd(m.loginSource)
}

// refreshLoginQR 强制丢弃当前源的缓存并重新申请。
func (m *Model) refreshLoginQR() tea.Cmd {
	if m.qrCache != nil {
		if entry := m.qrCache[m.loginSource]; entry != nil {
			entry.expiresAt = time.Time{}
			entry.fetching = false
		}
	}
	m.qr = nil
	m.qrSource = ""
	return m.ensureLoginQR()
}

// userFor 返回某音源当前登录用户；优先使用已加载的账号信息，必要时回退到 Source。
func (m *Model) userFor(srcID source.ID) (source.User, bool) {
	if m.users != nil {
		if u, ok := m.users[srcID]; ok && u.LoggedIn {
			return u, true
		}
	}
	if m.sources != nil {
		if src := m.sources.Get(srcID); src != nil && src.LoggedIn() {
			return src.User(), true
		}
	}
	return source.User{}, false
}

func (m *Model) accountSummary() string {
	var ids []source.ID
	if m.sources != nil {
		// 本地源没有登录态，不出现在账户摘要里。
		ids = m.sources.AccountIDs()
	}
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		name := m.sourceName(id)
		var src source.Source
		if m.sources != nil {
			src = m.sources.Get(id)
			if src != nil {
				name = src.Name()
			}
		}
		u, known := m.users[id]
		logged := u.LoggedIn
		if !known && src != nil {
			logged = src.LoggedIn()
			u = src.User()
		}
		if !logged {
			parts = append(parts, name+" 未登录")
			continue
		}
		who := u.Name
		if who == "" {
			who = "已登录"
		}
		parts = append(parts, name+" "+who)
	}
	return strings.Join(parts, " · ")
}

// logout 退出指定音源：清除 cookie 与账号，并冻结它的远端歌单镜像。
// 冻结只停止刷新，歌单、缓存曲目与混合歌单引用都保留；重新登录后自动解冻。
func (m *Model) logout(srcID source.ID) tea.Cmd {
	src := m.sources.Get(srcID)
	m.service().Logout(srcID)
	if m.users != nil {
		delete(m.users, srcID)
	}
	if m.qrCache != nil {
		delete(m.qrCache, srcID)
	}
	m.clearLikedCache()
	m.qr = nil
	m.qrSource = ""
	m.qrASCII = ""
	m.qrASCIICompact = ""
	m.qrPath = ""
	m.qrStatus = ""
	m.pendingPlaylistID = "local-default"
	m.playlistIdx = 0
	m.songs = nil
	m.songIdx = 0
	label := "已退出登录，远端歌单已冻结；本地歌单与队列保留"
	if src != nil {
		label = src.Name() + " 已退出登录，远端歌单已冻结；本地歌单与队列保留"
	}
	m.setNotice(label, false)
	return tea.Batch(m.loadUsersCmd(), m.loadLocalPlaylistsCmd(), m.ensureLoginQR(), m.daemonReloadAuthCmd())
}

// sessionCheckCmd 在业务请求返回「登录态过期」时立即触发账号校验。
// 真正的清理与冻结统一由 usersMsg -> handleExpiredSessions 处理，避免多处重复。
func (m *Model) sessionCheckCmd(err error) tea.Cmd {
	if err != nil && errors.Is(err, source.ErrSessionExpired) {
		return m.loadUsersCmd()
	}
	return nil
}

// handleExpiredSessions 处理平台判定失效的登录态：自动退出并冻结远端歌单。
// 只做本地清理与重载，不再向已过期的音源发请求。
func (m *Model) handleExpiredSessions(ids []source.ID) tea.Cmd {
	if len(ids) == 0 {
		return nil
	}
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, m.sourceName(id))
		m.service().Logout(id)
		delete(m.users, id)
		delete(m.qrCache, id)
		m.clearLikedCache()
		if m.qrSource == id {
			m.qr = nil
			m.qrSource = ""
			m.qrASCII = ""
			m.qrASCIICompact = ""
			m.qrPath = ""
			m.qrStatus = ""
		}
	}
	m.setWarn(strings.Join(names, "、") + " 登录已过期，已自动退出并冻结远端歌单；重新登录后自动恢复")
	var cmds []tea.Cmd
	if cmd := m.daemonReloadAuthCmd(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.store != nil {
		cmds = append(cmds, m.loadLocalPlaylistsCmd())
	}
	if m.view == viewLogin {
		if _, ok := m.userFor(m.loginSource); !ok {
			cmds = append(cmds, m.ensureLoginQR())
		}
	}
	return tea.Batch(cmds...)
}

// switchLoginSource 在登录页按上下键/ s 切换音源；优先复用缓存，没有才拉取。
func (m *Model) switchLoginSource(delta int) tea.Cmd {
	if m.sources == nil {
		return nil
	}
	ids := m.sources.AccountIDs()
	if len(ids) == 0 {
		return nil
	}
	idx := 0
	for i, id := range ids {
		if id == m.loginSource {
			idx = i
			break
		}
	}
	n := len(ids)
	m.loginSource = ids[((idx+delta)%n+n)%n]
	return m.ensureLoginQR()
}

func (m *Model) loginAppName(id source.ID) string {
	if m.sources != nil {
		return m.sources.LoginAppName(id)
	}
	return "手机 App"
}
