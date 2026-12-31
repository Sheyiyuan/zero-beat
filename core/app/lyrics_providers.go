package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/lrclib"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// RegisterLyricProvider 注册独立歌词来源。平台和独立来源共用绑定的 Source 字段，
// 所以平台 ID 和内置 LRCLIB 的 ID 保留给原来的提供方。
func (s *Service) RegisterLyricProvider(p lyrics.Provider) error {
	if s == nil {
		return fmt.Errorf("服务不可用")
	}
	if p == nil {
		return fmt.Errorf("歌词来源为空")
	}
	info := p.Info()
	id := strings.TrimSpace(info.ID)
	if id == "" || id != info.ID {
		return fmt.Errorf("歌词来源 ID 无效")
	}
	if strings.EqualFold(id, lrclib.ProviderID) || info.Kind == store.BindingKindLRCLIB {
		return fmt.Errorf("LRCLIB 的 ID 和绑定类型仅供内置歌词来源使用")
	}
	for _, src := range s.sources.All() {
		if strings.EqualFold(id, string(src.ID())) {
			return fmt.Errorf("歌词来源 ID %q 已被占用", id)
		}
	}
	s.activityMu.Lock()
	if s.lyricProviders == nil {
		s.lyricProviders = lyrics.NewRegistry()
	}
	reg := s.lyricProviders
	s.activityMu.Unlock()
	reg.Register(p)
	return nil
}

// UnregisterLyricProvider 仅注销独立来源，保留用户已有的歌词绑定。
func (s *Service) UnregisterLyricProvider(id string) bool {
	return s.standaloneLyricProviders().Unregister(id)
}

func (s *Service) standaloneLyricProviders() *lyrics.Registry {
	if s == nil {
		return nil
	}
	s.activityMu.RLock()
	reg := s.lyricProviders
	s.activityMu.RUnlock()
	return reg
}

func (s *Service) lyricRegistry() *lyrics.Registry {
	r := lyrics.NewRegistry()
	for _, src := range s.sources.All() {
		caps := src.Caps()
		if caps.Has(source.CapSearch) && caps.Has(source.CapOfficialLyrics) {
			r.Register(sourceLyricProvider{src: src})
		}
	}
	r.Register(lrclib.NewProvider(s.lrclibClient()))
	for _, p := range s.standaloneLyricProviders().All() {
		r.Register(p)
	}
	return r
}

// LyricProviders 按候选展示顺序返回各来源的能力。
func (s *Service) LyricProviders() []lyrics.ProviderInfo {
	return s.lyricRegistry().Infos()
}

type sourceLyricProvider struct {
	src source.Source
	cid int64 // 已有平台绑定可能还指定了分 P 的 CID。
}

func (p sourceLyricProvider) Info() lyrics.ProviderInfo {
	id := string(p.src.ID())
	return lyrics.ProviderInfo{
		ID: id, Name: p.src.Name(), Mark: id, Kind: store.BindingKindSource, SupportsSearch: true,
	}
}

func (p sourceLyricProvider) Search(ctx context.Context, query string) ([]lyrics.Candidate, error) {
	page, err := p.src.Search(ctx, query, 1)
	if err != nil {
		return nil, err
	}
	info := p.Info()
	out := make([]lyrics.Candidate, 0, len(page.Candidates))
	for _, c := range page.Candidates {
		out = append(out, lyrics.Candidate{
			ProviderID: info.ID, Kind: info.Kind, Mark: info.Mark,
			ExternalID: c.ExternalID, Page: c.Page,
			Title: c.Title, Artist: c.Artist, Duration: c.Duration,
		})
	}
	return out, nil
}

func (p sourceLyricProvider) Fetch(ctx context.Context, cand lyrics.Candidate) (lyrics.FetchResult, error) {
	if p.src.Caps().Has(source.CapAccount) && !p.src.LoggedIn() {
		return lyrics.FetchResult{}, fmt.Errorf("%s 未登录", p.src.Name())
	}
	ref := source.Ref{Source: p.src.ID(), ExternalID: cand.ExternalID, Page: cand.Page, CID: p.cid}
	// 视频搜索只返回视频 ID，预览时再查选中分 P 的字幕 ID，无需取流。
	if browser, ok := source.AsBrowser(p.src); ok && ref.CID == 0 && p.src.Caps().Has(source.CapMultiPart) {
		page, err := browser.Browse(ctx, source.BrowseRef{
			Source: ref.Source, Kind: source.BrowseVideoParts, ID: ref.ExternalID,
		}, 1)
		if err != nil {
			return lyrics.FetchResult{}, err
		}
		for _, entry := range page.Entries {
			if track := entry.Track; track != nil && track.Page == max(ref.Page, 1) {
				ref.CID = track.CID
				break
			}
		}
	}
	lines, label, err := p.src.Lyrics(ctx, ref)
	if err != nil {
		return lyrics.FetchResult{}, err
	}
	return lyrics.FetchResult{Lines: lines, SourceLabel: label, WordSynced: lyrics.HasWords(lines)}, nil
}

// 独立来源用已有的 source + external_id 定位，plugin 只用于描述提供方。
func lyricCandidate(info lyrics.ProviderInfo, c lyrics.Candidate) LyricCandidate {
	if c.Mark == "" {
		c.Mark = info.Mark
	}
	out := LyricCandidate{
		Title: c.Title, Artist: c.Artist, Duration: c.Duration,
		HasSynced: c.HasSynced, Known: c.Known, Mark: c.Mark,
	}
	if info.Kind == store.BindingKindLRCLIB {
		out.Kind = store.BindingKindLRCLIB
		out.LRCLIBID = c.LRCLIBID
	} else {
		out.Kind = store.BindingKindSource
		out.Source = source.ID(info.ID)
		out.ExternalID = c.ExternalID
		out.Page = c.Page
	}
	return out
}

func (s *Service) fetchBoundProvider(ctx context.Context, b store.LyricBinding) (lyrics.FetchResult, error) {
	var p lyrics.Provider
	if src := s.sources.GetString(b.Source); src != nil {
		// 旧绑定和手工输入的引用不要求平台支持搜索。
		p = sourceLyricProvider{src: src, cid: b.CID}
	} else if p = s.standaloneLyricProviders().Get(b.Source); p == nil {
		if s.sources == nil {
			return lyrics.FetchResult{}, fmt.Errorf("没有可用的音源")
		}
		return lyrics.FetchResult{}, fmt.Errorf("音源 %q 不可用", b.Source)
	}
	info := p.Info()
	return p.Fetch(ctx, lyrics.Candidate{
		ProviderID: info.ID, Kind: info.Kind, Mark: info.Mark,
		ExternalID: b.ExternalID, Page: b.Page,
		Title: b.Title, Artist: b.Artist, Duration: b.Duration,
	})
}
