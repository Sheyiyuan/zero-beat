package plugin

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

type PluginLyricProvider struct{ pool *vmPool }

var _ lyrics.Provider = (*PluginLyricProvider)(nil)

func (p *PluginLyricProvider) Info() lyrics.ProviderInfo {
	m := p.pool.manifest
	return lyrics.ProviderInfo{ID: m.ID, Name: m.Name, Mark: m.Mark, Kind: "plugin", SupportsSearch: p.pool.exports["searchLyrics"]}
}

func (p *PluginLyricProvider) Search(ctx context.Context, query string) ([]lyrics.Candidate, error) {
	items, err := invoke[[]lyrics.Candidate](ctx, p.pool, "searchLyrics", query)
	if err != nil {
		return nil, err
	}
	info := p.Info()
	for i := range items {
		items[i].ProviderID = info.ID
		items[i].Kind = info.Kind
		if items[i].Mark == "" {
			items[i].Mark = info.Mark
		}
	}
	return items, nil
}

func (p *PluginLyricProvider) Fetch(ctx context.Context, cand lyrics.Candidate) (lyrics.FetchResult, error) {
	return p.pool.fetchLyrics(ctx, "fetchLyrics", candidateArg(cand), cmp.Or(p.pool.manifest.LyricName, p.pool.manifest.Name))
}

type lyricPayload struct {
	Format      string `json:"format"`
	Raw         string `json:"raw"`
	Translation string `json:"translation_raw"`
	Label       string `json:"label"`
	Lines       []struct {
		StartMS     int           `json:"start_ms"`
		EndMS       int64         `json:"end_ms"`
		Text        string        `json:"text"`
		Translation string        `json:"translation"`
		Words       []lyrics.Word `json:"words"`
	} `json:"lines"`
}

func (p *vmPool) fetchLyrics(ctx context.Context, name string, arg any, label string) (lyrics.FetchResult, error) {
	data, err := invoke[lyricPayload](ctx, p, name, arg)
	if err != nil {
		return lyrics.FetchResult{}, err
	}
	lines, err := data.parse()
	if err != nil {
		return lyrics.FetchResult{}, err
	}
	return lyrics.FetchResult{Lines: lines, SourceLabel: cmp.Or(data.Label, label), WordSynced: lyrics.HasWords(lines)}, nil
}

func (data lyricPayload) parse() ([]lyrics.Line, error) {
	var lines []lyrics.Line
	switch {
	case data.Lines != nil:
		for _, l := range data.Lines {
			lines = append(lines, lyrics.Line(l))
		}
	case data.Format == "lrc" || data.Format == "":
		lines = lyrics.Parse(data.Raw, data.Raw)
	case data.Format == "plain":
		lines = lyrics.Parse("", data.Raw)
	case data.Format == "yrc":
		lines = lyrics.ParseYRC(data.Raw)
	case data.Format == "bili_json":
		var doc struct {
			Body []struct {
				From, To float64
				Content  string
			}
		}
		if err := json.Unmarshal([]byte(data.Raw), &doc); err != nil {
			return nil, fmt.Errorf("invalid subtitles: %w", err)
		}
		for _, row := range doc.Body {
			if text := strings.TrimSpace(row.Content); text != "" {
				lines = append(lines, lyrics.Line{StartMS: int(math.Round(row.From * 1000)), EndMS: int64(math.Round(row.To * 1000)), Text: text})
			}
		}
	default:
		return nil, fmt.Errorf("unsupported lyric format %q", data.Format)
	}
	slices.SortStableFunc(lines, func(a, b lyrics.Line) int { return cmp.Compare(a.StartMS, b.StartMS) })
	if data.Translation != "" {
		translated := lyrics.ParseLRC(data.Translation)
		if len(translated) == 0 && data.Format == "yrc" {
			translated = lyrics.ParseYRC(data.Translation)
		}
		if data.Format == "plain" && len(translated) == 0 {
			for i, l := range lyrics.Parse("", data.Translation) {
				if i < len(lines) {
					lines[i].Translation = l.Text
				}
			}
		} else {
			mergeTranslations(lines, translated, data.Format == "yrc")
		}
	}
	return lines, nil
}

// YRC and its translated LRC can be offset by a few hundred milliseconds.
// Reserve exact matches before pairing nearby timestamps.
func mergeTranslations(lines, translated []lyrics.Line, yrc bool) {
	byTime := make(map[int]string, len(translated))
	for _, t := range translated {
		byTime[t.StartMS] = t.Text
	}
	for i, l := range lines {
		if text := byTime[l.StartMS]; text != "" {
			lines[i].Translation = text
		}
	}
	if !yrc {
		return
	}
	for _, l := range lines {
		delete(byTime, l.StartMS)
	}
	for i, l := range lines {
		if l.Translation != "" {
			continue
		}
		j, _ := slices.BinarySearchFunc(translated, l.StartMS, func(t lyrics.Line, start int) int { return cmp.Compare(t.StartMS, start) })
		best, delta := 0, 301
		for _, step := range []int{-1, 1} {
			k := j
			if step < 0 {
				k--
			}
			for ; k >= 0 && k < len(translated); k += step {
				ts := translated[k].StartMS
				d := max(ts, l.StartMS) - min(ts, l.StartMS)
				if d >= delta {
					break
				}
				if byTime[ts] != "" {
					best, delta = ts, d
					break
				}
			}
		}
		if delta <= 300 {
			lines[i].Translation = byTime[best]
			delete(byTime, best)
		}
	}
}
