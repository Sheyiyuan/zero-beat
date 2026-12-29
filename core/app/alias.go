package app

import (
	"fmt"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// CustomTitle 返回一首歌的用户自定义歌名别名；无存储或未设置时返回空串。
func (s *Service) CustomTitle(songID string) string {
	if s == nil || s.store == nil {
		return ""
	}
	return s.store.CustomTitle(songID)
}

// SaveCustomTitle 保存或清除一首歌的歌名别名（空串视为清除）。
// 成功后递增曲库同步版本号，并清理该曲目的歌词缓存（保留用户的手动歌词绑定）。
func (s *Service) SaveCustomTitle(songID, title string) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return fmt.Errorf("歌曲 ID 不能为空")
	}
	if err := s.store.SetCustomTitle(songID, title); err != nil {
		return err
	}
	bumpLibraryRevision()
	_ = s.store.DeleteLyricCache(songID)
	trimmed := strings.TrimSpace(title)
	s.recordLibraryEvent(EventAliasSet, store.Song{ID: songID}, "", map[string]any{
		"custom_title": trimmed,
		"cleared":      trimmed == "",
	})
	return nil
}

// withCustomTitle 补全歌曲的 CustomTitle（优先使用已有值，否则查存储兜底）。
func (s *Service) withCustomTitle(song store.Song) store.Song {
	if strings.TrimSpace(song.CustomTitle) != "" {
		return song
	}
	song = store.NormalizeSong(song)
	if s != nil && s.store != nil && song.ID != "" {
		if custom := s.store.CustomTitle(song.ID); custom != "" {
			song.CustomTitle = custom
		}
	}
	return song
}

// effectiveSongTitle 返回歌曲用于展示与搜词的有效标题。
func (s *Service) effectiveSongTitle(song store.Song) string {
	return s.withCustomTitle(song).DisplayTitle()
}
