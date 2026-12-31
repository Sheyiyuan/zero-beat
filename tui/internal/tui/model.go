// Package tui 是 zero-beat 的终端界面。
package tui

import (
	"context"
	"io"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/lrclib"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
	"github.com/sheyiyuan/zero-beat/tui/internal/keymap"
)

var defaultKeys = keymap.Default()

// remotePlaylistsCleanupMarker 标记「清空旧远端歌单镜像」的一次性维护已执行。
const remotePlaylistsCleanupMarker = "maintenance.remote_playlists.cleared_v1"

type libraryFocus int

const (
	focusSongs libraryFocus = iota
	focusPlaylists
)

type notice struct {
	text   string
	isErr  bool
	isWarn bool
	at     time.Time
}

// Model 是 TUI 的全部状态。
type Model struct {
	width, height int
	view          view
	ctx           context.Context

	sources *source.Registry
	store   *store.Store
	engine  player.Engine
	daemon  *DaemonClient
	pc      *player.Controller
	quality source.Quality
	keys    *keymap.Keymap

	daemonPosBase           time.Duration
	daemonPosAt             time.Time
	daemonQueueRev          string
	daemonAutoGainSupported *bool
	sourceInfos             []daemonSourceInfo
	lyricProviders          []lyrics.ProviderInfo
	browseRoots             []source.BrowseEntry
	lastAddPlaylistID       string
	daemonThemeMode         string
	daemonThemePalette      string
	daemonDownloadTasks     []daemonDownloadTask
	downloadedSet           map[string]bool
	daemonSyncArchiveDir    string
	daemonSyncPendingTaskID string
	daemonSyncPendingKind   string

	disconnectPolicy         CoreDisconnectPolicy
	daemonDisconnected       bool
	daemonDisconnectGraceful bool
	daemonDisconnectReason   string
	daemonDisconnectCursor   int
	daemonReconnecting       bool
	daemonReconnectErr       string

	resolveCancel context.CancelFunc
	queueVersion  uint64

	users map[source.ID]source.User
	// nextSessionCheck 是下一次后台校验登录态的时间。
	nextSessionCheck time.Time
	// nextSessionRefresh 是下一次主动续期登录态的时间。
	nextSessionRefresh time.Time

	playlists          []store.Playlist
	playlistIdx        int
	songs              []store.Song
	songIdx            int
	songsBusy          bool
	remoteSyncGen      int
	remoteSyncProgress *app.RemoteSyncProgress
	libraryFocus       libraryFocus
	playingPlaylistID  string
	manage             *playlistManageState
	manageGen          int
	historySelected    bool
	history            historyState

	// 歌曲列表的批量选择：按歌曲 ID 记录，并绑定所属歌单。
	selectionIDs  map[string]bool
	selPlaylistID string
	selAnchor     int

	queue          []store.Song
	queueIdx       int
	queueCursor    int
	shuffleBase    []store.Song
	shuffleBaseIdx int
	shuffleFn      func([]store.Song) // 测试可注入确定性的洗牌

	current    *store.Song
	fmSource   string
	likedCache map[string]bool
	state      media.State
	position   time.Duration
	duration   time.Duration
	volume     float64
	compDB     float64
	// songCompDB 是当前曲目的额外补偿（相对全局），autoGain 是自动响度均衡开关。
	songCompDB float64
	autoGain   bool
	speed      float64
	mode       playMode
	muted      bool

	// 同步：页面状态、输入缓冲与冲突选择。口令只在本机内存里短暂停留。
	syncMgr    *syncpkg.Manager
	syncStatus syncpkg.Status
	syncBusy   bool
	// 仅本机数据计数：同步页用来提示「换设备不会丢」。
	localOnly       int
	localAnnotation int
	syncRev         uint64
	syncEdit        string
	syncInput       string
	syncPass        string
	syncCursor      int
	syncAck         bool
	syncConflicts   syncpkg.ConflictIndex
	syncChoices     map[string]syncpkg.Choice
	syncConflictIdx int

	// resumeAt > 0 表示当前只是恢复出来的会话，尚未真正起播；space 从这里继续。
	resumeAt       time.Duration
	retryCount     int
	lastPersist    time.Time
	awaitingStream bool
	playRequest    int

	// 下一首预解析结果；只缓存一首，过期或队列变化即作废。
	prefetch player.Prefetch

	lyricBase     []lyrics.Line
	lyricLines    []lyrics.Line
	lyricIdx      int  // 正在播放的歌词行
	lyricFocus    int  // 中央焦点行（浏览时由用户移动；-1 表示跟随播放行）
	lyricFollow   bool // 焦点是否跟随播放行
	lyricOffsetMS int
	lyricSource   string
	lyricLoaded   bool
	// 标记只属于当前这版歌词，翻译偏好在切歌后保留。
	lyricSelection       map[int]bool
	lyricHideTranslation bool
	// lyricOffsetKey 是当前这版歌词的来源层级（auto/portable/local），
	// offset 按它读写，换源不会把偏移写到别的来源上。
	lyricOffsetKey store.BindingScope
	// lyricGen 是歌词请求代号：切歌/绑定后丢弃迟到的旧响应。
	lyricGen      int
	lyricDegraded bool
	lyricWarning  string
	lyricBound    bool
	// lyricConfigWarned 保证 lyrics.toml 的降级提示只显示一次，不随切歌反复刷。
	lyricConfigWarned bool
	lrclib            *lrclib.Client

	searchEditing      bool
	searchInput        string
	searchKeyword      string
	searchResults      []source.Candidate
	searchTypedEntries []source.BrowseEntry
	searchTypedHasMore bool
	searchKind         source.SearchKind
	localResults       []store.Song
	localSearchHits    []semanticSearchHit
	localSearchGen     int
	tagFilter          tagSearchFilter
	searchMode         searchMode
	searchIdx          int
	searchBusy         bool
	searchPage         int
	searchPages        int
	searchSource       source.ID // 空表示全部音源

	downloads *downloader.Manager

	downloadItems        []downloadItem
	downloadIdx          int
	downloadsBusy        bool
	localFirst           bool
	desktopNotifications bool
	notifySound          bool
	notifyPetBubble      bool
	notifyMusicCard      bool
	mouseOff             bool // 关闭鼠标捕获（设置里关掉，或 ZERO_MOUSE=0）

	loginSource     source.ID
	qrCache         map[source.ID]*qrCacheEntry
	helpPopup       bool
	helpPopupOffset int
	aboutPopup      bool
	// content 是评论区/相关推荐浮层；请求带代号，迟到响应不会覆盖新歌曲。
	content         *contentPopup
	contentRequest  int
	browse          *browseState
	discover        *browseState
	browseRequest   int
	menu            *menuState
	lastClickAt     time.Time
	lastClickX      int
	lastClickY      int
	lastClickTarget hitTarget
	lastClickIndex  int

	folderSource source.ID
	folderItems  []source.Playlist
	folderIdx    int
	folderBusy   bool

	mix *mixState

	// lyricBind 是歌词来源浮层；打开期间独占按键。
	lyricBind        *lyricBindState
	lyricBindRequest int

	clip       *clipState
	clipCache  store.Clip
	clipSongID string

	picker *targetPickerState

	palette       *paletteState
	aliasEdit     *aliasEditState
	tagsFilter    *tagsFilterState
	tagsFilterGen int
	trackTags     *trackTagsState
	trackTagsGen  int

	marqueeSong   string
	marqueeOffset int
	lastMarqueeAt time.Time

	// listScroll 记录每个列表当前窗口起点；只在光标移出窗口时滚动。
	listScroll map[listScrollKey]int

	prompt            promptKind
	promptInput       string
	pendingPlaylistID string
	// pendingPlayPlaylist 为 true 时，当前歌单曲目载入完成后自动从头播放
	// （右键菜单「播放歌单」在异步载入期间点下时会置位）。
	pendingPlayPlaylist bool
	pendingAddSongs     []store.Song
	pendingDownloadID   string
	pendingCloudSource  source.ID
	helpOffset          int

	sleepUntil time.Time
	sleepSlot  int

	qr             *source.QRCode
	qrSource       source.ID
	qrPath         string
	qrASCII        string // 完整登录链接的二维码
	qrASCIICompact string // 去掉跟踪参数后的二维码，终端矮时用
	qrStatus       string

	// demoQuality 仅用于 zero demo 截图，真实运行时以引擎里的流为准。
	demoQuality string

	note notice
}

