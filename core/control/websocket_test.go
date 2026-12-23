package control

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestWebSocketAuthenticationSelectsAccessAndRemovesToken(t *testing.T) {
	discovery := webSocketDiscovery{QueryToken: "query-token", CommandToken: "command-token"}
	tests := []struct {
		method string
		token  string
		access Access
		ok     bool
	}{
		{"core.hello", discovery.QueryToken, AccessQuery, true},
		{"core.hello", discovery.CommandToken, AccessCommand, true},
		{"core.hello", "wrong-token", AccessQuery, false},
		{"player.next", discovery.CommandToken, AccessQuery, false},
	}
	for _, test := range tests {
		data, err := json.Marshal(webSocketHello{
			JSONRPC: "2.0", ID: json.RawMessage("7"), Method: test.method,
			Params: map[string]json.RawMessage{
				"token": json.RawMessage(`"` + test.token + `"`),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		access, sanitized, id := authenticateWebSocket(data, discovery)
		if access != test.access || (sanitized != nil) != test.ok || string(id) != "7" {
			t.Fatalf("%s authentication returned access %v, accepted %v, id %s", test.method, access, sanitized != nil, id)
		}
		if test.ok {
			var hello webSocketHello
			if err := json.Unmarshal(sanitized, &hello); err != nil || hello.Method != "core.hello" || len(hello.Params) != 0 {
				t.Fatalf("authenticated request = %+v, %v", hello, err)
			}
		}
	}
}

func TestWebSocketDiscoveryIsPrivate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, webSocketDiscoveryFile)
	want := webSocketDiscovery{URL: "ws://127.0.0.1:1234/rpc", QueryToken: "query", CommandToken: "command"}
	info, err := writeWebSocketDiscovery(path, want)
	if err != nil {
		t.Fatal(err)
	}
	read, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, read) || (runtime.GOOS != "windows" && read.Mode().Perm() != 0o600) {
		t.Fatalf("discovery file metadata = %v", read)
	}
	if got := readWebSocketDiscovery(t, dir); got != want {
		t.Fatalf("discovery = %+v", got)
	}
}

