package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type daemonSourcesLoadedMsg struct {
	sources   []daemonSourceInfo
	providers []lyrics.ProviderInfo
	roots     []source.BrowseEntry
	err       error
}

type daemonSettingsLoadedMsg struct {
	settings daemonSettings
	err      error
}

type daemonLogoutDoneMsg struct {
	source source.ID
	err    error
}

type daemonPlaylistMutatedMsg struct {
	playlistID      string
	notice          string
	clearSelection  bool
	switchToLibrary bool
	reloadSongs     bool
	reloadPlaylists bool
	err             error
}

type daemonMixRefsLoadedMsg struct {
	editingID string
	refs      []store.Playlist
	err       error
}

type daemonLocalAddDoneMsg struct {
	target playlistTarget
	count  int
	total  int
	err    error
}

type daemonMergeRefDoneMsg struct {
	target      playlistTarget
	sourceTitle string
	added       bool
	err         error
}

type daemonAliasLoadedMsg struct {
	songID        string
	originalTitle string
	customTitle   string
	err           error
}

type daemonOpenSourceResolvedMsg struct {
	song   store.Song
	target sourceOpenTarget
	err    error
}

type daemonOpenLinkMsg struct {
	raw     string
	fromPal bool
	result  daemonOpenLinkResult
	err     error
}

type daemonClipLoadedMsg struct {
	songID string
	clip   store.Clip
	err    error
}

type daemonClipBeginMsg struct {
	songID     string
	token      string
	clip       store.Clip
	durationMS int64
	err        error
}

type daemonClipSavedMsg struct {
	songID string
	clip   store.Clip
	action string
	err    error
}

// daemonFetchSourcesCmd 拉取已注册音源、发现入口和歌词提供方。
func (m *Model) daemonFetchSourcesCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		sources, err := client.AuthSources(ctx)
		if err != nil {
			return daemonSourcesLoadedMsg{err: err}
		}
		roots, _ := client.BrowseRoots(ctx)
		// 部分 daemon 尚未开放 lyrics.providers，此时用音源清单生成筛选项。
		providers, _ := client.LyricsProviders(ctx)
		return daemonSourcesLoadedMsg{sources: sources, roots: roots, providers: providers}
	}
}

func (m *Model) daemonFetchSettingsCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		settings, err := client.SettingsGet(ctx)
		return daemonSettingsLoadedMsg{settings: settings, err: err}
	}
}

func (m *Model) sourceInfo(id source.ID) (daemonSourceInfo, bool) {
	if id == "" {
		return daemonSourceInfo{}, false
	}
	if m.isDaemonClient() && m.sourceInfos != nil {
		for _, info := range m.sourceInfos {
			if info.ID == id {
				return info, true
			}
		}
		return daemonSourceInfo{}, false
	}
	if m.sources == nil {
		return daemonSourceInfo{}, false
	}
	src := m.sources.Get(id)
	if src == nil {
		return daemonSourceInfo{}, false
	}
	return sourceInfoFromRegistry(m.sources, src), true
}

func sourceInfoFromRegistry(reg *source.Registry, src source.Source) daemonSourceInfo {
	u := src.User()
	manifest := reg.Manifest(src.ID())
	return daemonSourceInfo{
		ID:                        manifest.ID,
		Name:                      manifest.Name,
		Mark:                      manifest.Mark,
		Aliases:                   manifest.Aliases,
		CapsMask:                  manifest.Caps,
		Caps:                      manifest.CapNames,
		SupportsLogin:             manifest.Caps.Has(source.CapAccount),
		SupportsTypedSearch:       manifest.SupportsTypedSearch,
		LoggedIn:                  src.LoggedIn() || u.LoggedIn,
		UserID:                    u.ID,
		Username:                  u.Name,
		LoginAppName:              manifest.LoginAppName,
		LyricName:                 manifest.LyricName,
		Brand:                     manifest.Brand,
		WebLogin:                  manifest.WebLogin,
		URLHints:                  manifest.URLHints,
		SupportsFM:                manifest.SupportsFM,
		SupportsLike:              manifest.SupportsLike,
		SupportsFMTrash:           manifest.SupportsFMTrash,
		SupportsPlaylistManage:    manifest.SupportsPlaylistManage,
		SupportsMultiPart:         manifest.SupportsMultiPart,
		SupportsOfficialLyrics:    manifest.SupportsOfficialLyrics,
		NonWritableRemotePrefixes: manifest.NonWritableRemotePrefixes,
	}
}

