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
	queue    []string
	queued   map[string]bool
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

// SchedulePartsBackfill 异步调度需要补全分 P 缓存的 B 站曲目（零阻塞、FIFO 去重、严格串行后台队列）。
// 仅筛选 source=="bilibili" 且 (PartCount==0 || PartCount>1) 且本地无有效 7 天 TTL 缓存的视频。
func (s *Service) SchedulePartsBackfill(songs []store.Song) {
	if s == nil || s.store == nil || s.sources == nil || len(songs) == 0 {
		return
	}
	src := s.sources.Get(source.Bilibili)
	if src == nil {
		return
	}
	if _, ok := src.(source.Browser); !ok {
		return
	}

	s.backfill.mu.Lock()
	if s.backfill.closed || s.backfill.disabled {
		s.backfill.mu.Unlock()
		return
	}
	s.backfill.mu.Unlock()

	candidates := make([]string, 0, len(songs))
	seen := make(map[string]bool, len(songs))
	for _, raw := range songs {
		song := store.NormalizeSong(raw)
		if song.Source != string(source.Bilibili) {
			continue
		}
		if song.PartCount != 0 && song.PartCount <= 1 {
			continue
		}
		extID := strings.TrimSpace(song.ExternalID())
		if extID == "" || seen[extID] {
			continue
		}
		if source.ValidateBrowseRef(source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: extID}) != nil {
			continue
		}
		seen[extID] = true
		candidates = append(candidates, extID)
	}
	if len(candidates) == 0 {
		return
	}

	cached, err := s.store.VideoPartsBatch(string(source.Bilibili), candidates)
	if err != nil {
		return
	}
	now := time.Now()
	needed := make([]string, 0, len(candidates))
	for _, extID := range candidates {
		if hasFreshVideoParts(cached[extID], now) {
			continue
		}
		needed = append(needed, extID)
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
		s.backfill.queued = make(map[string]bool)
	}
	added := 0
	for _, extID := range needed {
		if s.backfill.queued[extID] {
			continue
		}
		s.backfill.queued[extID] = true
		s.backfill.queue = append(s.backfill.queue, extID)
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
		extID := s.backfill.queue[0]
		s.backfill.queue = s.backfill.queue[1:]
		s.backfill.mu.Unlock()

		_, err := s.EnsureVideoParts(ctx, source.Bilibili, extID, false, false)

		s.backfill.mu.Lock()
		delete(s.backfill.queued, extID)
		if netguard.IsBackgroundCircuitOpen(err) {
			// 命中后台风控熔断：立即丢弃剩余队列，等待下次触发，避免撞风控。
			s.backfill.queue = nil
			s.backfill.queued = nil
			s.backfill.running = false
			s.backfill.cancel = nil
			s.backfill.mu.Unlock()
			return
		}
		s.backfill.mu.Unlock()
	}
}

func (s *Service) schedulePlaylistPartsBackfill(p store.Playlist) {
	if s == nil || s.store == nil || p.Source != string(source.Bilibili) {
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