func TestWebSocketRPCScopesOriginAndSubscriptions(t *testing.T) {
	dir := t.TempDir()
	events := NewEventLog()
	rpc := NewRPC(func(msg any) {
		call := msg.(Invocation)
		call.Respond(map[string]any{"method": call.Method}, nil)
	}, events)
	const origin = "http://localhost:8080"
	server, err := ListenWebSocket(dir, origin, rpc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	discovery := readWebSocketDiscovery(t, dir)
	if server.Addr() == "" || server.URL() != discovery.URL {
		t.Fatalf("server addr/url = %q / %q, discovery = %q", server.Addr(), server.URL(), discovery.URL)
	}
	if discovery.QueryToken == "" || discovery.CommandToken == "" || discovery.QueryToken == discovery.CommandToken {
		t.Fatal("expected distinct, nonempty query and command credentials")
	}
	if conn, response, err := websocket.DefaultDialer.Dial(discovery.URL, http.Header{"Origin": {"http://localhost:8081"}}); err == nil {
		_ = conn.Close()
		t.Fatal("WebSocket accepted a different Origin")
	} else if response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized Origin: %v, %v", response, err)
	} else {
		_ = response.Body.Close()
	}

	unauthenticated := dialWebSocket(t, discovery.URL, "")
	writeWebSocketRequest(t, unauthenticated, 1, "events.read", nil)
	if reply := readWebSocketReply(t, unauthenticated, 1); reply.Error == nil || reply.Error.Code != -32001 {
		t.Fatalf("pre-authentication request returned %+v", reply)
	}
	if _, _, err := unauthenticated.ReadMessage(); err == nil {
		t.Fatal("unauthenticated connection remained open")
	}

	observer := dialWebSocket(t, discovery.URL, "")
	writeWebSocketRequest(t, observer, 1, "core.hello", map[string]any{"token": discovery.QueryToken})
	if reply := readWebSocketReply(t, observer, 1); reply.Error != nil {
		t.Fatalf("query handshake: %+v", reply.Error)
	}
	writeWebSocketRequest(t, observer, 2, "player.next", nil)
	if reply := readWebSocketReply(t, observer, 2); reply.Error == nil || reply.Error.Code != -32001 {
		t.Fatalf("query token accepted command: %+v", reply)
	}
	writeWebSocketRequest(t, observer, 3, "events.subscribe", nil)
	if reply := readWebSocketReply(t, observer, 3); reply.Error != nil {
		t.Fatalf("subscription: %+v", reply.Error)
	}
	checkpoint := readWebSocketBatch(t, observer)
	if len(checkpoint.Events) != 0 || checkpoint.Cursor == "" {
		t.Fatalf("checkpoint = %+v", checkpoint)
	}
	events.Append("track_changed", nil)
	live := readWebSocketBatch(t, observer)
	if len(live.Events) != 1 || live.Events[0].Type != "track_changed" {
		t.Fatalf("live batch = %+v", live)
	}

	writeWebSocketRequest(t, observer, 4, "events.subscribe", map[string]any{"after": checkpoint.Cursor})
	if reply := readWebSocketReply(t, observer, 4); reply.Error != nil {
		t.Fatalf("resubscription: %+v", reply.Error)
	}
	replay := readWebSocketBatch(t, observer)
	if len(replay.Events) != 1 || replay.Events[0].Seq != live.Events[0].Seq {
		t.Fatalf("resubscription replay = %+v", replay)
	}
	events.Append("playback_paused", nil)
	if got := readWebSocketBatch(t, observer); len(got.Events) != 1 || got.Events[0].Type != "playback_paused" {
		t.Fatalf("resubscription update = %+v", got)
	}
	writeWebSocketRequest(t, observer, 5, "events.read", map[string]any{"after": live.Cursor})
	if reply := readWebSocketReply(t, observer, 5); reply.Error != nil {
		t.Fatalf("query after stream update: %+v", reply.Error)
	}

	actor := dialWebSocket(t, discovery.URL, origin)
	writeWebSocketRequest(t, actor, 1, "core.hello", map[string]any{"token": discovery.CommandToken})
	if reply := readWebSocketReply(t, actor, 1); reply.Error != nil {
		t.Fatalf("command handshake: %+v", reply.Error)
	}
	writeWebSocketRequest(t, actor, 2, "player.next", nil)
	reply := readWebSocketReply(t, actor, 2)
	result, _ := reply.Result.(map[string]any)
	if reply.Error != nil || result["method"] != "player.next" {
		t.Fatalf("command request: %+v", reply)
	}

	server.Close()
	if _, err := os.Stat(filepath.Join(dir, webSocketDiscoveryFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("discovery file after shutdown: %v", err)
	}
	if _, _, err := observer.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseGoingAway) {
		t.Fatalf("subscription close = %v", err)
	}
}

func readWebSocketDiscovery(t *testing.T, dir string) webSocketDiscovery {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, webSocketDiscoveryFile))
	if err != nil {
		t.Fatal(err)
	}
	var discovery webSocketDiscovery
	if err := json.Unmarshal(data, &discovery); err != nil {
		t.Fatal(err)
	}
	return discovery
}

func dialWebSocket(t *testing.T, url, origin string) *websocket.Conn {
	t.Helper()
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	dialer := websocket.Dialer{HandshakeTimeout: DefaultTimeout}
	conn, _, err := dialer.Dial(url, header)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func writeWebSocketRequest(t *testing.T, conn *websocket.Conn, id int, method string, params map[string]any) {
	t.Helper()
	request := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	_ = conn.SetWriteDeadline(time.Now().Add(DefaultTimeout))
	if err := conn.WriteJSON(request); err != nil {
		t.Fatal(err)
	}
}

func readWebSocketReply(t *testing.T, conn *websocket.Conn, id int) RPCResponse {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(DefaultTimeout))
	var reply RPCResponse
	if err := conn.ReadJSON(&reply); err != nil {
		t.Fatal(err)
	}
	var receivedID int
	if err := json.Unmarshal(reply.ID, &receivedID); err != nil || receivedID != id || reply.JSONRPC != "2.0" {
		t.Fatalf("wanted reply id %d, got %+v", id, reply)
	}
	return reply
}

func readWebSocketBatch(t *testing.T, conn *websocket.Conn) EventBatch {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(DefaultTimeout))
	var notification RPCNotification
	if err := conn.ReadJSON(&notification); err != nil {
		t.Fatal(err)
	}
	if notification.Method != "events.batch" || notification.JSONRPC != "2.0" {
		t.Fatalf("event notification = %+v", notification)
	}
	return notification.Params
}
