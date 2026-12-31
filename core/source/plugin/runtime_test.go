package plugin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

func testPool(t *testing.T, script string, opts ManagerOptions) *vmPool {
	t.Helper()
	p, err := compile(t.Context(), "test.js", []byte(script), opts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func TestManifest(t *testing.T) {
	for _, id := range []string{"", "a.b", "A", "local", "lrclib", "_a", "-x", strings.Repeat("a", 33)} {
		if _, err := compile(t.Context(), "test.js", fmt.Appendf(nil, `exports.manifest={id:%q}`, id), ManagerOptions{}); err == nil {
			t.Errorf("accepted id %q", id)
		}
	}
	for _, host := range []string{"", "*", "*.com", "bad*host", "*.127.0.0.1", "https://host", "host/path", "host:90", "example..org", "a%00.com"} {
		m := PluginManifest{ID: "demo"}
		m.Network.AllowedHosts = []string{host}
		if err := m.validate(); err == nil {
			t.Errorf("accepted host %q", host)
		}
	}
	if _, err := compile(t.Context(), "large.js", make([]byte, maxScriptSize+1), ManagerOptions{}); err == nil {
		t.Fatal("oversized script")
	}
	p := testPool(t, `exports.manifest={id:"a-b_0",timeout_ms:90000,network:{allowed_hosts:["*.Example.Org","example.com"]}}`, ManagerOptions{})
	if p.manifest.TimeoutMS != 60000 || p.manifest.Kind != "source" || len(p.idle) != 0 {
		t.Fatal(p.manifest)
	}
	for raw, want := range map[string]bool{"https://a.example.org": true, "https://example.org": false, "https://example.com": true, "http://example.com": false, "https://notexample.org": false, "https://example.com.evil.test": false, "https://name@example.com": false, "file:///tmp/foo": false} {
		u, err := url.Parse(raw)
		if err != nil || (p.network.checkURL(u) == nil) != want {
			t.Errorf("bad URL decision %s", raw)
		}
	}
}

func TestTimeoutInterruptAndDiscard(t *testing.T) {
	p := testPool(t, `
 let dirty=false;
 return {manifest:{id:"slow",timeout_ms:100},run(loop){
   if(loop){dirty=true;while(true){}}
   return dirty;
 }};
 `, ManagerOptions{MaxVMs: 1})
	start := time.Now()
	if _, err := p.call(t.Context(), "run", true); !errors.Is(err, ErrPluginTimeout) || time.Since(start) > 2*time.Second || len(p.idle) != 0 {
		t.Fatalf("interrupt after %s: %v", time.Since(start), err)
	}
	if value, err := invoke[bool](t.Context(), p, "run", false); err != nil || value || len(p.idle) != 1 {
		t.Fatal(value, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := p.call(ctx, "run", true); !errors.Is(err, context.DeadlineExceeded) || len(p.idle) != 0 {
		t.Fatal(err)
	}
	p.slots <- struct{}{}
	ctx, cancel = context.WithCancel(t.Context())
	cancel()
	if _, err := p.call(ctx, "run", false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	<-p.slots
}

func TestHostState(t *testing.T) {
	const script = `
 module.exports={manifest:{id:"cache"},
   put(){
    if(!Object.isFrozen(host)||!Object.isFrozen(host.http)||!Object.isFrozen(host.crypto))throw Error("host mutable");
    host.session.set({x:"a",keep:"y"});
    host.session.set({x:"b"});
    host.session.delete("keep");
    host.session.get().x="changed";
    host.cache.set("item",{x:1},60000);
    host.cache.get("item").x=5;
    host.cache.set("expire","soon",5);
    host.log.warn("warn");host.log.debug("debug");
   },
   get(){
    const v=host.cache.get("item");
    return [v&&v.x,host.session.get().x,host.session.get().keep,host.cache.get("expire")];
   },
   clear(){host.session.clear();host.cache.delete("item")},
   util(){
    const u=host.util;
    return [u.urlDecode(u.urlEncode("a + b")),u.htmlUnescape("&amp;"),u.parseURL("https://example.org/a?x=42").query.x,u.nowMs()>0];
   }
 }
 `
	p := testPool(t, script, ManagerOptions{})
	other := testPool(t, script, ManagerOptions{})
	if err := p.action(t.Context(), "put"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	const empty = `[null,null,null,null]`
	check := func(pool *vmPool, name, want string) {
		t.Helper()
		raw, err := pool.call(t.Context(), name)
		if err != nil || string(raw) != want {
			t.Fatalf("%s = %s %v", name, raw, err)
		}
	}
	check(other, "get", empty)
	check(p, "get", `[1,"b",null,null]`)
	check(p, "util", `["a + b","&","42",true]`)
	if p.state.logs[0] != "warn warn" || p.state.logs[1] != "debug debug" {
		t.Fatal(p.state.logs)
	}
	if err := p.action(t.Context(), "clear"); err != nil {
		t.Fatal(err)
	}
	check(p, "get", empty)
	for i := range 1024 {
		p.state.put(fmt.Sprint(i), []byte("1"), 0)
	}
	if len(p.state.cache) != 512 {
		t.Fatal(len(p.state.cache))
	}
}

func TestHTTPPolicy(t *testing.T) {
	blocked := testPool(t, `exports.manifest={id:"nohttp"};exports.get=url=>host.http.request({url});`, ManagerOptions{})
	if _, err := blocked.call(t.Context(), "get", "https://example.org/"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatal(err)
	}
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.169.254", "fe80::1", "fc00::1", "0.0.0.0", "::", "224.0.0.1", "ff02::1", "::ffff:127.0.0.1"} {
		if _, err := blocked.network.dial(t.Context(), "tcp", net.JoinHostPort(ip, "443")); err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Errorf("%s: %v", ip, err)
		}
	}
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, "https://forbidden.example/no", http.StatusFound)
		case "/hop":
			http.Redirect(w, r, "/redirect", http.StatusFound)
		case "/large":
			io.WriteString(w, strings.Repeat("x", maxResponseSize+1))
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			w.Header().Set("X-Test", "yes")
			fmt.Fprintf(w, "%s:%s:%s", r.Method, r.Header.Get("Cookie"), b)
		}
	}))
	defer server.Close()
	p := testPool(t, `exports.manifest={id:"http",network:{allowed_hosts:["127.0.0.1"]},netguard:{foreground_interval_ms:-1}};
 exports.request=opts=>host.http.request(opts);`, ManagerOptions{AllowLoopbackForTest: true})
	if _, err := p.call(t.Context(), "request", requestOptions{URL: server.URL + "/hop"}); err == nil || !strings.Contains(err.Error(), "not allowed") || hits.Load() != 2 {
		t.Fatal(hits.Load(), err)
	}
	no := false
	result, err := invoke[response](t.Context(), p, "request", requestOptions{URL: server.URL + "/redirect", FollowRedirects: &no})
	if err != nil || result.Status != 302 || result.FinalURL != server.URL+"/redirect" {
		t.Fatal(result, err)
	}
	if _, err = p.call(t.Context(), "request", requestOptions{URL: server.URL + "/large"}); err == nil || !strings.Contains(err.Error(), "8 MiB") {
		t.Fatal(err)
	}
	p.state.account.setSession(map[string]string{"sid": "secret"}, true)
	result, err = invoke[response](t.Context(), p, "request", requestOptions{URL: server.URL + "/echo", Method: "put", BodyBase64: "b2s=", Cookies: map[string]string{"sid": "new"}})
	if err != nil || result.Body != "PUT:sid=new:ok" || result.Headers["X-Test"] != "yes" || result.BodyBase64 != nil {
		t.Fatal(result, err)
	}
	result, err = invoke[response](t.Context(), p, "request", requestOptions{URL: server.URL + "/echo", UseSessionCookies: &no, ResponseEncoding: "base64"})
	if err != nil || result.BodyBase64 == nil || *result.BodyBase64 != "R0VUOjo=" {
		t.Fatal(result, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestGuardAndCancellation(t *testing.T) {
	var calls atomic.Int32
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if netguard.PriorityFromContext(req.Context()) != netguard.PriorityBackground {
			t.Error("lost background priority")
		}
		calls.Add(1)
		if req.URL.Path == "/wait" {
			<-req.Context().Done()
			return nil, req.Context().Err()
		}
		return &http.Response{Request: req, StatusCode: 418, Body: http.NoBody}, nil
	})
	p := testPool(t, `exports.manifest={id:"guard",timeout_ms:500,network:{allowed_hosts:["example.org"]},
 netguard:{risk_status_codes:[418],circuit_threshold:1,cooldown_base_ms:-1,background_interval_ms:-1}};
 exports.get=path=>host.http.request({url:"https://example.org/"+path,dedupe_key:path});`,
		ManagerOptions{HTTPClient: &http.Client{Transport: transport}, AllowLoopbackForTest: true})
	ctx := netguard.WithBackground(t.Context())
	if _, err := p.call(ctx, "get", "wait"); !errors.Is(err, ErrPluginTimeout) {
		t.Fatal(err)
	}
	if _, err := p.call(ctx, "get", "risk"); err == nil || !strings.Contains(err.Error(), netguard.ErrBackgroundCircuitOpen.Error()) {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestLyricsFormats(t *testing.T) {
	p := testPool(t, `return {manifest:{id:"songs"},lyrics(ref){
 switch(ref.external_id){
 case "bili":return {format:"bili_json",raw:JSON.stringify({body:[{from:1.03,to:3.25,content:"text"}]})};
 case "plain":return {format:"plain",raw:"first\nsecond",translation_raw:"1\n2"};
 case "parsed":return {lines:[{start_ms:5,end_ms:42,text:"ok",translation:"translation"}]};
 default:return {format:"unknown"};
 }
 }}`, ManagerOptions{})
	s := &PluginSource{pool: p}
	for _, id := range []string{"bili", "plain", "parsed"} {
		lines, _, err := s.Lyrics(t.Context(), source.Ref{ExternalID: id})
		if err != nil || len(lines) == 0 {
			t.Fatal(id, err)
		}
		l := lines[0]
		switch id {
		case "bili":
			if l.StartMS != 1030 || l.EndMS != 3250 || l.Text != "text" {
				t.Fatal(l)
			}
		case "plain":
			if len(lines) != 2 || lines[1].Translation != "2" {
				t.Fatal(lines)
			}
		case "parsed":
			if l.StartMS != 5 || l.EndMS != 42 || l.Translation != "translation" {
				t.Fatal(l)
			}
		}
	}
	if _, _, err := s.Lyrics(t.Context(), source.Ref{}); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func TestJSFailureReusesHealthyVM(t *testing.T) {
	p := testPool(t, `let n=0; exports.manifest={id:"errors"};
 exports.run=()=>{if(++n===1)throw Error("try again");return n};`, ManagerOptions{})
	if _, err := p.call(t.Context(), "run"); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Fatal(err)
	}
	if n, err := invoke[int](t.Context(), p, "run"); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestSharedRequestCancelOneWaiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls.Add(1)
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-release:
				return &http.Response{Request: req, StatusCode: 200, Body: io.NopCloser(strings.NewReader("done"))}, nil
			}
		})
		p := testPool(t, `exports.manifest={id:"shared",network:{allowed_hosts:["example.org"]}};
 exports.get=()=>host.http.request({url:"https://example.org/",dedupe_key:"shared"}).body;`,
			ManagerOptions{HTTPClient: &http.Client{Transport: transport}, AllowLoopbackForTest: true})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		first := make(chan error, 1)
		go func() { _, err := p.call(ctx, "get"); first <- err }()
		synctest.Wait()
		second := make(chan string, 1)
		go func() {
			result, err := invoke[string](t.Context(), p, "get")
			if err != nil {
				t.Error(err)
			}
			second <- result
		}()
		synctest.Wait()
		cancel()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		close(release)
		if result := <-second; result != "done" || calls.Load() != 1 {
			t.Fatal(result, calls.Load())
		}
	})
}
