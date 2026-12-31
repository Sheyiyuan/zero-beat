package plugin_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func database(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

const audioJS = `
const base = %q;
const get = path => host.http.request({url:base+path});
module.exports={
 manifest:{id:"demo",name:"Demo",mark:"D",aliases:["music"],version:"1",
  capabilities:["search","browse","account","remote_playlists","official_lyrics"],
  network:{allowed_hosts:["127.0.0.1"]},netguard:{foreground_interval_ms:-1},
  brand:{badge_text:"Demo"},cover_headers:{Referer:"demo"},url_hints:["demo:"],
  web_login:{required_cookie:"sid"},non_writable_remote_prefixes:["sub:"]},
 startQRLogin(){return {key:"qr",url:base+"/qr"}},
 pollQRLogin(key){
   const r=host.http.request({url:base+"/login",method:"POST",form:{key},headers:{"X-Demo":"yes"}});
   host.session.set(r.set_cookies);
   return {logged_in:r.status===200};
 },
 account(){return {id:"42",name:get("/user").body,logged_in:!!host.session.get().sid}},
 search(keyword,page){
   if(keyword==="expire")throw {code:"session_expired"};
   if(keyword==="marker")throw new Error("ERR_SESSION_EXPIRED: test");
   if(keyword==="hold"){
     host.cache.set("item",{title:"shared"},60000);
     get("/hold");
   }
   if(keyword==="read"){
     let item=host.cache.get("item");
     return {candidates:[{title:item.title}]};
   }
   const title=get("/search?q="+host.util.urlEncode(keyword)).body;
   return {page,pages:5,candidates:[{track:{external_id:"7",source:"local",page:1,title,extra:{demo_key:"x"}},play:3}]}
 },
 resolve(ref,q){return {track:ref,stream:{url:base+"/file/"+ref.external_id,headers:{"X_Q":String(q)}}}},
 lyrics(ref){
   if(ref.external_id==="7")return {format:"lrc",raw:get("/lrc").body,translation_raw:"[00:01.50]译文",label:"synced"};
   return {format:"yrc",raw:"[1200,300](1200,300,0)字",translation_raw:"[00:01.25]word"}
 },
 browseRoots(){return [{ref:{kind:"list",id:"1"}}]},
 trackProfiles(ref){return [{title:ref.external_id,ref:{kind:"list",id:"2"}}]},
 browse(ref,page){return {title:ref.id,page,entries:[{track:{external_id:"7"}}],has_more:true}},
 validateBrowseRef(ref){return ref.kind==="list" && !!ref.id},
 canImportBrowseRef(ref){return ref.id==="1"},
 parseBrowseTarget(input){return input==="demo!" ? {matched:true,ref:{kind:"list",id:"1"}} : null},
 parseTarget(input,page){return input==="song!" ? {external_id:"7",page} : null},
 remotePlaylists(){return [{remote_id:"p",title:"List",read_only:true}]},
 playlistTracks(id){return [{external_id:id+"7",title:"Song"}]},
 openTrackLink(ref,pos){return {web_url:base+"/track/"+ref.external_id+"?t="+pos}}
};
`

func TestAudioPlugin(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Method != "POST" || r.FormValue("key") != "qr" || r.Header.Get("X-Demo") != "yes" {
				t.Error("bad login request")
			}
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "token"})
		case "/user":
			if r.Header.Get("Cookie") != "sid=token" {
				t.Error("missing session cookie")
			}
			io.WriteString(w, "Alice")
		case "/search":
			io.WriteString(w, r.URL.Query().Get("q"))
		case "/hold":
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		case "/lrc":
			io.WriteString(w, "[00:01.50]hello")
		default:
			t.Errorf("unexpected request %v", r.URL)
		}
	}))
	defer server.Close()
	db := database(t)
	reg := source.NewRegistry()
	svc := app.New(reg, db, nil)
	m := plugin.NewManager(plugin.ManagerOptions{Dir: t.TempDir(), Sources: reg, App: svc, Store: db, AllowLoopbackForTest: true})
	_, err := m.InstallFromBytes(t.Context(), "demo.js", fmt.Appendf(nil, audioJS, server.URL), "")
	if err != nil {
		t.Fatal(err)
	}
	src := reg.GetByName("music")
	if src == nil || src.LoggedIn() || !src.Caps().Has(source.CapSearch) || reg.CoverHeaders("demo", "")["Referer"] != "demo" || !reg.IsNonWritableRemoteID("demo", "sub:1") {
		t.Fatal("manifest", reg.Manifests())
	}
	if _, ok := source.AsFMProvider(src); ok || reg.Manifest("demo").SupportsLike || reg.Manifest("demo").SupportsPlaylistManage {
		t.Fatal("unexported feature")
	}
	ctx := t.Context()
	qr, err := svc.StartLogin(ctx, src.ID())
	if err != nil || qr.URL != server.URL+"/qr" {
		t.Fatal(qr, err)
	}
	status, err := svc.PollLogin(ctx, src, qr.Key)
	if err != nil || !status.LoggedIn || !src.LoggedIn() {
		t.Fatal(status, err)
	}
	if err = svc.SaveAccount(src.ID(), src.Session()); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		if _, err = m.SetEnabled(t.Context(), "demo", enabled); err != nil {
			t.Fatal(err)
		}
	}
	src = reg.Get("demo")
	if !src.LoggedIn() {
		t.Fatal("saved login not hydrated")
	}
	src.Session()["sid"] = "changed"
	user, err := src.Account(ctx)
	if err != nil || user.Name != "Alice" || src.User() != user {
		t.Fatal(user, err)
	}
	page, err := svc.Search(ctx, "a & 字", 2, "demo")
	if err != nil || len(page.Candidates) != 1 || page.Pages != 5 {
		t.Fatal(page, err)
	}
	item := page.Candidates[0]
	if item.Title != "a & 字" || item.Source != "demo" || item.ExternalID != "7" || item.Play != 3 || item.Extra["demo_key"] != "x" {
		t.Fatal(item)
	}
	ref := item.Ref()
	resolved, err := src.Resolve(ctx, ref, source.QualityHigh)
	if err != nil || resolved.Stream.URL != server.URL+"/file/7" || resolved.Stream.Headers["X_Q"] != "1" || resolved.Track.Key() != ref.Key() {
		t.Fatal(resolved, err)
	}
	lines, label, err := src.Lyrics(ctx, ref)
	if err != nil || label != "synced" || len(lines) != 1 || lines[0].StartMS != 1500 || lines[0].Translation != "译文" {
		t.Fatal(lines, label, err)
	}
	lines, _, err = src.Lyrics(ctx, source.Ref{ExternalID: "8"})
	if err != nil || !lyrics.HasWords(lines) || lines[0].EndMS != 1500 || lines[0].Translation != "word" {
		t.Fatal(lines, err)
	}
	br, err := reg.ParseBrowseTarget("demo!")
	if err != nil || br.ID != "1" || br.Source != "demo" || !reg.CanImportBrowseRef(br) || reg.ValidateBrowseRef(source.BrowseRef{Source: "demo", Kind: "no"}) == nil {
		t.Fatal(br, err)
	}
	browser, ok := source.AsBrowser(src)
	if !ok || browser.BrowseRoots()[0].Ref != br {
		t.Fatal("browser missing")
	}
	profiles, err := browser.TrackProfiles(ctx, ref)
	if err != nil || len(profiles) != 1 || profiles[0].Title != "7" {
		t.Fatal(profiles, err)
	}
	result, err := browser.Browse(ctx, br, 3)
	if err != nil || !result.HasMore || result.Page != 3 || len(result.Entries) != 1 || result.Entries[0].Track.Source != "demo" {
		t.Fatal(result, err)
	}
	parsed, ok, err := reg.ParseTarget("song!", 4)
	if err != nil || !ok || parsed.Page != 4 || parsed.ExternalID != "7" {
		t.Fatal(parsed, err)
	}
	lists, err := src.RemotePlaylists(ctx)
	if err != nil || len(lists) != 1 || lists[0].Source != "demo" || !lists[0].ReadOnly {
		t.Fatal(lists, err)
	}
	if imported, err := svc.ImportRemotePlaylist(lists[0]); err != nil || imported.ID != "plugin:demo:p" {
		t.Fatal(imported, err)
	}
	tracks, err := src.PlaylistTracks(ctx, lists[0].RemoteID)
	if err != nil || len(tracks) != 1 || tracks[0].ExternalID != "p7" || tracks[0].Source != "demo" {
		t.Fatal(tracks, err)
	}
	if link, ok := reg.OpenTrackLink(ref, 13); !ok || link.WebURL != server.URL+"/track/7?t=13" {
		t.Fatal(link)
	}
	done := make(chan error, 1)
	go func() { _, err := src.Search(ctx, "hold", 1); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("request ended early: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("first VM did not reach HTTP")
	}
	shared, err := src.Search(ctx, "read", 1)
	close(release)
	if err != nil || len(shared.Candidates) != 1 || shared.Candidates[0].Title != "shared" {
		t.Fatal(shared, err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"expire", "marker"} {
		if _, err = src.Search(ctx, key, 1); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatal(err)
		}
	}
	src.Logout()
	if src.LoggedIn() || src.User().Name != "" {
		t.Fatal("logout retained account")
	}
}

