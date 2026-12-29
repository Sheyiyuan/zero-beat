package sync

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// ActivityPath 返回指定 UTC 月份（YYYY-MM）的行为日志在仓库中的相对路径。
func ActivityPath(monthUTC string) string {
	return ActivityDir + "/" + monthUTC + ".jsonl"
}

// activityMonthFromPath 从 activity/<YYYY-MM>.jsonl 提取合法月份；不匹配时返回空串。
func activityMonthFromPath(path string) string {
	if !strings.HasPrefix(path, ActivityDir+"/") || !strings.HasSuffix(path, ".jsonl") {
		return ""
	}
	month := strings.TrimSuffix(strings.TrimPrefix(path, ActivityDir+"/"), ".jsonl")
	if len(month) != 7 || strings.ContainsAny(month, "/\\\x00") {
		return ""
	}
	if _, err := time.Parse("2006-01", month); err != nil {
		return ""
	}
	return month
}

// activityRecord 以固定字段顺序编码单行 JSONL，保证跨设备导出逐字节确定。
type activityRecord struct {
	ID         string `json:"id"`
	TS         int64  `json:"ts"`
	SessionID  string `json:"session_id,omitempty"`
	PlayID     string `json:"play_id,omitempty"`
	DeviceID   string `json:"device_id,omitempty"`
	Client     string `json:"client,omitempty"`
	EventType  string `json:"event_type"`
	SongID     string `json:"song_id,omitempty"`
	PlaylistID string `json:"playlist_id,omitempty"`
	PositionMS int64  `json:"position_ms,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	SongTitle  string `json:"song_title,omitempty"`
	SongArtist string `json:"song_artist,omitempty"`
	SongSource string `json:"song_source,omitempty"`
	Payload    string `json:"payload,omitempty"`
}

func recordFromEvent(ev store.ActivityEvent) activityRecord {
	ev = sanitizeActivityEvent(ev)
	return activityRecord{
		ID:         ev.ID,
		TS:         ev.TS,
		SessionID:  ev.SessionID,
		PlayID:     ev.PlayID,
		DeviceID:   ev.DeviceID,
		Client:     ev.Client,
		EventType:  ev.EventType,
		SongID:     ev.SongID,
		PlaylistID: ev.PlaylistID,
		PositionMS: ev.PositionMS,
		DurationMS: ev.DurationMS,
		SongTitle:  ev.SongTitle,
		SongArtist: ev.SongArtist,
		SongSource: ev.SongSource,
		Payload:    ev.Payload,
	}
}

func eventFromRecord(rec activityRecord) store.ActivityEvent {
	return store.ActivityEvent{
		ID:         rec.ID,
		TS:         rec.TS,
		SessionID:  rec.SessionID,
		PlayID:     rec.PlayID,
		DeviceID:   rec.DeviceID,
		Client:     rec.Client,
		EventType:  rec.EventType,
		SongID:     rec.SongID,
		PlaylistID: rec.PlaylistID,
		PositionMS: rec.PositionMS,
		DurationMS: rec.DurationMS,
		SongTitle:  rec.SongTitle,
		SongArtist: rec.SongArtist,
		SongSource: rec.SongSource,
		Payload:    rec.Payload,
	}
}

// sanitizeActivityEvent 脱敏并规范化待同步事件：
// 对本地曲目（song_source=="local" 或 song_id 以 "local:" 开头）剥离任何可能泄露的本机路径。
func sanitizeActivityEvent(ev store.ActivityEvent) store.ActivityEvent {
	isLocal := ev.SongSource == "local" || strings.HasPrefix(ev.SongID, "local:")
	if isLocal {
		if looksLikeLocalPath(ev.SongTitle) {
			ev.SongTitle = filepath.Base(ev.SongTitle)
		}
		ev.Payload = sanitizePayloadJSON(ev.Payload, true)
		return ev
	}
	ev.Payload = sanitizePayloadJSON(ev.Payload, false)
	return ev
}

var localPathPayloadKeys = map[string]bool{
	"path":       true,
	"file_path":  true,
	"filepath":   true,
	"root_path":  true,
	"local_path": true,
	"file":       true,
	"dir":        true,
	"directory":  true,
	"url":        true,
}

func sanitizePayloadJSON(raw string, stripLocalPaths bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		if stripLocalPaths && looksLikeLocalPath(raw) {
			return ""
		}
		return raw
	}
	if stripLocalPaths {
		stripPathKeys(obj)
	}
	if len(obj) == 0 {
		return ""
	}
	encoded, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return string(encoded)
}

func stripPathKeys(obj map[string]any) {
	for k, v := range obj {
		if localPathPayloadKeys[strings.ToLower(k)] {
			delete(obj, k)
			continue
		}
		switch val := v.(type) {
		case string:
			if looksLikeLocalPath(val) {
				delete(obj, k)
			}
		case map[string]any:
			stripPathKeys(val)
			if len(val) == 0 {
				delete(obj, k)
			}
		}
	}
}

func looksLikeLocalPath(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "~/") || strings.HasPrefix(s, `\\`) || strings.HasPrefix(strings.ToLower(s), "file://") {
		return true
	}
	// Windows 盘符路径（如 C:\... 或 C:/...）
	if len(s) >= 3 && ((s[0] >= 'A' && s[0] <= 'Z') || (s[0] >= 'a' && s[0] <= 'z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	return false
}

// parseActivityJSONL 解析月度 JSONL 文件中的全部事件。
func parseActivityJSONL(data []byte) ([]store.ActivityEvent, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out []store.ActivityEvent
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec activityRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("第 %d 行 JSON 无效: %w", lineNo, err)
		}
		if strings.TrimSpace(rec.ID) == "" || strings.TrimSpace(rec.EventType) == "" {
			return nil, fmt.Errorf("第 %d 行缺少 id 或 event_type", lineNo)
		}
		out = append(out, eventFromRecord(rec))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validateActivityJSONL(data []byte) error {
	_, err := parseActivityJSONL(data)
	return err
}

// mergeAndEncodeActivity 对多组事件按 id 取并集去重、严格按 (ts ASC, id ASC) 排序并编码为紧凑 JSONL。
func mergeAndEncodeActivity(lists ...[]store.ActivityEvent) ([]byte, int, error) {
	byID := make(map[string]store.ActivityEvent)
	for _, list := range lists {
		for _, ev := range list {
			if strings.TrimSpace(ev.ID) == "" || strings.TrimSpace(ev.EventType) == "" {
				continue
			}
			sanitized := sanitizeActivityEvent(ev)
			if _, exists := byID[sanitized.ID]; !exists {
				byID[sanitized.ID] = sanitized
			}
		}
	}
	if len(byID) == 0 {
		return nil, 0, nil
	}
	merged := make([]store.ActivityEvent, 0, len(byID))
	for _, ev := range byID {
		merged = append(merged, ev)
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].TS != merged[j].TS {
			return merged[i].TS < merged[j].TS
		}
		return merged[i].ID < merged[j].ID
	})

	var buf bytes.Buffer
	for _, ev := range merged {
		line, err := json.Marshal(recordFromEvent(ev))
		if err != nil {
			return nil, 0, err
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), len(merged), nil
}

// buildActivityFiles 将本机按月分片的活动事件与已有仓库文件只增合并导出为 activity/<YYYY-MM>.jsonl。
func buildActivityFiles(in SnapshotInput, snap *Snapshot) error {
	if in.SkipActivity || in.Store == nil {
		return nil
	}
	monthSet := make(map[string]bool)
	localMonths, err := in.Store.ListActivityMonths()
	if err != nil {
		return err
	}
	for _, m := range localMonths {
		monthSet[m] = true
	}
	if in.ExistingDir != "" {
		entries, err := os.ReadDir(filepath.Join(in.ExistingDir, ActivityDir))
		if err != nil && !os.IsNotExist(err) {
			snap.Warnings = append(snap.Warnings, "读取已有 activity/ 失败："+err.Error())
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if m := activityMonthFromPath(ActivityDir + "/" + entry.Name()); m != "" {
				monthSet[m] = true
			}
		}
	}
	if len(monthSet) == 0 {
		return nil
	}
	months := make([]string, 0, len(monthSet))
	for m := range monthSet {
		months = append(months, m)
	}
	sort.Strings(months)

	for _, month := range months {
		localEvents, err := in.Store.ListActivityEventsByMonth(month)
		if err != nil {
			return err
		}
		var existingEvents []store.ActivityEvent
		relPath := ActivityPath(month)
		if in.ExistingDir != "" {
			if raw, rerr := readRepoFile(in.ExistingDir, relPath); rerr == nil {
				parsed, perr := parseActivityJSONL(raw)
				if perr != nil {
					snap.Warnings = append(snap.Warnings, "解析已有活动日志失败："+relPath+"（"+perr.Error()+"）")
				} else {
					existingEvents = parsed
				}
			} else if !os.IsNotExist(rerr) {
				snap.Warnings = append(snap.Warnings, "读取已有活动日志失败："+relPath+"（"+rerr.Error()+"）")
			}
		}
		encoded, count, err := mergeAndEncodeActivity(existingEvents, localEvents)
		if err != nil {
			return err
		}
		if count == 0 {
			continue
		}
		snap.Files[relPath] = encoded
		snap.ActivityEvents += count
	}
	return nil
}

// importActivity 扫描仓库内全部 activity/*.jsonl，幂等写入 SQLite 并重建受影响的 play_runs。
func importActivity(in ImportInput) (int, []string) {
	var warnings []string
	entries, err := os.ReadDir(filepath.Join(in.Dir, ActivityDir))
	if err != nil {
		if !os.IsNotExist(err) {
			warnings = append(warnings, "读取 activity/ 失败："+err.Error())
		}
		return 0, warnings
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if activityMonthFromPath(ActivityDir+"/"+entry.Name()) != "" {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	totalInserted := 0
	var affectedPlayIDs []string
	seenPlay := make(map[string]bool)

	for _, name := range names {
		relPath := ActivityDir + "/" + name
		raw, err := readRepoFile(in.Dir, relPath)
		if err != nil {
			warnings = append(warnings, "读取活动日志失败："+name+"（"+err.Error()+"）")
			continue
		}
		events, err := parseActivityJSONL(raw)
		if err != nil {
			warnings = append(warnings, "解析活动日志失败："+name+"（"+err.Error()+"）")
			continue
		}
		if len(events) == 0 {
			continue
		}
		inserted, playIDs, err := in.Store.AppendActivityEventsTracked(events)
		if err != nil {
			warnings = append(warnings, "导入活动日志失败："+name+"（"+err.Error()+"）")
			continue
		}
		totalInserted += inserted
		for _, pid := range playIDs {
			if !seenPlay[pid] {
				seenPlay[pid] = true
				affectedPlayIDs = append(affectedPlayIDs, pid)
			}
		}
	}

	if len(affectedPlayIDs) > 0 {
		if err := in.Store.ReconcilePlayRunsFromEvents(affectedPlayIDs); err != nil {
			warnings = append(warnings, "重建播放汇总失败："+err.Error())
		}
	}
	return totalInserted, warnings
}

// resolveActivityConflicts 自动合并所有 activity/*.jsonl 冲突：
// 读取 local 与 remote 两端事件，按 id 并集去重、按 (ts ASC, id ASC) 排序写回并暂存，
// 直接从 remaining 冲突列表移除，永远不触发手动冲突事务。
func (c *Client) resolveActivityConflicts(ctx context.Context, g *Git, paths []string, _ *Result) ([]string, error) {
	var remaining []string
	for _, path := range paths {
		if activityMonthFromPath(path) == "" {
			remaining = append(remaining, path)
			continue
		}
		ours, hasOurs, err := g.conflictFile(ctx, "local", path)
		if err != nil {
			return nil, err
		}
		theirs, hasTheirs, err := g.conflictFile(ctx, "remote", path)
		if err != nil {
			return nil, err
		}
		var localEvents, remoteEvents []store.ActivityEvent
		if hasOurs {
			localEvents, err = parseActivityJSONL(ours)
			if err != nil {
				return nil, fmt.Errorf("解析本地活动日志冲突 %s: %w", path, err)
			}
		}
		if hasTheirs {
			remoteEvents, err = parseActivityJSONL(theirs)
			if err != nil {
				return nil, fmt.Errorf("解析远端活动日志冲突 %s: %w", path, err)
			}
		}
		merged, count, err := mergeAndEncodeActivity(localEvents, remoteEvents)
		if err != nil {
			return nil, err
		}
		full := filepath.Join(c.repoPath(), filepath.FromSlash(path))
		if count == 0 {
			if err := removeIfExists(full); err != nil {
				return nil, err
			}
		} else {
			if err := writeFileAtomic(full, merged, 0o600); err != nil {
				return nil, err
			}
		}
		if err := g.AddPath(ctx, path); err != nil {
			return nil, err
		}
	}
	return remaining, nil
}
