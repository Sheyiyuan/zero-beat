package store

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// TagFacet 描述单个语义标签及其关联曲目数。
type TagFacet struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// EnergyFacet 描述单个能量等级及其关联曲目数。
type EnergyFacet struct {
	Energy string `json:"energy"`
	Count  int    `json:"count"`
}

// TagFacets 是全库或指定歌单范围内的语义标签聚合视图。
type TagFacets struct {
	Tags              []TagFacet    `json:"tags"`
	Energies          []EnergyFacet `json:"energies"`
	InstrumentalCount int           `json:"instrumental_count"`
	VocalCount        int           `json:"vocal_count"`
	TaggedCount       int           `json:"tagged_count"`
	TotalCount        int           `json:"total_count"`
}

// ListSyncTrackTags 列出所有可进入跨端同步的曲目标签，排除本地曲目并按 song_id 升序返回。
func (s *Store) ListSyncTrackTags() ([]TrackTags, error) {
	local, err := s.localSongIDSet()
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`
SELECT song_id, tags_json, summary, instrumental, energy, updated_at
FROM track_tags
ORDER BY song_id ASC`)
	if err != nil {
		return nil, fmt.Errorf("store: 列出可同步曲目标签: %w", err)
	}
	defer rows.Close()

	out := make([]TrackTags, 0)
	for rows.Next() {
		entry, err := scanTrackTagsRow(rows)
		if err != nil {
			return nil, fmt.Errorf("store: 解析曲目标签: %w", err)
		}
		if local[entry.SongID] || strings.HasPrefix(entry.SongID, "local:") {
			continue
		}
		out = append(out, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: 遍历可同步曲目标签: %w", err)
	}
	return out, nil
}

