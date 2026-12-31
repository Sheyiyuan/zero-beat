package rpc

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/mobile/wire"
)

func TestJSPluginMobileLifecycle(t *testing.T) {
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Platform: "android", Sources: source.NewRegistry(),
	})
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
	hello := object(t, c.hello(t)["result"])
	if !slices.Contains(stringsOf(hello["capabilities"]), "plugins") || !SlowMethods("plugins.install") {
		t.Fatalf("plugins missing from feature methods: %v", hello)
	}

	bad := c.call(t, 3, "plugins.install", map[string]any{"filename": "../bad.js", "code": "broken"})
	if code := object(t, bad["error"])["code"]; code != float64(CodeInvalidParams) {
		t.Fatal(bad)
	}
	checkTime := func(status map[string]any) {
		t.Helper()
		value, _ := status["installed_at"].(string)
		if _, err := time.Parse("2006-01-02T15:04:05.000Z", value); err != nil {
			t.Fatal(status, err)
		}
	}
	id := 3
	request := func(method string, params any, mutation bool) map[string]any {
		t.Helper()
		id += 2
		c.write(t, map[string]any{"jsonrpc": Version, "id": id, "method": method, "params": params})
		var result map[string]any
		notified := false
		for result == nil || mutation && !notified {
			msg := c.read(t)
			if event := msg["method"]; event != nil {
				if event == "all.changed" {
					if !mutation || notified || len(object(t, msg["params"])) != 0 {
						t.Fatalf("unexpected notification for %s: %v", method, msg)
					}
					notified = true
				}
				continue
			}
			if msg["id"] != float64(id) || msg["error"] != nil {
				t.Fatalf("%s: %v", method, msg)
			}
			result = object(t, msg["result"])
		}
		switch method {
		case "plugins.install", "plugins.enable", "plugins.reload":
			checkTime(result)
		case "plugins.list":
			for _, item := range result["plugins"].([]any) {
				checkTime(object(t, item))
			}
		}
		return result
	}
	contains := func(method, key, id string) bool {
		t.Helper()
		items := request(method, nil, false)[key].([]any)
		return slices.ContainsFunc(items, func(item any) bool { return object(t, item)["id"] == id })
	}
	const audio = `exports.manifest={id:"radio",name:"Radio",version:"1",capabilities:["search"]};
	exports.search=q=>({candidates:[{track:{external_id:"a",title:q}}]});`
	const url = "https://example.org/radio.js"
	status := request("plugins.install", map[string]any{"filename": "radio.js", "code": audio, "source_url": url}, true)
	if status["id"] != "radio" || status["enabled"] != true || status["source_url"] != url ||
		!contains("auth.sources", "sources", "radio") || !contains("auth.accounts", "sources", "radio") {
		t.Fatalf("audio install: %v", status)
	}

	const lyrics = `exports.manifest={kind:"lyrics",id:"poem",name:"Poem"};
	exports.searchLyrics=q=>[{external_id:"a",title:q}];
	exports.fetchLyrics=c=>({format:"lrc",raw:"[00:01]test"});`
	path := filepath.Join(t.TempDir(), "poem.js")
	if err := os.WriteFile(path, []byte(lyrics), 0600); err != nil {
		t.Fatal(err)
	}
	poem := request("plugins.install", map[string]any{"path": path}, true)
	if poem["kind"] != "lyrics" || !contains("lyrics.providers", "providers", "poem") ||
		contains("auth.accounts", "sources", "poem") || len(request("plugins.list", nil, false)["plugins"].([]any)) != 2 {
		t.Fatalf("lyrics install: %v", poem)
	}
	for _, enabled := range []bool{false, true} {
		for _, id := range []string{"radio", "poem"} {
			got := request("plugins.enable", map[string]any{"id": id, "enabled": enabled}, true)
			if got["id"] != id || got["enabled"] != enabled {
				t.Fatalf("set %s enabled=%t: %v", id, enabled, got)
			}
		}
		if contains("auth.accounts", "sources", "radio") != enabled || contains("lyrics.providers", "providers", "poem") != enabled {
			t.Fatalf("registrations after enabled=%t", enabled)
		}
	}
	next := strings.Replace(audio, `version:"1"`, `version:"2"`, 1)
	if err := os.WriteFile(status["path"].(string), []byte(next), 0600); err != nil {
		t.Fatal(err)
	}
	if got := request("plugins.reload", map[string]any{"id": "radio"}, true); got["version"] != "2" {
		t.Fatalf("reload: %v", got)
	}
	for _, id := range []string{"radio", "poem"} {
		got := request("plugins.remove", map[string]any{"id": id}, true)
		if got["ok"] != true || got["id"] != id {
			t.Fatalf("remove: %v", got)
		}
	}
	if contains("auth.accounts", "sources", "radio") || contains("lyrics.providers", "providers", "poem") ||
		len(request("plugins.list", nil, false)["plugins"].([]any)) != 0 {
		t.Fatal("removed plugins still visible")
	}
}

type hiddenTargetParser struct{ manageTestSource }

func (*hiddenTargetParser) SupportsFeature(name string) bool {
	return name != source.FeatureTargetParser
}
func (*hiddenTargetParser) ParseTarget(string, int) (source.Ref, bool, error) {
	panic("called disabled target parser")
}
func TestVideoRefGatesTargetParser(t *testing.T) {
	id, ext := (manageParams{ExternalID: "BV1mob000001"}).videoRef(source.NewRegistry(&hiddenTargetParser{}))
	if id != string(source.Bilibili) || ext != "BV1mob000001" {
		t.Fatal(id, ext)
	}
}

func TestMobilePluginStreamAndSong(t *testing.T) {
	song := wire.FromSong(store.Song{Source: "stage", RemoteID: "7", Extra: map[string]any{"variant": "live"}})
	got, err := songFromWire(song)
	if err != nil || got.Extra["variant"] != "live" {
		t.Fatal(got, err)
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer upstream.Close()
	eng := NewRemoteEngine()
	defer eng.Shutdown()
	tr := &speedMockTransport{}
	eng.attach(tr)
	stream := media.Stream{URL: upstream.URL, Policy: &netguard.StreamPolicy{PrivateHosts: []string{"127.0.0.1"}}}
	if err = eng.Load(t.Context(), "plugin", stream, 0, session.PlayIntent{}); err != nil {
		t.Fatal(err)
	}
	target := tr.calls[0].params["url"].(string)
	if target == stream.URL || !strings.HasPrefix(target, "http://127.0.0.1:") {
		t.Fatalf("plugin stream bypassed proxy: %s", target)
	}
	resp, err := http.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatal(resp.StatusCode)
	}
	current := eng.CurrentStream()
	if current.URL != upstream.URL || current.Policy == nil {
		t.Fatal("CurrentStream must keep the original URL for replays")
	}
	if err = eng.Load(t.Context(), "replay", current, 0, session.PlayIntent{}); err != nil {
		t.Fatal(err)
	}
	if resp, err = http.Get(target); err == nil {
		resp.Body.Close()
		t.Fatal("old proxy survived replay")
	}
	target = tr.calls[1].params["url"].(string)
	if err = eng.Stop(t.Context(), "replay"); err != nil {
		t.Fatal(err)
	}
	if resp, err = http.Get(target); err == nil {
		resp.Body.Close()
		t.Fatal("proxy still active after stop")
	}
}
