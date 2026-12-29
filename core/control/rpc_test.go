package control

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestRPCSharesDispatchAndChecksPermissions(t *testing.T) {
	invoked := make(chan string, 1)
	rpc := NewRPC(func(message any) {
		request := message.(Invocation)
		invoked <- request.Method
		request.Respond(map[string]bool{"executed": true}, nil)
	}, NewEventLog())
	query, _ := rpc.Handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":"q1","method":"player.state"}`), AccessQuery)
	if query.Error != nil || string(query.ID) != `"q1"` || <-invoked != "player.state" {
		t.Fatalf("query response = %+v", query)
	}
	command := []byte(`{"jsonrpc":"2.0","id":2,"method":"player.next"}`)
	denied, _ := rpc.Handle(t.Context(), command, AccessQuery)
	if denied.Error == nil || denied.Error.Code != -32001 {
		t.Fatalf("read-only command response = %+v", denied)
	}
	select {
	case method := <-invoked:
		t.Fatalf("unexpected invocation for %s", method)
	default:
	}
	allowed, _ := rpc.Handle(t.Context(), command, AccessCommand)
	if allowed.Error != nil || <-invoked != "player.next" {
		t.Fatalf("command response = %+v", allowed)
	}
}

func TestRPCSubscribeAnchorsAtAcknowledgment(t *testing.T) {
	log := NewEventLog()
	rpc := NewRPC(nil, log)
	log.Append("before", nil)
	response, after := rpc.Handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":1,"method":"events.subscribe"}`), AccessQuery)
	if response.Error != nil || after == nil || *after == "" {
		t.Fatalf("subscription response = %+v, cursor %v", response, after)
	}
	log.Append("after", nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_ = rpc.Follow(ctx, *after, func(batch EventBatch) error {
		if len(batch.Events) != 1 || batch.Events[0].Type != "after" {
			t.Fatalf("first batch = %+v", batch)
		}
		cancel()
		return nil
	})
}

func TestRPCHelloAdvertisesAvailableMethods(t *testing.T) {
	rpc := NewRPC(nil, NewEventLog())
	request := []byte(`{"jsonrpc":"2.0","id":1,"method":"core.hello"}`)
	for _, access := range []Access{AccessQuery, AccessCommand} {
		response, _ := rpc.Handle(t.Context(), request, access)
		raw, err := json.Marshal(response.Result)
		if err != nil || response.Error != nil {
			t.Fatalf("hello = %+v, %v", response, err)
		}
		var caps struct {
			Query   []string `json:"query"`
			Command []string `json:"command"`
		}
		if err := json.Unmarshal(raw, &caps); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(caps.Query, "events.subscribe") ||
			!slices.Contains(caps.Query, MethodCoreInfo) ||
			!slices.Contains(caps.Query, "auth.sources") ||
			!slices.Contains(caps.Query, "auth.accounts") ||
			!slices.Contains(caps.Query, "library.song.get") ||
			!slices.Contains(caps.Query, "library.lyrics.get") ||
			!slices.Contains(caps.Query, "library.tags.get") ||
			!slices.Contains(caps.Query, "library.tags.untagged") ||
			!slices.Contains(caps.Query, "library.tags.list") ||
			!slices.Contains(caps.Query, "library.alias.get") ||
			!slices.Contains(caps.Query, "library.playlist.manage") ||
			!slices.Contains(caps.Query, "library.video_parts") ||
			!slices.Contains(caps.Query, "lyrics.get") ||
			!slices.Contains(caps.Query, "lyrics.candidates") ||
			!slices.Contains(caps.Query, "lyrics.preview") ||
			!slices.Contains(caps.Query, "clip.get") ||
			!slices.Contains(caps.Query, "download.list") ||
			!slices.Contains(caps.Query, "download.tasks") ||
			!slices.Contains(caps.Query, "sync.status") ||
			!slices.Contains(caps.Query, "sync.conflicts") ||
			!slices.Contains(caps.Query, "sync.conflict_version") ||
			!slices.Contains(caps.Query, "sync.archives") ||
			!slices.Contains(caps.Query, "sync.archive_text") ||
			!slices.Contains(caps.Query, "search.semantic") ||
			!slices.Contains(caps.Query, "history.recent") ||
			!slices.Contains(caps.Query, "history.events") ||
			!slices.Contains(caps.Query, "history.stats") ||
			!slices.Contains(caps.Query, "player.like_status") ||
			slices.Contains(caps.Command, "auth.login.start") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "auth.login.poll") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "auth.login.cancel") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "auth.logout") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "player.next") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "player.like") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "player.fm_trash") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "library.remove_song") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "library.tags.set") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "library.alias.set") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "library.playlist.hide") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "library.playlist.parts_mode") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "lyrics.bind") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "lyrics.unbind") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "lyrics.offset") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "clip.begin") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "clip.edit") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "download.start") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "download.action") != (access == AccessCommand) ||
			slices.Contains(caps.Command, "sync.action") != (access == AccessCommand) ||
			slices.Contains(caps.Command, MethodAuthReload) != (access == AccessCommand) ||
			slices.Contains(caps.Command, MethodCoreShutdown) != (access == AccessCommand) {
			t.Fatalf("capabilities for %v = %+v", access, caps)
		}
	}
}

