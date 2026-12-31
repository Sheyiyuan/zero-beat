package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const radioJS = `
const base = %q, version = "v1";
module.exports = {
  manifest: {id:"radio", name:"Test Radio", version, capabilities:["search","browse"],
    network:{allowed_hosts:["127.0.0.1"]}},
  search(q, page) {
    const hit = host.http.request({url:base+"/search?q="+host.util.urlEncode(q)});
    return {page, pages:3, candidates:[{track:{external_id:"42", extra:{variant:"live"}, title:version+" "+hit.body}}]};
  },
  resolve(ref) { if (ref.extra.variant !== "live") throw Error("variant lost"); return {track:ref, stream:{url:base+"/audio/"+ref.external_id}}; },
  browseRoots() { return [{title:"Top", ref:{kind:"chart", id:"hits"}}]; },
  validateBrowseRef(ref) { return ref.kind==="chart" && ref.id==="hits"; },
  browse(ref, page) {
    return {title:ref.id, page, entries:[{track:{external_id:"42",title:"Hit "+page}}]};
  },
  openTrackLink(ref, sec) { return {web_url:base+"/play/"+ref.external_id+"?t="+sec}; }
};
`

const verseJS = `
exports.manifest = {id:"verse",kind:"lyrics",name:"Verse",version:"1"};
exports.searchLyrics = q => [{external_id:"lyric-7",title:"Verse "+q,has_synced:true}];
exports.fetchLyrics = c => ({format:"lrc",raw:"[00:01.20]Line "+c.external_id,label:"Verse"});
`

