package tui

import (
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	tagFacetsFetchLimit      = 200
	semanticSearchFetchLimit = 200
)

// tagFacetItem 描述单个语义标签及其曲目数。
type tagFacetItem struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

// energyFacetItem 描述单个能量等级及其曲目数。
type energyFacetItem struct {
	Energy string `json:"energy"`
	Count  int    `json:"count"`
}

// tagFacetsData 是曲库或歌单的语义标签聚合视图。
type tagFacetsData struct {
	Tags              []tagFacetItem    `json:"tags"`
	Energies          []energyFacetItem `json:"energies"`
	InstrumentalCount int               `json:"instrumental_count"`
	VocalCount        int               `json:"vocal_count"`
	TaggedCount       int               `json:"tagged_count"`
	TotalCount        int               `json:"total_count"`
}

// trackTagsDetail 是单首曲目的 AI 语义标签与摘要详情。
type trackTagsDetail struct {
	SongID       string   `json:"song_id"`
	Found        bool     `json:"found"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental"`
	Energy       string   `json:"energy"`
	UpdatedAt    string   `json:"updated_at"`
}

// semanticSearchHit 是本地语义/标签检索的单条命中结果。
type semanticSearchHit struct {
	Song          store.Song
	Tags          []string
	Summary       string
	Instrumental  *bool
	Energy        string
	HasLyrics     bool
	MatchedFields []string
	LyricSnippet  string
}

// tagSearchFilter 保存本地搜索当前激活的 AI 标签、能量与纯音乐筛选条件。
type tagSearchFilter struct {
	Tags         []string
	MatchAnyTag  bool
	Energy       string
	Instrumental *bool
}

func (f tagSearchFilter) active() bool {
	return len(f.Tags) > 0 || strings.TrimSpace(f.Energy) != "" || f.Instrumental != nil
}

func (f tagSearchFilter) clone() tagSearchFilter {
	out := tagSearchFilter{
		MatchAnyTag: f.MatchAnyTag,
		Energy:      strings.TrimSpace(f.Energy),
	}
	if len(f.Tags) > 0 {
		out.Tags = append([]string(nil), f.Tags...)
	}
	if f.Instrumental != nil {
		v := *f.Instrumental
		out.Instrumental = &v
	}
	return out
}

func (f *tagSearchFilter) clear() {
	f.Tags = nil
	f.MatchAnyTag = false
	f.Energy = ""
	f.Instrumental = nil
}

// ---- Daemon RPC 语义标签与检索查询 ----

type daemonSemanticSearchItem struct {
	SongID        string            `json:"song_id"`
	Song          daemonHistorySong `json:"song"`
	Tags          []string          `json:"tags"`
	Summary       string            `json:"summary"`
	Instrumental  *bool             `json:"instrumental"`
	Energy        string            `json:"energy"`
	HasLyrics     bool              `json:"has_lyrics"`
	MatchedFields []string          `json:"matched_fields"`
	LyricSnippet  string            `json:"lyric_snippet"`
}

type daemonSemanticSearchResult struct {
	Items  []daemonSemanticSearchItem `json:"items"`
	Offset int                        `json:"offset"`
	Limit  int                        `json:"limit"`
	Total  int                        `json:"total"`
}

// LibraryTagsList 通过 daemon RPC library.tags.list 获取语义标签词频与属性分布。
func (c *DaemonClient) LibraryTagsList(ctx context.Context, playlistID string, limit int) (tagFacetsData, error) {
	params := map[string]any{}
	if pid := strings.TrimSpace(playlistID); pid != "" {
		params["playlist_id"] = pid
	}
	if limit > 0 {
		params["limit"] = limit
	}
	var res tagFacetsData
	if err := c.Call(ctx, "library.tags.list", params, &res); err != nil {
		return tagFacetsData{}, err
	}
	if res.Tags == nil {
		res.Tags = []tagFacetItem{}
	}
	if res.Energies == nil {
		res.Energies = []energyFacetItem{}
	}
	return res, nil
}

// LibraryTagsGet 通过 daemon RPC library.tags.get 获取单首曲目的 AI 标签与摘要。
func (c *DaemonClient) LibraryTagsGet(ctx context.Context, songID string) (trackTagsDetail, error) {
	params := map[string]any{}
	if id := strings.TrimSpace(songID); id != "" {
		params["song_id"] = id
	}
	var res trackTagsDetail
	if err := c.Call(ctx, "library.tags.get", params, &res); err != nil {
		return trackTagsDetail{}, err
	}
	if res.Tags == nil {
		res.Tags = []string{}
	}
	return res, nil
}

