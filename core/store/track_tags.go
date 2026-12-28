package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

// TrackTags 是一首歌的结构化语义标签与摘要。
//
// Instrumental 使用三态：nil 表示未知（落库 -1），false 表示非纯音乐（0），
// true 表示纯音乐（1）。
type TrackTags struct {
	SongID       string
	Tags         []string
	Summary      string
	Instrumental *bool
	Energy       string
	UpdatedAt    time.Time
}

// SemanticSearchFilter 描述本地语义/标签/歌词检索条件。
type SemanticSearchFilter struct {
	Query        string
	Tags         []string
	MatchAnyTag  bool
	Instrumental *bool
	Energy       string
	PlaylistID   string
	Source       string
	HasLyrics    *bool
	Limit        int
	Offset       int
}

// SemanticSearchHit 是本地语义/歌词检索的一条命中结果。
type SemanticSearchHit struct {
	Song          Song
	Tags          []string
	Summary       string
	Instrumental  *bool
	Energy        string
	HasLyrics     bool
	MatchedFields []string
	LyricSnippet  string
}

func normalizeTags(tags []string) []string {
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

func instrumentalToInt(v *bool) int {
	if v == nil {
		return -1
	}
	if *v {
		return 1
	}
	return 0
}

func intToInstrumental(v int) *bool {
	switch v {
	case 0:
		b := false
		return &b
	case 1:
		b := true
		return &b
	default:
		return nil
	}
}

type sqlExecer interface {
	Exec(query string, args ...any) (sql.Result, error)
}

func upsertTrackTagsExec(ex sqlExecer, entry TrackTags) error {
	entry.SongID = strings.TrimSpace(entry.SongID)
	if entry.SongID == "" {
		return fmt.Errorf("store: 曲目标签缺少歌曲 ID")
	}
	tags := normalizeTags(entry.Tags)
	rawTags, err := json.Marshal(tags)
	if err != nil {
		return fmt.Errorf("store: 编码曲目标签: %w", err)
	}
	if entry.UpdatedAt.IsZero() {
		entry.UpdatedAt = time.Now()
	}
	_, err = ex.Exec(`
INSERT INTO track_tags (song_id, tags_json, summary, instrumental, energy, updated_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(song_id) DO UPDATE SET
	tags_json    = excluded.tags_json,
	summary      = excluded.summary,
	instrumental = excluded.instrumental,
	energy       = excluded.energy,
	updated_at   = excluded.updated_at`,
		entry.SongID,
		string(rawTags),
		strings.TrimSpace(entry.Summary),
		instrumentalToInt(entry.Instrumental),
		strings.TrimSpace(entry.Energy),
		entry.UpdatedAt.Unix(),
	)
	if err != nil {
		return fmt.Errorf("store: 写入曲目标签: %w", err)
	}
	return nil
}

// SetTrackTags 写入或更新一首歌的结构化标签与摘要。
func (s *Store) SetTrackTags(entry TrackTags) error {
	return upsertTrackTagsExec(s.db, entry)
}

// BatchSetTrackTags 在单个事务中批量写入或更新曲目标签。
func (s *Store) BatchSetTrackTags(entries []TrackTags) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: 开启事务: %w", err)
	}
	defer tx.Rollback()
	for _, entry := range entries {
		if err := upsertTrackTagsExec(tx, entry); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GetTrackTags 读取一首歌的结构化标签；不存在时返回 ok=false, err=nil。
func (s *Store) GetTrackTags(songID string) (TrackTags, bool, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return TrackTags{}, false, nil
	}
	var (
		out          TrackTags
		tagsJSON     string
		instrumental int
		updatedAt    int64
	)
	err := s.db.QueryRow(`
SELECT song_id, tags_json, summary, instrumental, energy, updated_at
FROM track_tags WHERE song_id = ?`, songID).Scan(
		&out.SongID, &tagsJSON, &out.Summary, &instrumental, &out.Energy, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return TrackTags{}, false, nil
	}
	if err != nil {
		return TrackTags{}, false, fmt.Errorf("store: 读取曲目标签: %w", err)
	}
	out.Tags = decodeTagsJSON(tagsJSON)
	out.Instrumental = intToInstrumental(instrumental)
	if updatedAt > 0 {
		out.UpdatedAt = time.Unix(updatedAt, 0)
	}
	return out, true, nil
}

func decodeTagsJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}
	}
	var tags []string
	if err := json.Unmarshal([]byte(raw), &tags); err != nil {
		return []string{}
	}
	return normalizeTags(tags)
}

