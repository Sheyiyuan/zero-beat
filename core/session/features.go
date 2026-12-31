package session

import (
	"context"
	"strings"
	"sync"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/source"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

// Features owns non-playback workflows. Its lifetime is the native session,
// never a page or socket. Operations are drained before the store is closed.
type Features struct {
	authMu         sync.Mutex
	loginMu        sync.Mutex
	logins         map[string]*loginAttempt
	resourceMu     sync.Mutex
	resourceScans  map[string]*resourceScan
	downloads      *downloader.Manager
	syncer         *coresync.Manager
	onProgressSync func() // 仅用于测试观测续播进度同步通知
	workMu         sync.Mutex
	workWG         sync.WaitGroup
	work           map[string]*workItem

	s           *Session
	gate        sync.RWMutex
	mu          sync.Mutex
	subscribers map[chan string]struct{}
	closed      bool
}

func (s *Session) Features() *Features { return s.features }

func newFeatures(s *Session) *Features {
	return &Features{s: s, subscribers: make(map[chan string]struct{})}
}

func feature[T any](f *Features, ctx context.Context, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	f.gate.RLock()
	defer f.gate.RUnlock()
	if err := f.s.ready(ctx); err != nil {
		return zero, err
	}
	local, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(f.s.root, cancel)
	defer stop()
	result, err := fn(local)
	// API 响应可能轮换 MUSIC_U 一类的 Cookie；所有命令结束后顺手比对并
	// 落盘，避免进程重启时把旧 token 当成登录态。
	f.s.svc.PersistSessions()
	return result, err
}

func (f *Features) Subscribe() (<-chan string, func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ch := make(chan string, 32)
	if f.closed {
		close(ch)
		return ch, func() {}
	}
	f.subscribers[ch] = struct{}{}
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			if _, ok := f.subscribers[ch]; ok {
				delete(f.subscribers, ch)
				close(ch)
			}
		})
	}
}

func (f *Features) changed(kind string) {
	if f.syncer != nil && (kind == "library.changed" || kind == "auth.changed") {
		f.syncer.NotifyChange()
	}
	f.invalidate(kind)
}

func (f *Features) notifyProgressChanged() {
	if f == nil {
		return
	}
	if f.onProgressSync != nil {
		f.onProgressSync()
	}
	if f.syncer != nil {
		f.syncer.NotifyChange()
	}
}

func (f *Features) invalidate(kind string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for ch := range f.subscribers {
		select {
		case ch <- kind:
		default:
			// A full observer gets an invalidation for every domain, not a lost result.
		draining:
			for {
				select {
				case <-ch:
				default:
					break draining
				}
			}
			ch <- "all.changed"
		}
	}
}

func (f *Features) close() {
	if f.downloads != nil {
		f.downloads.Close()
	}
	if f.syncer != nil {
		f.syncer.Close()
	}
	f.gate.Lock()
	// Close has already cancelled the root and marked Session closed. Wait for
	// accepted operations to leave the gate, then let queued tasks observe that
	// closed state before draining them (never wait while holding the gate).
	f.gate.Unlock()
	f.workWG.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	for ch := range f.subscribers {
		close(ch)
		delete(f.subscribers, ch)
	}
}

func (f *Features) SourceInfos(ctx context.Context) ([]source.Source, error) {
	return feature(f, ctx, func(context.Context) ([]source.Source, error) { return f.s.svc.Sources().All(), nil })
}

// SourceManifests 按注册顺序返回各端可直接使用的公开音源清单。
func (f *Features) SourceManifests(ctx context.Context) ([]source.SourceManifest, error) {
	return feature(f, ctx, func(context.Context) ([]source.SourceManifest, error) {
		return f.s.svc.Sources().Manifests(), nil
	})
}

// OpenTrackLink 只生成返回来源的链接，由客户端选择浏览器或平台应用。
func (f *Features) OpenTrackLink(ctx context.Context, ref source.Ref, positionSec int) (source.ExternalLink, error) {
	return feature(f, ctx, func(context.Context) (source.ExternalLink, error) {
		link, ok := f.s.svc.Sources().OpenTrackLink(ref, positionSec)
		if !ok {
			return source.ExternalLink{}, ErrUnsupported
		}
		return link, nil
	})
}

