package app

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type videoKey struct {
	source     string
	externalID string
}

type partsBackfiller struct {
	mu       sync.Mutex
	queue    []videoKey
	queued   map[videoKey]bool
	running  bool
	closed   bool
	disabled bool
	cancel   context.CancelFunc
	wg       sync.WaitGroup
}

// SetPartsBackfillDisabled 控制是否关闭后台分 P 静默补全（测试环境按需使用）。
func (s *Service) SetPartsBackfillDisabled(disabled bool) {
	if s == nil {
		return
	}
	s.backfill.mu.Lock()
	s.backfill.disabled = disabled
	if disabled {
		s.backfill.queue = nil
		s.backfill.queued = nil
	}
	s.backfill.mu.Unlock()
}

// Close 优雅停止 Service 持有的后台任务（如分 P 静默补全 worker），保证无 goroutine 泄漏。
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.backfill.mu.Lock()
	s.backfill.closed = true
	s.backfill.queue = nil
	s.backfill.queued = nil
	cancel := s.backfill.cancel
	s.backfill.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.backfill.wg.Wait()
	if rec := s.Activity(); rec != nil {
		rec.Close()
	}
}

// SchedulePartsBackfill 按音源批量检查 7 天缓存，按原顺序串行补全未知或多分 P 曲目。
func (s *Service) SchedulePartsBackfill(songs []store.Song) {
	if s == nil || s.store == nil || s.sources == nil || len(songs) == 0 {
		return
	}
	s.backfill.mu.Lock()
	if s.backfill.closed || s.backfill.disabled {
		s.backfill.mu.Unlock()
		return
	}
	s.backfill.mu.Unlock()

	var candidates []videoKey
	bySource := make(map[string][]string)
	needed := make(map[videoKey]bool)
	for _, song := range songs {
		if song.PartCount != 0 && song.PartCount <= 1 {
			continue
		}
		id := source.ID(song.Source)
		if !s.sources.SupportsMultiPart(id) {
			continue
		}
		key := videoKey{source: song.Source, externalID: strings.TrimSpace(song.ExternalID())}
		if key.externalID == "" || needed[key] {
			continue
		}
		ref := source.BrowseRef{Source: id, Kind: source.BrowseVideoParts, ID: key.externalID}
		if s.sources.ValidateBrowseRef(ref) != nil {
			continue
		}
		needed[key] = true
		candidates = append(candidates, key)
		bySource[song.Source] = append(bySource[song.Source], key.externalID)
	}
	now := time.Now()
	for id, externalIDs := range bySource {
		cached, err := s.store.VideoPartsBatch(id, externalIDs)
		for _, extID := range externalIDs {
			if err != nil || hasFreshVideoParts(cached[extID], now) {
				delete(needed, videoKey{source: id, externalID: extID})
			}
		}
	}
	if len(needed) == 0 {
		return
	}

	s.backfill.mu.Lock()
	if s.backfill.closed || s.backfill.disabled {
		s.backfill.mu.Unlock()
		return
	}
	if s.backfill.queued == nil {
		s.backfill.queued = make(map[videoKey]bool)
	}
	added := 0
	for _, key := range candidates {
		if !needed[key] || s.backfill.queued[key] {
			continue
		}
		s.backfill.queued[key] = true
		s.backfill.queue = append(s.backfill.queue, key)
		added++
	}
	if added == 0 || s.backfill.running {
		s.backfill.mu.Unlock()
		return
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	s.backfill.cancel = cancel
	s.backfill.running = true
	s.backfill.wg.Add(1)
	s.backfill.mu.Unlock()

	go s.runPartsBackfill(workerCtx)
}

func (s *Service) runPartsBackfill(ctx context.Context) {
	defer s.backfill.wg.Done()
	for {
		s.backfill.mu.Lock()
		if s.backfill.closed || s.backfill.disabled || ctx.Err() != nil || len(s.backfill.queue) == 0 {
			s.backfill.running = false
			s.backfill.cancel = nil
			if s.backfill.closed || s.backfill.disabled {
				s.backfill.queue = nil
				s.backfill.queued = nil
			}
			s.backfill.mu.Unlock()
			return
		}
		key := s.backfill.queue[0]
		s.backfill.queue = s.backfill.queue[1:]
		s.backfill.mu.Unlock()

		_, err := s.EnsureVideoParts(ctx, source.ID(key.source), key.externalID, false, false)

		s.backfill.mu.Lock()
		delete(s.backfill.queued, key)
		if netguard.IsBackgroundCircuitOpen(err) {
			// 熔断仅丢弃当前音源的待处理项，其他音源继续按原顺序补全。
			remaining := s.backfill.queue[:0]
			for _, pending := range s.backfill.queue {
				if pending.source == key.source {
					delete(s.backfill.queued, pending)
				} else {
					remaining = append(remaining, pending)
				}
			}
			s.backfill.queue = remaining
		}
		s.backfill.mu.Unlock()
	}
}

func (s *Service) schedulePlaylistPartsBackfill(p store.Playlist) {
	if s == nil || s.store == nil || !s.sources.SupportsMultiPart(source.ID(p.Source)) {
		return
	}
	songs, err := s.store.PlaylistSongs(p.ID)
	if err != nil || len(songs) == 0 {
		return
	}
	s.SchedulePartsBackfill(songs)
}

func hasFreshVideoParts(parts []store.VideoPart, now time.Time) bool {
	if len(parts) == 0 {
		return false
	}
	var latest int64
	for _, p := range parts {
		if p.FetchedAt > latest {
			latest = p.FetchedAt
		}
	}
	if latest <= 0 {
		return false
	}
	return now.Sub(time.Unix(latest, 0)) < videoPartsCacheTTL
}
