package daemon

import (
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/netease"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
)

func TestSourceManifestAndTrackLinkRPC(t *testing.T) {
	reg := source.NewRegistry(bilibili.New(bili.New()), netease.New())
	_, dir, _ := startTestDaemon(t, Options{Sources: reg})
	raw := callJSONRPC(t, dir, "auth.sources", nil)
	var result struct {
		Sources []struct {
			ID        string                 `json:"id"`
			Caps      []string               `json:"caps"`
			Mask      uint32                 `json:"caps_mask"`
			Brand     source.BrandMeta       `json:"brand"`
			WebLogin  *source.WebLoginPolicy `json:"web_login"`
			Prefixes  []string               `json:"non_writable_remote_prefixes"`
			Hints     []string               `json:"url_hints"`
			MultiPart bool                   `json:"supports_multi_part"`
			FM        bool                   `json:"supports_fm"`
			Like      bool                   `json:"supports_like"`
			Trash     bool                   `json:"supports_fm_trash"`
			Manage    bool                   `json:"supports_playlist_manage"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Sources) != 2 {
		t.Fatalf("auth.sources: %s, %v", raw, err)
	}
	b, n := result.Sources[0], result.Sources[1]
	if b.ID != "bilibili" || b.Brand.AccentHex != "#FB7299" || !b.MultiPart || b.WebLogin == nil || b.WebLogin.RequiredCookie != "SESSDATA" ||
		!slices.Contains(b.Caps, "multi_part") || !source.Capability(b.Mask).Has(source.CapMultiPart) ||
		!slices.Contains(b.Prefixes, "series:") || !slices.Contains(b.Hints, "b23.tv") ||
		n.ID != "netease" || !n.FM || !n.Like || !n.Trash || !n.Manage || n.MultiPart {
		t.Fatalf("unexpected source metadata: %s", raw)
	}
	raw = callJSONRPC(t, dir, "source.open_link", map[string]any{
		"track_ref": map[string]any{"source": "bilibili", "external_id": "BV17x411w7KC", "page": 2}, "position_sec": 12,
	})
	var link source.ExternalLink
	if err := json.Unmarshal(raw, &link); err != nil || link.WebURL != "https://www.bilibili.com/video/BV17x411w7KC?p=2&t=12" ||
		link.AppURL != "bilibili://video/BV17x411w7KC?page=2&start_progress=12000" {
		t.Fatalf("source.open_link: %s, %v", raw, err)
	}
}

type feedPlugin struct{ phase2ASource }

func (p *feedPlugin) ValidateBrowseRef(ref source.BrowseRef) error {
	if ref.Kind != "feed" || ref.ID == "" {
		return errors.New("invalid feed")
	}
	return nil
}
func (p *feedPlugin) CanImportBrowseRef(ref source.BrowseRef) bool {
	return p.ValidateBrowseRef(ref) == nil && ref.ID == "a:b"
}
func (p *feedPlugin) ParseBrowseTarget(input string) (source.BrowseRef, bool, error) {
	if input == "https://feed.example/a/b" {
		return source.BrowseRef{Source: p.ID(), Kind: "feed", ID: "a:b"}, true, nil
	}
	return source.BrowseRef{}, false, nil
}

func TestPluginBrowseRPCAndImport(t *testing.T) {
	ref := source.BrowseRef{Source: "custom", Kind: "feed", ID: "a:b"}
	src := &feedPlugin{phase2ASource{
		fakeSource: fakeSource{id: ref.Source}, caps: source.CapBrowse,
		pages: map[source.BrowseRef]source.BrowsePage{ref: {
			Title: "Podcast", Entries: []source.BrowseEntry{{Track: &source.Track{Source: ref.Source, ExternalID: "spoken", Title: "Talk"}}},
		}},
	}}
	d := newTestDaemon(t, src)
	params := map[string]any{"text": "https://feed.example/a/b"}
	parsed := invokeDirect(t, d, "browse.parse", params)
	if parsed.Error != nil || *parsed.Result.(map[string]any)["ref"].(*contentBrowseRef) != *publicBrowseRef(ref) {
		t.Fatalf("parse: %+v", parsed)
	}
	link := invokeDirect(t, d, "source.open_link", params)
	if link.Error != nil || link.Result.(map[string]any)["kind"] != "browse" {
		t.Fatalf("open: %+v", link)
	}
	page := invokeDirect(t, d, "browse.page", map[string]any{"browse_ref": publicBrowseRef(ref)})
	if page.Error != nil || page.Result.(map[string]any)["importable"] != true {
		t.Fatalf("page: %+v", page)
	}
	imported := invokeDirect(t, d, "library.import_browse", map[string]any{"browse_ref": publicBrowseRef(ref)})
	if imported.Error != nil {
		t.Fatal(imported.Error)
	}
	pl := imported.Result.(rpcLibraryPlaylist)
	if pl.Count != 1 || pl.RemoteID != "browse:feed:a:b" {
		t.Fatalf("import: %+v", pl)
	}
	ref.ID = "private"
	bad := invokeDirect(t, d, "library.import_browse", map[string]any{"browse_ref": publicBrowseRef(ref)})
	if bad.Error == nil || bad.Error.Code != -32602 {
		t.Fatalf("expected invalid params: %+v", bad)
	}
}

type multiPartParser struct{ phase2ASource }

func (s *multiPartParser) ParseTarget(input string, _ int) (source.Ref, bool, error) {
	return source.Ref{Source: s.ID(), ExternalID: input}, true, nil
}

func TestMissingMultiPartSourceMustBeUnambiguous(t *testing.T) {
	plugin := func(id source.ID) *multiPartParser {
		return &multiPartParser{phase2ASource{fakeSource: fakeSource{id: id}, caps: source.CapMultiPart}}
	}
	d := newTestDaemon(t, plugin("first"), plugin("second"))
	params := rpcPlaylistManageParams{ExternalID: "shared"}
	if id, _ := params.videoRef(d.session.Service()); id != "" {
		t.Fatalf("ambiguous ID inferred as %q", id)
	}
	params.Source = "second"
	if id, ext := params.videoRef(d.session.Service()); id != "second" || ext != "shared" {
		t.Fatalf("explicit target lost: %q %q", id, ext)
	}
}

func TestGenericBrowserDailyImport(t *testing.T) {
	ref := source.BrowseRef{Source: "feed", Kind: source.BrowseDaily}
	d := newTestDaemon(t, &phase2ASource{
		fakeSource: fakeSource{id: ref.Source}, caps: source.CapBrowse,
		pages: map[source.BrowseRef]source.BrowsePage{ref: {
			Entries: []source.BrowseEntry{{Track: &source.Track{Source: ref.Source, ExternalID: "song"}}},
		}},
	})
	out := invokeDirect(t, d, "library.import_browse", map[string]any{"browse_ref": publicBrowseRef(ref)})
	if out.Error != nil || out.Result.(rpcLibraryPlaylist).Count != 1 {
		t.Fatalf("daily import: %+v", out)
	}
}
