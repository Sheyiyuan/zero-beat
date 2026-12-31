package session

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestSessionRestoresPluginsIndependently(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	reg := source.NewRegistry()
	open := func() *Session {
		t.Helper()
		s, err := Open(ctx, OpenOptions{DataDir: dir, Sources: reg})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	s := open()
	f := s.Features()
	if _, err := f.InstallPluginBytes(ctx, "radio.js", []byte(`exports.manifest={id:"radio",capabilities:["account"]}`), ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Store().SaveAccount("radio", []byte(`{"sid":"saved"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.InstallPluginBytes(ctx, "off.js", []byte(`exports.manifest={id:"off"}`), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.SetPluginEnabled(ctx, "off", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if reg.Get("radio") != nil {
		t.Fatal("closed session left a plugin registered")
	}
	if err := f.RemovePlugin(ctx, "radio"); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close: %v", err)
	}

	broken := filepath.Join(dir, "plugins", "broken.js")
	if err := os.WriteFile(broken, []byte("invalid !"), 0600); err != nil {
		t.Fatal(err)
	}
	s = open()
	list, err := s.Features().Plugins(ctx)
	if err != nil || len(list) != 3 || list[0].Path != broken || list[0].Error == "" ||
		list[1].ID != "off" || list[1].Enabled || list[2].ID != "radio" || !list[2].Enabled {
		t.Fatalf("restored plugins: %+v, %v", list, err)
	}
	if radio := reg.Get("radio"); radio == nil || radio.Session()["sid"] != "saved" || reg.Get("off") != nil {
		t.Fatalf("restored sources: %+v", reg.Manifests())
	}
}

func TestPluginChangesAndProductionDefaults(t *testing.T) {
	s, err := Open(t.Context(), OpenOptions{DataDir: t.TempDir(), Sources: source.NewRegistry()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := s.Features()
	events, cancel := f.Subscribe()
	defer cancel()
	invalid := []byte(`exports.manifest={id:"demo",network:{allowed_hosts:["*.127.0.0.1"]}}`)
	if _, err := f.InstallPluginBytes(t.Context(), "demo.js", invalid, ""); err == nil {
		t.Fatal("production defaults accepted a wildcard IP")
	}
	ctx, stop := context.WithCancel(t.Context())
	stop()
	code := []byte(`exports.manifest={id:"demo",network:{allowed_hosts:["127.0.0.1"]}}`)
	if _, err := f.InstallPluginBytes(ctx, "demo.js", code, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled install: %v", err)
	}
	if _, err := f.InstallPluginBytes(t.Context(), "demo.js", code, ""); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || <-events != "all.changed" {
		t.Fatal("expected one invalidation for the successful install")
	}
}

func TestPluginsUnavailable(t *testing.T) {
	f := newFeatures(&Session{})
	if list, err := f.Plugins(t.Context()); err != nil || list == nil || len(list) != 0 {
		t.Fatalf("plugins without manager: %+v, %v", list, err)
	}
	if err := f.RemovePlugin(t.Context(), "demo"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("mutation without manager: %v", err)
	}
}

func TestQRLoginCannotOutlivePlugin(t *testing.T) {
	ctx := t.Context()
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	s := openTestSession(t, newFakeEngine(), nil, func(opts *OpenOptions) { opts.PluginOptions = &plugin.ManagerOptions{AllowLoopbackForTest: true} })
	defer s.Close()
	f := s.Features()
	code := fmt.Appendf(nil, `return {manifest:{id:"auth",capabilities:["account"],network:{allowed_hosts:["127.0.0.1"]}},
 startQRLogin(){return {key:"same-key"}},
 pollQRLogin(){host.session.set({sid:"stale"});host.http.request({url:%q});return {logged_in:true}}}`, server.URL)
	if _, err := f.InstallPluginBytes(ctx, "auth.js", code, ""); err != nil {
		t.Fatal(err)
	}
	qr, err := f.StartLogin(ctx, "auth")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := f.PollLogin(ctx, "auth", qr.Key); done <- err }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("poll did not start")
	}
	for _, enabled := range []bool{false, true} {
		if _, err := f.SetPluginEnabled(ctx, "auth", enabled); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("poll not cancelled")
	}
	if got := s.Service().Sources().Get("auth").Session(); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := s.Store().LoadAccount("auth"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := f.PollLogin(ctx, "auth", qr.Key); err == nil {
		t.Fatal("stale key accepted")
	}
	if _, err := f.StartLogin(ctx, "auth"); err != nil {
		t.Fatal(err)
	}
	if err := f.RemovePlugin(ctx, "auth"); err != nil {
		t.Fatal(err)
	}
	fresh := []byte(`return {manifest:{id:"auth",capabilities:["account"]},startQRLogin(){host.session.set({nonce:"test"});return {key:"new"}},pollQRLogin(){host.session.set({sid:host.session.get().nonce});return {logged_in:true}}}`)
	if _, err := f.InstallPluginBytes(ctx, "auth.js", fresh, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.PollLogin(ctx, "auth", qr.Key); err == nil {
		t.Fatal("old QR survived removal")
	}
	qr, err = f.StartLogin(ctx, "auth")
	if err != nil {
		t.Fatal(err)
	}
	if st, err := f.PollLogin(ctx, "auth", qr.Key); err != nil || !st.LoggedIn || s.svc.Sources().Get("auth").Session()["sid"] != "test" {
		t.Fatal(st, err)
	}
}

func TestPluginSearchAndClosePersistCookies(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	reg := source.NewRegistry()
	open := func() *Session {
		s, err := Open(ctx, OpenOptions{DataDir: dir, Sources: reg})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := open()
	code := []byte(`exports.manifest={id:"rotate",capabilities:["search"]};exports.search=q=>{host.session.set({sid:q});return {candidates:[]}}`)
	if _, err := s.Features().InstallPluginBytes(ctx, "rotate.js", code, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx, "search", 1, "rotate"); err != nil {
		t.Fatal(err)
	}
	if data, err := s.store.LoadAccount("rotate"); err != nil || string(data) != `{"sid":"search"}` {
		t.Fatal(string(data), err)
	}
	reg.Get("rotate").SetSession(map[string]string{"sid": "close"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	open()
	if got := reg.Get("rotate").Session()["sid"]; got != "close" {
		t.Fatal(got)
	}
}

func TestPluginPrefetchAndShortTrackProgress(t *testing.T) {
	ctx := t.Context()
	engine := newFakeEngine()
	s := openTestSession(t, engine, nil, func(opts *OpenOptions) { opts.Now = time.Now })
	f := s.Features()
	code := func(version string) []byte {
		return fmt.Appendf(nil, `return {manifest:{id:"live"}, trackKind:()=>"track",
 resolve(r){return {track:r,stream:{url:"https://example.org/%s/"+r.external_id,duration:100}}}}`, version)
	}
	status, err := f.InstallPluginBytes(ctx, "live.js", code("old"), "")
	if err != nil {
		t.Fatal(err)
	}
	songs := []store.Song{testSong("a", "a"), testSong("b", "b")}
	for i := range songs {
		songs[i].Source = "live"
		songs[i] = store.NormalizeSong(songs[i])
	}
	if _, err := s.Play(ctx, PlayInput{Queue: songs}); err != nil {
		t.Fatal(err)
	}
	load := waitLoad(t, engine, 1)
	engine.emit(EngineEvent{PlaybackID: load.id, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying})
	waitState(t, s, media.StatePlaying)
	if err := s.call(ctx, func() error {
		s.onTick()
		if s.lastProgressSave.IsZero() {
			return errors.New("short track left progress check due")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 2*time.Second, func() bool {
		var ready bool
		s.call(ctx, func() error { ready = s.prefetch.Matches(songs[1].ID, s.now()); return nil })
		return ready
	})
	if err := os.WriteFile(status.Path, code("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.ReloadPlugin(ctx, "live"); err != nil {
		t.Fatal(err)
	}
	if err := s.call(ctx, func() error {
		if s.prefetch.Matches(songs[1].ID, s.now()) || s.prefetchKey != "" || s.prefetchCancel != nil {
			return errors.New("cached prefetch survived reload")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Next(ctx); err != nil {
		t.Fatal(err)
	}
	if next := waitLoad(t, engine, 2); next.url != "https://example.org/new/b" {
		t.Fatal(next)
	}
	for _, op := range []string{"disable", "remove"} {
		pending, cancel := context.WithCancel(ctx)
		if err := s.call(ctx, func() error {
			s.prefetchCancel = cancel
			s.prefetchSource = "live"
			_, s.prefetchGen = s.svc.Sources().Lookup("live")
			s.prefetchKey = "pending"
			return nil
		}); err != nil {
			cancel()
			t.Fatal(err)
		}
		if op == "disable" {
			_, err = f.SetPluginEnabled(ctx, "live", false)
		} else {
			err = f.RemovePlugin(ctx, "live")
		}
		if err != nil || pending.Err() == nil {
			cancel()
			t.Fatal(op, err)
		}
		cancel()
		if op == "disable" {
			if _, err = f.SetPluginEnabled(ctx, "live", true); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestPluginProbeCancelledAndBundleCleanupWarning(t *testing.T) {
	dir := t.TempDir()
	bundle := filepath.Join(dir, "plugins", "bundle")
	if err := os.MkdirAll(bundle, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "index.js"), []byte(`exports.manifest={id:"bundle"}`), 0600); err != nil {
		t.Fatal(err)
	}
	s := openTestSession(t, newFakeEngine(), nil, func(o *OpenOptions) { o.DataDir = dir })
	f := s.Features()
	events, unsubscribe := f.Subscribe()
	defer unsubscribe()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if _, err := f.InstallPluginBytes(ctx, "spin.js", []byte(`while(true){}`), ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "plugins", "spin.js")); !os.IsNotExist(err) || len(events) != 0 {
		t.Fatal(err, len(events))
	}
	icon := filepath.Join(bundle, "icon.svg")
	if err := os.Mkdir(icon, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(icon, "keep"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := f.RemovePlugin(t.Context(), "bundle"); err != nil {
		t.Fatal(err)
	}
	if s.svc.Sources().Get("bundle") != nil || len(s.plugins.List()) != 0 || len(events) != 1 || <-events != "all.changed" {
		t.Fatal("removal was not published")
	}
}

func TestSearchSessionDeletionAndLateResponse(t *testing.T) {
	ctx := t.Context()
	entered, release := make(chan struct{}), make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	s := openTestSession(t, newFakeEngine(), nil, func(o *OpenOptions) { o.PluginOptions = &plugin.ManagerOptions{AllowLoopbackForTest: true} })
	f := s.Features()
	code := fmt.Appendf(nil, `exports.manifest={id:"late",capabilities:["search"],network:{allowed_hosts:["127.0.0.1"]}};
 exports.search=q=>{
  if(q==="late")host.http.request({url:%q});
  if(q==="delete")host.session.delete("sid");
  else if(q==="clear")host.session.clear();
  else host.session.set({sid:q});
  return {candidates:[]}
 }`, server.URL)
	if _, err := f.InstallPluginBytes(ctx, "late.js", code, ""); err != nil {
		t.Fatal(err)
	}
	search := func(q string) error { _, err := s.Search(ctx, q, 1, "late"); return err }
	for _, op := range []string{"delete", "clear"} {
		if err := search("old"); err != nil {
			t.Fatal(err)
		}
		if err := search(op); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store().LoadAccount("late"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("%s left persisted cookies: %v", op, err)
		}
	}
	old := s.svc.Sources().Get("late")
	done := make(chan error, 1)
	go func() { done <- search("late") }()
	select {
	case <-entered:
	case err := <-done:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("search did not start")
	}
	for _, enabled := range []bool{false, true} {
		if _, err := f.SetPluginEnabled(ctx, "late", enabled); err != nil {
			t.Fatal(err)
		}
	}
	if err := search("new"); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	persister, ok := source.AsSessionPersister(old)
	if !ok {
		t.Fatal("missing session persistence")
	}
	if saved, err := persister.PersistSession(s.Store()); saved || err != nil {
		t.Fatal(saved, err)
	}
	if data, err := s.Store().LoadAccount("late"); err != nil || string(data) != `{"sid":"new"}` {
		t.Fatal(string(data), err)
	}
}

func TestSnapshotIsolatesPluginExtra(t *testing.T) {
	song := store.Song{Source: "demo", RemoteID: "7", Extra: map[string]any{"nested": []any{"live"}}}
	s := &Session{}
	s.snap.Player.Queue = []store.Song{song}
	s.snap.Player.ShuffleBase = []store.Song{song}
	s.snap.Player.Current = &song
	s.snap.LastEnded.Track = &song
	view := s.Snapshot()
	for _, item := range []*store.Song{view.Player.Current, view.LastEnded.Track, &view.Player.Queue[0], &view.Player.ShuffleBase[0]} {
		item.Extra["nested"].([]any)[0] = "mutated"
		if song.Extra["nested"].([]any)[0] != "live" {
			t.Fatal("snapshot shared live plugin metadata")
		}
	}
}