// New 构造界面模型，并恢复上次的音量、模式与队列。
func New(sources *source.Registry, st *store.Store, engine player.Engine, syncMgr *syncpkg.Manager) *Model {
	var cleaned bool
	if st != nil {
		cleaned, _ = st.CleanRemotePlaylistsOnce(remotePlaylistsCleanupMarker)
	}
	keys := defaultKeys
	var keyErr error
	var keyWarnings []string
	if path, err := config.KeymapPath(); err == nil {
		if loaded, warns, err := keymap.LoadWithWarnings(path); err != nil {
			keyErr = err
		} else {
			keys = loaded
			keyWarnings = warns
		}
	}
	m := &Model{
		ctx:              context.Background(),
		sources:          sources,
		store:            st,
		engine:           engine,
		quality:          source.QualityAuto,
		keys:             keys,
		lyricFocus:       -1,
		lyricFollow:      true,
		selAnchor:        -1,
		volume:           0.8,
		speed:            1.0,
		mode:             modeListLoop,
		state:            media.StateIdle,
		searchPage:       1,
		lrclib:           lrclib.New(),
		users:            map[source.ID]source.User{},
		qrCache:          map[source.ID]*qrCacheEntry{},
		syncMgr:          syncMgr,
		syncChoices:      map[string]syncpkg.Choice{},
		syncRev:          app.LibraryRevision(),
		disconnectPolicy: DisconnectSmart,
	}
	if sources != nil {
		for _, src := range sources.All() {
			// 本地源没有登录态，账号摘要只看有 CapAccount 的音源。
			if !src.Caps().Has(source.CapAccount) {
				continue
			}
			if u := src.User(); u.LoggedIn {
				m.users[src.ID()] = u
			}
		}
		if ids := sources.AccountIDs(); len(ids) > 0 {
			m.loginSource = ids[0]
		}
	}
	prefs := app.New(sources, st, nil).Preferences()
	m.volume = prefs.Volume
	m.compDB = prefs.CompDB
	if engine != nil {
		m.autoGain = prefs.AutoGain && engine.AutoGainSupported()
	} else {
		m.autoGain = prefs.AutoGain
	}
	m.mode = playMode(prefs.Mode)
	m.speed = normalizePlaybackSpeed(prefs.Speed)
	m.quality = prefs.Quality
	m.playingPlaylistID = prefs.PlayingPlaylist
	m.localFirst = prefs.LocalFirst
	m.desktopNotifications = prefs.DesktopNotifications
	m.notifySound = prefs.NotifySound
	m.notifyPetBubble = prefs.NotifyPetBubble
	m.notifyMusicCard = prefs.NotifyMusicCard
	m.mouseOff = !prefs.Mouse || os.Getenv("ZERO_MOUSE") == "0"
	if engine != nil {
		engine.SetVolume(m.volume)
		engine.SetCompensationDB(m.compDB)
		engine.SetAutoGain(m.autoGain)
		engine.SetSpeed(m.speed)
	}
	if cleaned {
		m.setNotice("已清理旧的远端歌单，按 f 重新导入", false)
	}
	if keyErr != nil {
		m.setNotice("快捷键配置无效，已回退默认："+keyErr.Error(), true)
	} else if len(keyWarnings) > 0 {
		m.setWarn("快捷键配置部分降级：" + strings.Join(keyWarnings, "；"))
	}
	p, themeErr := resolveTheme(st)
	applyTheme(p)
	if themeErr != nil {
		m.setNotice("主题配置无效，已回退："+themeErr.Error(), true)
	}
	if engine != nil && prefs.AutoGain && !m.autoGain {
		m.setWarn("当前 ffmpeg 不提供 loudnorm，自动响度均衡已关闭")
	}
	return m
}

