//go:build unix

package control

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

func TestEventsFollowAndReplay(t *testing.T) {
	dir := t.TempDir()
	log := NewEventLog()
	server, err := Listen(dir, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	go server.Serve()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var checkpoint EventBatch
	if err := ReadEvents(ctx, dir, "", false, func(batch EventBatch) error {
		checkpoint = batch
		return nil
	}); err != nil || checkpoint.Cursor == "" || len(checkpoint.Events) != 0 {
		t.Fatalf("initial events = %+v, %v", checkpoint, err)
	}
	log.Append("track_changed", nil)

	updates := make(chan EventBatch, 2)
	finished := make(chan error, 1)
	go func() {
		finished <- ReadEvents(ctx, dir, checkpoint.Cursor, true, func(batch EventBatch) error {
			updates <- batch
			return nil
		})
	}()
	readBatch := func() EventBatch {
		t.Helper()
		select {
		case batch := <-updates:
			return batch
		case err := <-finished:
			t.Fatalf("event stream ended early: %v", err)
		case <-ctx.Done():
			t.Fatal("event stream timed out")
		}
		return EventBatch{}
	}
	first := readBatch()
	if len(first.Events) != 1 || first.Events[0].Type != "track_changed" {
		t.Fatalf("replay = %+v", first)
	}
	log.Append("playback_paused", nil)
	second := readBatch()
	if len(second.Events) != 1 || second.Events[0].Seq != first.Events[0].Seq+1 {
		t.Fatalf("live batch = %+v", second)
	}
	server.Close()
	select {
	case err := <-finished:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("stream after server exit = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("server exit did not close the event stream")
	}
}

func TestEventSubscriberCancelsWhileIdle(t *testing.T) {
	dir := t.TempDir()
	server, err := Listen(dir, nil, NewEventLog())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Close)
	go server.Serve()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = ReadEvents(ctx, dir, "", true, func(batch EventBatch) error {
		if batch.Cursor == "" || len(batch.Events) != 0 {
			t.Fatalf("initial follow batch = %+v", batch)
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled stream = %v", err)
	}
}