func TestStandaloneLyrics(t *testing.T) {
	reg := source.NewRegistry()
	svc := app.New(reg, nil, nil)
	m := plugin.NewManager(plugin.ManagerOptions{Dir: t.TempDir(), Sources: reg, App: svc})
	_, err := m.InstallFromBytes(t.Context(), "poem.js", []byte(`
 exports.manifest={id:"poem",kind:"lyrics",name:"Poem",mark:"P"};
 exports.searchLyrics=q=>[{external_id:"id_1",title:q,artist:"singer",page:2,has_synced:true,known:true}];
 exports.fetchLyrics=c=>{
  if(c.external_id!=="id_1"||c.page!==2||c.provider_id!=="poem")throw Error("wrong candidate");
  return {format:"lrc",raw:"[00:02.01]song",translation_raw:"[00:02.01]歌",label:"Poem"};
 };
 `), "")
	if err != nil || len(reg.All()) != 0 {
		t.Fatal(err, reg.All())
	}
	song := store.Song{Title: "song", Artist: "singer", Source: "local", RemoteID: "file"}
	items, err := svc.SearchLyricCandidates(t.Context(), song, "song", "poem")
	if err != nil || len(items) != 1 || items[0].Source != "poem" || !items[0].HasSynced {
		t.Fatal(items, err)
	}
	preview, err := svc.PreviewLyricBinding(t.Context(), song, items[0])
	if err != nil || preview.Count != 1 || preview.Lines[0].Translation != "歌" || preview.Lines[0].StartMS != 2010 {
		t.Fatal(preview, err)
	}
	if _, err = m.SetEnabled(t.Context(), "poem", false); err != nil {
		t.Fatal(err)
	}
	if items, err = svc.SearchLyricCandidates(t.Context(), song, "song", "poem"); err != nil || len(items) != 0 {
		t.Fatal(items, err)
	}
	if _, err = m.SetEnabled(t.Context(), "poem", true); err != nil {
		t.Fatal(err)
	}
	if err = m.Remove(t.Context(), "poem"); err != nil || len(svc.LyricProviders()) != 1 {
		t.Fatal(err, svc.LyricProviders())
	}
}

