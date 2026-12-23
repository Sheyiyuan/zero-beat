//go:build unix

package control

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestUnixRPCAndLegacyEventsShareCursor(t *testing.T) {
	dir := t.TempDir()
	log := NewEventLog()
	rpc := NewRPC(func(message tea.Msg) {
		request := message.(Invocation)
		log.Append("play_mode_changed", nil)
		request.Respond(nil, nil)
	}, log)
	server, err := ListenRPC(dir, rpc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	go server.Serve()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	if err := CallRPC(ctx, dir, "core.hello", nil, func(message json.RawMessage) error {
		var response RPCResponse
		if err := json.Unmarshal(message, &response); err != nil {
			return err
		}
		if response.Result == nil {
			t.Fatalf("hello without params = %+v", response)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	checkpoint, _ := log.Read("")
	err = CallRPC(ctx, dir, "player.mode", json.RawMessage(`{"mode":"ordered"}`), func(message json.RawMessage) error {
		var response RPCResponse
		if err := json.Unmarshal(message, &response); err != nil {
			return err
		}
		if response.Error != nil {
			return response.Error
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var legacy EventBatch
	if err := ReadEvents(ctx, dir, checkpoint.Cursor, false, func(batch EventBatch) error {
		legacy = batch
		return nil
	}); err != nil || len(legacy.Events) != 1 || legacy.Events[0].Type != "play_mode_changed" {
		t.Fatalf("legacy events = %+v, %v", legacy, err)
	}

	done := errors.New("received batch")
	params, _ := json.Marshal(map[string]string{"after": checkpoint.Cursor})
	err = CallRPC(ctx, dir, "events.subscribe", params, func(message json.RawMessage) error {
		var update RPCNotification
		if err := json.Unmarshal(message, &update); err != nil {
			return err
		}
		if update.Method == "" {
			return nil
		}
		if update.Method != "events.batch" || update.Params.Cursor != legacy.Cursor ||
			len(update.Params.Events) != 1 || update.Params.Events[0].Seq != legacy.Events[0].Seq {
			t.Fatalf("subscription = %+v, legacy %+v", update, legacy)
		}
		return done
	})
	if !errors.Is(err, done) {
		t.Fatalf("subscription ended with %v", err)
	}
}
