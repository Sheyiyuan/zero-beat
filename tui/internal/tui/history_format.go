package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// historyEventFilter 枚举时间线事件分类筛选条件。
type historyEventFilter int

const (
	historyFilterAll historyEventFilter = iota
	historyFilterPlayback
	historyFilterQueue
	historyFilterLibrary
	historyFilterCount
)

func (f historyEventFilter) label() string {
	switch f {
	case historyFilterPlayback:
		return "仅播放"
	case historyFilterQueue:
		return "仅队列"
	case historyFilterLibrary:
		return "仅曲库信号"
	default:
		return "全部"
	}
}

func (f historyEventFilter) matches(eventType string) bool {
	if f == historyFilterAll {
		return true
	}
	switch app.ActivityEventType(eventType) {
	case app.EventSessionStart, app.EventSessionStop, app.EventSessionInterrupted, app.EventSessionRestore,
		app.EventPlayStart, app.EventPause, app.EventResume, app.EventReplay, app.EventSeek,
		app.EventTrackComplete, app.EventTrackSkip, app.EventPlayStop, app.EventPlayFailed,
		app.EventModeChange, app.EventQualityChange, app.EventSleepTimerSet:
		return f == historyFilterPlayback
	case app.EventQueueAdd, app.EventQueueRemove, app.EventQueueReorder, app.EventQueueClear:
		return f == historyFilterQueue
	case app.EventPlaylistAdd, app.EventSongHide, app.EventSongUnhide, app.EventAliasSet, app.EventClipEdit:
		return f == historyFilterLibrary
	default:
		return false
	}
}

// historyEventLabel 返回操作时间线事件的中文语义标签。
func historyEventLabel(ev historyEventItem) string {
	switch app.ActivityEventType(ev.EventType) {
	case app.EventSessionStart:
		return "启动会话"
	case app.EventSessionStop:
		if payloadStr(ev.Payload, "state") == "paused" {
			return "暂停退出"
		}
		return "结束会话"
	case app.EventSessionInterrupted:
		return "硬退出中断"
	case app.EventSessionRestore:
		if payloadBoolVal(ev.Payload, "after_restart") {
			return "重启续播"
		}
		return "恢复会话"
	case app.EventPlayStart:
		if payloadBoolVal(ev.Payload, "after_restart") {
			return "重启续播"
		}
		return "起播"
	case app.EventPause:
		return "暂停"
	case app.EventResume:
		if payloadBoolVal(ev.Payload, "after_restart") {
			return "重启续播"
		}
		return "继续播放"
	case app.EventReplay:
		return "重播"
	case app.EventSeek:
		return "拖拽进度"
	case app.EventTrackComplete:
		return "完播"
	case app.EventTrackSkip:
		return "切歌"
	case app.EventPlayStop:
		return "停止播放"
	case app.EventPlayFailed:
		return "播放失败"
	case app.EventQueueAdd:
		return "加入队列"
	case app.EventQueueRemove:
		return "移除队列"
	case app.EventQueueReorder:
		return "调整队列"
	case app.EventQueueClear:
		return "清空队列"
	case app.EventModeChange:
		to := payloadStr(ev.Payload, "to")
		if to == "repeat_one" || to == "loop_one" {
			return "切单曲循环"
		}
		return "切换模式"
	case app.EventQualityChange:
		return "切换音质"
	case app.EventSleepTimerSet:
		return "睡眠定时"
	case app.EventPlaylistAdd:
		return "加入歌单"
	case app.EventSongHide:
		return "本地隐藏"
	case app.EventSongUnhide:
		if payloadBoolVal(ev.Payload, "unlocked") {
			return "解锁分 P"
		}
		return "取消隐藏"
	case app.EventAliasSet:
		return "设置别名"
	case app.EventClipEdit:
		return "编辑片段"
	default:
		if ev.EventType != "" {
			return ev.EventType
		}
		return "操作"
	}
}

