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

	"github.com/sheyiyuan/zero-beat/core/store"
)

const maxSyncPlaybackProgressEntries = 500

// playbackProgressRecord 以固定字段顺序编码单行紧凑 JSONL，保证跨设备导出逐字节确定。
type playbackProgressRecord struct {
	SongID     string `json:"song_id"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	UpdatedAt  int64  `json:"updated_at"`
}

func recordFromPlaybackProgress(entry store.PlaybackProgress) playbackProgressRecord {
	posMS := entry.PositionMS
	if posMS < 0 {
		posMS = 0
	}
	durMS := entry.DurationMS
	if durMS < 0 {
		durMS = 0
	}
	updatedAt := entry.UpdatedAt
	if updatedAt < 0 {
		updatedAt = 0
	}
	return playbackProgressRecord{
		SongID:     strings.TrimSpace(entry.SongID),
		PositionMS: posMS,
		DurationMS: durMS,
		UpdatedAt:  updatedAt,
	}
}

func playbackProgressFromRecord(rec playbackProgressRecord) store.PlaybackProgress {
	return store.PlaybackProgress{
		SongID:     strings.TrimSpace(rec.SongID),
		PositionMS: rec.PositionMS,
		DurationMS: rec.DurationMS,
		UpdatedAt:  rec.UpdatedAt,
	}
}

func canonicalPlaybackProgressBytes(entry store.PlaybackProgress) ([]byte, playbackProgressRecord, error) {
	rec := recordFromPlaybackProgress(entry)
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, playbackProgressRecord{}, err
	}
	return raw, rec, nil
}

// parsePlaybackProgressJSONL 解析 progress.jsonl 中的全部续播进度记录（含墓碑）。
func parsePlaybackProgressJSONL(data []byte) ([]store.PlaybackProgress, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out []store.PlaybackProgress
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec playbackProgressRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("第 %d 行 JSON 无效: %w", lineNo, err)
		}
		if strings.TrimSpace(rec.SongID) == "" {
			return nil, fmt.Errorf("第 %d 行缺少 song_id", lineNo)
		}
		if rec.PositionMS < 0 || rec.DurationMS < 0 || rec.UpdatedAt < 0 {
			return nil, fmt.Errorf("第 %d 行包含负数时间字段", lineNo)
		}
		out = append(out, playbackProgressFromRecord(rec))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validatePlaybackProgressJSONL(data []byte) error {
	_, err := parsePlaybackProgressJSONL(data)
	return err
}

type mergedProgressEntry struct {
	entry store.PlaybackProgress
	ts    int64
	raw   []byte
}

func capProgressBucket(bucket []mergedProgressEntry) []mergedProgressEntry {
	if len(bucket) <= maxSyncPlaybackProgressEntries {
		return bucket
	}
	sort.Slice(bucket, func(i, j int) bool {
		if bucket[i].ts != bucket[j].ts {
			return bucket[i].ts > bucket[j].ts
		}
		return bucket[i].entry.SongID < bucket[j].entry.SongID
	})
	return bucket[:maxSyncPlaybackProgressEntries]
}

// mergePlaybackProgressLWW 按 song_id 执行 Last-Write-Wins 合并：
// 跳过空 ID 与 local: 曲目；updated_at 较大者胜出，相等时按规范化紧凑 JSON 字节序较大者胜出，
// 确保任意两台设备以任意合并顺序都能逐字节收敛。活跃记录（position_ms>0）与清除墓碑（position_ms==0）
// 各自独立按 (updated_at DESC, song_id ASC) 裁剪至 500 条，最终合并结果按 song_id 升序返回。
func mergePlaybackProgressLWW(lists ...[]store.PlaybackProgress) ([]mergedProgressEntry, error) {
	byID := make(map[string]mergedProgressEntry)
	for _, list := range lists {
		for _, item := range list {
			raw, rec, err := canonicalPlaybackProgressBytes(item)
			if err != nil {
				return nil, err
			}
			if rec.SongID == "" || strings.HasPrefix(rec.SongID, "local:") {
				continue
			}
			cand := mergedProgressEntry{
				entry: playbackProgressFromRecord(rec),
				ts:    rec.UpdatedAt,
				raw:   raw,
			}
			cur, exists := byID[rec.SongID]
			if !exists || cand.ts > cur.ts || (cand.ts == cur.ts && bytes.Compare(cand.raw, cur.raw) > 0) {
				byID[rec.SongID] = cand
			}
		}
	}
	if len(byID) == 0 {
		return nil, nil
	}

	active := make([]mergedProgressEntry, 0, len(byID))
	tombstones := make([]mergedProgressEntry, 0)
	for _, item := range byID {
		if item.entry.PositionMS > 0 {
			active = append(active, item)
		} else {
			tombstones = append(tombstones, item)
		}
	}
	active = capProgressBucket(active)
	tombstones = capProgressBucket(tombstones)

	out := make([]mergedProgressEntry, 0, len(active)+len(tombstones))
	out = append(out, active...)
	out = append(out, tombstones...)
	sort.Slice(out, func(i, j int) bool { return out[i].entry.SongID < out[j].entry.SongID })
	return out, nil
}

func encodeMergedPlaybackProgress(entries []mergedProgressEntry) []byte {
	if len(entries) == 0 {
		return nil
	}
	var buf bytes.Buffer
	for _, item := range entries {
		buf.Write(item.raw)
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// mergeAndEncodePlaybackProgress 对多组续播进度执行 LWW 合并并编码为紧凑 JSONL。
func mergeAndEncodePlaybackProgress(lists ...[]store.PlaybackProgress) ([]byte, int, error) {
	merged, err := mergePlaybackProgressLWW(lists...)
	if err != nil {
		return nil, 0, err
	}
	if len(merged) == 0 {
		return nil, 0, nil
	}
	return encodeMergedPlaybackProgress(merged), len(merged), nil
}

// buildPlaybackProgressFile 将本机可同步续播进度（含墓碑）与已有仓库 progress.jsonl 做 LWW 合并导出。
func buildPlaybackProgressFile(in SnapshotInput, snap *Snapshot) error {
	if in.SkipProgress || in.Store == nil {
		return nil
	}
	localEntries, err := in.Store.ListSyncPlaybackProgress()
	if err != nil {
		return err
	}
	var existingEntries []store.PlaybackProgress
	if in.ExistingDir != "" {
		raw, rerr := readRepoFile(in.ExistingDir, ProgressFile)
		if rerr != nil {
			if !os.IsNotExist(rerr) {
				snap.Warnings = append(snap.Warnings, "读取已有续播进度失败："+ProgressFile+"（"+rerr.Error()+"）")
			}
		} else {
			parsed, perr := parsePlaybackProgressJSONL(raw)
			if perr != nil {
				snap.Warnings = append(snap.Warnings, "解析已有续播进度失败："+ProgressFile+"（"+perr.Error()+"）")
			} else {
				existingEntries = parsed
			}
		}
	}

	encoded, count, err := mergeAndEncodePlaybackProgress(existingEntries, localEntries)
	if err != nil {
		return err
	}
	if count == 0 {
		return nil
	}
	snap.Files[ProgressFile] = encoded
	snap.PlaybackProgress = count
	return nil
}

// importPlaybackProgress 读取仓库内 progress.jsonl，跳过本地曲目并按 LWW 规则写入 SQLite。
// KeepLocal 首次加入时若本机记录更新（updated_at 更大）或同时间戳字节序胜出，保留本机记录，随后导出合并再推送。
func importPlaybackProgress(in ImportInput) (int, []string) {
	var warnings []string
	raw, err := readRepoFile(in.Dir, ProgressFile)
	if err != nil {
		if !os.IsNotExist(err) {
			warnings = append(warnings, "读取续播进度失败："+ProgressFile+"（"+err.Error()+"）")
		}
		return 0, warnings
	}
	parsed, err := parsePlaybackProgressJSONL(raw)
	if err != nil {
		warnings = append(warnings, "解析续播进度失败："+ProgressFile+"（"+err.Error()+"）")
		return 0, warnings
	}
	if len(parsed) == 0 {
		return 0, warnings
	}

	merged, err := mergePlaybackProgressLWW(parsed)
	if err != nil {
		warnings = append(warnings, "合并远端续播进度失败："+err.Error())
		return 0, warnings
	}
	if len(merged) == 0 {
		return 0, warnings
	}

	songIDs := make([]string, len(merged))
	for i, item := range merged {
		songIDs[i] = item.entry.SongID
	}
	existing, err := in.Store.GetPlaybackProgressSyncBatch(songIDs)
	if err != nil {
		warnings = append(warnings, "读取本地续播进度失败："+err.Error())
		return 0, warnings
	}

	toUpsert := make([]store.PlaybackProgress, 0, len(merged))
	for _, item := range merged {
		local, ok := existing[item.entry.SongID]
		if !ok {
			toUpsert = append(toUpsert, item.entry)
			continue
		}
		localRaw, localRec, err := canonicalPlaybackProgressBytes(local)
		if err != nil {
			toUpsert = append(toUpsert, item.entry)
			continue
		}
		if item.ts < localRec.UpdatedAt {
			continue
		}
		if item.ts == localRec.UpdatedAt && bytes.Compare(item.raw, localRaw) <= 0 {
			continue
		}
		toUpsert = append(toUpsert, item.entry)
	}
	if len(toUpsert) == 0 {
		return 0, warnings
	}
	if err := in.Store.BatchUpsertPlaybackProgress(toUpsert); err != nil {
		warnings = append(warnings, "导入续播进度失败："+err.Error())
		return 0, warnings
	}
	return len(toUpsert), warnings
}

// resolvePlaybackProgressConflicts 自动合并 progress.jsonl 冲突：
// 读取 local 与 remote 两端记录，按 song_id 执行 LWW + 确定性字典序合并写回并暂存，
// 直接从 remaining 冲突列表移除，永不触发手动冲突事务。
func (c *Client) resolvePlaybackProgressConflicts(ctx context.Context, g *Git, paths []string, _ *Result) ([]string, error) {
	var remaining []string
	for _, path := range paths {
		if path != ProgressFile {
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
		var localEntries, remoteEntries []store.PlaybackProgress
		if hasOurs {
			localEntries, err = parsePlaybackProgressJSONL(ours)
			if err != nil {
				return nil, fmt.Errorf("解析本地续播进度冲突 %s: %w", path, err)
			}
		}
		if hasTheirs {
			remoteEntries, err = parsePlaybackProgressJSONL(theirs)
			if err != nil {
				return nil, fmt.Errorf("解析远端续播进度冲突 %s: %w", path, err)
			}
		}
		merged, count, err := mergeAndEncodePlaybackProgress(localEntries, remoteEntries)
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
