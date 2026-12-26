package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureLogs(t *testing.T) *lockedBuffer {
	t.Helper()
	prevOut := log.Writer()
	prevFlags := log.Flags()
	buf := &lockedBuffer{}
	log.SetOutput(buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return buf
}

func TestRedactSecrets(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		noLeaks  []string
		contains []string
	}{
		{
			name:     "url",
			input:    "fetch https://music.163.com/song?id=1&token=xyz failed",
			noLeaks:  []string{"music.163.com", "xyz"},
			contains: []string{"[url]"},
		},
		{
			name:     "headers",
			input:    "Authorization: Bearer abcdef1234567890\nCookie: MUSIC_U=mycookie; bili_jct=myjct",
			noLeaks:  []string{"abcdef1234567890", "mycookie", "myjct"},
			contains: []string{"Authorization: [redacted]", "Cookie: [redacted]"},
		},
		{
			name:     "key_values",
			input:    "MUSIC_U=secret_u SESSDATA=secret_s bili_jct=secret_j token=secret_t",
			noLeaks:  []string{"secret_u", "secret_s", "secret_j", "secret_t"},
			contains: []string{"MUSIC_U=[redacted]", "SESSDATA=[redacted]", "bili_jct=[redacted]", "token=[redacted]"},
		},
		{
			name:     "bearer_and_jwt",
			input:    "Bearer very_long_secret_token_value jwt eyJhbGciOiJIUzI1NiJ9.payload123456.sig123456",
			noLeaks:  []string{"very_long_secret_token_value", "eyJhbGciOiJIUzI1NiJ9", "payload123456"},
			contains: []string{"Bearer [redacted]", "[redacted]"},
		},
		{
			name:     "safe_diagnostic",
			input:    "rpc: err method=player.play dur=15ms code=-32010 cause=netease: 取流失败",
			contains: []string{"rpc: err method=player.play dur=15ms code=-32010 cause=netease: 取流失败"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Redact(tc.input)
			for _, leak := range tc.noLeaks {
				if strings.Contains(got, leak) {
					t.Fatalf("leaked %q in %q", leak, got)
				}
			}
			for _, want := range tc.contains {
				if !strings.Contains(got, want) {
					t.Fatalf("missing %q in %q", want, got)
				}
			}
		})
	}
}

func TestErrCauseClassification(t *testing.T) {
	if got := errCause(context.DeadlineExceeded); got != "deadline_exceeded" {
		t.Fatalf("deadline: got %q", got)
	}
	if got := errCause(context.Canceled); got != "canceled" {
		t.Fatalf("canceled: got %q", got)
	}
	if got := errCause(featureError{context.DeadlineExceeded}); got != "deadline_exceeded" {
		t.Fatalf("feature deadline: got %q", got)
	}
	if got := errCause(featureError{errors.New("netease failed https://secret.example MUSIC_U=sec123")}); strings.Contains(got, "secret.example") || strings.Contains(got, "sec123") || !strings.Contains(got, "[url]") {
		t.Fatalf("feature error not redacted: %q", got)
	}
}

