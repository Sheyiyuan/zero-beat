package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const likedIDsCacheTTL = 5 * time.Minute

type likedCacheEntry struct {
	ids       map[string]bool
	fetchedAt time.Time
}

type likedIDsCache struct {
	mu      sync.Mutex
	entries map[source.ID]likedCacheEntry
}

func (c *likedIDsCache) lookup(id source.ID, trackID string, now time.Time) (liked bool, hit bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return false, false
	}
	entry, ok := c.entries[id]
	if !ok || now.Sub(entry.fetchedAt) >= likedIDsCacheTTL {
		return false, false
	}
	return entry.ids[trackID], true
}

func (c *likedIDsCache) store(id source.ID, ids map[string]bool, now time.Time) {
	copied := make(map[string]bool, len(ids))
	for k, v := range ids {
		if v {
			copied[k] = true
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[source.ID]likedCacheEntry{}
	}
	c.entries[id] = likedCacheEntry{ids: copied, fetchedAt: now}
}

func (c *likedIDsCache) updateIfPresent(id source.ID, trackID string, like bool, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return
	}
	entry, ok := c.entries[id]
	if !ok || now.Sub(entry.fetchedAt) >= likedIDsCacheTTL {
		return
	}
	if like {
		entry.ids[trackID] = true
	} else {
		delete(entry.ids, trackID)
	}
	c.entries[id] = entry
}

func (c *likedIDsCache) invalidate(id source.ID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		return
	}
	if id == "" {
		clear(c.entries)
		return
	}
	delete(c.entries, id)
}

// InvalidateLikedCache 清除指定音源（或全部音源）的红心曲目内存缓存。
func (s *Service) InvalidateLikedCache(id source.ID) {
	if s == nil {
		return
	}
	s.likedCache.invalidate(id)
}

// LikeTrack 将曲目标记为红心喜欢或取消喜欢；登录态过期时尝试续期并重试一次，
// 成功后增量更新内存中的红心集合缓存。
func (s *Service) LikeTrack(ctx context.Context, song store.Song, like bool) error {
	song = store.NormalizeSong(song)
	if s.sources == nil {
		return fmt.Errorf("没有可用的音源")
	}
	src := s.sources.GetString(song.Source)
	if src == nil {
		return fmt.Errorf("未知音源 %q", song.Source)
	}
	liker, ok := source.AsTrackLiker(src)
	if !ok {
		return fmt.Errorf("%s 不支持红心喜欢", src.Name())
	}
	ref := RefFromSong(song)
	if !s.sources.SupportsFeedback(ref) {
		return fmt.Errorf("该曲目不支持反馈")
	}
	err := liker.LikeTrack(ctx, ref, like)
	if errors.Is(err, source.ErrSessionExpired) {
		if refresher, ok := source.AsSessionRefresher(src); ok {
			if rerr := refresher.RefreshSession(ctx); rerr == nil {
				s.persistSession(src)
				err = liker.LikeTrack(ctx, ref, like)
			}
		}
	}
	s.persistSession(src)
	if err != nil {
		return err
	}
	s.likedCache.updateIfPresent(src.ID(), ref.ExternalID, like, time.Now())
	return nil
}

// IsTrackLiked 查询指定曲目是否已红心喜欢。
// 对于不支持 LikedTracksReader、未登录或播客节目等场景，优雅返回 supported=false。
func (s *Service) IsTrackLiked(ctx context.Context, song store.Song) (liked bool, supported bool, err error) {
	song = store.NormalizeSong(song)
	if s.sources == nil {
		return false, false, nil
	}
	src := s.sources.GetString(song.Source)
	if src == nil {
		return false, false, nil
	}
	reader, ok := source.AsLikedTracksReader(src)
	if !ok {
		return false, false, nil
	}
	if !src.LoggedIn() {
		return false, false, nil
	}
	ref := RefFromSong(song)
	if ref.ExternalID == "" || !s.sources.SupportsFeedback(ref) {
		return false, false, nil
	}
	now := time.Now()
	if hitLiked, hit := s.likedCache.lookup(src.ID(), ref.ExternalID, now); hit {
		return hitLiked, true, nil
	}
	ids, err := reader.LikedTrackIDs(ctx)
	if errors.Is(err, source.ErrSessionExpired) {
		if refresher, ok := source.AsSessionRefresher(src); ok {
			if rerr := refresher.RefreshSession(ctx); rerr == nil {
				s.persistSession(src)
				ids, err = reader.LikedTrackIDs(ctx)
			}
		}
	}
	s.persistSession(src)
	if err != nil {
		return false, true, err
	}
	s.likedCache.store(src.ID(), ids, time.Now())
	return ids[ref.ExternalID], true, nil
}

// TrashFMTrack 在私人 FM 中将曲目移入垃圾桶（不喜欢）；登录态过期时尝试续期并重试一次。
func (s *Service) TrashFMTrack(ctx context.Context, song store.Song, playedSeconds int) error {
	song = store.NormalizeSong(song)
	if s.sources == nil {
		return fmt.Errorf("没有可用的音源")
	}
	src := s.sources.GetString(song.Source)
	if src == nil {
		return fmt.Errorf("未知音源 %q", song.Source)
	}
	trasher, ok := source.AsFMTrasher(src)
	if !ok {
		return fmt.Errorf("%s 不支持私人 FM 不喜欢", src.Name())
	}
	ref := RefFromSong(song)
	if !s.sources.SupportsFeedback(ref) {
		return fmt.Errorf("该曲目不支持反馈")
	}
	err := trasher.TrashFMTrack(ctx, ref, playedSeconds)
	if errors.Is(err, source.ErrSessionExpired) {
		if refresher, ok := source.AsSessionRefresher(src); ok {
			if rerr := refresher.RefreshSession(ctx); rerr == nil {
				s.persistSession(src)
				err = trasher.TrashFMTrack(ctx, ref, playedSeconds)
			}
		}
	}
	s.persistSession(src)
	return err
}
