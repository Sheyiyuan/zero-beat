package session

import (
	"context"

	"github.com/sheyiyuan/zero-beat/core/store"
)

type likedStatusResult struct {
	song      store.Song
	liked     bool
	supported bool
}

// LikeTrack 将指定或当前曲目标记为红心喜欢或取消喜欢。
func (f *Features) LikeTrack(ctx context.Context, target *store.Song, like bool) (store.Song, error) {
	return feature(f, ctx, func(ctx context.Context) (store.Song, error) {
		return f.s.LikeTrack(ctx, target, like)
	})
}

// IsTrackLiked 查询指定或当前曲目的红心喜欢状态与支持情况。
func (f *Features) IsTrackLiked(ctx context.Context, target *store.Song) (store.Song, bool, bool, error) {
	res, err := feature(f, ctx, func(ctx context.Context) (likedStatusResult, error) {
		song, liked, supported, err := f.s.IsTrackLiked(ctx, target)
		return likedStatusResult{song: song, liked: liked, supported: supported}, err
	})
	return res.song, res.liked, res.supported, err
}

// TrashFMTrack 在私人 FM 中将指定或当前曲目标记为不喜欢，并按需移除与切歌。
func (f *Features) TrashFMTrack(ctx context.Context, target *store.Song, skip bool) (FMTrashResult, error) {
	return feature(f, ctx, func(ctx context.Context) (FMTrashResult, error) {
		return f.s.TrashFMTrack(ctx, target, skip)
	})
}