// GetTrackTagsBatch 批量读取一组曲目的结构化标签，避免逐首查询产生 N+1。
func (s *Store) GetTrackTagsBatch(songIDs []string) (map[string]TrackTags, error) {
	out := make(map[string]TrackTags)
	if len(songIDs) == 0 {
		return out, nil
	}
	ids := make([]string, 0, len(songIDs))
	seen := make(map[string]bool, len(songIDs))
	for _, raw := range songIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return out, nil
	}

	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		end := start + batchSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = id
		}
		rows, err := s.db.Query(`
SELECT song_id, tags_json, summary, instrumental, energy, updated_at
FROM track_tags
WHERE song_id IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("store: 批量读取曲目标签: %w", err)
		}
		for rows.Next() {
			entry, err := scanTrackTagsRow(rows)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: 解析批量曲目标签: %w", err)
			}
			out[entry.SongID] = entry
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: 遍历批量曲目标签: %w", err)
		}
		rows.Close()
	}
	return out, nil
}

// ListTagFacets 聚合全库或指定歌单内的标签词频、能量分布、纯音乐/人声数及打标覆盖率。
//
// 范围判定与 SearchTracksSemantic 保持一致：playlistID 非空时通过 PlaylistSongs 展开
// （自动兼容 local/remote/folder/mixin 并排除歌单隐藏项）；playlistID 为空时统计 songs 表全部曲目。
func (s *Store) ListTagFacets(playlistID string, limit int) (TagFacets, error) {
	agg := newTagFacetAggregator()
	playlistID = strings.TrimSpace(playlistID)

	if playlistID != "" {
		songs, err := s.PlaylistSongs(playlistID)
		if err != nil {
			return TagFacets{}, err
		}
		uniqueIDs := make([]string, 0, len(songs))
		seen := make(map[string]bool, len(songs))
		for _, song := range songs {
			if song.ID == "" || seen[song.ID] {
				continue
			}
			seen[song.ID] = true
			uniqueIDs = append(uniqueIDs, song.ID)
		}
		agg.totalCount = len(uniqueIDs)
		if len(uniqueIDs) > 0 {
			byID, err := s.GetTrackTagsBatch(uniqueIDs)
			if err != nil {
				return TagFacets{}, err
			}
			for _, id := range uniqueIDs {
				if entry, ok := byID[id]; ok {
					agg.add(entry.Tags, entry.Instrumental, entry.Energy)
				}
			}
		}
		return agg.finish(limit), nil
	}

	rows, err := s.db.Query(`
SELECT t.song_id, COALESCE(t.tags_json, '[]'), COALESCE(t.instrumental, -1), COALESCE(t.energy, '')
FROM songs s
LEFT JOIN track_tags t ON t.song_id = s.id`)
	if err != nil {
		return TagFacets{}, fmt.Errorf("store: 聚合曲目标签分布: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			taggedID     sql.NullString
			tagsJSON     string
			instrumental int
			energy       string
		)
		if err := rows.Scan(&taggedID, &tagsJSON, &instrumental, &energy); err != nil {
			return TagFacets{}, fmt.Errorf("store: 解析标签分布行: %w", err)
		}
		agg.totalCount++
		if taggedID.Valid {
			agg.add(decodeTagsJSON(tagsJSON), intToInstrumental(instrumental), energy)
		}
	}
	if err := rows.Err(); err != nil {
		return TagFacets{}, fmt.Errorf("store: 遍历标签分布行: %w", err)
	}
	return agg.finish(limit), nil
}

func scanTrackTagsRow(r rowScanner) (TrackTags, error) {
	var (
		out          TrackTags
		tagsJSON     string
		instrumental int
		updatedAt    int64
	)
	if err := r.Scan(&out.SongID, &tagsJSON, &out.Summary, &instrumental, &out.Energy, &updatedAt); err != nil {
		return TrackTags{}, err
	}
	out.Tags = decodeTagsJSON(tagsJSON)
	out.Instrumental = intToInstrumental(instrumental)
	if updatedAt > 0 {
		out.UpdatedAt = time.Unix(updatedAt, 0)
	}
	return out, nil
}

type tagFacetBucket struct {
	count     int
	spellings map[string]int
}

type tagFacetAggregator struct {
	tags              map[string]*tagFacetBucket
	energies          map[string]int
	instrumentalCount int
	vocalCount        int
	taggedCount       int
	totalCount        int
}

func newTagFacetAggregator() *tagFacetAggregator {
	return &tagFacetAggregator{
		tags:     make(map[string]*tagFacetBucket),
		energies: make(map[string]int),
	}
}

func (a *tagFacetAggregator) add(tags []string, instrumental *bool, energy string) {
	a.taggedCount++
	if instrumental != nil {
		if *instrumental {
			a.instrumentalCount++
		} else {
			a.vocalCount++
		}
	}
	if e := strings.ToLower(strings.TrimSpace(energy)); e != "" {
		a.energies[e]++
	}
	for _, t := range normalizeTags(tags) {
		key := strings.ToLower(t)
		bucket := a.tags[key]
		if bucket == nil {
			bucket = &tagFacetBucket{spellings: make(map[string]int, 1)}
			a.tags[key] = bucket
		}
		bucket.count++
		bucket.spellings[t]++
	}
}

func (a *tagFacetAggregator) finish(limit int) TagFacets {
	tagList := make([]TagFacet, 0, len(a.tags))
	for _, bucket := range a.tags {
		best := ""
		bestCount := -1
		for spelling, cnt := range bucket.spellings {
			if cnt > bestCount || (cnt == bestCount && spelling < best) {
				best = spelling
				bestCount = cnt
			}
		}
		tagList = append(tagList, TagFacet{Tag: best, Count: bucket.count})
	}
	sort.Slice(tagList, func(i, j int) bool {
		if tagList[i].Count != tagList[j].Count {
			return tagList[i].Count > tagList[j].Count
		}
		return tagList[i].Tag < tagList[j].Tag
	})
	if limit > 0 && len(tagList) > limit {
		tagList = tagList[:limit]
	}

	energyList := make([]EnergyFacet, 0, len(a.energies))
	for energy, cnt := range a.energies {
		energyList = append(energyList, EnergyFacet{Energy: energy, Count: cnt})
	}
	sort.Slice(energyList, func(i, j int) bool {
		if energyList[i].Count != energyList[j].Count {
			return energyList[i].Count > energyList[j].Count
		}
		return energyList[i].Energy < energyList[j].Energy
	})

	return TagFacets{
		Tags:              tagList,
		Energies:          energyList,
		InstrumentalCount: a.instrumentalCount,
		VocalCount:        a.vocalCount,
		TaggedCount:       a.taggedCount,
		TotalCount:        a.totalCount,
	}
}