func TestLifecycle(t *testing.T) {
	db := database(t)
	song, err := db.UpsertSong(store.Song{Source: "demo", RemoteID: "stored", Title: "keep me", Page: 1})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	reg := source.NewRegistry()
	opts := plugin.ManagerOptions{Dir: dir, Sources: reg, Store: db}
	m := plugin.NewManager(opts)
	code := `return {manifest:{id:"demo",capabilities:["search"]},search(q){return {candidates:[{title:"v1"+q}]}}}`
	st, err := m.InstallFromBytes(t.Context(), "custom.js", []byte(code), "https://example.com/custom.js")
	if err != nil || !st.Enabled || st.InstalledAt.IsZero() {
		t.Fatal(st, err)
	}
	check := func(want string) {
		t.Helper()
		src := reg.Get("demo")
		if src == nil {
			t.Fatal("missing live plugin")
		}
		page, err := src.Search(t.Context(), "!", 1)
		if err != nil || len(page.Candidates) != 1 || page.Candidates[0].Title != want+"!" {
			t.Fatal(page, err)
		}
	}
	check("v1")
	if _, err = m.SetEnabled(t.Context(), "demo", false); err != nil || reg.Get("demo") != nil {
		t.Fatal(err)
	}
	m = plugin.NewManager(opts)
	if err = m.LoadAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := m.List()
	if len(list) != 1 || list[0].Enabled || list[0].SourceURL != st.SourceURL || !list[0].InstalledAt.Equal(st.InstalledAt) || reg.Get("demo") != nil {
		t.Fatal(list)
	}
	if _, err = m.SetEnabled(t.Context(), "demo", true); err != nil {
		t.Fatal(err)
	}
	check("v1")
	if err = os.WriteFile(st.Path, []byte("invalid !"), 0600); err != nil {
		t.Fatal(err)
	}
	if status, err := m.Reload(t.Context(), "demo"); err == nil || status.Error == "" {
		t.Fatal(status, err)
	}
	check("v1")
	if err = os.WriteFile(st.Path, []byte(strings.ReplaceAll(code, "v1", "v2")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Reload(t.Context(), "demo"); err != nil {
		t.Fatal(err)
	}
	check("v2")
	if err = m.Remove(t.Context(), "demo"); err != nil || len(m.List()) != 0 || reg.Get("demo") != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(st.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "state.json")); err != nil || strings.Contains(string(data), "demo") {
		t.Fatal(string(data), err)
	}
	if saved, err := db.Song(song.ID); err != nil || saved.Title != "keep me" {
		t.Fatal(saved, err)
	}
}

func TestDiscoveryAndInstallFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "bundle"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, code := range map[string]string{"bad.js": "not valid!", "bundle/index.js": `module.exports={manifest:{id:"bundle"}}`, "bundle/icon.svg": "<svg/>", "bundle/keep": "other data"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reg := source.NewRegistry()
	m := plugin.NewManager(plugin.ManagerOptions{Dir: dir, Sources: reg})
	if err := m.LoadAll(t.Context()); err != nil {
		t.Fatal(err)
	}
	list := m.List()
	if len(list) != 2 || list[0].Error == "" || reg.Manifest("bundle").Brand.IconSVG != "<svg/>" {
		t.Fatal(list)
	}
	path := filepath.Join(t.TempDir(), "more.js")
	if err := os.WriteFile(path, []byte(`exports.manifest={id:"more"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallFromFile(t.Context(), path); err != nil || reg.Get("more") == nil {
		t.Fatal(err)
	}
	if err := m.Remove(t.Context(), "bundle"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bundle", "keep")); err != nil {
		t.Fatal(err)
	}
}

func TestCloudAndBrowsePlaylistNamespaces(t *testing.T) {
	reg := source.NewRegistry()
	svc := app.New(reg, database(t), nil)
	defer svc.Close()
	m := plugin.NewManager(plugin.ManagerOptions{Dir: t.TempDir(), Sources: reg})
	defer m.Close()
	ids := map[string]bool{}
	for id, remote := range map[string]string{"jazz": "live-pl-1", "jazz-pl-live": "1", "jazz-browse-artist": "1:other"} {
		code := fmt.Appendf(nil, `const list={remote_id:%q,title:"cloud"};return {manifest:{id:%q},
  remotePlaylists:()=>[list],createPlaylist:()=>list,renamePlaylist(){},deletePlaylist(){},unsubscribePlaylist(){}}`, remote, id)
		if _, err := m.InstallFromBytes(t.Context(), id+".js", code, ""); err != nil {
			t.Fatal(err)
		}
		src := reg.GetString(id)
		lists, err := src.RemotePlaylists(t.Context())
		if err != nil || len(lists) != 1 {
			t.Fatal(err, lists)
		}
		cloud, err := svc.CreateCloudPlaylist(t.Context(), src.ID(), "cloud", false)
		browse := app.BrowsePlaylistID(source.BrowseRef{Source: src.ID(), Kind: source.BrowsePlaylist, ID: remote})
		if err != nil || cloud.ID != lists[0].ID || cloud.ID != browse || ids[cloud.ID] {
			t.Fatal(cloud, err, browse, lists)
		}
		ids[cloud.ID] = true
	}
	first := app.BrowsePlaylistID(source.BrowseRef{Source: "jazz", Kind: source.BrowseArtist, ID: "live-browse-artist-1"})
	second := app.BrowsePlaylistID(source.BrowseRef{Source: "jazz-browse-artist-live", Kind: source.BrowseArtist, ID: "1"})
	if first == second {
		t.Fatal(first, second)
	}
	for _, id := range []source.ID{source.NetEase, source.Bilibili} {
		for kind, suffix := range map[source.BrowseKind]string{source.BrowsePlaylist: "-pl-1", source.BrowseArtist: "-browse-artist-1"} {
			if got := app.BrowsePlaylistID(source.BrowseRef{Source: id, Kind: kind, ID: "1"}); got != string(id)+suffix {
				t.Fatal(got)
			}
		}
	}
}

func TestSearchExtraSurvivesQueueRestartAndResolve(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	path := filepath.Join(dir, "songs.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	reg := source.NewRegistry()
	manager := plugin.NewManager(plugin.ManagerOptions{Dir: filepath.Join(dir, "plugins"), Sources: reg})
	defer manager.Close()
	const script = `exports.manifest={id:"concert",capabilities:["search"]};
	exports.search=()=>({candidates:[{track:{external_id:"7",title:"Show",extra:{variant:"live",meta:{parts:[true,2]}}}}]});
	exports.resolve=ref=>{
		if(ref.extra.variant!=="live" || ref.extra.meta.parts[1]!==2) throw Error("lost variant");
		return {track:{title:"Live Show"},stream:{url:"https://cdn.example/live.flac"}};
	};`
	if _, err = manager.InstallFromBytes(ctx, "concert.js", []byte(script), ""); err != nil {
		t.Fatal(err)
	}
	svc := app.New(reg, db, nil)
	page, err := svc.Search(ctx, "show", 1, "concert")
	if err != nil || len(page.Candidates) != 1 {
		t.Fatal(page, err)
	}
	track := page.Candidates[0].Track
	song := app.SongFromTrack(track)
	track.Extra["variant"] = "changed"
	track.Extra["meta"].(map[string]any)["parts"].([]any)[1] = 0
	if _, err = db.UpsertSong(song); err != nil {
		t.Fatal(err)
	}
	if err = svc.SaveQueue([]store.Song{song}, 0, 0); err != nil {
		t.Fatal(err)
	}
	svc.Close()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc = app.New(reg, db, nil)
	defer svc.Close()
	q := svc.RestoreQueue()
	if !q.OK || len(q.Songs) != 1 {
		t.Fatal(q)
	}
	saved := q.Songs[0]
	ref := app.RefFromSong(saved)
	if ref.Extra == nil || ref.Key() != track.Key() {
		t.Fatal(ref)
	}
	(*ref.Extra)["variant"] = "changed"
	(*ref.Extra)["meta"].(map[string]any)["parts"].([]any)[1] = 0
	got, stream, err := svc.Resolve(ctx, saved, 0)
	if err != nil || stream.URL != "https://cdn.example/live.flac" || got.Title != "Live Show" || got.Extra["variant"] != "live" {
		t.Fatalf("replay: %+v %v %v", got, stream, err)
	}
}
