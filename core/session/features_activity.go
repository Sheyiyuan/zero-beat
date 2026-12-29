package session

import (
	"context"

	"github.com/sheyiyuan/zero-beat/core/store"
)

// HistoryRecent 查询最近播放记录（联表歌曲与别名，缺失回退快照）。
func (f *Features) HistoryRecent(ctx context.Context, limit, offset int, dedupe bool) ([]store.RecentPlayEntry, error) {
	return feature(f, ctx, func(context.Context) ([]store.RecentPlayEntry, error) {
		if f.s.activity != nil {
			f.s.activity.Flush()
		}
		return f.s.store.ListRecentPlays(limit, offset, dedupe)
	})
}

// HistoryEvents 查询原始行为事件流水。
func (f *Features) HistoryEvents(ctx context.Context, q store.ActivityQuery) ([]store.ActivityEvent, error) {
	return feature(f, ctx, func(context.Context) ([]store.ActivityEvent, error) {
		if f.s.activity != nil {
			f.s.activity.Flush()
		}
		return f.s.store.ListActivityEvents(q)
	})
}

// HistoryStats 聚合指定时间范围内的听歌与操作统计。
func (f *Features) HistoryStats(ctx context.Context, sinceMS, untilMS int64, topLimit int) (store.ListeningStats, error) {
	return feature(f, ctx, func(context.Context) (store.ListeningStats, error) {
		if f.s.activity != nil {
			f.s.activity.Flush()
		}
		return f.s.store.ListeningStats(sinceMS, untilMS, topLimit)
	})
}