func TestRPCCoreInfoAndShutdownPermissions(t *testing.T) {
	rpc := NewRPC(func(message any) {
		req := message.(Invocation)
		switch req.Method {
		case MethodCoreInfo:
			req.Respond(CoreInfo{
				Version:      "1.0.0",
				PID:          1234,
				DataDir:      "/tmp/zero",
				SocketPath:   "/tmp/zero/control.sock",
				WSAddr:       "127.0.0.1:9999",
				Capabilities: []string{"rpc", "events"},
			}, nil)
		case MethodCoreShutdown:
			req.Respond(map[string]bool{"shutting_down": true}, nil)
		default:
			req.Respond(nil, InvalidParams("unexpected"))
		}
	}, NewEventLog())

	infoResp, _ := rpc.Handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":1,"method":"core.info"}`), AccessQuery)
	if infoResp.Error != nil {
		t.Fatalf("core.info with query access failed: %+v", infoResp.Error)
	}
	raw, err := json.Marshal(infoResp.Result)
	if err != nil {
		t.Fatal(err)
	}
	var info CoreInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		t.Fatal(err)
	}
	if info.Version != "1.0.0" || info.PID != 1234 || info.WSAddr != "127.0.0.1:9999" {
		t.Fatalf("unexpected CoreInfo: %+v", info)
	}

	denied, _ := rpc.Handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":2,"method":"core.shutdown"}`), AccessQuery)
	if denied.Error == nil || denied.Error.Code != -32001 {
		t.Fatalf("core.shutdown should require command access: %+v", denied)
	}
	allowed, _ := rpc.Handle(t.Context(), []byte(`{"jsonrpc":"2.0","id":3,"method":"core.shutdown"}`), AccessCommand)
	if allowed.Error != nil {
		t.Fatalf("core.shutdown with command access failed: %+v", allowed.Error)
	}
}

func TestRPCMethodTimeout(t *testing.T) {
	for _, m := range []string{
		"player.fm", "player.like", "player.fm_trash", "player.like_status",
		"library.songs", "search.query",
		"auth.accounts", "auth.login.start", "auth.login.poll",
		"lyrics.get", "lyrics.candidates", "lyrics.bind",
		"clip.get", "clip.edit",
		"download.list", "download.start", "download.action",
		"sync.status", "sync.action", "sync.conflicts",
	} {
		if got := methodTimeout(m); got != 20*time.Second {
			t.Fatalf("methodTimeout(%q) = %v, want 20s", m, got)
		}
	}
	for _, m := range []string{"player.state", "player.next", "player.pause"} {
		if got := methodTimeout(m); got != DefaultTimeout {
			t.Fatalf("methodTimeout(%q) = %v, want %v", m, got, DefaultTimeout)
		}
	}
}
