package lrclib

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
)

const ProviderID = "lrclib"

type provider struct {
	client *Client
}

// NewProvider 复用客户端的请求池和配置，提供独立的歌词检索与取回能力。
func NewProvider(client *Client) lyrics.Provider {
	if client == nil {
		client = New()
	}
	return &provider{client: client}
}

func (*provider) Info() lyrics.ProviderInfo {
	return lyrics.ProviderInfo{
		ID: ProviderID, Name: "LRCLIB", Mark: ProviderID, Kind: "lrclib", SupportsSearch: true,
	}
}

func (p *provider) Search(ctx context.Context, query string) ([]lyrics.Candidate, error) {
	results, err := p.client.Search(ctx, query)
	if err != nil {
		return nil, err
	}
	info := p.Info()
	out := make([]lyrics.Candidate, 0, len(results))
	for _, r := range results {
		out = append(out, lyrics.Candidate{
			ProviderID: info.ID,
			Kind:       info.Kind,
			Mark:       info.Mark,
			LRCLIBID:   r.ID,
			Title:      r.TrackName,
			Artist:     r.ArtistName,
			Duration:   int(r.Duration / time.Second),
			HasSynced:  strings.TrimSpace(r.SyncedLyrics) != "",
			Known:      true,
		})
	}
	return out, nil
}

func (p *provider) Fetch(ctx context.Context, cand lyrics.Candidate) (lyrics.FetchResult, error) {
	r, err := p.client.GetByID(ctx, cand.LRCLIBID)
	if err != nil {
		return lyrics.FetchResult{}, err
	}
	return lyrics.FetchResult{
		Lines:       lyrics.Parse(r.SyncedLyrics, r.PlainLyrics),
		SourceLabel: p.Info().Name,
	}, nil
}

// GetByID 用于精确取回已选定的记录，记录被删除时返回绑定失效的原因。
func (c *Client) GetByID(ctx context.Context, id int64) (Result, error) {
	r, ok, err := c.Get(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, errors.New("LRCLIB 记录不存在")
	}
	return r, nil
}
