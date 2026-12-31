package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
)

func pluginCLI(t *testing.T, args ...string) string {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = old }()
	err = run(append([]string{"plugin"}, args...))
	if closeErr := out.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatalf("zero plugin %v: %v", args, err)
	}
	data, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(data))
}

func cliPluginList(t *testing.T) []plugin.PluginStatus {
	t.Helper()
	raw := pluginCLI(t, "list", "--json")
	var list []plugin.PluginStatus
	if err := json.Unmarshal([]byte(raw), &list); err != nil || list == nil {
		t.Fatalf("list --json: %s, %v", raw, err)
	}
	return list
}

func TestPluginOffline(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvDataDir, dir)
	t.Chdir(t.TempDir())
	const script = `exports.manifest={id:"testfm",name:"Test FM",version:"v1"};`
	const url = "https://example.org/fm.js"
	if err := os.WriteFile("fm.js", []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if got := pluginCLI(t, "install", "fm.js", "--source-url", url); got != "testfm\tTest FM\tsource\tv1\tenabled" {
		t.Fatalf("install: %s", got)
	}
	list := cliPluginList(t)
	if len(list) != 1 || list[0].SourceURL != url || list[0].Path != filepath.Join(dir, "plugins", "fm.js") || !list[0].Enabled {
		t.Fatalf("installed: %+v", list)
	}
	pluginCLI(t, "disable", "testfm")
	if got := pluginCLI(t, "list"); got != "testfm\tTest FM\tsource\tv1\tdisabled" {
		t.Fatalf("disabled list: %s", got)
	}
	pluginCLI(t, "enable", "testfm")
	if err := os.WriteFile(list[0].Path, []byte(strings.ReplaceAll(script, "v1", "v2")), 0600); err != nil {
		t.Fatal(err)
	}
	if got := pluginCLI(t, "reload", "testfm"); got != "testfm\tTest FM\tsource\tv2\tenabled" {
		t.Fatalf("reload: %s", got)
	}
	const lyrics = `exports.manifest={id:"verse",kind:"lyrics"};
	exports.searchLyrics=q=>[]; exports.fetchLyrics=c=>({});`
	if err := os.WriteFile("verse.js", []byte(lyrics), 0600); err != nil {
		t.Fatal(err)
	}
	pluginCLI(t, "install", "verse.js")
	if got := cliPluginList(t); len(got) != 2 || got[1].Kind != "lyrics" || !got[1].Enabled || got[0].SourceURL != url {
		t.Fatalf("lyrics and audio: %+v", got)
	}
	pluginCLI(t, "remove", "testfm")
	pluginCLI(t, "remove", "verse")
	if got := pluginCLI(t, "list", "--json"); got != "[]" {
		t.Fatalf("empty list: %s", got)
	}
	for _, path := range []string{list[0].Path, control.SocketPath(dir), filepath.Join(dir, "zero-beat.db")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected offline file %s: %v", path, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "plugins", "bad.js"), []byte("broken !"), 0600); err != nil {
		t.Fatal(err)
	}
	bad := cliPluginList(t)
	if len(bad) != 1 || bad[0].Error == "" || !strings.Contains(pluginCLI(t, "list"), "bad.js") {
		t.Fatalf("broken plugin not reported: %+v", bad)
	}
}

