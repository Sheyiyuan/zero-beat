package lyrics

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// ProviderInfo 描述歌词来源。ID 用于持久化，Mark 用于显示和筛选。
type ProviderInfo struct {
	ID               string
	Name             string
	Mark             string
	Kind             string // source | lrclib | plugin
	SupportsSearch   bool
	SupportsWordSync bool
}

// Candidate 用提供方自己的标识定位一版歌词。Duration 的单位是秒。
type Candidate struct {
	ProviderID string
	Kind       string
	ExternalID string
	Page       int
	LRCLIBID   int64
	Title      string
	Artist     string
	Duration   int
	HasSynced  bool
	Known      bool // 是否已知这条候选有无时间轴
	Mark       string
}

// FetchResult 描述实际取得的歌词，WordSynced 表示这次结果含逐字时间轴。
type FetchResult struct {
	Lines       []Line
	SourceLabel string
	WordSynced  bool
}

// Provider 只负责歌词。Info 在注册期间保持稳定，Fetch 按候选标识取回歌词。
type Provider interface {
	Info() ProviderInfo
	Search(ctx context.Context, query string) ([]Candidate, error)
	Fetch(ctx context.Context, cand Candidate) (FetchResult, error)
}

// Registry 按注册顺序列出歌词来源，允许在搜索期间注册新来源。
type Registry struct {
	mu    sync.RWMutex
	order []Provider
	index map[string]int
}

func NewRegistry(providers ...Provider) *Registry {
	r := &Registry{}
	for _, p := range providers {
		r.Register(p)
	}
	return r
}

// Register 忽略空提供方和空 ID。重复注册同一 ID 时保留原来的位置。
func (r *Registry) Register(p Provider) {
	if p == nil {
		return
	}
	id := strings.ToLower(strings.TrimSpace(p.Info().ID))
	if id == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i, ok := r.index[id]; ok {
		r.order[i] = p
		return
	}
	if r.index == nil {
		r.index = make(map[string]int)
	}
	r.index[id] = len(r.order)
	r.order = append(r.order, p)
}

// Unregister 移除指定来源，保留其他来源的相对顺序。
func (r *Registry) Unregister(id string) bool {
	if r == nil {
		return false
	}
	id = strings.ToLower(strings.TrimSpace(id))
	r.mu.Lock()
	defer r.mu.Unlock()
	i, ok := r.index[id]
	if !ok {
		return false
	}
	r.order = slices.Delete(r.order, i, i+1)
	delete(r.index, id)
	for key, pos := range r.index {
		if pos > i {
			r.index[key] = pos - 1
		}
	}
	return true
}

// All 返回独立快照，调用提供方时无需持有注册表锁。
func (r *Registry) All() []Provider {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return slices.Clone(r.order)
}

func (r *Registry) Get(id string) Provider {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if i, ok := r.index[strings.ToLower(strings.TrimSpace(id))]; ok {
		return r.order[i]
	}
	return nil
}

func (r *Registry) Infos() []ProviderInfo {
	all := r.All()
	infos := make([]ProviderInfo, 0, len(all))
	for _, p := range all {
		infos = append(infos, p.Info())
	}
	return infos
}

func (r *Registry) Searchable() []Provider {
	return slices.DeleteFunc(r.All(), func(p Provider) bool {
		return !p.Info().SupportsSearch
	})
}
