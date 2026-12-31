package rpc

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

type samplePlugin struct {
	*manageTestSource
	cookies map[string]string
}

func (*samplePlugin) ID() source.ID { return "studio" }
func (*samplePlugin) Name() string  { return "Studio" }
func (*samplePlugin) Caps() source.Capability {
	return source.CapAccount | source.CapBrowse | source.CapSearch | source.CapOfficialLyrics | source.CapMultiPart
}
func (*samplePlugin) Manifest() source.SourceManifest {
	return source.SourceManifest{
		Brand:                     source.BrandMeta{IconKey: "studio", AccentHex: "#abcd12"},
		WebLogin:                  &source.WebLoginPolicy{RequiredCookie: "auth", AllowedCookies: []string{"auth", "device"}},
		CoverHeaders:              map[string]string{"Referer": "https://studio.invalid"},
		URLHints:                  []string{"studio.invalid"},
		NonWritableRemotePrefixes: []string{"feed:"},
	}
}
func (*samplePlugin) TrackKind(ref source.Ref) source.TrackKind {
	if ref.ExternalID == "talk" {
		return source.TrackKindEpisode
	}
	return source.TrackKindMusic
}
func (*samplePlugin) OpenTrackLink(ref source.Ref, seconds int) (source.ExternalLink, bool) {
	return source.ExternalLink{WebURL: fmt.Sprintf("https://studio.invalid/%s/%d?t=%d", ref.ExternalID, ref.Page, seconds), AppURL: "studio://listen/" + ref.ExternalID, Label: "Studio"}, true
}
func (*samplePlugin) ValidateBrowseRef(source.BrowseRef) error     { return nil }
func (*samplePlugin) CanImportBrowseRef(ref source.BrowseRef) bool { return ref.Kind == "studio-feed" }
func (s *samplePlugin) Session() map[string]string                 { return s.cookies }
func (s *samplePlugin) SetSession(cookies map[string]string)       { s.cookies = cookies }
func (s *samplePlugin) Account(context.Context) (source.User, error) {
	return source.User{LoggedIn: s.cookies["auth"] != ""}, nil
}

func TestPluginMobileRPC(t *testing.T) {
	plugin := &samplePlugin{manageTestSource: &manageTestSource{}}
	reg := source.NewRegistry(plugin, &manageTestSource{})
	s, err := session.Open(t.Context(), session.OpenOptions{DataDir: t.TempDir(), Sources: reg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	srv, err := Serve(s, NewRemoteEngine(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)
	c := dial(t, srv)
	accounts := object(t, object(t, c.hello(t)["result"])["account"])
	if len(accounts) != 1 || accounts["studio"] == nil {
		t.Fatalf("unexpected accounts: %v", accounts)
	}
	id := 1
	request := func(method string, params any) map[string]any {
		t.Helper()
		id += 2
		res := c.call(t, id, method, params)
		for res["method"] != nil {
			res = c.read(t)
		}
		if res["error"] != nil {
			t.Fatalf("%s: %v", method, res["error"])
		}
		return object(t, res["result"])
	}
	sources := request("auth.accounts", nil)["sources"].([]any)
	first := object(t, sources[0])
	if first["id"] != "studio" || first["supports_multi_part"] != true || object(t, first["web_login"])["required_cookie"] != "auth" ||
		object(t, first["brand"])["icon_key"] != "studio" || object(t, first["cover_headers"])["Referer"] != "https://studio.invalid" || object(t, sources[1])["web_login"] != nil {
		t.Fatal(sources)
	}
	providers := request("lyrics.providers", nil)["providers"].([]any)
	provider := object(t, providers[0])
	if provider["id"] != "studio" || provider["supports_search"] != true {
		t.Fatal(provider)
	}
	ref := wire.FromRef(source.Ref{Source: "studio", ExternalID: "talk", Page: 3})
	link := request("source.open_track_link", map[string]any{"track_ref": ref, "position_sec": 42})
	if link["web_url"] != "https://studio.invalid/talk/3?t=42" || link["app_url"] != "studio://listen/talk" || link["android_packages"] == nil {
		t.Fatal(link)
	}
	policies := request("source.track_policies", map[string]any{"track_refs": []wire.TrackRef{ref}})["policies"].([]any)
	policy := object(t, policies[0])
	if policy["can_open_link"] != true || policy["supports_feedback"] != false || policy["can_write"] != false || policy["supports_related"] != false {
		t.Fatal(policy)
	}
	page := request("browse.page", map[string]any{"browse_ref": wire.BrowseRef{Source: "studio", Kind: "studio-feed", ID: "feed"}})
	if page["importable"] != true {
		t.Fatal(page)
	}
	if src, _ := (manageParams{ExternalID: "BV123"}).videoRef(reg); src != "" {
		t.Fatal("ambiguous external id", src)
	}
	if src, _ := (manageParams{ExternalID: "clip"}).videoRef(source.NewRegistry(plugin)); src != "studio" {
		t.Fatal("unique multipart plugin", src)
	}
}

func TestManifestCookiePolicy(t *testing.T) {
	for _, policy := range []*source.WebLoginPolicy{nil, {}, {RequiredCookie: "auth"}, {AllowedCookies: []string{"auth"}}, {RequiredCookie: "auth", AllowedCookies: []string{"device"}}} {
		if _, err := sanitizeWebCookies(policy, map[string]string{"auth": "secret"}); err == nil || !strings.Contains(err.Error(), "这个来源不能在本机页面登录") {
			t.Fatalf("invalid policy: %v", err)
		}
	}
	plugin := &samplePlugin{manageTestSource: &manageTestSource{}}
	policy := source.NewRegistry(plugin).Manifest(plugin.ID()).WebLogin
	if _, err := commitWebAccount(t.Context(), plugin, policy, t.TempDir(), map[string]string{"auth": "value"}); err != nil || plugin.cookies["auth"] != "value" {
		t.Fatalf("session not retained: %v", err)
	}
}
