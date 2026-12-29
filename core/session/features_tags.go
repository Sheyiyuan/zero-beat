package session

import (
	"context"

	"github.com/sheyiyuan/zero-beat/core/store"
)

type trackTagsLookup struct {
	entry store.TrackTags
	found bool
}

type untaggedSongsPage struct {
	songs []store.Song
	total int
}

type semanticSearchPage struct {
	hits  []store.SemanticSearchHit
	total int
}

// GetTrackTags 读取单首曲目的结构化语义标签。
func (f *Features) GetTrackTags(ctx context.Context, songID string) (store.TrackTags, bool, error) {
	res, err := feature(f, ctx, func(context.Context) (trackTagsLookup, error) {
		entry, found, err := f.s.svc.GetTrackTags(songID)
		return trackTagsLookup{entry: entry, found: found}, err
	})
	return res.entry, res.found, err
}

// GetTrackTagsBatch 批量读取一组曲目的结构化语义标签。
func (f *Features) GetTrackTagsBatch(ctx context.Context, songIDs []string) (map[string]store.TrackTags, error) {
	return feature(f, ctx, func(context.Context) (map[string]store.TrackTags, error) {
		return f.s.svc.GetTrackTagsBatch(songIDs)
	})
}

// BatchSetTrackTags 批量写入曲目标签，并广播 library.changed 以触发防抖同步与界面刷新。
func (f *Features) BatchSetTrackTags(ctx context.Context, entries []store.TrackTags) error {
	_, err := feature(f, ctx, func(context.Context) (struct{}, error) {
		if err := f.s.svc.BatchSetTrackTags(entries); err != nil {
			return struct{}{}, err
		}
		if len(entries) > 0 {
			f.changed("library.changed")
		}
		return struct{}{}, nil
	})
	return err
}

// ListUntaggedSongs 分页列出全库或指定歌单内尚未打标的曲目。
func (f *Features) ListUntaggedSongs(ctx context.Context, playlistID string, limit, offset int) ([]store.Song, int, error) {
	res, err := feature(f, ctx, func(context.Context) (untaggedSongsPage, error) {
		songs, total, err := f.s.svc.ListUntaggedSongs(playlistID, limit, offset)
		return untaggedSongsPage{songs: songs, total: total}, err
	})
	return res.songs, res.total, err
}

// ListTagFacets 聚合全库或指定歌单内的语义标签词频与属性分布。
func (f *Features) ListTagFacets(ctx context.Context, playlistID string, limit int) (store.TagFacets, error) {
	return feature(f, ctx, func(context.Context) (store.TagFacets, error) {
		return f.s.svc.ListTagFacets(playlistID, limit)
	})
}

// SearchTracksSemantic 在本地曲库中执行语义与标签检索。
func (f *Features) SearchTracksSemantic(ctx context.Context, filter store.SemanticSearchFilter) ([]store.SemanticSearchHit, int, error) {
	res, err := feature(f, ctx, func(context.Context) (semanticSearchPage, error) {
		hits, total, err := f.s.svc.SearchTracksSemantic(filter)
		return semanticSearchPage{hits: hits, total: total}, err
	})
	return res.hits, res.total, err
}