func TestDaemonJSPlugins(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/search" {
			t.Errorf("unexpected plugin URL: %s", r.URL)
		}
		fmt.Fprint(w, "result "+r.URL.Query().Get("q"))
	}))
	defer server.Close()
	engine := newFakeEngine()
	d, dir, _ := startTestDaemon(t, Options{
		Sources: source.NewRegistry(), Engine: engine,
		PluginOptions: &plugin.ManagerOptions{AllowLoopbackForTest: true},
	})
	call := func(method string, params, result any) {
		t.Helper()
		raw := callJSONRPC(t, dir, method, params)
		if err := json.Unmarshal(raw, result); err != nil {
			t.Fatalf("%s: %s: %v", method, raw, err)
		}
	}
	list := func() []plugin.PluginStatus {
		t.Helper()
		var result struct{ Plugins []plugin.PluginStatus }
		call("plugins.list", nil, &result)
		if result.Plugins == nil {
			t.Fatal("plugins.list must return an array")
		}
		return result.Plugins
	}
	checkSources := func(enabled bool) {
		t.Helper()
		var result struct{ Sources []rpcAuthSourceInfo }
		call("auth.sources", nil, &result)
		if !enabled && len(result.Sources) == 0 {
			return
		}
		if !enabled || len(result.Sources) != 1 || result.Sources[0].ID != "radio" ||
			result.Sources[0].Name != "Test Radio" || !slices.Contains(result.Sources[0].Caps, "search") {
			t.Fatalf("radio enabled=%t, sources: %+v", enabled, result.Sources)
		}
	}
	checkLyrics := func(enabled bool) {
		t.Helper()
		var result struct{ Providers []rpcLyricProviderInfo }
		call("lyrics.providers", nil, &result)
		found := slices.ContainsFunc(result.Providers, func(p rpcLyricProviderInfo) bool {
			return p.ID == "verse" && p.Name == "Verse" && p.SupportsSearch
		})
		if found != enabled {
			t.Fatalf("verse enabled=%t, providers: %+v", enabled, result.Providers)
		}
	}

	code := fmt.Sprintf(radioJS, server.URL)
	before, _ := d.Events().Read("")
	var radio plugin.PluginStatus
	call("plugins.install", map[string]any{"filename": "fm.js", "code": code, "source_url": server.URL}, &radio)
	if radio.ID != "radio" || radio.Kind != "source" || !radio.Enabled || radio.SourceURL != server.URL || radio.Version != "v1" {
		t.Fatalf("installed radio: %+v", radio)
	}
	waitForEventType(t, d.Events(), before.Cursor, control.EventAuthChanged)
	checkSources(true)
	search := func(version string) rpcLibrarySong {
		t.Helper()
		var result struct {
			Pages      int
			Candidates []struct{ Track rpcLibraryTrack }
		}
		call("search.query", map[string]any{"source": "radio", "query": "rock & pop"}, &result)
		if result.Pages != 3 || len(result.Candidates) != 1 {
			t.Fatalf("search: %+v", result)
		}
		hit := result.Candidates[0].Track
		if hit.Title != version+" result rock & pop" || hit.TrackRef.Source != "radio" || hit.TrackRef.ExternalID != "42" || hit.TrackRef.Extra["variant"] != "live" {
			t.Fatalf("search hit: %+v", hit)
		}
		return hit.TrackRef
	}
	ref := search("v1")
	var roots struct{ Entries []contentBrowseEntry }
	call("browse.roots", map[string]any{"source": "radio"}, &roots)
	if len(roots.Entries) != 1 || roots.Entries[0].BrowseRef == nil || roots.Entries[0].BrowseRef.ID != "hits" {
		t.Fatalf("roots: %+v", roots)
	}
	var page struct {
		Title   string
		Entries []contentBrowseEntry
	}
	call("browse.page", map[string]any{"browse_ref": roots.Entries[0].BrowseRef, "page": 2}, &page)
	if page.Title != "hits" || len(page.Entries) != 1 || page.Entries[0].Track == nil ||
		page.Entries[0].Track.Title != "Hit 2" || page.Entries[0].Track.Source != "radio" {
		t.Fatalf("page: %+v", page)
	}
	var link source.ExternalLink
	call("source.open_link", map[string]any{"track_ref": ref, "position_sec": 12}, &link)
	if link.WebURL != server.URL+"/play/42?t=12" {
		t.Fatalf("link: %+v", link)
	}
	callJSONRPC(t, dir, "player.play", map[string]any{"track_ref": ref})
	waitUntil(t, 3*time.Second, "JS stream delivered to engine", func() bool {
		return engine.CurrentStream().URL == server.URL+"/audio/42"
	})

	path := filepath.Join(t.TempDir(), "verse.js")
	if err := os.WriteFile(path, []byte(verseJS), 0600); err != nil {
		t.Fatal(err)
	}
	before, _ = d.Events().Read("")
	var verse plugin.PluginStatus
	call("plugins.install", map[string]any{"path": path}, &verse)
	if verse.ID != "verse" || verse.Kind != "lyrics" || !verse.Enabled || len(list()) != 2 {
		t.Fatalf("installed verse: %+v", verse)
	}
	waitForEventType(t, d.Events(), before.Cursor, control.EventLyricsChanged)
	checkSources(true)
	checkLyrics(true)
	var lyrics struct{ Candidates []rpcLyricCandidate }
	call("lyrics.candidates", map[string]any{"track_ref": ref, "source": "verse", "query": "song"}, &lyrics)
	if len(lyrics.Candidates) != 1 || lyrics.Candidates[0].Title != "Verse song" || lyrics.Candidates[0].Source != "verse" {
		t.Fatalf("lyrics: %+v", lyrics)
	}
	var preview struct{ Lines []rpcLyricLine }
	call("lyrics.preview", map[string]any{"track_ref": ref, "candidate": lyrics.Candidates[0]}, &preview)
	if len(preview.Lines) != 1 || preview.Lines[0].Text != "Line lyric-7" || preview.Lines[0].StartMS != 1200 {
		t.Fatalf("preview: %+v", preview)
	}

	for _, enabled := range []bool{false, true} {
		for _, id := range []string{"radio", "verse"} {
			var status plugin.PluginStatus
			call("plugins.enable", map[string]any{"id": id, "enabled": enabled}, &status)
			if status.ID != id || status.Enabled != enabled {
				t.Fatalf("enable %s: %+v", id, status)
			}
		}
		checkSources(enabled)
		checkLyrics(enabled)
	}
	if err := os.WriteFile(radio.Path, []byte("broken !"), 0600); err != nil {
		t.Fatal(err)
	}
	if out := invokeDirect(t, d, "plugins.reload", map[string]any{"id": "radio"}); out.Error == nil || list()[0].Error == "" {
		t.Fatalf("broken reload: %+v", out)
	}
	search("v1")
	if err := os.WriteFile(radio.Path, []byte(strings.ReplaceAll(code, "v1", "v2")), 0600); err != nil {
		t.Fatal(err)
	}
	var updated plugin.PluginStatus
	call("plugins.reload", map[string]any{"id": "radio"}, &updated)
	if updated.Version != "v2" || updated.Error != "" || list()[0].Error != "" {
		t.Fatalf("reload: %+v", updated)
	}
	search("v2")
	for _, id := range []string{"radio", "verse"} {
		var removed struct {
			OK bool
			ID string
		}
		call("plugins.remove", map[string]any{"id": id}, &removed)
		if !removed.OK || removed.ID != id {
			t.Fatalf("remove %s: %+v", id, removed)
		}
	}
	checkSources(false)
	checkLyrics(false)
	if got := list(); len(got) != 0 {
		t.Fatalf("remaining plugins: %+v", got)
	}
}

