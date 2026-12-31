package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestCancelledMutationsAndProbe(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	reg := source.NewRegistry()
	m := NewManager(ManagerOptions{Dir: dir, Sources: reg})
	code := []byte(`exports.manifest={id:"keep"}`)
	st, err := m.InstallFromBytes(ctx, "keep.js", code, "")
	if err != nil {
		t.Fatal(err)
	}
	original := reg.Get("keep")
	statePath := filepath.Join(dir, "state.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(context.Context) error{
		m.LoadAll,
		func(ctx context.Context) error { _, err := m.InstallFromBytes(ctx, "keep.js", code, "new"); return err },
		func(ctx context.Context) error { _, err := m.Reload(ctx, "keep"); return err },
		func(ctx context.Context) error { _, err := m.SetEnabled(ctx, "keep", false); return err },
		func(ctx context.Context) error { return m.Remove(ctx, "keep") },
	} {
		cancelled, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		done := make(chan error, 1)
		go func() { done <- mutate(cancelled) }()
		cancel()
		m.mu.Unlock()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(st.Path, []byte(`while(true){}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, probe := range []func(context.Context) error{m.LoadAll, func(ctx context.Context) error { _, err := m.Reload(ctx, "keep"); return err }} {
		deadline, cancel := context.WithTimeout(ctx, 35*time.Millisecond)
		start := time.Now()
		err := probe(deadline)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
			t.Fatal(err)
		}
	}
	if data, err := os.ReadFile(statePath); err != nil || string(data) != string(state) || reg.Get("keep") != original || m.List()[0] != st {
		t.Fatal(string(data), err, m.List())
	}
	if _, err := m.InstallFromBytes(ctx, "bad/path.js", code, ""); !errors.Is(err, ErrInvalidParams) {
		t.Fatal(err)
	}
}

func TestColdBrokenOwnershipPruneAndRepair(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	reg := source.NewRegistry()
	opts := ManagerOptions{Dir: dir, Sources: reg}
	m := NewManager(opts)
	const url = "https://example.org/pkg"
	for _, id := range []string{"reload", "remove", "replace", "disable", "gone"} {
		st, err := m.InstallFromBytes(ctx, id+"-custom.js", fmt.Appendf(nil, `exports.manifest={id:%q}`, id), url)
		if err != nil {
			t.Fatal(err)
		}
		if id == "gone" {
			err = os.Remove(st.Path)
		} else {
			err = os.WriteFile(st.Path, []byte("broken !"), 0600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	m.Close()
	m = NewManager(opts)
	if err := m.LoadAll(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.List()) != 4 || len(reg.All()) != 0 {
		t.Fatal(m.List())
	}
	for _, st := range m.List() {
		if st.ID == "" || st.Error == "" || st.Enabled || st.SourceURL != url || st.InstalledAt.IsZero() || m.plugins[st.ID].pool != nil {
			t.Fatalf("%+v", st)
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "state.json")); err != nil || strings.Contains(string(data), "gone") {
		t.Fatal(string(data), err)
	}
	if err := m.Remove(ctx, "remove"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "remove-custom.js")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := m.SetEnabled(ctx, "disable", false); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"reload", "disable"} {
		if err := os.WriteFile(filepath.Join(dir, id+"-custom.js"), fmt.Appendf(nil, `exports.manifest={id:%q}`, id), 0600); err != nil {
			t.Fatal(err)
		}
		st, err := m.Reload(ctx, id)
		if err != nil || st.Error != "" || st.Enabled != (id == "reload") || (reg.Get(source.ID(id)) != nil) != st.Enabled {
			t.Fatal(st, err)
		}
	}
	if st, err := m.InstallFromBytes(ctx, "replace-custom.js", []byte(`exports.manifest={id:"replace"}`), ""); err != nil || st.SourceURL != url || !st.Enabled || reg.Get("replace") == nil {
		t.Fatal(st, err)
	}
}

func TestBrokenFileWithAmbiguousOwners(t *testing.T) {
	dir := t.TempDir()
	for path, data := range map[string]string{"bad.js": "bad !", "state.json": `{"a":{"file":"bad.js"},"b":{"file":"bad.js"}}`} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	m := NewManager(ManagerOptions{Dir: dir, Sources: source.NewRegistry()})
	if err := m.LoadAll(t.Context()); err != nil || len(m.List()) != 1 || m.List()[0].ID != "" || len(m.plugins) != 0 {
		t.Fatal(err, m.List())
	}
}

type accountStore map[string][]byte

func (a accountStore) DeleteAccount(id string) error { delete(a, id); return nil }

func (a accountStore) LoadAccount(id string) ([]byte, error) { return a[id], nil }
func (a accountStore) SaveAccount(id string, p []byte) error { a[id] = p; return nil }

func TestCorruptAccountAndFlushBeforeDetach(t *testing.T) {
	ctx := t.Context()
	reg := source.NewRegistry()
	db := accountStore{"test": []byte("{")}
	m := NewManager(ManagerOptions{Dir: t.TempDir(), Sources: reg, Store: db})
	code := []byte(`exports.manifest={id:"test"};exports.trackKind=()=>"episode"`)
	if _, err := m.InstallFromBytes(ctx, "file.js", code, ""); err != nil || reg.Get("test").LoggedIn() {
		t.Fatal(err)
	}
	ref := source.Ref{Source: "test", ExternalID: "f"}
	if !reg.IsEpisode(ref) {
		t.Fatal("missing initial kind")
	}
	if _, err := m.InstallFromBytes(ctx, "file.js", []byte(`exports.manifest={id:"test"};exports.trackKind=()=>"track"`), ""); err != nil || reg.IsEpisode(ref) {
		t.Fatal("stale classification", err)
	}
	for _, op := range []string{"reload", "disable", "remove"} {
		reg.Get("test").SetSession(map[string]string{"sid": op})
		var err error
		switch op {
		case "reload":
			_, err = m.Reload(ctx, "test")
		case "disable":
			_, err = m.SetEnabled(ctx, "test", false)
		case "remove":
			err = m.Remove(ctx, "test")
		}
		var got map[string]string
		if err != nil || json.Unmarshal(db["test"], &got) != nil || got["sid"] != op {
			t.Fatal(op, err, got)
		}
		if op == "disable" {
			if _, err = m.SetEnabled(ctx, "test", true); err != nil || reg.Get("test").Session()["sid"] != op {
				t.Fatal(err)
			}
		}
	}
}

func TestRetireClosesIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	server.Start()
	defer server.Close()
	reg := source.NewRegistry()
	m := NewManager(ManagerOptions{Dir: t.TempDir(), Sources: reg, AllowLoopbackForTest: true})
	code := fmt.Appendf(nil, `exports.manifest={id:"http",network:{allowed_hosts:["127.0.0.1"]}};exports.search=()=>{host.http.request({url:%q});return {}}`, server.URL)
	if _, err := m.InstallFromBytes(t.Context(), "http.js", code, ""); err != nil {
		t.Fatal(err)
	}
	for _, reload := range []bool{true, false} {
		if _, err := reg.Get("http").Search(t.Context(), "q", 1); err != nil {
			t.Fatal(err)
		}
		select {
		case <-closed:
			t.Fatal("connection closed before retirement")
		default:
		}
		if reload {
			if _, err := m.Reload(t.Context(), "http"); err != nil {
				t.Fatal(err)
			}
		} else {
			m.Close()
		}
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatal("idle connection left open")
		}
	}
}
