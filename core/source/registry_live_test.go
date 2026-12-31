package source

import (
	"context"
	"slices"
	"sync"
	"testing"
)

type hiddenFM struct{ stub }

func (hiddenFM) PersonalFM(context.Context) ([]Track, error) { return nil, nil }
func (hiddenFM) SupportsFeature(name string) bool            { return name != FeatureFMProvider }

func TestLiveRegistry(t *testing.T) {
	var r Registry
	a := stub{id: "a", name: "first", aliases: []string{"common"}}
	b := stub{id: "b", name: "second", aliases: []string{"old", "common", "a"}}
	r.Register(a)
	r.Register(b)
	r.Register(stub{id: "c"})
	if r.GetByName("a").ID() != "a" || r.GetByName("common").ID() != "b" {
		t.Fatal(r.Manifests())
	}
	b.name = "changed"
	b.aliases = []string{"new", "common"}
	r.Register(hiddenFM{b})
	if !slices.Equal(r.IDs(), []ID{"a", "b", "c"}) || r.GetByName("second") != nil || r.GetByName("old") != nil || r.GetByName("new").Name() != "changed" {
		t.Fatal(r.Manifests())
	}
	if fm, ok := AsFMProvider(r.Get("b")); ok || fm != nil || r.Manifest("b").SupportsFM {
		t.Fatal("ignored dynamic feature check")
	}
	if !r.Unregister("b") || r.Unregister("b") || r.Get("b") != nil || r.Manifest("b").ID != "" || r.GetByName("common").ID() != "a" || !slices.Equal(r.IDs(), []ID{"a", "c"}) {
		t.Fatal(r.Manifests())
	}
}

func TestConcurrentRegistry(t *testing.T) {
	r := NewRegistry(stub{id: "a"})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 200 {
				r.Register(stub{id: "b", name: "test", aliases: []string{"example"}})
				r.Unregister("b")
			}
		})
		wg.Go(func() {
			for range 200 {
				for _, m := range r.Manifests() {
					if m.ID == "" {
						t.Error("torn manifest snapshot")
					}
				}
				r.All()
				r.AccountIDs()
				r.AccountSources()
				r.IDs()
				r.GetByName("example")
				r.LyricName("b")
				r.LoginAppName("b")
				r.CoverHeaders("b", "")
				r.IsNonWritableRemoteID("b", "p")
				r.ParseTarget("123", 1)
			}
		})
	}
	wg.Wait()
}