func TestDispatchErrorAndSlowLogging(t *testing.T) {
	buf := captureLogs(t)
	prevThreshold := slowLogThreshold
	slowLogThreshold = 20 * time.Millisecond
	t.Cleanup(func() { slowLogThreshold = prevThreshold })

	fake := newFake()
	srv := startServer(t, fake)
	c := dial(t, srv)
	c.hello(t)

	// Invalid params error -> logged with method, dur, code, cause.
	res := c.call(t, 3, MethodSongs, map[string]any{"playlist_id": ""})
	errObj := object(t, res["error"])
	if int(errObj["code"].(float64)) != CodeInvalidParams {
		t.Fatalf("unexpected error: %v", res)
	}

	// Unknown method error -> logged with CodeMethodNotFound.
	res = c.call(t, 5, "no.such.method", map[string]any{})
	errObj = object(t, res["error"])
	if int(errObj["code"].(float64)) != CodeMethodNotFound {
		t.Fatalf("unexpected error: %v", res)
	}

	// Slow / cancelled request: send search, cancel it, then read both responses on one goroutine.
	fake.blockSearch = true
	c.write(t, map[string]any{"jsonrpc": Version, "id": 7, "method": MethodSearch, "params": map[string]any{"keyword": "slow", "page": 1}})
	time.Sleep(40 * time.Millisecond)
	c.write(t, map[string]any{"jsonrpc": Version, "id": 9, "method": MethodCancel, "params": map[string]any{"rpc_id": 7}})
	var canceled map[string]any
	for i := 0; i < 2; i++ {
		msg := c.read(t)
		if id, ok := msg["id"].(float64); ok && int(id) == 7 {
			canceled = msg
		}
	}
	if canceled == nil || int(object(t, canceled["error"])["code"].(float64)) != CodeCancelled {
		t.Fatalf("expected cancel: %v", canceled)
	}

	// Verify slow success path directly using a delayed session method via custom fake.
	slowFake := &slowResumeSession{fakeSession: newFake(), delay: 35 * time.Millisecond}
	slowSrv, err := Serve(slowFake, NewRemoteEngine(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(slowSrv.Shutdown)
	sc := dial(t, slowSrv)
	sc.hello(t)
	okRes := sc.call(t, 11, MethodResume, map[string]any{})
	if okRes["error"] != nil {
		t.Fatalf("slow resume error: %v", okRes)
	}

	logs := buf.String()
	for _, want := range []string{
		"rpc: err method=library.songs",
		"code=-32602",
		"rpc: err method=no.such.method",
		"code=-32601",
		"rpc: err method=search.query",
		"cause=canceled",
		"rpc: slow method=player.resume",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in logs:\n%s", want, logs)
		}
	}
}

type slowResumeSession struct {
	*fakeSession
	delay time.Duration
}

func (s *slowResumeSession) Resume(ctx context.Context) error {
	select {
	case <-time.After(s.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestConnDropLogging(t *testing.T) {
	buf := captureLogs(t)
	fake := newFake()
	srv := startServer(t, fake)

	// 1. Frame too large triggers read drop log.
	early := dial(t, srv)
	blob := make([]byte, MaxHelloFrame+1)
	for i := range blob {
		blob[i] = 'x'
	}
	_ = early.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, _ = early.conn.Write(append(blob, '\n'))
	assertClosed(t, early.conn)

	// 2. Outbound queue overflow triggers drop log.
	c := dial(t, srv)
	c.hello(t)
	srv.gateMu.Lock()
	srv.gate = make(chan struct{})
	srv.gateMu.Unlock()
	snap := fake.Snapshot()
	for i := 0; i < ReliableQueue+2; i++ {
		if !srv.publish(snap) {
			break
		}
	}
	assertClosed(t, c.conn)
	waitDisc(t, fake)

	// 3. writeLoop write error triggers write drop log.
	srv.gateMu.Lock()
	srv.gate = nil
	srv.gateMu.Unlock()
	sConn, pConn := net.Pipe()
	_ = pConn.Close()
	cc := newClientConn(srv, sConn)
	cc.out.push([]byte("hello\n"), nil)
	cc.writeLoop()
	cc.close()

	logs := buf.String()
	for _, want := range []string{
		"rpc: read drop authed=false err=rpc: frame too large",
		"rpc: drop op=enqueue",
		"err=rpc: queue overflow",
		"rpc: write drop err=",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in logs:\n%s", want, logs)
		}
	}
}

func TestEngineLoadAndFailedLogging(t *testing.T) {
	buf := captureLogs(t)
	srv, engine := startServerEngine(t, newFake())
	c := dial(t, srv)
	c.hello(t)

	// 1. engine.load rejected.
	go func() {
		msg := c.read(t)
		c.write(t, map[string]any{
			"jsonrpc": Version,
			"id":      msg["id"],
			"result":  map[string]any{"accepted": false, "playback_id": "pb_rej"},
		})
	}()
	if err := engine.Load(context.Background(), "pb_rej", media.Stream{URL: "https://cdn.example/secret"}, 0, session.PlayIntent{}); err == nil {
		t.Fatal("expected load rejection error")
	}

	// 2. engine.load error with sensitive content.
	go func() {
		msg := c.read(t)
		c.write(t, map[string]any{
			"jsonrpc": Version,
			"id":      msg["id"],
			"error": map[string]any{
				"code":    CodeUnavailable,
				"message": "open https://cdn.example/a.mp3 MUSIC_U=secret_val failed",
				"data":    map[string]any{},
			},
		})
	}()
	if err := engine.Load(context.Background(), "pb_err", media.Stream{URL: "https://cdn.example/secret"}, 0, session.PlayIntent{}); err == nil {
		t.Fatal("expected load error")
	}

	// 3. Incoming engine.failed event with URL and secret.
	raw, _ := json.Marshal(map[string]any{
		"playback_id": "pb_fail",
		"seq":         2,
		"error":       "codec error at https://stream.example/track.flac Authorization: Bearer topsecret123456",
	})
	item, ok := eventFromParams(EventEngineFailed, raw)
	if !ok || item.ev.Err == nil {
		t.Fatalf("expected failed event item, got ok=%v item=%+v", ok, item)
	}

	logs := buf.String()
	for _, want := range []string{
		"rpc: engine.load rejected playback_id=pb_rej",
		"rpc: engine.load failed playback_id=pb_err err=open [url] MUSIC_U=[redacted] failed",
		"rpc: engine.failed playback_id=pb_fail err=codec error at [url] Authorization: [redacted]",
	} {
		if !strings.Contains(logs, want) {
			t.Fatalf("missing %q in logs:\n%s", want, logs)
		}
	}
	for _, leak := range []string{"cdn.example", "secret_val", "stream.example", "topsecret123456"} {
		if strings.Contains(logs, leak) {
			t.Fatalf("leaked %q in logs:\n%s", leak, logs)
		}
	}
}
