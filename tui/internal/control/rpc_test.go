package control

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestRPCSharesDispatchAndChecksPermissions(t *testing.T) {
	invoked := make(chan string, 1)
	rpc := NewRPC(func(message tea.Msg) {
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
		if !slices.Contains(caps.Query, "events.subscribe") || slices.Contains(caps.Command, "player.next") != (access == AccessCommand) {
			t.Fatalf("capabilities for %v = %+v", access, caps)
		}
	}
}