// historyEventDetail 返回操作时间线事件的中文摘要细节。
func historyEventDetail(ev historyEventItem) string {
	var parts []string
	switch app.ActivityEventType(ev.EventType) {
	case app.EventSessionInterrupted:
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "已听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
		if ev.PositionMS > 0 {
			parts = append(parts, "停在 "+formatDuration(time.Duration(ev.PositionMS)*time.Millisecond))
		}
	case app.EventSessionStop:
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "实听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
	case app.EventSessionRestore:
		if ev.PositionMS > 0 {
			parts = append(parts, "断点 "+formatDuration(time.Duration(ev.PositionMS)*time.Millisecond))
		}
		if gap := payloadInt64Val(ev.Payload, "paused_gap_ms"); gap > 0 {
			parts = append(parts, "间隔 "+formatHumanDuration(time.Duration(gap)*time.Millisecond))
		}
	case app.EventPlayStart:
		if origin := payloadStr(ev.Payload, "origin"); origin != "" {
			parts = append(parts, historyOriginLabel(origin))
		}
		if payloadBoolVal(ev.Payload, "after_restart") {
			parts = append(parts, "上次暂停续播")
		}
	case app.EventPause:
		if ev.PositionMS > 0 {
			parts = append(parts, formatDuration(time.Duration(ev.PositionMS)*time.Millisecond))
		}
		if reason := payloadStr(ev.Payload, "reason"); reason == "sleep_timer" {
			parts = append(parts, "睡眠定时")
		}
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "实听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
	case app.EventResume:
		if ev.PositionMS > 0 {
			parts = append(parts, "从 "+formatDuration(time.Duration(ev.PositionMS)*time.Millisecond))
		}
	case app.EventReplay:
		if from := payloadInt64Val(ev.Payload, "from_ms"); from > 0 {
			parts = append(parts, "从 "+formatDuration(time.Duration(from)*time.Millisecond)+" 重播")
		}
		if cnt := payloadInt64Val(ev.Payload, "replay_count"); cnt > 1 {
			parts = append(parts, fmt.Sprintf("第 %d 次", cnt))
		}
	case app.EventSeek:
		from := payloadInt64Val(ev.Payload, "from_ms")
		to := payloadInt64Val(ev.Payload, "to_ms")
		if to == 0 && ev.PositionMS > 0 {
			to = ev.PositionMS
		}
		parts = append(parts, formatDuration(time.Duration(from)*time.Millisecond)+" → "+formatDuration(time.Duration(to)*time.Millisecond))
	case app.EventTrackComplete:
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "实听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
		if payloadStr(ev.Payload, "reason") == "clip_end" {
			parts = append(parts, "片段结束")
		}
	case app.EventTrackSkip:
		switch payloadStr(ev.Payload, "direction") {
		case "next":
			parts = append(parts, "下一首")
		case "prev":
			parts = append(parts, "上一首")
		case "switch":
			parts = append(parts, "切换曲目")
		}
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "实听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
	case app.EventPlayStop:
		if ms := payloadInt64Val(ev.Payload, "played_ms"); ms > 0 {
			parts = append(parts, "实听 "+formatDuration(time.Duration(ms)*time.Millisecond))
		}
	case app.EventPlayFailed:
		if errMsg := payloadStr(ev.Payload, "error"); errMsg != "" {
			parts = append(parts, errMsg)
		}
	case app.EventQueueAdd:
		if payloadStr(ev.Payload, "action") == "insert_next" {
			parts = append(parts, "插到下一首")
		} else {
			parts = append(parts, "追加末尾")
		}
	case app.EventQueueRemove:
		if payloadBoolVal(ev.Payload, "was_current") {
			parts = append(parts, "当前曲目")
		}
	case app.EventQueueReorder:
		from := payloadInt64Val(ev.Payload, "from_index")
		to := payloadInt64Val(ev.Payload, "to_index")
		if from != to {
			parts = append(parts, fmt.Sprintf("#%d → #%d", from+1, to+1))
		}
	case app.EventQueueClear:
		if n := payloadInt64Val(ev.Payload, "removed_count"); n > 0 {
			parts = append(parts, fmt.Sprintf("移除 %d 首", n))
		}
	case app.EventModeChange:
		from := historyModeLabel(payloadStr(ev.Payload, "from"))
		to := historyModeLabel(payloadStr(ev.Payload, "to"))
		if from != "" && to != "" {
			parts = append(parts, from+" → "+to)
		} else if to != "" {
			parts = append(parts, to)
		}
	case app.EventQualityChange:
		from := historyQualityLabel(payloadStr(ev.Payload, "from"))
		to := historyQualityLabel(payloadStr(ev.Payload, "to"))
		if from != "" && to != "" {
			parts = append(parts, from+" → "+to)
		} else if to != "" {
			parts = append(parts, to)
		}
	case app.EventSleepTimerSet:
		mins := payloadFloatVal(ev.Payload, "minutes")
		if mins <= 0 {
			parts = append(parts, "已关闭")
		} else {
			parts = append(parts, fmt.Sprintf("%.0f 分钟后暂停", mins))
		}
	case app.EventAliasSet:
		if alias := strings.TrimSpace(payloadStr(ev.Payload, "custom_title")); alias != "" {
			parts = append(parts, "→ "+alias)
		} else {
			parts = append(parts, "清除别名")
		}
	case app.EventClipEdit:
		startMS := payloadInt64Val(ev.Payload, "start_ms")
		endMS := payloadInt64Val(ev.Payload, "end_ms")
		if startMS == 0 && endMS == 0 {
			parts = append(parts, "清除片段")
		} else {
			parts = append(parts, formatDuration(time.Duration(startMS)*time.Millisecond)+"-"+formatDuration(time.Duration(endMS)*time.Millisecond))
		}
	}
	return strings.Join(parts, " · ")
}