func (m *Model) allSourceInfos() []daemonSourceInfo {
	if m.isDaemonClient() && m.sourceInfos != nil {
		return m.sourceInfos
	}
	if m.sources == nil {
		return nil
	}
	all := m.sources.All()
	out := make([]daemonSourceInfo, 0, len(all))
	for _, src := range all {
		out = append(out, sourceInfoFromRegistry(m.sources, src))
	}
	return out
}

func (m *Model) accountSourceInfos() []daemonSourceInfo {
	all := m.allSourceInfos()
	out := make([]daemonSourceInfo, 0, len(all))
	for _, info := range all {
		if info.SupportsLogin || info.CapsMask.Has(source.CapAccount) {
			out = append(out, info)
		}
	}
	return out
}

func (m *Model) accountSourceIDs() []source.ID {
	infos := m.accountSourceInfos()
	out := make([]source.ID, 0, len(infos))
	for _, info := range infos {
		out = append(out, info.ID)
	}
	return out
}

func (m *Model) sourceCaps(id source.ID) source.Capability {
	if info, ok := m.sourceInfo(id); ok {
		return info.CapsMask
	}
	return 0
}

func (m *Model) sourceLoggedIn(id source.ID) bool {
	if m.users != nil {
		if u, ok := m.users[id]; ok {
			return u.LoggedIn
		}
	}
	if info, ok := m.sourceInfo(id); ok {
		return info.LoggedIn
	}
	return false
}

func (m *Model) sourceSupportsBrowse(id source.ID) bool {
	if m.isDaemonClient() {
		return m.sourceCaps(id).Has(source.CapBrowse)
	}
	return m.browseSource(id) != nil
}

func (m *Model) sourceSupportsTypedSearch(id source.ID) bool {
	if m.isDaemonClient() {
		if id != "" {
			if info, ok := m.sourceInfo(id); ok {
				return info.SupportsTypedSearch
			}
			return false
		}
		for _, info := range m.sourceInfos {
			if info.SupportsTypedSearch {
				return true
			}
		}
		return false
	}
	if m.sources == nil {
		return false
	}
	if id != "" {
		_, ok := source.AsTypedSearcher(m.sources.Get(id))
		return ok
	}
	for _, src := range m.sources.All() {
		if _, ok := source.AsTypedSearcher(src); ok {
			return true
		}
	}
	return false
}

func (m *Model) sourceLyricName(id source.ID) string {
	if info, ok := m.sourceInfo(id); ok && strings.TrimSpace(info.LyricName) != "" {
		return info.LyricName
	}
	if !m.isDaemonClient() && m.sources != nil {
		return m.sources.LyricName(id)
	}
	return "平台歌词"
}

func (m *Model) applyDaemonSourcesLoaded(msg daemonSourcesLoadedMsg) {
	if msg.err != nil {
		return
	}
	m.sourceInfos = msg.sources
	m.lyricProviders = msg.providers
	if m.lyricProviders == nil {
		m.lyricProviders = m.lyricProviderInfos()
	}
	m.browseRoots = msg.roots
	if m.users == nil {
		m.users = map[source.ID]source.User{}
	}
	for _, info := range msg.sources {
		if !info.SupportsLogin && !info.CapsMask.Has(source.CapAccount) {
			continue
		}
		if _, exists := m.users[info.ID]; !exists {
			m.users[info.ID] = source.User{
				ID:       info.UserID,
				Name:     info.Username,
				LoggedIn: info.LoggedIn,
			}
		}
	}
	if m.loginSource == "" {
		if ids := m.accountSourceIDs(); len(ids) > 0 {
			m.loginSource = ids[0]
		}
	}
	if m.discover != nil && m.discover.isRoots {
		m.discover.result.Entries = m.allBrowseRoots()
		m.discover.cursor = clampInt(m.discover.cursor, 0, max(0, len(m.discover.result.Entries)-1))
	}
}

