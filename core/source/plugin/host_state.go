package plugin

import (
	"encoding/json"
	"html"
	"maps"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/sheyiyuan/zero-beat/core/source"
)

// A hot swap shares the account with in-flight calls, but gets a fresh cache.
type accountState struct {
	persistMu sync.Mutex
	detached  bool // guarded by persistMu
	mu        sync.Mutex
	dirty     bool
	session   map[string]string
	user      source.User
	gen       uint64
}

type hostState struct {
	account    *accountState
	mu         sync.Mutex
	cache      map[string]cacheEntry
	cacheBytes int
	logs       [64]string
	nextLog    int
}

type cacheEntry struct {
	data    json.RawMessage
	expires time.Time
}

func newHostState() *hostState {
	return &hostState{account: &accountState{session: make(map[string]string)}, cache: make(map[string]cacheEntry)}
}

func (s *accountState) cookies() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.session)
}

func (s *accountState) setSession(values map[string]string, replace bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dirty = true
	if replace {
		s.gen++
		clear(s.session)
		s.user = source.User{}
	}
	maps.Copy(s.session, values)
}

// Caller holds s.mu. Empty cookie values do not establish a session.
func (s *accountState) hasCookies() bool {
	for _, value := range s.session {
		if value != "" {
			return true
		}
	}
	return false
}

func (s *hostState) drop(key string) {
	s.cacheBytes -= len(s.cache[key].data)
	delete(s.cache, key)
}

func (s *hostState) cached(key string) json.RawMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.cache[key]
	if ok && !c.expires.IsZero() && !time.Now().Before(c.expires) {
		s.drop(key)
		return nil
	}
	return c.data
}

func (s *hostState) put(key string, data json.RawMessage, ttl int64) {
	const maxBytes = 16 << 20
	s.mu.Lock()
	defer s.mu.Unlock()
	s.drop(key)
	if len(data) > maxBytes || len(key) > 4096 {
		return
	}
	for k := range s.cache {
		if len(s.cache) < 512 && s.cacheBytes+len(data) <= maxBytes {
			break
		}
		s.drop(k)
	}
	c := cacheEntry{data: data}
	if ttl > 0 {
		c.expires = time.Now().Add(time.Duration(ttl) * time.Millisecond)
	}
	s.cache[key] = c
	s.cacheBytes += len(data)
}

func (s *hostState) logger(level string) func(string) {
	return func(msg string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.logs[s.nextLog] = level + " " + msg[:min(len(msg), 2048)]
		s.nextLog = (s.nextLog + 1) % len(s.logs)
	}
}

func (v *machine) check(err error) {
	if err != nil {
		panic(v.rt.NewTypeError("%s", err.Error()))
	}
}

func (v *machine) decode(value goja.Value, out any) {
	raw, err := v.json(value)
	v.check(err)
	v.check(json.Unmarshal(raw, out))
}

// Construct ordinary JS objects, not reflected Go maps. Neither host nor its
// namespaces can be replaced by a script or by another invocation on this VM.
func (v *machine) installHost() *goja.Object {
	rt, s := v.rt, v.state
	freeze, _ := goja.AssertFunction(rt.Get("Object").ToObject(rt).Get("freeze"))
	object := func(methods map[string]any) *goja.Object {
		obj := rt.NewObject()
		for name, fn := range methods {
			v.check(obj.Set(name, fn))
		}
		_, err := freeze(goja.Undefined(), obj)
		v.check(err)
		return obj
	}
	host := object(map[string]any{
		"session": object(map[string]any{
			"get": func() goja.Value { return v.value(s.account.cookies()) },
			"set": func(call goja.FunctionCall) goja.Value {
				var cookies map[string]string
				v.decode(call.Argument(0), &cookies)
				s.account.setSession(cookies, false)
				return goja.Undefined()
			},
			"delete": func(key string) {
				s.account.mu.Lock()
				defer s.account.mu.Unlock()
				s.account.gen++
				s.account.dirty = true
				delete(s.account.session, key)
				if !s.account.hasCookies() {
					s.account.user = source.User{}
				}
			},
			"clear": func() { s.account.setSession(nil, true) },
		}),
		"cache": object(map[string]any{
			"get": func(key string) goja.Value {
				if raw := s.cached(key); raw != nil {
					return v.value(raw)
				}
				return goja.Undefined()
			},
			"set": func(call goja.FunctionCall) goja.Value {
				data, err := v.json(call.Argument(1))
				v.check(err)
				s.put(call.Argument(0).String(), data, call.Argument(2).ToInteger())
				return goja.Undefined()
			},
			"delete": func(key string) {
				s.mu.Lock()
				defer s.mu.Unlock()
				s.drop(key)
			},
		}),
		"util": object(map[string]any{
			"htmlUnescape": html.UnescapeString,
			"urlEncode":    url.QueryEscape,
			"urlDecode":    func(raw string) string { value, err := url.QueryUnescape(raw); v.check(err); return value },
			"nowMs":        func() int64 { return time.Now().UnixMilli() },
			"parseURL": func(raw string) goja.Value {
				u, err := url.Parse(raw)
				v.check(err)
				q := make(map[string]string)
				for key, values := range u.Query() {
					q[key] = values[0]
				}
				return v.value(map[string]any{"scheme": u.Scheme, "host": u.Host, "hostname": u.Hostname(), "port": u.Port(), "path": u.Path, "query": q, "raw_query": u.RawQuery, "fragment": u.Fragment})
			},
		}),
		"log":    object(map[string]any{"debug": s.logger("debug"), "warn": s.logger("warn")}),
		"crypto": object(v.cryptoAPI()),
		"http":   object(map[string]any{"request": v.request}),
	})
	v.check(rt.GlobalObject().DefineDataProperty("host", host, goja.FLAG_FALSE, goja.FLAG_FALSE, goja.FLAG_TRUE))
	return host
}

func optionalString(call goja.FunctionCall, index int, defaultValue string) string {
	arg := call.Argument(index)
	if goja.IsUndefined(arg) || goja.IsNull(arg) {
		return defaultValue
	}
	return strings.ToLower(arg.String())
}
