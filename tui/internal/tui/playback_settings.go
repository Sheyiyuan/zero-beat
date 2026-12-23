package tui

import (
	"bytes"
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

type playbackSettings struct {
	volume, compDB, songCompDB  float64
	muted, autoGain, localFirst bool
	quality                     source.Quality
	sleepUntil                  time.Time
}

func (m *Model) playbackSettings() playbackSettings {
	return playbackSettings{
		volume: m.volume, compDB: m.compDB, songCompDB: m.songCompDB,
		muted: m.muted, autoGain: m.autoGain, localFirst: m.localFirst,
		quality: m.quality, sleepUntil: m.sleepUntil,
	}
}

func qualityName(quality source.Quality) string {
	switch quality {
	case source.QualityHigh:
		return "high"
	case source.QualityLossless:
		return "lossless"
	default:
		return "auto"
	}
}

func (settings playbackSettings) fields() map[string]any {
	var sleepUntil any
	if !settings.sleepUntil.IsZero() {
		sleepUntil = settings.sleepUntil.UTC().Format(time.RFC3339Nano)
	}
	return map[string]any{
		"volume": settings.volume, "muted": settings.muted, "quality": qualityName(settings.quality),
		"auto_gain": settings.autoGain, "local_first": settings.localFirst,
		"comp_db": settings.compDB, "song_comp_db": settings.songCompDB, "sleep_until": sleepUntil,
	}
}

func (m *Model) recordSettingsChanges(before playbackSettings) {
	after := m.playbackSettings()
	if before == after {
		return
	}
	previous, changes := before.fields(), after.fields()
	for field, value := range changes {
		if previous[field] == value {
			delete(changes, field)
		}
	}
	if len(changes) != 0 {
		m.PlaybackEvents().Append("playback_settings_changed", map[string]any{"changes": changes})
	}
}

func (m *Model) setPlaybackVolume(volume float64) {
	m.withController(func(c *player.Controller) { c.SetVolume(clamp01(volume)) })
	m.service().SaveVolume(m.volume)
}

func (m *Model) setRPCPlaybackSetting(raw json.RawMessage) (any, *control.RPCError, tea.Cmd) {
	var params struct {
		Key   string          `json:"key"`
		Value json.RawMessage `json:"value"`
	}
	if err := control.DecodeParams(raw, &params); err != nil {
		return nil, err, nil
	}
	if len(params.Value) == 0 || bytes.Equal(bytes.TrimSpace(params.Value), []byte("null")) {
		return nil, control.InvalidParams("缺少设置值"), nil
	}
	var cmd tea.Cmd
	switch params.Key {
	case "muted", "mute", "auto_gain", "local_first":
		var value bool
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("设置值必须是布尔值"), nil
		}
		switch params.Key {
		case "muted", "mute":
			if m.muted != value {
				m.toggleMute()
			}
		case "auto_gain":
			if m.autoGain != value {
				if m.engine != nil && !m.engine.AutoGainSupported() {
					return nil, control.Conflict("当前引擎不支持响度均衡"), nil
				}
				cmd = m.toggleAutoGain()
			}
		case "local_first":
			if m.localFirst != value {
				m.localFirst = value
				m.service().SaveLocalFirst(value)
			}
		}
	case "quality":
		var value string
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("音质必须为 auto、high 或 lossless"), nil
		}
		quality := source.QualityAuto
		switch value {
		case "auto":
		case "high":
			quality = source.QualityHigh
		case "lossless":
			quality = source.QualityLossless
		default:
			return nil, control.InvalidParams("音质必须为 auto、high 或 lossless"), nil
		}
		if m.quality != quality {
			m.withController(func(c *player.Controller) {
				c.SetQuality(quality)
				c.PrefetchCache().Clear()
			})
			m.service().SaveQuality(quality)
		}
	case "comp_db", "song_comp_db", "sleep_minutes", "sleep":
		var value float64
		if json.Unmarshal(params.Value, &value) != nil {
			return nil, control.InvalidParams("设置值必须是数字"), nil
		}
		switch params.Key {
		case "comp_db":
			if value < -20 || value > 12 {
				return nil, control.InvalidParams("全局音量补偿必须在 -20 到 12 dB 之间"), nil
			}
			m.changeComp(value - m.compDB)
		case "song_comp_db":
			if m.current == nil {
				return nil, control.Conflict("当前没有曲目"), nil
			}
			if value < -12 || value > 12 {
				return nil, control.InvalidParams("单曲音量补偿必须在 -12 到 12 dB 之间"), nil
			}
			m.changeSongComp(value - m.songCompDB)
		case "sleep_minutes", "sleep":
			if value < 0 || value > 1440 {
				return nil, control.InvalidParams("定时范围为 0 到 1440 分钟"), nil
			}
			m.withController(func(c *player.Controller) { c.SetSleep(time.Duration(value * float64(time.Minute))) })
		}
	default:
		return nil, control.InvalidParams("未知播放设置"), nil
	}
	return m.playbackSettings().fields(), nil, cmd
}