func daemonAccountsToUsers(accounts []daemonAuthAccount) map[source.ID]source.User {
	out := make(map[source.ID]source.User, len(accounts))
	for _, acc := range accounts {
		if acc.Source == "" {
			continue
		}
		out[acc.Source] = source.User{
			ID:       acc.UserID,
			Name:     acc.Username,
			Avatar:   acc.Avatar,
			LoggedIn: acc.LoggedIn,
		}
	}
	return out
}

func daemonSearchResultToMsg(keyword string, page int, filter source.ID, kind source.SearchKind, res daemonSearchQueryResult, err error) searchMsg {
	msg := searchMsg{
		keyword: keyword,
		page:    page,
		source:  filter,
		kind:    kind,
		err:     err,
	}
	if res.Warning != "" {
		msg.warn = &daemonWarningErr{text: res.Warning}
	}
	if err != nil {
		return msg
	}
	if kind != source.SearchTracks {
		msg.typedEntries = toBrowseEntries(res.Entries)
		msg.hasMore = res.HasMore
		return msg
	}
	cands := make([]source.Candidate, 0, len(res.Candidates))
	for _, c := range res.Candidates {
		cands = append(cands, source.Candidate{
			Track: c.Track.toTrack(),
			VIP:   c.VIP,
		})
	}
	msg.candidates = cands
	msg.pages = res.Pages
	return msg
}

type daemonWarningErr struct{ text string }

func (e *daemonWarningErr) Error() string { return e.text }

func daemonPollLoginOnce(client *DaemonClient, srcID source.ID, key string) tea.Msg {
	if client == nil || key == "" {
		return qrPollMsg{source: srcID, err: &daemonWarningErr{text: "二维码已失效，按 r 重新获取"}}
	}
	ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
	defer cancel()
	res, err := client.AuthLoginPoll(ctx, string(srcID), key)
	return qrPollMsg{
		source: srcID,
		status: source.LoginStatus{
			Code:     res.Code,
			Message:  res.Message,
			LoggedIn: res.LoggedIn,
			Expired:  res.Expired,
		},
		err: err,
	}
}

func (m *Model) daemonCreatePlaylistCmd(title, kind string, localOnly bool, refs []string, pending []store.Song, switchToLibrary bool) tea.Cmd {
	client := m.daemon
	copiedRefs := append([]string(nil), refs...)
	copiedSongs := append([]store.Song(nil), pending...)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		p, err := client.CreatePlaylist(ctx, title, kind, localOnly, copiedRefs, copiedSongs)
		playlistName := "本地歌单"
		if kind == "mixin" {
			playlistName = "混合歌单"
		} else if localOnly {
			playlistName = "仅本机歌单"
		}
		notice := "已新建" + playlistName + "：" + p.Title
		if len(copiedSongs) == 1 {
			notice = "已新建" + playlistName + "并加入：" + p.Title
		} else if len(copiedSongs) > 1 {
			notice = fmt.Sprintf("已新建%s并加入：%s（%d 首）", playlistName, p.Title, len(copiedSongs))
		}
		return daemonPlaylistMutatedMsg{
			playlistID:      p.ID,
			notice:          notice,
			switchToLibrary: switchToLibrary,
			reloadPlaylists: true,
			err:             err,
		}
	}
}

func (m *Model) daemonBrowseCmd(ctx context.Context, cancel context.CancelFunc, ref source.BrowseRef, request, page int, authorsOnly bool, song *store.Song) tea.Cmd {
	client := m.daemon
	return func() tea.Msg {
		defer cancel()
		if song != nil {
			displayTitle := song.DisplayTitle()
			entries, err := client.BrowseProfiles(ctx, *song, authorsOnly)
			title := "歌手 / 用户主页 · " + displayTitle
			if authorsOnly {
				title = "当前播放 · 作者 · " + displayTitle
			}
			return browseMsg{
				request: request,
				result: source.BrowsePage{
					Title:   title,
					Entries: entries,
					Page:    1,
				},
				err: err,
			}
		}
		res, err := client.BrowsePage(ctx, ref, page)
		return browseMsg{request: request, result: res.BrowsePage, importable: res.Importable, err: err}
	}
}

