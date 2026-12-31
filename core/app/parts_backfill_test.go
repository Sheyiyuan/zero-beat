package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type partsPlugin struct {
	baseFake
	calls *[]videoKey
}

func (*partsPlugin) BrowseRoots() []source.BrowseEntry { return nil }
func (*partsPlugin) TrackProfiles(context.Context, source.Ref) ([]source.BrowseEntry, error) {
	return nil, nil
}
func (p *partsPlugin) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	if ref.Source != p.ID() || ref.Kind != source.BrowseVideoParts || page != 1 || netguard.PriorityFromContext(ctx) != netguard.PriorityBackground {
		return source.BrowsePage{}, context.Canceled
	}
	*p.calls = append(*p.calls, videoKey{string(p.ID()), ref.ID})
	if ref.ID == "trip" {
		return source.BrowsePage{}, netguard.ErrBackgroundCircuitOpen
	}
	return source.BrowsePage{Entries: []source.BrowseEntry{
		{Track: &source.Track{Source: p.ID(), ExternalID: ref.ID, Page: 1}},
		{Track: &source.Track{Source: p.ID(), ExternalID: ref.ID, Page: 2}},
	}}, nil
}

func TestPartsBackfillByCapabilityAndSource(t *testing.T) {
	st := openTestStore(t)
	var calls []videoKey
	svc := New(source.NewRegistry(
		&partsPlugin{baseFake{id: "a", caps: source.CapMultiPart}, &calls},
		&partsPlugin{baseFake{id: "b", caps: source.CapMultiPart}, &calls},
		&partsPlugin{baseFake{id: "plain", caps: source.CapBrowse}, &calls},
		&baseFake{id: "no-browser", caps: source.CapMultiPart},
	), st, nil)
	defer svc.Close()
	for id, days := range map[string]int{"fresh": 6, "expired": 8} {
		if err := st.SaveVideoParts("a", id, []store.VideoPart{{Page: 1, FetchedAt: time.Now().AddDate(0, 0, -days).Unix()}}); err != nil {
			t.Fatal(err)
		}
	}
	songs := []store.Song{
		{Source: "plain", RemoteID: "ignored"},
		{Source: "no-browser", RemoteID: "ignored"},
		{Source: "a", RemoteID: "single", PartCount: 1},
		{Source: "a", RemoteID: "fresh"},
		{Source: "a", RemoteID: "shared", PartCount: 2},
		{Source: "b", RemoteID: "shared"},
		{Source: "a", RemoteID: "shared", Page: 2},
		{Source: "a", RemoteID: "expired"},
	}
	svc.SchedulePartsBackfill(songs)
	svc.backfill.wg.Wait()
	svc.SchedulePartsBackfill(songs)
	svc.backfill.wg.Wait()
	want := []videoKey{{"a", "shared"}, {"b", "shared"}, {"a", "expired"}}
	if !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
	for _, key := range want {
		parts, _, err := st.VideoParts(key.source, key.externalID)
		if err != nil || len(parts) != 2 {
			t.Fatalf("cache for %v: %+v, %v", key, parts, err)
		}
	}
	calls = nil
	svc.SchedulePartsBackfill([]store.Song{{Source: "a", RemoteID: "trip"}, {Source: "a", RemoteID: "drop"}, {Source: "b", RemoteID: "keep"}})
	svc.backfill.wg.Wait()
	if !slices.Equal(calls, []videoKey{{"a", "trip"}, {"b", "keep"}}) {
		t.Fatalf("circuit should only affect its own source: %v", calls)
	}
}