func TestPluginRPCInvalidParams(t *testing.T) {
	d := newTestDaemon(t)
	if out := invokeDirect(t, d, "plugins.install", map[string]any{"filename": "../bad.js", "code": "broken"}); out.Error == nil || out.Error.Code != -32602 {
		t.Fatal(out)
	}
	empty := &Daemon{session: &session.Session{}}
	req := control.Invocation{Context: t.Context(), Method: "plugins.list", Reply: make(chan control.Outcome, 1)}
	empty.handlePluginsRPC(req)
	if out := <-req.Reply; out.Error == nil {
		t.Fatal(out)
	}
	for method, params := range map[string]any{
		"plugins.install": map[string]any{"filename": "empty.js", "code": " "},
		"plugins.enable":  map[string]any{"id": "radio"},
		"plugins.reload":  map[string]any{},
		"plugins.remove":  map[string]any{"id": " "},
	} {
		if out := invokeDirect(t, d, method, params); out.Error == nil || out.Error.Code != -32602 {
			t.Errorf("%s: %+v", method, out)
		}
	}
}

type changingAuthSource struct {
	*fakeRichSource
	replace func()
}

func (s *changingAuthSource) User() source.User {
	if s.replace != nil {
		fn := s.replace
		s.replace = nil
		fn()
	}
	return source.User{ID: string(s.ID()) + "-user", LoggedIn: true}
}
func (s *changingAuthSource) SupportsFeature(feature string) bool {
	return feature != source.FeatureTrackReader
}
func (s *changingAuthSource) Track(context.Context, source.Ref) (source.Track, error) {
	panic("called disabled reader")
}

func TestDaemonAuthPairsSnapshotDuringReplacement(t *testing.T) {
	for _, method := range []string{"auth.sources", "auth.accounts"} {
		first := &changingAuthSource{fakeRichSource: newFakeRichSource("first")}
		next := &changingAuthSource{fakeRichSource: newFakeRichSource("next")}
		d := newTestDaemon(t, first, next)
		reg := d.session.Service().Sources()
		first.replace = func() { reg.Unregister("first"); reg.Unregister("next"); reg.Register(newFakeRichSource("third")) }
		out := invokeDirect(t, d, method, nil)
		if out.Error != nil {
			t.Fatal(out.Error)
		}
		result := out.Result.(map[string]any)
		if method == "auth.accounts" {
			accounts := result["accounts"].([]rpcAuthAccount)
			if len(accounts) != 2 || accounts[0].Source != "first" || accounts[0].UserID != "first-user" || accounts[1].Source != "next" || accounts[1].UserID != "next-user" {
				t.Fatal(accounts)
			}
		} else {
			items := result["sources"].([]rpcAuthSourceInfo)
			if len(items) != 2 || items[0].ID != "first" || items[0].UserID != "first-user" || items[1].ID != "next" || items[1].UserID != "next-user" {
				t.Fatal(items)
			}
		}
		reg.Register(first)
		if song := d.enrichSongDetails(t.Context(), store.Song{Source: "first", RemoteID: "test"}); song.Title != "" {
			t.Fatal(song)
		}
	}
}