// ListUntaggedSongs 分页列出尚未打标（不在 track_tags 中）的曲目及总数。
// playlistID 非空时只在该歌单范围内统计（兼容 local/remote/folder/mixin）。
func (s *Store) ListUntaggedSongs(playlistID string, limit, offset int) ([]Song, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	playlistID = strings.TrimSpace(playlistID)
	if playlistID != "" {
		songs, err := s.PlaylistSongs(playlistID)
		if err != nil {
			return nil, 0, err
		}
		tagged, err := s.taggedSongIDSet()
		if err != nil {
			return nil, 0, err
		}
		untagged := make([]Song, 0, len(songs))
		for _, song := range songs {
			if !tagged[song.ID] {
				untagged = append(untagged, song)
			}
		}
		total := len(untagged)
		if offset >= total {
			return []Song{}, total, nil
		}
		end := offset + limit
		if end > total {
			end = total
		}
		return untagged[offset:end], total, nil
	}

	var total int
	if err := s.db.QueryRow(`
SELECT COUNT(*)
FROM songs s
LEFT JOIN track_tags t ON t.song_id = s.id
WHERE t.song_id IS NULL`).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("store: 统计未打标曲目: %w", err)
	}
	if total == 0 || offset >= total {
		return []Song{}, total, nil
	}
	rows, err := s.db.Query(`
SELECT s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid, s.title, s.artist, s.album, s.duration, s.cover, s.added_at
FROM songs s
LEFT JOIN track_tags t ON t.song_id = s.id
WHERE t.song_id IS NULL
ORDER BY s.added_at DESC, s.id ASC
LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, 0, fmt.Errorf("store: 读取未打标曲目: %w", err)
	}
	out := make([]Song, 0, limit)
	for rows.Next() {
		song, err := scanSong(rows)
		if err != nil {
			rows.Close()
			return nil, 0, err
		}
		out = append(out, song)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, 0, err
	}
	rows.Close()
	if err := s.attachCustomTitles(out); err != nil {
		return nil, 0, err
	}
	return out, total, nil
}

func (s *Store) taggedSongIDSet() (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT song_id FROM track_tags`)
	if err != nil {
		return nil, fmt.Errorf("store: 读取已打标曲目: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

type semanticCandidate struct {
	song         Song
	tags         []string
	summary      string
	instrumental *bool
	energy       string
	plainText    string
	syncedLRC    string
}

// SearchTracksSemantic 在本地曲库中结合元数据、结构化标签、摘要与缓存歌词执行多条件检索。
//
// Query 支持空格分隔多词 AND 匹配，并直接基于 Unicode 子串匹配，确保中文歌词片段、
// 歌名与标签检索不会因分词器差异漏召回。
func (s *Store) SearchTracksSemantic(filter SemanticSearchFilter) ([]SemanticSearchHit, int, error) {
	var allowedIDs map[string]bool
	if pid := strings.TrimSpace(filter.PlaylistID); pid != "" {
		songs, err := s.PlaylistSongs(pid)
		if err != nil {
			return nil, 0, err
		}
		allowedIDs = make(map[string]bool, len(songs))
		for _, song := range songs {
			allowedIDs[song.ID] = true
		}
		if len(allowedIDs) == 0 {
			return []SemanticSearchHit{}, 0, nil
		}
	}

	var (
		where []string
		args  []any
	)
	if src := strings.TrimSpace(filter.Source); src != "" {
		where = append(where, `lower(s.source) = lower(?)`)
		args = append(args, src)
	}
	if filter.Instrumental != nil {
		where = append(where, `COALESCE(t.instrumental, -1) = ?`)
		args = append(args, instrumentalToInt(filter.Instrumental))
	}
	if energy := strings.TrimSpace(filter.Energy); energy != "" {
		where = append(where, `lower(COALESCE(t.energy, '')) = lower(?)`)
		args = append(args, energy)
	}

	querySQL := `
SELECT s.id, s.source, s.remote_id, s.bvid, s.page, s.part_count, s.cid, s.title, s.artist, s.album, s.duration, s.cover, s.added_at,
       COALESCE(t.tags_json, '[]'), COALESCE(t.summary, ''), COALESCE(t.instrumental, -1), COALESCE(t.energy, ''),
       COALESCE(l.plain_text, ''), COALESCE(l.synced_lrc, ''),
       COALESCE(ct.value, '')
FROM songs s
LEFT JOIN track_tags t ON t.song_id = s.id
LEFT JOIN lyric_cache l ON l.song_id = s.id
LEFT JOIN settings ct ON ct.key = 'custom_title:' || s.id`
	if len(where) > 0 {
		querySQL += ` WHERE ` + strings.Join(where, ` AND `)
	}

	rows, err := s.db.Query(querySQL, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store: 语义检索曲库: %w", err)
	}
	defer rows.Close()

	candidates := make([]semanticCandidate, 0)
	for rows.Next() {
		var (
			song         Song
			added        int64
			tagsJSON     string
			summary      string
			instrumental int
			energy       string
			plainText    string
			syncedLRC    string
			customTitle  string
		)
		if err := rows.Scan(
			&song.ID, &song.Source, &song.RemoteID, &song.BVID, &song.Page, &song.PartCount, &song.CID,
			&song.Title, &song.Artist, &song.Album, &song.Duration, &song.Cover, &added,
			&tagsJSON, &summary, &instrumental, &energy,
			&plainText, &syncedLRC,
			&customTitle,
		); err != nil {
			return nil, 0, fmt.Errorf("store: 解析语义检索结果: %w", err)
		}
		if allowedIDs != nil && !allowedIDs[song.ID] {
			continue
		}
		song.CustomTitle = strings.TrimSpace(customTitle)
		song.AddedAt = time.Unix(added, 0)
		candidates = append(candidates, semanticCandidate{
			song:         song,
			tags:         decodeTagsJSON(tagsJSON),
			summary:      summary,
			instrumental: intToInstrumental(instrumental),
			energy:       energy,
			plainText:    plainText,
			syncedLRC:    syncedLRC,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store: 遍历语义检索结果: %w", err)
	}

	wantTags := normalizeLowerList(filter.Tags)
	rawQuery := strings.TrimSpace(filter.Query)
	lowerQuery := strings.ToLower(rawQuery)
	terms := strings.Fields(lowerQuery)

	type scoredHit struct {
		hit   SemanticSearchHit
		score int
	}
	scored := make([]scoredHit, 0)
	for _, c := range candidates {
		lyricText := strings.TrimSpace(c.plainText)
		if lyricText == "" {
			lyricText = stripLRCTimestamps(c.syncedLRC)
		}
		hasLyrics := lyricText != "" || strings.TrimSpace(c.syncedLRC) != ""
		if filter.HasLyrics != nil && hasLyrics != *filter.HasLyrics {
			continue
		}

		tagLowerSet := make(map[string]bool, len(c.tags))
		lowerTags := make([]string, len(c.tags))
		for i, t := range c.tags {
			lt := strings.ToLower(t)
			lowerTags[i] = lt
			tagLowerSet[lt] = true
		}

		matchedFieldsMap := map[string]bool{}
		score := 0

		// 1. 标签过滤（AND / OR）
		if len(wantTags) > 0 {
			matchedCount := 0
			for _, wt := range wantTags {
				if tagLowerSet[wt] {
					matchedCount++
				}
			}
			if filter.MatchAnyTag {
				if matchedCount == 0 {
					continue
				}
			} else {
				if matchedCount < len(wantTags) {
					continue
				}
			}
			score += matchedCount * 10
			matchedFieldsMap["tags"] = true
		}

		// 2. 关键词多词 AND 匹配与打分
		if len(terms) > 0 {
			lowerTitle := strings.ToLower(c.song.Title)
			lowerCustomTitle := strings.ToLower(strings.TrimSpace(c.song.CustomTitle))
			lowerArtist := strings.ToLower(c.song.Artist)
			lowerAlbum := strings.ToLower(c.song.Album)
			lowerSummary := strings.ToLower(c.summary)
			lowerLyrics := strings.ToLower(lyricText)

			allMatched := true
			for _, term := range terms {
				termMatched := false

				// 标签匹配
				tagBest := 0
				for _, lt := range lowerTags {
					if lt == term {
						if tagBest < 100 {
							tagBest = 100
						}
					} else if strings.Contains(lt, term) {
						if tagBest < 60 {
							tagBest = 60
						}
					}
				}
				if tagBest > 0 {
					score += tagBest
					matchedFieldsMap["tags"] = true
					termMatched = true
				}

				// 标题/歌名别名匹配
				if (lowerCustomTitle != "" && lowerCustomTitle == term) || lowerTitle == term {
					score += 100
					matchedFieldsMap["title"] = true
					termMatched = true
				} else if (lowerCustomTitle != "" && strings.Contains(lowerCustomTitle, term)) || strings.Contains(lowerTitle, term) {
					score += 70
					matchedFieldsMap["title"] = true
					termMatched = true
				}

				// 歌手匹配
				if lowerArtist == term {
					score += 60
					matchedFieldsMap["artist"] = true
					termMatched = true
				} else if strings.Contains(lowerArtist, term) {
					score += 45
					matchedFieldsMap["artist"] = true
					termMatched = true
				}

				// 摘要匹配
				if lowerSummary != "" && strings.Contains(lowerSummary, term) {
					score += 40
					matchedFieldsMap["summary"] = true
					termMatched = true
				}

				// 专辑匹配
				if lowerAlbum != "" && strings.Contains(lowerAlbum, term) {
					score += 30
					matchedFieldsMap["album"] = true
					termMatched = true
				}

				// 歌词正文匹配
				if lowerLyrics != "" && strings.Contains(lowerLyrics, term) {
					score += 20
					matchedFieldsMap["lyrics"] = true
					termMatched = true
				}

				if !termMatched {
					allMatched = false
					break
				}
			}
			if !allMatched {
				continue
			}

			// 整句/短语加权
			if len(terms) > 1 {
				if (lowerCustomTitle != "" && lowerCustomTitle == lowerQuery) || lowerTitle == lowerQuery || tagLowerSet[lowerQuery] {
					score += 50
				} else if (lowerCustomTitle != "" && strings.Contains(lowerCustomTitle, lowerQuery)) || strings.Contains(lowerTitle, lowerQuery) {
					score += 20
				}
				if lowerSummary != "" && strings.Contains(lowerSummary, lowerQuery) {
					score += 10
				}
				if lowerLyrics != "" && strings.Contains(lowerLyrics, lowerQuery) {
					score += 5
				}
			}
		}

		matchedFields := orderedMatchedFields(matchedFieldsMap)
		snippet := ""
		if matchedFieldsMap["lyrics"] && lyricText != "" {
			snippet = extractLyricSnippet(lyricText, terms)
		}

		scored = append(scored, scoredHit{
			hit: SemanticSearchHit{
				Song:          c.song,
				Tags:          c.tags,
				Summary:       c.summary,
				Instrumental:  c.instrumental,
				Energy:        c.energy,
				HasLyrics:     hasLyrics,
				MatchedFields: matchedFields,
				LyricSnippet:  snippet,
			},
			score: score,
		})
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		ai, aj := scored[i].hit.Song.AddedAt.Unix(), scored[j].hit.Song.AddedAt.Unix()
		if ai != aj {
			return ai > aj
		}
		return scored[i].hit.Song.ID < scored[j].hit.Song.ID
	})

	total := len(scored)
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	if offset >= total {
		return []SemanticSearchHit{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := make([]SemanticSearchHit, 0, end-offset)
	for _, item := range scored[offset:end] {
		out = append(out, item.hit)
	}
	return out, total, nil
}

func normalizeLowerList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

func orderedMatchedFields(m map[string]bool) []string {
	order := []string{"tags", "title", "artist", "album", "summary", "lyrics"}
	out := make([]string, 0, len(m))
	for _, f := range order {
		if m[f] {
			out = append(out, f)
		}
	}
	return out
}

// stripLRCTimestamps 在 plain_text 缺失时从 synced_lrc 提取可读纯文本。
func stripLRCTimestamps(lrc string) string {
	lrc = strings.TrimSpace(lrc)
	if lrc == "" {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(lrc, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		for strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				break
			}
			line = strings.TrimSpace(line[end+1:])
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// extractLyricSnippet 从纯文本歌词中围绕命中的首个关键词截取约 60~120 字符上下文片段。
func extractLyricSnippet(plainText string, terms []string) string {
	rawLines := strings.Split(strings.ReplaceAll(plainText, "\r\n", "\n"), "\n")
	parts := make([]string, 0, len(rawLines))
	for _, l := range rawLines {
		l = strings.TrimSpace(l)
		if l != "" {
			parts = append(parts, l)
		}
	}
	normalized := strings.Join(parts, " / ")
	runes := []rune(normalized)
	const maxRunes = 100
	if len(runes) <= maxRunes {
		return normalized
	}
	lowerRunes := make([]rune, len(runes))
	for i, r := range runes {
		lowerRunes[i] = unicode.ToLower(r)
	}

	bestIdx := -1
	for _, term := range terms {
		termRunes := []rune(strings.ToLower(term))
		if len(termRunes) == 0 {
			continue
		}
		if idx := indexRunes(lowerRunes, termRunes); idx >= 0 {
			if bestIdx < 0 || idx < bestIdx {
				bestIdx = idx
			}
		}
	}
	if bestIdx < 0 {
		bestIdx = 0
	}

	start := bestIdx - 35
	if start < 0 {
		start = 0
	}
	end := start + maxRunes
	if end > len(runes) {
		end = len(runes)
		start = end - maxRunes
		if start < 0 {
			start = 0
		}
	}

	var b strings.Builder
	if start > 0 {
		b.WriteString("...")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("...")
	}
	return b.String()
}

func indexRunes(haystack, needle []rune) int {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return -1
	}
	limit := len(haystack) - len(needle)
	for i := 0; i <= limit; i++ {
		matched := true
		for j := range needle {
			if haystack[i+j] != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return i
		}
	}
	return -1
}
