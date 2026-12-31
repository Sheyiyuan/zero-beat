package source

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

type pluginBrowser struct{ stub }

func (pluginBrowser) BrowseRoots() []BrowseEntry                                { return nil }
func (pluginBrowser) TrackProfiles(context.Context, Ref) ([]BrowseEntry, error) { return nil, nil }
func (pluginBrowser) Browse(context.Context, BrowseRef, int) (BrowsePage, error) {
	return BrowsePage{}, nil
}

func TestRegistryGenericBrowser(t *testing.T) {
	src := pluginBrowser{stub{id: "plugin", name: "New Source", mark: "N", aliases: []string{"new"}}}
	r := NewRegistry(src, stub{id: "plain"})
	m := r.Manifest("plugin")
	if m.ID != src.ID() || m.Name != src.Name() || m.Mark != src.Mark() || m.Caps != src.Caps() ||
		!slices.Equal(m.CapNames, []string{"search"}) || !slices.Equal(m.Aliases, src.Aliases()) ||
		m.LoginAppName != "New Source App" || m.LyricName != "New Source歌词" {
		t.Fatalf("default manifest: %+v", m)
	}
	for _, ref := range []BrowseRef{{"plugin", "custom", "one:two"}, {"plugin", "home", ""}} {
		if err := r.ValidateBrowseRef(ref); err != nil {
			t.Fatal(err)
		}
		if got, err := r.ParseBrowseTarget(ref.String()); err != nil || got != ref {
			t.Fatalf("parse(%q): %+v, %v", ref, got, err)
		}
	}
	for _, input := range []string{"plugin::id", "plugin:   :id", "plain:home", "missing:list:123"} {
		if _, err := r.ParseBrowseTarget(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	if !r.CanImportBrowseRef(BrowseRef{"plugin", BrowsePlaylist, "x"}) || r.CanImportBrowseRef(BrowseRef{"plugin", "home", ""}) {
		t.Fatal("generic import policy")
	}
	for _, reg := range []*Registry{r, nil} {
		if got, err := reg.ParseBrowseTarget("https://music.163.com/#/artist?id=1"); err != nil || got != (BrowseRef{NetEase, BrowseArtist, "1"}) {
			t.Fatalf("compatibility parse: %+v, %v", got, err)
		}
	}
}

type customPlugin struct{ pluginBrowser }

func (p customPlugin) Manifest() SourceManifest {
	return SourceManifest{Aliases: []string{"custom-alias"}, NonWritableRemotePrefixes: []string{"locked:"}, CoverHeaders: map[string]string{"Referer": "https://custom.example/"}}
}
func (p customPlugin) ValidateBrowseRef(ref BrowseRef) error {
	if ref.Kind != "feed" || ref.ID == "" {
		return fmt.Errorf("bad feed")
	}
	return nil
}
func (p customPlugin) CanImportBrowseRef(ref BrowseRef) bool {
	return p.ValidateBrowseRef(ref) == nil && ref.ID == "public"
}
func (p customPlugin) ParseBrowseTarget(s string) (BrowseRef, bool, error) {
	if s == "https://custom.example/public" {
		return BrowseRef{p.ID(), "feed", "public"}, true, nil
	}
	return BrowseRef{}, false, nil
}
func (p customPlugin) TrackKind(ref Ref) TrackKind {
	if ref.ExternalID == "spoken" {
		return TrackKindEpisode
	}
	return TrackKindMusic
}

func TestRegistryPluginDelegation(t *testing.T) {
	p := customPlugin{pluginBrowser{stub{id: "custom"}}}
	r := NewRegistry(p)
	for _, input := range []string{"custom:feed:public", "https://custom.example/public"} {
		ref, err := r.ParseBrowseTarget(input)
		if err != nil || ref != (BrowseRef{"custom", "feed", "public"}) || !r.CanImportBrowseRef(ref) {
			t.Fatalf("%s: %+v, %v", input, ref, err)
		}
	}
	if _, err := r.ParseBrowseTarget("custom:playlist:1"); err == nil || r.CanImportBrowseRef(BrowseRef{"custom", "feed", "private"}) {
		t.Fatal("custom validation bypassed")
	}
	if r.GetByName("custom-alias") == nil || !r.IsNonWritableRemoteID("custom", "locked:1") || r.CoverHeaders("custom", "")["Referer"] != "https://custom.example/" {
		t.Fatal("custom manifest ignored")
	}
	ep := Ref{Source: p.ID(), ExternalID: "spoken"}
	music := Ref{Source: p.ID(), ExternalID: "program:42"}
	if !r.IsEpisode(ep) || r.CanWriteTrack(ep) || r.IsEpisode(music) || !r.CanWriteTrack(music) {
		t.Fatal("track policy must use the correct source")
	}
}

type partialManifestPlugin struct {
	stub
	headers map[string]string
}

func (*partialManifestPlugin) Caps() Capability { return CapMultiPart | CapOfficialLyrics }
func (*partialManifestPlugin) Manifest() SourceManifest {
	return SourceManifest{Brand: BrandMeta{BadgeText: "P"}}
}
func (*partialManifestPlugin) PersonalFM(context.Context) ([]Track, error) { return nil, nil }
func (p *partialManifestPlugin) CoverHeaders() map[string]string           { return p.headers }

func TestPartialManifestAndRuntimeHeaders(t *testing.T) {
	p := &partialManifestPlugin{stub: stub{id: "partial", aliases: []string{"alias"}}, headers: map[string]string{"Cookie": "private"}}
	r := NewRegistry(p)
	m := r.Manifest(p.ID())
	if m.ID != p.ID() || !m.SupportsFM || !m.SupportsMultiPart || !m.SupportsOfficialLyrics ||
		m.Brand.BadgeText != "P" || r.GetByName("alias") != p {
		t.Fatalf("declarative metadata lost defaults: %+v", m)
	}
	const cover = "https://img.example/cover"
	if len(m.CoverHeaders) != 0 || r.CoverHeaders(p.ID(), cover)["Cookie"] != "private" {
		t.Fatal("runtime headers must be kept separate from public metadata")
	}
	p.headers = nil
	if len(r.CoverHeaders(p.ID(), cover)) != 0 || len(r.CoverHeaders("", "https://hdslb.com.example/")) != 0 {
		t.Fatal("unexpected fallback headers")
	}
}