func (f *Features) Comments(ctx context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	return feature(f, ctx, func(ctx context.Context) (source.CommentPage, error) {
		src := f.s.svc.Sources().Get(ref.Source)
		r, ok := source.AsCommentReader(src)
		if !ok || !src.Caps().Has(source.CapComments) {
			return source.CommentPage{}, ErrUnsupported
		}
		return r.Comments(ctx, ref, max(1, page))
	})
}

// CommentReplies 分页读取指定根评论下的回复。
func (f *Features) CommentReplies(ctx context.Context, ref source.Ref, rootID string, page int) (source.CommentPage, error) {
	return feature(f, ctx, func(ctx context.Context) (source.CommentPage, error) {
		src := f.s.svc.Sources().Get(ref.Source)
		r, ok := source.AsCommentReplyReader(src)
		if !ok || !src.Caps().Has(source.CapComments) {
			return source.CommentPage{}, ErrUnsupported
		}
		return r.CommentReplies(ctx, ref, rootID, max(1, page))
	})
}

func (f *Features) Related(ctx context.Context, ref source.Ref) ([]source.Candidate, error) {
	return feature(f, ctx, func(ctx context.Context) ([]source.Candidate, error) {
		src := f.s.svc.Sources().Get(ref.Source)
		r, ok := source.AsRelatedRecommender(src)
		if !ok || !src.Caps().Has(source.CapRelated) || !f.s.svc.Sources().SupportsRelated(ref) {
			return nil, ErrUnsupported
		}
		return r.Related(ctx, ref)
	})
}

func (f *Features) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	return feature(f, ctx, func(ctx context.Context) (source.BrowsePage, error) {
		src := f.s.svc.Sources().Get(ref.Source)
		r, ok := source.AsBrowser(src)
		if !ok || !src.Caps().Has(source.CapBrowse) {
			return source.BrowsePage{}, ErrUnsupported
		}
		if err := f.s.svc.Sources().ValidateBrowseRef(ref); err != nil {
			return source.BrowsePage{}, err
		}
		return r.Browse(ctx, ref, max(1, page))
	})
}

func (f *Features) Roots(ctx context.Context) ([]source.BrowseEntry, error) {
	return feature(f, ctx, func(context.Context) ([]source.BrowseEntry, error) {
		out := []source.BrowseEntry{}
		for _, src := range f.s.svc.Sources().All() {
			if b, ok := source.AsBrowser(src); ok && src.Caps().Has(source.CapBrowse) {
				out = append(out, b.BrowseRoots()...)
			}
		}
		return out, nil
	})
}

func (f *Features) Profiles(ctx context.Context, ref source.Ref, authorsOnly bool) ([]source.BrowseEntry, error) {
	return feature(f, ctx, func(ctx context.Context) ([]source.BrowseEntry, error) {
		src := f.s.svc.Sources().Get(ref.Source)
		b, ok := source.AsBrowser(src)
		if !ok || !src.Caps().Has(source.CapBrowse) {
			return nil, ErrUnsupported
		}
		all, err := b.TrackProfiles(ctx, ref)
		if err != nil {
			return nil, err
		}
		out := []source.BrowseEntry{}
		seen := map[source.BrowseRef]bool{}
		for _, v := range all {
			if authorsOnly && v.Ref.Kind != source.BrowseArtist && v.Ref.Kind != source.BrowseUser {
				continue
			}
			if !seen[v.Ref] {
				seen[v.Ref] = true
				out = append(out, v)
			}
		}
		return out, nil
	})
}

// SearchTyped 按类型搜索支持 TypedSearcher 的音源（如播客电台、声音单集）。
func (f *Features) SearchTyped(ctx context.Context, keyword string, kind source.SearchKind, page int, sourceID string) (app.TypedSearchResult, error) {
	return feature(f, ctx, func(ctx context.Context) (app.TypedSearchResult, error) {
		return f.s.svc.SearchTyped(ctx, keyword, kind, max(1, page), source.ID(strings.TrimSpace(sourceID)))
	})
}

// StartFM 启动指定音源（或默认音源）的私人漫游播放。
func (f *Features) StartFM(ctx context.Context, sourceID string) (Accepted, error) {
	return feature(f, ctx, func(ctx context.Context) (Accepted, error) {
		return f.s.StartFM(ctx, source.ID(strings.TrimSpace(sourceID)))
	})
}