func TestPluginLiveDaemon(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvDataDir, dir)
	t.Chdir(t.TempDir())
	reg := source.NewRegistry()
	d, err := daemon.New(t.Context(), daemon.Options{
		DataDir: dir, Sources: reg, DisableAudio: true, DisableNotifications: true, DisableTray: true, DisableMPRIS: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Run(context.Background()) }()
	t.Cleanup(func() {
		d.RequestShutdown()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	// Local scripts can be larger than the RPC frame even with a source URL.
	const url = "https://example.org/live.js"
	code := `exports.manifest={id:"live",name:"First"}; //` + strings.Repeat("x", control.MaxRPCMessage)
	if err := os.WriteFile("live.js", []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	pluginCLI(t, "install", "live.js", "--source-url", url)
	list := cliPluginList(t)
	if reg.Get("live") == nil || len(list) != 1 || list[0].SourceURL != url {
		t.Fatalf("live install: %+v", list)
	}
	pluginCLI(t, "disable", "live")
	if reg.Get("live") != nil {
		t.Fatal("source still registered")
	}
	pluginCLI(t, "enable", "live")
	if err := os.WriteFile(list[0].Path, []byte(`exports.manifest={id:"live",name:"Second"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := cliPluginList(t); got[0].Name != "First" {
		t.Fatalf("expected live snapshot before reload: %+v", got)
	}
	pluginCLI(t, "reload", "live")
	if src := reg.Get("live"); src == nil || src.Name() != "Second" {
		t.Fatalf("live reload: %v", src)
	}
	pluginCLI(t, "remove", "live")
	if reg.Get("live") != nil {
		t.Fatal("removed source still registered")
	}
}

func TestOfflineBrokenPluginRepair(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvDataDir, dir)
	file := filepath.Join(t.TempDir(), "custom.js")
	if err := os.WriteFile(file, []byte(`exports.manifest={id:"recover"}`), 0600); err != nil {
		t.Fatal(err)
	}
	pluginCLI(t, "install", file, "--source-url", "https://example.org/original")
	path := filepath.Join(dir, "plugins", "custom.js")
	if err := os.WriteFile(path, []byte("not js !"), 0600); err != nil {
		t.Fatal(err)
	}
	if list := cliPluginList(t); len(list) != 1 || list[0].ID != "recover" || list[0].Enabled || list[0].Error == "" {
		t.Fatal(list)
	}
	pluginCLI(t, "disable", "recover")
	pluginCLI(t, "install", file)
	if list := cliPluginList(t); len(list) != 1 || list[0].Enabled || list[0].Error != "" || list[0].SourceURL != "https://example.org/original" {
		t.Fatal(list)
	}
	pluginCLI(t, "enable", "recover")
	if err := os.WriteFile(path, []byte("not js !"), 0600); err != nil {
		t.Fatal(err)
	}
	pluginCLI(t, "remove", "recover")
	if list := cliPluginList(t); len(list) != 0 {
		t.Fatal(list)
	}
}

const cliAccountPlugin = `exports.manifest={id:"stage",aliases:["gig"],name:"Stage",capabilities:["account"]};
exports.startQRLogin=()=>({key:"test",url:"https://example.org/login"});
exports.pollQRLogin=key=>{
  if(key!=="test")throw Error("wrong key");
  host.session.set({sid:"confirmed"});
  return {logged_in:true};
};
exports.account=()=>({logged_in:!!host.session.get().sid});
exports.parseTarget=text=>text==="gig:show"?{external_id:"7",extra:{variant:"live"}}:null;
exports.resolve=ref=>{
  if(host.session.get().sid!=="confirmed" || ref.extra.variant!=="live")throw Error("lost session or variant");
  host.session.set({resolved:ref.external_id});
  return {track:{title:"Live Show"},stream:{url:"https://cdn.example/live.flac"}};
};`

func installCLIAccount(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvDataDir, dir)
	path := filepath.Join(t.TempDir(), "stage.js")
	if err := os.WriteFile(path, []byte(cliAccountPlugin), 0600); err != nil {
		t.Fatal(err)
	}
	pluginCLI(t, "install", path)
	return dir
}

func TestPluginStandaloneLoginAndPlay(t *testing.T) {
	dir := installCLIAccount(t)
	if err := run([]string{"login", "stage"}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"gig:show", "stage:7:1"} {
		song, stream, standalone, err := resolveStandalone(t.Context(), dir, target, false)
		if err != nil || !standalone || song.Title != "Live Show" || song.Extra["variant"] != "live" || stream.URL != "https://cdn.example/live.flac" || stream.Policy == nil {
			t.Fatalf("offline %s: %+v %+v %v", target, song, stream, err)
		}
	}
	if _, _, standalone, err := resolveStandalone(t.Context(), dir, "12345", false); err != nil || standalone {
		t.Fatalf("built-in auto-start: %v, %v", standalone, err)
	}
	pluginCLI(t, "disable", "stage")
	if err := run([]string{"login", "gig"}); err == nil {
		t.Fatal("disabled plugin logged in")
	}
	if err := run([]string{"play", "gig:show"}); err == nil {
		t.Fatal("disabled target played")
	}
}

func TestPluginPlayAndLoginUseLiveRegistry(t *testing.T) {
	dir := installCLIAccount(t)
	reg := source.NewRegistry()
	d, err := daemon.New(t.Context(), daemon.Options{DataDir: dir, Sources: reg, DisableAudio: true, DisableNotifications: true, DisableTray: true, DisableMPRIS: true})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- d.Run(context.Background()) }()
	t.Cleanup(func() {
		d.RequestShutdown()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	// A second registry would now see a broken plugin. The live one still works.
	if err = os.WriteFile(filepath.Join(dir, "plugins", "stage.js"), []byte("broken !"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = run([]string{"login", "GIG"}); err != nil {
		t.Fatal(err)
	}
	src := reg.Get("stage")
	if src == nil || src.Session()["sid"] != "confirmed" {
		t.Fatal("daemon did not accept login")
	}
	if err = run([]string{"play", "gig:show"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for src.Session()["resolved"] != "7" && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if src.Session()["resolved"] != "7" {
		t.Fatal("daemon did not resolve plugin target with its variant")
	}
	current := d.Session().Snapshot().Player.Current
	if current == nil || current.ID != "stage:7:1" || current.Extra["variant"] != "live" {
		t.Fatalf("current: %+v", current)
	}
}
