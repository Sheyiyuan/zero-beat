package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

const (
	defaultMobileTagFacetsLimit      = 100
	maxMobileTagFacetsLimit          = 500
	defaultMobileSemanticSearchLimit = 50
	maxMobileSemanticSearchLimit     = 200
)

type wireTrackTagsInfo struct {
	SongID       string   `json:"song_id"`
	Found        bool     `json:"found"`
	Tags         []string `json:"tags"`
	Summary      string   `json:"summary"`
	Instrumental *bool    `json:"instrumental"`
	Energy       string   `json:"energy"`
	UpdatedAt    string   `json:"updated_at"`
}

type wireTagFacet struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type wireEnergyFacet struct {
	Energy string `json:"energy"`
	Count  int    `json:"count"`
}

type wireTagFacetsResult struct {
	Tags              []wireTagFacet    `json:"tags"`
	Energies          []wireEnergyFacet `json:"energies"`
	InstrumentalCount int               `json:"instrumental_count"`
	VocalCount        int               `json:"vocal_count"`
	TaggedCount       int               `json:"tagged_count"`
	TotalCount        int               `json:"total_count"`
}

type wireSemanticSearchHit struct {
	Song          wire.Song `json:"song"`
	Tags          []string  `json:"tags"`
	Summary       string    `json:"summary"`
	Instrumental  *bool     `json:"instrumental"`
	Energy        string    `json:"energy"`
	HasLyrics     bool      `json:"has_lyrics"`
	MatchedFields []string  `json:"matched_fields"`
	LyricSnippet  string    `json:"lyric_snippet"`
}

type wireSemanticSearchResult struct {
	Items  []wireSemanticSearchHit `json:"items"`
	Offset int                     `json:"offset"`
	Limit  int                     `json:"limit"`
	Total  int                     `json:"total"`
}

func (c *clientConn) handleTags(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	owner, ok := c.srv.sess.(featureSession)
	if !ok {
		return nil, errMethod
	}
	f := owner.Features()

	result, err := func() (any, error) {
		switch method {
		case MethodTagsList:
			var p struct {
				PlaylistID string `json:"playlist_id"`
				Limit      int    `json:"limit"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			if p.Limit < 0 {
				return nil, errParams
			}
			limit := clampMobileLimit(p.Limit, defaultMobileTagFacetsLimit, maxMobileTagFacetsLimit)
			facets, err := f.ListTagFacets(ctx, strings.TrimSpace(p.PlaylistID), limit)
			if err != nil {
				return nil, err
			}
			return projectMobileTagFacets(facets), nil

		case MethodTagsGet:
			var p struct {
				SongID string `json:"song_id"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			songID := strings.TrimSpace(p.SongID)
			if songID == "" {
				cur := c.srv.sess.Snapshot().Player.Current
				if cur == nil {
					return nil, errors.New("当前没有播放曲目，请提供 song_id")
				}
				songID = store.NormalizeSong(*cur).ID
			}
			entry, found, err := f.GetTrackTags(ctx, songID)
			if err != nil {
				return nil, err
			}
			if !found {
				return wireTrackTagsInfo{
					SongID: songID,
					Found:  false,
					Tags:   []string{},
				}, nil
			}
			tags := entry.Tags
			if tags == nil {
				tags = []string{}
			}
			return wireTrackTagsInfo{
				SongID:       entry.SongID,
				Found:        true,
				Tags:         tags,
				Summary:      entry.Summary,
				Instrumental: entry.Instrumental,
				Energy:       entry.Energy,
				UpdatedAt:    formatMobileTagTime(entry.UpdatedAt),
			}, nil

		case MethodSearchSemantic:
			var p struct {
				Query        string   `json:"query"`
				Tags         []string `json:"tags"`
				MatchAnyTag  bool     `json:"match_any_tag"`
				Instrumental *bool    `json:"instrumental"`
				Energy       string   `json:"energy"`
				PlaylistID   string   `json:"playlist_id"`
				Source       string   `json:"source"`
				HasLyrics    *bool    `json:"has_lyrics"`
				Limit        int      `json:"limit"`
				Offset       int      `json:"offset"`
			}
			if err := decodeParams(raw, &p); err != nil {
				return nil, errParams
			}
			if p.Limit < 0 || p.Offset < 0 {
				return nil, errParams
			}
			limit := clampMobileLimit(p.Limit, defaultMobileSemanticSearchLimit, maxMobileSemanticSearchLimit)
			hits, total, err := f.SearchTracksSemantic(ctx, store.SemanticSearchFilter{
				Query:        p.Query,
				Tags:         p.Tags,
				MatchAnyTag:  p.MatchAnyTag,
				Instrumental: p.Instrumental,
				Energy:       p.Energy,
				PlaylistID:   p.PlaylistID,
				Source:       p.Source,
				HasLyrics:    p.HasLyrics,
				Limit:        limit,
				Offset:       p.Offset,
			})
			if err != nil {
				return nil, err
			}
			items := make([]wireSemanticSearchHit, 0, len(hits))
			for _, hit := range hits {
				items = append(items, projectMobileSemanticHit(hit))
			}
			view := wireSemanticSearchResult{
				Items:  items,
				Offset: p.Offset,
				Limit:  limit,
				Total:  total,
			}
			if _, err := wire.Marshal(view); err != nil {
				return nil, err
			}
			return view, nil

		default:
			return nil, errMethod
		}
	}()
	if err != nil && err != errMethod && err != errParams {
		return nil, featureError{err}
	}
	return result, err
}

func projectMobileTagFacets(facets store.TagFacets) wireTagFacetsResult {
	tags := make([]wireTagFacet, 0, len(facets.Tags))
	for _, t := range facets.Tags {
		tags = append(tags, wireTagFacet{Tag: t.Tag, Count: t.Count})
	}
	energies := make([]wireEnergyFacet, 0, len(facets.Energies))
	for _, e := range facets.Energies {
		energies = append(energies, wireEnergyFacet{Energy: e.Energy, Count: e.Count})
	}
	return wireTagFacetsResult{
		Tags:              tags,
		Energies:          energies,
		InstrumentalCount: facets.InstrumentalCount,
		VocalCount:        facets.VocalCount,
		TaggedCount:       facets.TaggedCount,
		TotalCount:        facets.TotalCount,
	}
}

func projectMobileSemanticHit(hit store.SemanticSearchHit) wireSemanticSearchHit {
	tags := hit.Tags
	if tags == nil {
		tags = []string{}
	}
	matchedFields := hit.MatchedFields
	if matchedFields == nil {
		matchedFields = []string{}
	}
	return wireSemanticSearchHit{
		Song:          wire.FromSong(hit.Song),
		Tags:          tags,
		Summary:       hit.Summary,
		Instrumental:  hit.Instrumental,
		Energy:        hit.Energy,
		HasLyrics:     hit.HasLyrics,
		MatchedFields: matchedFields,
		LyricSnippet:  hit.LyricSnippet,
	}
}

func formatMobileTagTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}