// SearchSemantic 通过 daemon RPC search.semantic 执行本地语义与标签检索。
func (c *DaemonClient) SearchSemantic(ctx context.Context, query string, filter tagSearchFilter, playlistID string, limit int) ([]semanticSearchHit, int, error) {
	params := map[string]any{
		"query": strings.TrimSpace(query),
	}
	if len(filter.Tags) > 0 {
		params["tags"] = filter.Tags
		if filter.MatchAnyTag {
			params["match_any_tag"] = true
		}
	}
	if filter.Instrumental != nil {
		params["instrumental"] = *filter.Instrumental
	}
	if energy := strings.TrimSpace(filter.Energy); energy != "" {
		params["energy"] = energy
	}
	if pid := strings.TrimSpace(playlistID); pid != "" {
		params["playlist_id"] = pid
	}
	if limit > 0 {
		params["limit"] = limit
	}
	var res daemonSemanticSearchResult
	if err := c.Call(ctx, "search.semantic", params, &res); err != nil {
		return nil, 0, err
	}
	out := make([]semanticSearchHit, 0, len(res.Items))
	for _, item := range res.Items {
		song := item.Song.toSong()
		if song.ID == "" {
			song.ID = strings.TrimSpace(item.SongID)
		}
		out = append(out, semanticSearchHit{
			Song:          song,
			Tags:          cloneStringSlice(item.Tags),
			Summary:       item.Summary,
			Instrumental:  cloneBoolPtr(item.Instrumental),
			Energy:        item.Energy,
			HasLyrics:     item.HasLyrics,
			MatchedFields: cloneStringSlice(item.MatchedFields),
			LyricSnippet:  item.LyricSnippet,
		})
	}
	return out, res.Total, nil
}

// ---- Bubble Tea 异步消息与双模式（Daemon / Store）命令 ----

type tagFacetsLoadedMsg struct {
	gen        int
	playlistID string
	facets     tagFacetsData
	err        error
}

type trackTagsLoadedMsg struct {
	gen    int
	songID string
	detail trackTagsDetail
	err    error
}

type localSemanticSearchMsg struct {
	gen   int
	mode  searchMode
	hits  []semanticSearchHit
	total int
	err   error
}

func (m *Model) loadTagFacetsCmd(gen int, playlistID string) tea.Cmd {
	playlistID = strings.TrimSpace(playlistID)
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			facets, err := client.LibraryTagsList(ctx, playlistID, tagFacetsFetchLimit)
			return tagFacetsLoadedMsg{gen: gen, playlistID: playlistID, facets: facets, err: err}
		}
	}
	st := m.store
	return func() tea.Msg {
		msg := tagFacetsLoadedMsg{gen: gen, playlistID: playlistID}
		if st == nil {
			return msg
		}
		raw, err := st.ListTagFacets(playlistID, tagFacetsFetchLimit)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.facets = tagFacetsFromStore(raw)
		return msg
	}
}

func (m *Model) loadTrackTagsCmd(gen int, songID string) tea.Cmd {
	songID = strings.TrimSpace(songID)
	if m.isDaemonClient() {
		client := m.daemon
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
			defer cancel()
			detail, err := client.LibraryTagsGet(ctx, songID)
			return trackTagsLoadedMsg{gen: gen, songID: songID, detail: detail, err: err}
		}
	}
	st := m.store
	return func() tea.Msg {
		msg := trackTagsLoadedMsg{gen: gen, songID: songID}
		if st == nil || songID == "" {
			msg.detail = trackTagsDetail{SongID: songID, Found: false, Tags: []string{}}
			return msg
		}
		entry, found, err := st.GetTrackTags(songID)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.detail = trackTagsFromStore(songID, entry, found)
		return msg
	}
}

func (m *Model) runDaemonSemanticSearchCmd(
	gen int,
	mode searchMode,
	query string,
	filter tagSearchFilter,
	playlistID string,
	restrictIDs map[string]bool,
) tea.Cmd {
	client := m.daemon
	clonedFilter := filter.clone()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		hits, total, err := client.SearchSemantic(ctx, query, clonedFilter, playlistID, semanticSearchFetchLimit)
		if err == nil && len(restrictIDs) > 0 {
			filtered := make([]semanticSearchHit, 0, len(hits))
			for _, h := range hits {
				if restrictIDs[h.Song.ID] {
					filtered = append(filtered, h)
				}
			}
			hits = filtered
			total = len(hits)
		}
		return localSemanticSearchMsg{gen: gen, mode: mode, hits: hits, total: total, err: err}
	}
}

