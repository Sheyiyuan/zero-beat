package sync

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// TagShard 返回曲目 ID 对应的 16 桶十六进制分片名（0-f），基于 sha256(song_id) 首 nibble。
func TagShard(songID string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(songID)))
	return fmt.Sprintf("%x", sum[0]>>4)
}

// TagShardPath 返回分片文件在同步仓库中的相对路径（tags/<0-f>.jsonl）。
func TagShardPath(shard string) string {
	return TagsDir + "/" + shard + ".jsonl"
}

// tagShardFromPath 从 tags/<0-f>.jsonl 提取合法分片名；不匹配时返回空串。
func tagShardFromPath(path string) string {
	if !strings.HasPrefix(path, TagsDir+"/") || !strings.HasSuffix(path, ".jsonl") {
		return ""
	}
	shard := strings.TrimSuffix(strings.TrimPrefix(path, TagsDir+"/"), ".jsonl")
	if len(shard) != 1 {
		return ""
	}
	c := shard[0]
	if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
		return shard
	}
	return ""
}

// trackTagRecord 以固定字段顺序编码单行紧凑 JSONL，保证跨设备导出逐字节确定。
type trackTagRecord struct {
	SongID       string   `json:"song_id"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental,omitempty"`
	Energy       string   `json:"energy"`
	UpdatedAt    int64    `json:"updated_at"`
}

func normalizeSyncTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		t := strings.TrimSpace(raw)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	return out
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	b := *v
	return &b
}

func recordFromTrackTags(entry store.TrackTags) trackTagRecord {
	var updatedAt int64
	if !entry.UpdatedAt.IsZero() {
		updatedAt = entry.UpdatedAt.Unix()
	}
	return trackTagRecord{
		SongID:       strings.TrimSpace(entry.SongID),
		Tags:         normalizeSyncTags(entry.Tags),
		Summary:      strings.TrimSpace(entry.Summary),
		Instrumental: cloneBoolPtr(entry.Instrumental),
		Energy:       strings.TrimSpace(entry.Energy),
		UpdatedAt:    updatedAt,
	}
}

func trackTagsFromRecord(rec trackTagRecord) store.TrackTags {
	var updatedAt time.Time
	if rec.UpdatedAt > 0 {
		updatedAt = time.Unix(rec.UpdatedAt, 0)
	} else {
		updatedAt = time.Unix(0, 0)
	}
	return store.TrackTags{
		SongID:       strings.TrimSpace(rec.SongID),
		Tags:         normalizeSyncTags(rec.Tags),
		Summary:      strings.TrimSpace(rec.Summary),
		Instrumental: cloneBoolPtr(rec.Instrumental),
		Energy:       strings.TrimSpace(rec.Energy),
		UpdatedAt:    updatedAt,
	}
}

func canonicalTrackTagBytes(entry store.TrackTags) ([]byte, trackTagRecord, error) {
	rec := recordFromTrackTags(entry)
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, trackTagRecord{}, err
	}
	return raw, rec, nil
}

