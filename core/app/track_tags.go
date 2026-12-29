package app

import (
	"fmt"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// GetTrackTags 读取单首曲目的结构化语义标签；未打标时返回 found=false, err=nil。
func (s *Service) GetTrackTags(songID string) (store.TrackTags, bool, error) {
	if s == nil || s.store == nil {
		return store.TrackTags{}, false, fmt.Errorf("没有可用的存储")
	}
	return s.store.GetTrackTags(songID)
}

// GetTrackTagsBatch 批量读取一组曲目的结构化语义标签。
func (s *Service) GetTrackTagsBatch(songIDs []string) (map[string]store.TrackTags, error) {
	if s == nil || s.store == nil {
		return nil, fmt.Errorf("没有可用的存储")
	}
	return s.store.GetTrackTagsBatch(songIDs)
}

// BatchSetTrackTags 在单个事务中批量写入或更新曲目标签，并在成功后递增曲库版本号。
func (s *Service) BatchSetTrackTags(entries []store.TrackTags) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	if len(entries) == 0 {
		return nil
	}
	if err := s.store.BatchSetTrackTags(entries); err != nil {
		return err
	}
	bumpLibraryRevision()
	return nil
}

// ListUntaggedSongs 分页列出全库或指定歌单中尚未打标的曲目。
func (s *Service) ListUntaggedSongs(playlistID string, limit, offset int) ([]store.Song, int, error) {
	if s == nil || s.store == nil {
		return nil, 0, fmt.Errorf("没有可用的存储")
	}
	return s.store.ListUntaggedSongs(playlistID, limit, offset)
}

// ListTagFacets 聚合全库或指定歌单内的语义标签词频与属性分布。
func (s *Service) ListTagFacets(playlistID string, limit int) (store.TagFacets, error) {
	if s == nil || s.store == nil {
		return store.TagFacets{}, fmt.Errorf("没有可用的存储")
	}
	return s.store.ListTagFacets(playlistID, limit)
}

// SearchTracksSemantic 在本地曲库中按元数据、标签、摘要与缓存歌词执行语义检索。
func (s *Service) SearchTracksSemantic(filter store.SemanticSearchFilter) ([]store.SemanticSearchHit, int, error) {
	if s == nil || s.store == nil {
		return nil, 0, fmt.Errorf("没有可用的存储")
	}
	return s.store.SearchTracksSemantic(filter)
}