// searchLocalStoreSemantic 在直连 SQLite 模式下执行本地语义与标签检索。
func (m *Model) searchLocalStoreSemantic(
	mode searchMode,
	query string,
	filter tagSearchFilter,
	playlistID string,
) ([]semanticSearchHit, error) {
	trimmedQuery := strings.TrimSpace(query)
	if trimmedQuery == "" && !filter.active() {
		return nil, nil
	}
	if m.store == nil {
		if filter.active() || mode == searchLocalAll {
			return nil, nil
		}
		lower := strings.ToLower(trimmedQuery)
		out := make([]semanticSearchHit, 0)
		for _, song := range m.songs {
			if songMatches(song, lower) {
				out = append(out, semanticSearchHit{Song: song})
			}
		}
		return out, nil
	}

	req := store.SemanticSearchFilter{
		Query:        trimmedQuery,
		Tags:         filter.Tags,
		MatchAnyTag:  filter.MatchAnyTag,
		Instrumental: filter.Instrumental,
		Energy:       filter.Energy,
		Limit:        500,
	}
	var restrictIDs map[string]bool
	if mode == searchLocalPlaylist {
		usePlaylistID := false
		if pid := strings.TrimSpace(playlistID); pid != "" {
			if plSongs, err := m.store.PlaylistSongs(pid); err == nil && len(plSongs) > 0 {
				req.PlaylistID = pid
				usePlaylistID = true
			}
		}
		if !usePlaylistID {
			restrictIDs = make(map[string]bool, len(m.songs))
			for _, song := range m.songs {
				norm := store.NormalizeSong(song)
				if norm.ID != "" {
					restrictIDs[norm.ID] = true
				}
			}
			if len(restrictIDs) == 0 {
				return nil, nil
			}
		}
	}

	rawHits, _, err := m.store.SearchTracksSemantic(req)
	if err != nil {
		return nil, err
	}
	out := make([]semanticSearchHit, 0, len(rawHits))
	seen := make(map[string]bool, len(rawHits))
	for _, h := range rawHits {
		song := store.NormalizeSong(h.Song)
		if restrictIDs != nil && !restrictIDs[song.ID] {
			continue
		}
		seen[song.ID] = true
		out = append(out, semanticSearchHitFromStore(h))
	}
	// 无真实歌单 ID 时（如仅内存测试列表或未落库的内存曲目），无标签筛选条件下补齐内存曲目匹配。
	if mode == searchLocalPlaylist && restrictIDs != nil && !filter.active() && trimmedQuery != "" {
		lower := strings.ToLower(trimmedQuery)
		for _, song := range m.songs {
			norm := store.NormalizeSong(song)
			if seen[norm.ID] {
				continue
			}
			if songMatches(norm, lower) {
				out = append(out, semanticSearchHit{Song: norm})
			}
		}
	}
	return out, nil
}

func tagFacetsFromStore(raw store.TagFacets) tagFacetsData {
	tags := make([]tagFacetItem, 0, len(raw.Tags))
	for _, t := range raw.Tags {
		tags = append(tags, tagFacetItem{Tag: t.Tag, Count: t.Count})
	}
	energies := make([]energyFacetItem, 0, len(raw.Energies))
	for _, e := range raw.Energies {
		energies = append(energies, energyFacetItem{Energy: e.Energy, Count: e.Count})
	}
	return tagFacetsData{
		Tags:              tags,
		Energies:          energies,
		InstrumentalCount: raw.InstrumentalCount,
		VocalCount:        raw.VocalCount,
		TaggedCount:       raw.TaggedCount,
		TotalCount:        raw.TotalCount,
	}
}

func trackTagsFromStore(songID string, entry store.TrackTags, found bool) trackTagsDetail {
	if !found {
		return trackTagsDetail{
			SongID: songID,
			Found:  false,
			Tags:   []string{},
		}
	}
	updated := ""
	if !entry.UpdatedAt.IsZero() {
		updated = entry.UpdatedAt.UTC().Format(time.RFC3339)
	}
	return trackTagsDetail{
		SongID:       entry.SongID,
		Found:        true,
		Tags:         cloneStringSlice(entry.Tags),
		Summary:      entry.Summary,
		Instrumental: cloneBoolPtr(entry.Instrumental),
		Energy:       entry.Energy,
		UpdatedAt:    updated,
	}
}

func semanticSearchHitFromStore(h store.SemanticSearchHit) semanticSearchHit {
	return semanticSearchHit{
		Song:          store.NormalizeSong(h.Song),
		Tags:          cloneStringSlice(h.Tags),
		Summary:       h.Summary,
		Instrumental:  cloneBoolPtr(h.Instrumental),
		Energy:        h.Energy,
		HasLyrics:     h.HasLyrics,
		MatchedFields: cloneStringSlice(h.MatchedFields),
		LyricSnippet:  h.LyricSnippet,
	}
}

func cloneStringSlice(src []string) []string {
	if len(src) == 0 {
		return []string{}
	}
	return slices.Clone(src)
}

func cloneBoolPtr(v *bool) *bool {
	if v == nil {
		return nil
	}
	b := *v
	return &b
}
