// Package tray 提供跨平台系统托盘抽象。
// Linux 平台通过纯 D-Bus（org.kde.StatusNotifierItem + com.canonical.dbusmenu）实现，
// 其余平台提供 no-op 实现，不引入任何 CGo 依赖。
package tray

import "context"

// PlaybackStatus 表示托盘展示的播放状态。
type PlaybackStatus string

const (
	PlaybackStopped PlaybackStatus = "stopped"
	PlaybackPlaying PlaybackStatus = "playing"
	PlaybackPaused  PlaybackStatus = "paused"
)

// IconPixmap 描述一张 RGBA 像素图标（每像素 4 字节，顺序为 R, G, B, A）。
// Linux SNI 导出时会自动转换为规范要求的网络字节序 ARGB32（A, R, G, B）。
type IconPixmap struct {
	Width  int
	Height int
	RGBA   []byte
}

// State 是推送给系统托盘的展示状态快照。
type State struct {
	Playback    PlaybackStatus // 播放状态：stopped / playing / paused
	Title       string         // 当前曲目标题；空表示空闲
	Subtitle    string         // 歌手或副标题
	Tooltip     string         // 自定义悬浮提示正文；为空时根据 Title/Subtitle/Playback 自动生成
	IconName    string         // freedesktop 主题图标名；为空且无 IconPixmaps 时优先使用内置默认图标，再回退默认图标名
	IconPixmaps []IconPixmap   // 可选 RGBA 像素图标数据（支持多尺寸）；为空且无 IconName 时使用 DefaultIconPixmaps()
}

// Callbacks 定义托盘用户交互回调，任意字段均可为 nil。
type Callbacks struct {
	OnActivate  func() // 左键点击托盘图标或点击「打开窗口」
	OnPlayPause func() // 中键点击托盘图标或点击「播放 / 暂停」
	OnNext      func() // 点击「下一首」
	OnPrev      func() // 点击「上一首」
	OnQuit      func() // 点击「退出 Zero」（触发 core.shutdown）
}

// Service 定义系统托盘服务生命周期与状态更新接口。
type Service interface {
	// Start 启动托盘并注册到桌面环境。
	// 当桌面环境缺少 D-Bus 会话总线或 StatusNotifierWatcher 时应优雅降级，
	// 不 panic、不阻塞调用方启动流程。ctx 取消时自动清理退出。
	Start(ctx context.Context) error
	// Update 更新托盘展示状态（标题、提示、图标与右键菜单）。线程安全。
	Update(state State)
	// Close 停止托盘并释放底层资源。幂等。
	Close() error
}
