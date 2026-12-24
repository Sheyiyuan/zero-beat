package store

import (
	"fmt"
	"strings"
)

const customTitleKey = "custom_title:"

// CustomTitle 返回一首歌的用户自定义歌名别名；未设置或 songID 为空时返回空串。
func (s *Store) CustomTitle(songID string) string {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return ""
	}
	return strings.TrimSpace(s.Setting(customTitleKey+songID, ""))
}

// SetCustomTitle 写入或清除一首歌的歌名别名；title 去除首尾空白后为空视为清除。
func (s *Store) SetCustomTitle(songID, title string) error {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return fmt.Errorf("store: 歌曲 ID 不能为空")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		if _, err := s.db.Exec(`DELETE FROM settings WHERE key = ?`, customTitleKey+songID); err != nil {
			return fmt.Errorf("store: 清除歌名别名: %w", err)
		}
		return nil
	}
	return s.SetSetting(customTitleKey+songID, title)
}

// CustomTitles 批量读取一组歌曲的歌名别名，避免逐首查询产生 N+1。
func (s *Store) CustomTitles(songIDs []string) (map[string]string, error) {
	out := make(map[string]string)
	if len(songIDs) == 0 {
		return out, nil
	}
	keys := make([]string, 0, len(songIDs))
	seen := make(map[string]bool, len(songIDs))
	for _, raw := range songIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		keys = append(keys, customTitleKey+id)
	}
	if len(keys) == 0 {
		return out, nil
	}

	const batchSize = 500
	for start := 0; start < len(keys); start += batchSize {
		end := start + batchSize
		if end > len(keys) {
			end = len(keys)
		}
		chunk := keys[start:end]
		placeholders := strings.Repeat("?,", len(chunk)-1) + "?"
		args := make([]any, len(chunk))
		for i, k := range chunk {
			args[i] = k
		}
		rows, err := s.db.Query(`SELECT key, value FROM settings WHERE key IN (`+placeholders+`)`, args...)
		if err != nil {
			return nil, fmt.Errorf("store: 批量读取歌名别名: %w", err)
		}
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				rows.Close()
				return nil, fmt.Errorf("store: 解析歌名别名: %w", err)
			}
			if title := strings.TrimSpace(v); title != "" {
				out[strings.TrimPrefix(k, customTitleKey)] = title
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("store: 遍历歌名别名: %w", err)
		}
		rows.Close()
	}
	return out, nil
}

// attachCustomTitles 批量把 settings 中的歌名别名填充到歌曲切片上。
func (s *Store) attachCustomTitles(songs []Song) error {
	if len(songs) == 0 {
		return nil
	}
	ids := make([]string, len(songs))
	for i := range songs {
		ids[i] = songs[i].ID
	}
	titles, err := s.CustomTitles(ids)
	if err != nil {
		return err
	}
	if len(titles) == 0 {
		return nil
	}
	for i := range songs {
		if custom, ok := titles[songs[i].ID]; ok {
			songs[i].CustomTitle = custom
		}
	}
	return nil
}
