package app

import (
	"math"
	"strconv"

	"github.com/sheyiyuan/zero-beat/core/source"
)

// Preferences 是跨会话保存的播放偏好。
type Preferences struct {
	Volume               float64
	CompDB               float64
	AutoGain             bool
	Speed                float64
	Quality              source.Quality
	Mode                 int
	PlayingPlaylist      string
	LocalFirst           bool
	Mouse                bool
	DesktopNotifications bool
	NotifySound          bool
	NotifyPetBubble      bool
	NotifyMusicCard      bool
}

func clampPlaybackSpeed(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 1.0
	}
	if v < 0.5 {
		return 0.5
	}
	if v > 2.0 {
		return 2.0
	}
	return v
}

// Preferences 从 settings 表读取播放偏好，并为缺失项提供默认值。
func (s *Service) Preferences() Preferences {
	prefs := Preferences{
		Volume:          0.8,
		Speed:           1.0,
		LocalFirst:      true,
		Mouse:           true,
		NotifyPetBubble: true,
		NotifyMusicCard: true,
	}
	if s.store == nil {
		return prefs
	}
	if v, err := strconv.ParseFloat(s.store.Setting("volume", "0.8"), 64); err == nil {
		prefs.Volume = v
	}
	if v, err := strconv.ParseFloat(s.store.Setting("comp_db", "0"), 64); err == nil {
		prefs.CompDB = v
	}
	if v, err := strconv.ParseFloat(s.store.Setting("playback_speed", "1"), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		prefs.Speed = clampPlaybackSpeed(v)
	}
	// 模式取值 0..3（列表循环 / 单曲 / 随机 / 顺序）；越界值按默认处理，
	// 这样旧版本二进制读到新配置也不会崩。
	if v, err := strconv.Atoi(s.store.Setting("mode", "0")); err == nil && v >= 0 && v <= 3 {
		prefs.Mode = v
	}
	if v, err := strconv.Atoi(s.store.Setting("quality", "0")); err == nil {
		prefs.Quality = source.ParseQuality(v)
	}
	prefs.PlayingPlaylist = s.store.Setting("playing_playlist", "")
	prefs.LocalFirst = s.store.Setting("local_first", "1") != "0"
	prefs.Mouse = s.store.Setting("mouse", "1") != "0"
	prefs.AutoGain = s.store.Setting("auto_gain", "0") != "0"
	prefs.DesktopNotifications = s.store.Setting("desktop_notifications", "0") != "0"
	prefs.NotifySound = s.store.Setting("notify_sound", "0") != "0"
	prefs.NotifyPetBubble = s.store.Setting("notify_pet_bubble", "1") != "0"
	prefs.NotifyMusicCard = s.store.Setting("notify_music_card", "1") != "0"
	return prefs
}

// SaveVolume 持久化音量。
func (s *Service) SaveVolume(v float64) {
	if s.store != nil {
		_ = s.store.SetSetting("volume", strconv.FormatFloat(v, 'f', 2, 64))
	}
}

// SaveCompDB 持久化全局响度补偿。
func (s *Service) SaveCompDB(v float64) {
	if s.store != nil {
		_ = s.store.SetSetting("comp_db", strconv.FormatFloat(v, 'f', 1, 64))
	}
}

// SaveAutoGain 持久化自动响度均衡开关。
func (s *Service) SaveAutoGain(enabled bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if enabled {
		value = "1"
	}
	_ = s.store.SetSetting("auto_gain", value)
}

// PlaybackSpeed 返回当前持久化的播放倍速（默认 1.0，范围 0.5–2.0）。
func (s *Service) PlaybackSpeed() float64 {
	return s.Preferences().Speed
}

// SaveSpeed 持久化播放倍速（夹断到 0.5–2.0）。
func (s *Service) SaveSpeed(v float64) {
	if s.store == nil {
		return
	}
	v = clampPlaybackSpeed(v)
	_ = s.store.SetSetting("playback_speed", strconv.FormatFloat(v, 'f', 2, 64))
}

// SongCompDB 读取单曲额外补偿（dB，相对全局）。
func (s *Service) SongCompDB(songID string) float64 {
	if s.store == nil || songID == "" {
		return 0
	}
	v, err := s.store.SongCompDB(songID)
	if err != nil {
		return 0
	}
	return v
}

// SaveSongCompDB 持久化单曲额外补偿。
func (s *Service) SaveSongCompDB(songID string, v float64) {
	if s.store == nil || songID == "" {
		return
	}
	defer bumpLibraryRevision()
	_ = s.store.SetSongCompDB(songID, v)
}

// SaveQuality 持久化音质偏好。
func (s *Service) SaveQuality(q source.Quality) {
	if s.store != nil {
		_ = s.store.SetSetting("quality", strconv.Itoa(int(q)))
	}
}

// SaveMode 持久化播放模式。
func (s *Service) SaveMode(mode int) {
	if s.store != nil {
		_ = s.store.SetSetting("mode", strconv.Itoa(mode))
	}
}

// SavePlayingPlaylist 持久化当前正在播放的歌单。
func (s *Service) SavePlayingPlaylist(id string) {
	if s.store != nil {
		_ = s.store.SetSetting("playing_playlist", id)
	}
}

// LocalFirstEnabled 返回「已下载歌曲优先本地播放」开关当前是否开启。
// store 为 nil（测试/纯搜索场景）时按开启处理。
func (s *Service) LocalFirstEnabled() bool {
	if s.store == nil {
		return true
	}
	return s.store.Setting("local_first", "1") != "0"
}

// SaveMouse 持久化鼠标捕获开关。
func (s *Service) SaveMouse(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("mouse", value)
}

// SaveLocalFirst 持久化「已下载歌曲优先本地播放」开关。
func (s *Service) SaveLocalFirst(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("local_first", value)
}

// DesktopNotificationsEnabled 返回桌面通知开关当前是否开启（默认关闭）。
func (s *Service) DesktopNotificationsEnabled() bool {
	if s.store == nil {
		return false
	}
	return s.store.Setting("desktop_notifications", "0") != "0"
}

// SaveDesktopNotifications 持久化桌面通知开关。
func (s *Service) SaveDesktopNotifications(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("desktop_notifications", value)
}

// NotifySoundEnabled 返回通知提示音开关当前是否开启（默认关闭，静音）。
func (s *Service) NotifySoundEnabled() bool {
	if s.store == nil {
		return false
	}
	return s.store.Setting("notify_sound", "0") != "0"
}

// SaveNotifySound 持久化通知提示音开关。
func (s *Service) SaveNotifySound(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("notify_sound", value)
}

// NotifyPetBubbleEnabled 返回桌宠切歌气泡开关当前是否开启（默认开启）。
func (s *Service) NotifyPetBubbleEnabled() bool {
	if s.store == nil {
		return true
	}
	return s.store.Setting("notify_pet_bubble", "1") != "0"
}

// SaveNotifyPetBubble 持久化桌宠切歌气泡开关。
func (s *Service) SaveNotifyPetBubble(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("notify_pet_bubble", value)
}

// NotifyMusicCardEnabled 返回桌宠音乐卡片开关当前是否开启（默认开启）。
func (s *Service) NotifyMusicCardEnabled() bool {
	if s.store == nil {
		return true
	}
	return s.store.Setting("notify_music_card", "1") != "0"
}

// SaveNotifyMusicCard 持久化桌宠音乐卡片开关。
func (s *Service) SaveNotifyMusicCard(on bool) {
	if s.store == nil {
		return
	}
	value := "0"
	if on {
		value = "1"
	}
	_ = s.store.SetSetting("notify_music_card", value)
}