// UseContext 绑定模型生命周期上下文（退出或取消时由调用方取消）。
func (m *Model) UseContext(ctx context.Context) { m.ctx = ctx }

func (m *Model) match(a keymap.Action, key tea.Key) bool {
	if m.keys == nil {
		return defaultKeys.Match(a, key)
	}
	return m.keys.Match(a, key)
}

func (m *Model) keyLabel(a keymap.Action) string {
	if m.keys == nil {
		return defaultKeys.Label(a)
	}
	return m.keys.Label(a)
}

// Init 启动定时器、事件监听与首批数据加载。
func (m *Model) Init() tea.Cmd {
	m.nextSessionCheck = time.Now().Add(sessionCheckInterval)
	m.nextSessionRefresh = time.Now().Add(sessionRefreshInterval)
	cmds := []tea.Cmd{
		tickCmd(),
		m.startupUsersCmd(),
		m.loadPlaylistsCmd(),
		m.loadDownloadedSetCmd(),
	}
	if m.isDaemonClient() {
		cmds = append(cmds,
			m.daemonFetchSnapshotCmd(),
			m.daemonFetchSourcesCmd(),
			m.daemonFetchDownloadTasksCmd(),
			m.syncStatusCmd(),
		)
	} else {
		if m.engine != nil {
			cmds = append(cmds, waitEngineCmd(m.engine.Events()))
		}
		cmds = append(cmds, m.restoreQueueCmd())
		if m.syncMgr != nil {
			m.syncMgr.Start()
			m.syncStatus = m.syncMgr.Status()
			cmds = append(cmds, waitSyncCmd(m.syncMgr))
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) ensureStored(song store.Song) store.Song {
	return m.service().UpsertSong(song)
}

// playerState 把视图镜像压成播放器快照。
func (m *Model) playerState() player.State {
	return player.State{
		Queue:          m.queue,
		Index:          m.queueIdx,
		Current:        m.current,
		PlaybackState:  m.state,
		Position:       m.position,
		Duration:       m.duration,
		Mode:           m.mode,
		Volume:         m.volume,
		CompDB:         m.compDB,
		SongCompDB:     m.songCompDB,
		AutoGain:       m.autoGain,
		Speed:          m.playbackSpeed(),
		Muted:          m.muted,
		ResumeAt:       m.resumeAt,
		Retry:          m.retryCount,
		Awaiting:       m.awaitingStream,
		Request:        m.playRequest,
		Prefetch:       m.prefetch,
		ShuffleBase:    m.shuffleBase,
		ShuffleBaseIdx: m.shuffleBaseIdx,
		SleepUntil:     m.sleepUntil,
		SleepSlot:      m.sleepSlot,
		Quality:        m.quality,
		LastPersist:    m.lastPersist,
	}
}

// applyPlayerState 把播放器快照拉回视图镜像。
func (m *Model) applyPlayerState(s player.State) {
	if m.queueIdx != s.Index {
		m.queueVersion++
	}
	// 从下载页起播等路径会直接换曲，缓冲期间不能再复制上一首的歌词。
	if m.current != nil && (s.Current == nil || m.current.ID != s.Current.ID) {
		m.clearLyrics()
	}
	m.queue = s.Queue
	m.queueIdx = s.Index
	m.current = s.Current
	m.state = s.PlaybackState
	m.position = s.Position
	m.duration = s.Duration
	m.mode = s.Mode
	m.volume = s.Volume
	m.compDB = s.CompDB
	m.songCompDB = s.SongCompDB
	m.autoGain = s.AutoGain
	m.speed = normalizePlaybackSpeed(s.Speed)
	m.muted = s.Muted
	m.resumeAt = s.ResumeAt
	m.retryCount = s.Retry
	m.awaitingStream = s.Awaiting
	m.playRequest = s.Request
	m.prefetch = s.Prefetch
	m.shuffleBase = s.ShuffleBase
	m.shuffleBaseIdx = s.ShuffleBaseIdx
	m.sleepUntil = s.SleepUntil
	m.sleepSlot = s.SleepSlot
	m.quality = s.Quality
	m.lastPersist = s.LastPersist
}

// controller 返回播放器控制器；首次使用时用当前镜像初始化。
func (m *Model) controller() *player.Controller {
	if m.pc == nil {
		m.pc = player.New(m.engine, m.service())
		m.pc.Load(m.playerState())
	}
	return m.pc
}

// withController 把镜像推给控制器，执行 fn 后再拉回。
func (m *Model) withController(fn func(*player.Controller)) {
	c := m.controller()
	if m.shuffleFn != nil {
		c.SetShuffleFunc(m.shuffleFn)
	}
	c.Load(m.playerState())
	fn(c)
	m.applyPlayerState(c.Export())
}

// withControllerBool 同 withController，但返回一个布尔结果。
func (m *Model) withControllerBool(fn func(*player.Controller) bool) bool {
	c := m.controller()
	if m.shuffleFn != nil {
		c.SetShuffleFunc(m.shuffleFn)
	}
	c.Load(m.playerState())
	got := fn(c)
	m.applyPlayerState(c.Export())
	return got
}

// sourceName 返回音源显示名；测试或极端情况下没有注册表时退回原始 ID。
func (m *Model) sourceName(id source.ID) string {
	if m.isDaemonClient() {
		if info, ok := m.sourceInfo(id); ok && info.Name != "" {
			return info.Name
		}
		return string(id)
	}
	if m.sources != nil {
		return m.sources.Name(id)
	}
	return string(id)
}

// sourceMark 返回列表行短标记；未知音源用 ? 兜底。
func (m *Model) sourceMark(id source.ID) string {
	if !m.isDaemonClient() {
		if src := m.sources.Get(id); src != nil && src.Mark() != "" {
			return src.Mark()
		}
	}
	if info, ok := m.sourceInfo(id); ok {
		if info.Mark != "" {
			return info.Mark
		}
		if info.Brand.BadgeText != "" {
			return info.Brand.BadgeText
		}
	}
	return "?"
}

func (m *Model) shutdown() {
	if m.isDaemonClient() {
		// 关窗不断音：薄客户端退出只断开事件流订阅，不停止后台 zero daemon 播放与任务。
		m.closeBrowse()
		m.closeContent()
		m.daemon.Close()
		return
	}
	m.releasePlaybackResolver()
	m.closeBrowse()
	m.closeContent()
	m.cancelDownloads()
	m.persistQueue()
	if m.syncMgr != nil {
		m.syncMgr.Close()
	}
	if closer, ok := m.engine.(io.Closer); ok {
		_ = closer.Close()
	}
}

func (m *Model) setNotice(text string, isErr bool) {
	m.note = notice{text: text, isErr: isErr, at: time.Now()}
}

// setWarn 显示黄色提示：不阻断操作，但需要用户知道（如快捷键配置被部分降级）。
func (m *Model) setWarn(text string) {
	m.note = notice{text: text, isWarn: true, at: time.Now()}
}

func (m *Model) setError(err error) {
	if err == nil {
		return
	}
	m.setNotice(err.Error(), true)
}

func (m *Model) isDownloaded(song store.Song) bool {
	if song.Source == "local" || len(m.downloadedSet) == 0 {
		return false
	}
	id := song.ID
	if id == "" {
		id = store.NormalizeSong(song).ID
	}
	return id != "" && m.downloadedSet[id]
}

func (m *Model) markDownloaded(songID string, downloaded bool) {
	if songID == "" {
		return
	}
	if downloaded {
		if m.downloadedSet == nil {
			m.downloadedSet = map[string]bool{}
		}
		m.downloadedSet[songID] = true
		return
	}
	delete(m.downloadedSet, songID)
}

func clampInt(v, low, high int) int {
	if v < low {
		return low
	}
	if v > high {
		return high
	}
	return v
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