// parseTrackTagsJSONL 解析单个分片 JSONL 文件中的全部曲目标签记录。
func parseTrackTagsJSONL(data []byte) ([]store.TrackTags, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var out []store.TrackTags
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec trackTagRecord
		if err := json.Unmarshal(line, &rec); err != nil {
			return nil, fmt.Errorf("第 %d 行 JSON 无效: %w", lineNo, err)
		}
		if strings.TrimSpace(rec.SongID) == "" {
			return nil, fmt.Errorf("第 %d 行缺少 song_id", lineNo)
		}
		out = append(out, trackTagsFromRecord(rec))
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func validateTrackTagsJSONL(data []byte) error {
	_, err := parseTrackTagsJSONL(data)
	return err
}

type mergedTagEntry struct {
	entry store.TrackTags
	ts    int64
	raw   []byte
}

// mergeTrackTagsLWW 按 song_id 执行 Last-Write-Wins 合并：
// 跳过 local: 曲目；updated_at 较大者胜出，相等时按规范化紧凑 JSON 字节序较大者胜出，
// 确保任意两台设备以任意合并顺序都能逐字节收敛。返回按 song_id 升序排列的结果。
func mergeTrackTagsLWW(lists ...[]store.TrackTags) ([]mergedTagEntry, error) {
	byID := make(map[string]mergedTagEntry)
	for _, list := range lists {
		for _, item := range list {
			raw, rec, err := canonicalTrackTagBytes(item)
			if err != nil {
				return nil, err
			}
			if rec.SongID == "" || strings.HasPrefix(rec.SongID, "local:") {
				continue
			}
			cand := mergedTagEntry{
				entry: trackTagsFromRecord(rec),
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
	out := make([]mergedTagEntry, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].entry.SongID < out[j].entry.SongID })
	return out, nil
}

func encodeMergedTrackTags(entries []mergedTagEntry) []byte {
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

// mergeAndEncodeTrackTags 对多组标签执行 LWW 合并并编码为紧凑 JSONL。
func mergeAndEncodeTrackTags(lists ...[]store.TrackTags) ([]byte, int, error) {
	merged, err := mergeTrackTagsLWW(lists...)
	if err != nil {
		return nil, 0, err
	}
	if len(merged) == 0 {
		return nil, 0, nil
	}
	return encodeMergedTrackTags(merged), len(merged), nil
}

// buildTrackTagsFiles 将本机可同步曲目标签与已有仓库 tags/*.jsonl 做 LWW 合并，
// 按 sha256(song_id) 首 nibble 分片写入 tags/<0-f>.jsonl，空分片不写出。
func buildTrackTagsFiles(in SnapshotInput, snap *Snapshot) error {
	if in.Store == nil {
		return nil
	}
	localTags, err := in.Store.ListSyncTrackTags()
	if err != nil {
		return err
	}
	var existingTags []store.TrackTags
	if in.ExistingDir != "" {
		entries, err := os.ReadDir(filepath.Join(in.ExistingDir, TagsDir))
		if err != nil && !os.IsNotExist(err) {
			snap.Warnings = append(snap.Warnings, "读取已有 tags/ 失败："+err.Error())
		}
		var names []string
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			if tagShardFromPath(TagsDir+"/"+entry.Name()) != "" {
				names = append(names, entry.Name())
			}
		}
		sort.Strings(names)
		for _, name := range names {
			relPath := TagsDir + "/" + name
			raw, rerr := readRepoFile(in.ExistingDir, relPath)
			if rerr != nil {
				if !os.IsNotExist(rerr) {
					snap.Warnings = append(snap.Warnings, "读取已有标签分片失败："+relPath+"（"+rerr.Error()+"）")
				}
				continue
			}
			parsed, perr := parseTrackTagsJSONL(raw)
			if perr != nil {
				snap.Warnings = append(snap.Warnings, "解析已有标签分片失败："+relPath+"（"+perr.Error()+"）")
				continue
			}
			existingTags = append(existingTags, parsed...)
		}
	}

	merged, err := mergeTrackTagsLWW(existingTags, localTags)
	if err != nil {
		return err
	}
	if len(merged) == 0 {
		return nil
	}

	buckets := make(map[string][]mergedTagEntry, 16)
	for _, item := range merged {
		shard := TagShard(item.entry.SongID)
		buckets[shard] = append(buckets[shard], item)
	}
	shards := make([]string, 0, len(buckets))
	for shard := range buckets {
		shards = append(shards, shard)
	}
	sort.Strings(shards)

	for _, shard := range shards {
		encoded := encodeMergedTrackTags(buckets[shard])
		if len(encoded) == 0 {
			continue
		}
		snap.Files[TagShardPath(shard)] = encoded
	}
	snap.TrackTags = len(merged)
	return nil
}

// importTrackTags 扫描仓库内全部 tags/<0-f>.jsonl，跳过本地曲目并按 LWW 规则写入 SQLite。
// KeepLocal 首次加入时若本机记录更新（updated_at 更大）会保留本机记录，随后导出合并再推送。
func importTrackTags(in ImportInput) (int, []string) {
	var warnings []string
	entries, err := os.ReadDir(filepath.Join(in.Dir, TagsDir))
	if err != nil {
		if !os.IsNotExist(err) {
			warnings = append(warnings, "读取 tags/ 失败："+err.Error())
		}
		return 0, warnings
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if tagShardFromPath(TagsDir+"/"+entry.Name()) != "" {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)

	var remoteAll []store.TrackTags
	for _, name := range names {
		relPath := TagsDir + "/" + name
		raw, err := readRepoFile(in.Dir, relPath)
		if err != nil {
			warnings = append(warnings, "读取标签分片失败："+name+"（"+err.Error()+"）")
			continue
		}
		parsed, err := parseTrackTagsJSONL(raw)
		if err != nil {
			warnings = append(warnings, "解析标签分片失败："+name+"（"+err.Error()+"）")
			continue
		}
		remoteAll = append(remoteAll, parsed...)
	}
	if len(remoteAll) == 0 {
		return 0, warnings
	}

	merged, err := mergeTrackTagsLWW(remoteAll)
	if err != nil {
		warnings = append(warnings, "合并远端标签失败："+err.Error())
		return 0, warnings
	}
	if len(merged) == 0 {
		return 0, warnings
	}

	songIDs := make([]string, len(merged))
	for i, item := range merged {
		songIDs[i] = item.entry.SongID
	}
	existing, err := in.Store.GetTrackTagsBatch(songIDs)
	if err != nil {
		warnings = append(warnings, "读取本地曲目标签失败："+err.Error())
		return 0, warnings
	}

	toUpsert := make([]store.TrackTags, 0, len(merged))
	for _, item := range merged {
		local, ok := existing[item.entry.SongID]
		if !ok {
			toUpsert = append(toUpsert, item.entry)
			continue
		}
		localRaw, localRec, err := canonicalTrackTagBytes(local)
		if err != nil {
			toUpsert = append(toUpsert, item.entry)
			continue
		}
		if item.ts < localRec.UpdatedAt {
			continue
		}
		if item.ts == localRec.UpdatedAt {
			if bytes.Equal(item.raw, localRaw) {
				continue
			}
			if in.KeepLocal && bytes.Compare(item.raw, localRaw) <= 0 {
				continue
			}
		}
		toUpsert = append(toUpsert, item.entry)
	}
	if len(toUpsert) == 0 {
		return 0, warnings
	}
	if err := in.Store.BatchSetTrackTags(toUpsert); err != nil {
		warnings = append(warnings, "导入曲目标签失败："+err.Error())
		return 0, warnings
	}
	return len(toUpsert), warnings
}

// resolveTrackTagsConflicts 自动合并所有 tags/<0-f>.jsonl 冲突：
// 读取 local 与 remote 两端记录，按 song_id 执行 LWW + 确定性字典序合并写回并暂存，
// 直接从 remaining 冲突列表移除，不触发手动冲突事务。
func (c *Client) resolveTrackTagsConflicts(ctx context.Context, g *Git, paths []string, _ *Result) ([]string, error) {
	var remaining []string
	for _, path := range paths {
		if tagShardFromPath(path) == "" {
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
		var localTags, remoteTags []store.TrackTags
		if hasOurs {
			localTags, err = parseTrackTagsJSONL(ours)
			if err != nil {
				return nil, fmt.Errorf("解析本地标签分片冲突 %s: %w", path, err)
			}
		}
		if hasTheirs {
			remoteTags, err = parseTrackTagsJSONL(theirs)
			if err != nil {
				return nil, fmt.Errorf("解析远端标签分片冲突 %s: %w", path, err)
			}
		}
		merged, count, err := mergeAndEncodeTrackTags(localTags, remoteTags)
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
