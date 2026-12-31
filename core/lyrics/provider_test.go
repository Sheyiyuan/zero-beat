package lyrics

import (
	"context"
	"slices"
	"testing"
)

type testProvider struct{ info ProviderInfo }

func (p testProvider) Info() ProviderInfo { return p.info }
func (testProvider) Search(context.Context, string) ([]Candidate, error) {
	return nil, nil
}
func (testProvider) Fetch(context.Context, Candidate) (FetchResult, error) {
	return FetchResult{}, nil
}

func TestRegistryOrderAndSnapshots(t *testing.T) {
	a := testProvider{ProviderInfo{ID: "alpha", SupportsSearch: true}}
	b := testProvider{ProviderInfo{ID: "beta"}}
	r := NewRegistry(nil, a, b, testProvider{})
	replacement := testProvider{ProviderInfo{ID: "alpha", Name: "A", SupportsSearch: true}}
	r.Register(replacement)
	if got := r.Get("ALPHA"); got != replacement || r.Get("missing") != nil {
		t.Fatalf("按 ID 取回提供方失败: %+v", got)
	}
	if got := r.Searchable(); !slices.Equal(got, []Provider{replacement}) {
		t.Fatalf("可搜索来源不符: %+v", got)
	}
	r.All()[0] = nil
	if got := r.Infos(); !slices.Equal(got, []ProviderInfo{replacement.info, b.info}) {
		t.Fatalf("顺序或快照不符: %+v", got)
	}
}