func (m *Model) daemonOpenLinkCmd(raw string, fromPal bool) tea.Cmd {
	client := m.daemon
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		res, err := client.OpenLink(ctx, raw)
		return daemonOpenLinkMsg{raw: raw, fromPal: fromPal, result: res, err: err}
	}
}

func (m *Model) looksLikeSourceLink(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return true
	}
	prefix, _, hasPrefix := strings.Cut(lower, ":")
	for _, info := range m.allSourceInfos() {
		if hasPrefix && prefix != "" && strings.EqualFold(prefix, string(info.ID)) {
			return true
		}
		for _, hint := range info.URLHints {
			if hint := strings.ToLower(strings.TrimSpace(hint)); hint != "" && strings.Contains(lower, hint) {
				return true
			}
		}
	}
	return false
}

func (m *Model) handleDaemonFeatureMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch v := msg.(type) {
	case daemonSourcesLoadedMsg:
		firstLoad := m.sourceInfos == nil
		m.applyDaemonSourcesLoaded(v)
		var cmds []tea.Cmd
		if firstLoad && v.err == nil && m.current != nil {
			cmds = append(cmds, m.refreshLikeStatusCmd(*m.current))
		}
		if m.view == viewLogin && m.qr == nil && m.loginSource != "" {
			if _, ok := m.userFor(m.loginSource); !ok {
				cmds = append(cmds, m.ensureLoginQR())
			}
		}
		return tea.Batch(cmds...), true

	case daemonSettingsLoadedMsg:
		if v.err == nil {
			m.applyDaemonSettings(v.settings)
		}
		return nil, true

	case daemonLogoutDoneMsg:
		if v.err != nil {
			m.setError(v.err)
			return nil, true
		}
		return m.finishLogout(v.source, true), true

	case daemonPlaylistMutatedMsg:
		if v.err != nil {
			m.setError(v.err)
		} else if v.notice != "" {
			m.setNotice(v.notice, false)
		}
		if v.clearSelection {
			m.clearSelection()
		}
		if v.err == nil {
			if v.playlistID != "" {
				m.pendingPlaylistID = v.playlistID
			} else if v.reloadPlaylists {
				m.pendingPlaylistID = ""
			}
			if v.switchToLibrary {
				_ = m.switchView(viewLibrary)
			}
		}
		var cmds []tea.Cmd
		if v.reloadPlaylists && v.err == nil {
			cmds = append(cmds, m.loadLocalPlaylistsCmd())
		}
		if v.reloadSongs {
			cmds = append(cmds, m.loadSongsCmd(false))
		}
		return tea.Batch(cmds...), true

	case daemonMixRefsLoadedMsg:
		if m.mix == nil || m.mix.editingID != v.editingID {
			return nil, true
		}
		if v.err != nil {
			m.setError(v.err)
			return nil, true
		}
		m.mix.items, m.mix.selected = orderMixItems(m.mix.items, v.refs)
		m.mix.idx = clampInt(m.mix.idx, 0, max(0, len(m.mix.items)-1))
		return nil, true

	case daemonLocalAddDoneMsg:
		if v.err != nil {
			if m.picker != nil {
				m.picker.err = v.err.Error()
			}
			m.setError(v.err)
			return nil, true
		}
		m.picker = nil
		m.lastAddPlaylistID = v.target.ID
		if v.total <= 1 {
			m.setNotice(fmt.Sprintf("已加入歌单：%s", v.target.Title), false)
		} else {
			m.setNotice(fmt.Sprintf("已加入歌单：%s（%d 首）", v.target.Title, v.count), false)
		}
		return m.loadLocalPlaylistsCmd(), true

	case daemonMergeRefDoneMsg:
		if v.err != nil {
			if m.picker != nil {
				m.picker.err = v.err.Error()
			}
			m.setError(v.err)
			return nil, true
		}
		m.picker = nil
		if v.added {
			m.setNotice(fmt.Sprintf("已将「%s」引用到「%s」", v.sourceTitle, v.target.Title), false)
		} else {
			m.setNotice(fmt.Sprintf("「%s」已经引用了「%s」", v.target.Title, v.sourceTitle), false)
		}
		return m.loadLocalPlaylistsCmd(), true

	case daemonAliasLoadedMsg:
		if v.err != nil {
			return nil, true
		}
		if m.aliasEdit != nil && m.aliasEdit.song.ID == v.songID {
			if v.originalTitle != "" {
				m.aliasEdit.song.Title = v.originalTitle
			}
			prevCustom := strings.TrimSpace(m.aliasEdit.song.CustomTitle)
			nextCustom := strings.TrimSpace(v.customTitle)
			m.aliasEdit.song.CustomTitle = nextCustom
			if m.aliasEdit.input == prevCustom {
				m.aliasEdit.input = nextCustom
			}
		}
		if m.current != nil && m.current.ID == v.songID {
			nextCustom := strings.TrimSpace(v.customTitle)
			if m.current.CustomTitle != nextCustom {
				cur := *m.current
				cur.CustomTitle = nextCustom
				m.current = &cur
				return m.lyricsCmd(*m.current), true
			}
		}
		return nil, true

	case daemonOpenSourceResolvedMsg:
		if v.err != nil {
			m.setError(v.err)
			return nil, true
		}
		isCurrent := m.current != nil && v.song.ID != "" && m.current.ID == v.song.ID
		return m.executeOpenSourceTarget(v.target, isCurrent), true

	case daemonOpenLinkMsg:
		if v.err != nil {
			m.searchBusy = false
			if v.fromPal {
				m.setError(v.err)
				return nil, true
			}
			return m.searchCmd(v.raw, 1), true
		}
		if v.result.Matched {
			m.searchBusy = false
			switch v.result.Kind {
			case "track":
				if v.result.Song != nil {
					return m.playSong(v.result.Song.toSong()), true
				}
			case "browse":
				if v.result.BrowseRef != nil {
					return m.openBrowse(source.BrowseRef{
						Source: v.result.BrowseRef.Source,
						Kind:   v.result.BrowseRef.Kind,
						ID:     v.result.BrowseRef.ID,
					}), true
				}
			}
		}
		if v.fromPal {
			m.setNotice("不支持此主页或电台链接", true)
			return nil, true
		}
		return m.searchCmd(v.raw, 1), true

	case daemonClipLoadedMsg:
		if v.err == nil && m.current != nil && m.current.ID == v.songID {
			m.setActiveClip(v.songID, sanitizeClip(v.clip, m.duration))
		}
		return nil, true

	case daemonClipBeginMsg:
		if m.clip == nil || m.clip.songID != v.songID {
			return nil, true
		}
		m.clip.busy = false
		if v.err != nil {
			m.clip.err = v.err.Error()
			return nil, true
		}
		if v.durationMS > 0 && m.duration == 0 {
			m.duration = time.Duration(v.durationMS) * time.Millisecond
		}
		clip := sanitizeClip(v.clip, m.duration)
		m.clip.token = v.token
		m.clip.original = clip
		m.clip.startMS = clip.StartMS
		m.clip.endMS = clip.EndMS
		m.setActiveClip(v.songID, clip)
		return nil, true

	case daemonClipSavedMsg:
		if v.action == "preview" || v.action == "cancel" {
			if v.err != nil && m.clip != nil && m.clip.songID == v.songID {
				m.clip.err = v.err.Error()
			}
			return nil, true
		}
		if v.err != nil {
			if m.clip != nil && m.clip.songID == v.songID {
				m.clip.busy = false
				m.clip.err = v.err.Error()
			} else {
				m.setError(v.err)
			}
			return nil, true
		}
		m.setActiveClip(v.songID, sanitizeClip(v.clip, m.duration))
		if m.clip != nil && m.clip.songID == v.songID {
			m.clip = nil
		}
		if v.action == "clear" {
			m.setNotice("已清除片段设置", false)
		} else {
			m.setNotice("已保存片段，正在从起点重新播放", false)
		}
		return nil, true
	}
	return nil, false
}