func historyEndReasonLabel(reason string) string {
	switch reason {
	case "completed":
		return "完播"
	case "skipped":
		return "切歌"
	case "interrupted":
		return "中断"
	case "stopped":
		return "停止"
	case "failed":
		return "失败"
	case "playing":
		return "播中"
	default:
		return ""
	}
}

func historyModeLabel(mode string) string {
	switch mode {
	case "list_loop":
		return "列表循环"
	case "repeat_one", "loop_one":
		return "单曲循环"
	case "shuffle":
		return "随机播放"
	case "ordered":
		return "顺序播放"
	default:
		return mode
	}
}

func historyQualityLabel(q string) string {
	switch q {
	case "auto":
		return "自动"
	case "high":
		return "高音质"
	case "lossless":
		return "无损"
	default:
		return q
	}
}

func historyOriginLabel(origin string) string {
	switch origin {
	case "playlist":
		return "歌单"
	case "queue":
		return "队列"
	case "search":
		return "搜索"
	case "history":
		return "历史"
	case "fm":
		return "私人漫游"
	default:
		return origin
	}
}

func (m *Model) historySourceLabel(src string) string {
	src = strings.TrimSpace(src)
	if src == "" || strings.EqualFold(src, "unknown") {
		return "其他"
	}
	if info, ok := m.sourceInfo(source.ID(src)); ok && info.Name != "" {
		return info.Name
	}
	if src == string(source.Local) {
		return "本地"
	}
	return src
}

// formatRecentPlayMeta 构造最近播放行的实听/总时长、播次与状态标记。
func formatRecentPlayMeta(e historyRecentItem) string {
	durMS := e.DurationMS
	if durMS <= 0 && e.Song.Duration > 0 {
		durMS = int64(e.Song.Duration) * 1000
	}
	playedText := formatDuration(time.Duration(maxInt64(0, e.PlayedMS)) * time.Millisecond)
	if durMS > 0 {
		playedText += "/" + formatDuration(time.Duration(durMS)*time.Millisecond)
	}
	parts := []string{playedText}
	if e.PlayCount > 0 {
		parts = append(parts, fmt.Sprintf("×%d", e.PlayCount))
	}
	if e.SwitchedRepeatOne {
		parts = append(parts, "单曲循环")
	}
	if e.AfterRestart {
		parts = append(parts, "续播")
	}
	if e.ReplayCount > 0 {
		parts = append(parts, fmt.Sprintf("重播×%d", e.ReplayCount))
	}
	if label := historyEndReasonLabel(e.EndReason); label != "" {
		parts = append(parts, label)
	}
	return strings.Join(parts, " ")
}

func formatHistoryTimestamp(tsMS int64, now time.Time) string {
	if tsMS <= 0 {
		return "—"
	}
	t := time.UnixMilli(tsMS).Local()
	nowLocal := now.Local()
	diff := nowLocal.Sub(t)
	if diff >= 0 && diff < time.Minute {
		return "刚刚"
	}
	if diff >= 0 && diff < time.Hour {
		return fmt.Sprintf("%d分钟前", int(diff/time.Minute))
	}
	y1, m1, d1 := nowLocal.Date()
	y2, m2, d2 := t.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return t.Format("今天 15:04")
	}
	yesterday := nowLocal.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if yy == y2 && ym == m2 && yd == d2 {
		return t.Format("昨天 15:04")
	}
	return t.Format("01-02 15:04")
}

func formatEventClock(tsMS int64, now time.Time) string {
	if tsMS <= 0 {
		return "——:——"
	}
	t := time.UnixMilli(tsMS).Local()
	y1, m1, d1 := now.Local().Date()
	y2, m2, d2 := t.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return t.Format("15:04:05")
	}
	return t.Format("01-02 15:04")
}

func formatHumanDuration(d time.Duration) string {
	if d <= 0 {
		return "0秒"
	}
	totalSec := int64(d.Round(time.Second) / time.Second)
	if totalSec <= 0 {
		return "1秒"
	}
	h := totalSec / 3600
	m := (totalSec % 3600) / 60
	s := totalSec % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%d小时%d分", h, m)
	case m > 0:
		return fmt.Sprintf("%d分%d秒", m, s)
	default:
		return fmt.Sprintf("%d秒", s)
	}
}

func decodeEventPayload(raw string) map[string]any {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw[0] != '{' {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return nil
	}
	return m
}

func payloadStr(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v, _ := m[key].(string)
	return v
}

func payloadBoolVal(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	v, _ := m[key].(bool)
	return v
}

func payloadInt64Val(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	}
	return 0
}

func payloadFloatVal(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	switch v := m[key].(type) {
	case float64:
		return v
	case int64:
		return float64(v)
	case int:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	}
	return 0
}
