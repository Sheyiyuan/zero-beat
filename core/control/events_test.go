package control

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
)

func TestEventLogBatchesAndWakesAllReaders(t *testing.T) {
	log := NewEventLog()
	log.Append("track_started", "old track")
	initial, first := log.Read("")
	_, second := log.Read(initial.Cursor)
	if initial.Reset != "" || initial.Events == nil || len(initial.Events) != 0 || initial.Cursor == "" {
		t.Fatalf("initial read should start at the tail: %+v", initial)
	}

	payload := map[string]string{"song_id": "song-2"}
	log.Append("track_started", payload)
	payload["song_id"] = "mutated"
	log.Append("paused", nil)
	select {
	case <-first:
	default:
		t.Fatal("first reader was not notified")
	}
	select {
	case <-second:
	default:
		t.Fatal("second reader was not notified")
	}

	batch, next := log.Read(initial.Cursor)
	if batch.Reset != "" || len(batch.Events) != 2 || batch.Cursor == initial.Cursor {
		t.Fatalf("unexpected batch: %+v", batch)
	}
	started, paused := batch.Events[0], batch.Events[1]
	if started.Seq != 2 || started.Type != "track_started" || started.Time.IsZero() || string(started.Data) != `{"song_id":"song-2"}` {
		t.Fatalf("unexpected start event: %+v", started)
	}
	if paused.Seq != 3 || paused.Type != "paused" || string(paused.Data) != "null" {
		t.Fatalf("unexpected pause event: %+v", paused)
	}
	select {
	case <-next:
		t.Fatal("notification should wait for an append after the read")
	default:
	}
	started.Data[0] = '['
	again, _ := log.Read(initial.Cursor)
	if !json.Valid(again.Events[0].Data) {
		t.Fatal("mutating a returned batch changed the log")
	}
}

func TestEventLogCursorResetsAndRetentionBoundary(t *testing.T) {
	log := NewEventLog()
	oldest, _ := log.Read("")
	log.Append("track_started", nil)
	boundary, _ := log.Read("")
	for range eventLogCapacity {
		log.Append("track_started", nil)
	}
	retained, _ := log.Read(boundary.Cursor)
	if retained.Reset != "" || len(retained.Events) != eventLogCapacity || retained.Events[0].Seq != 2 || retained.Events[eventLogCapacity-1].Seq != eventLogCapacity+1 {
		t.Fatalf("cursor at the retention boundary should give all retained events: %s (%d events)", retained.Reset, len(retained.Events))
	}

	foreign, _ := NewEventLog().Read("")
	instance, _, _ := strings.Cut(retained.Cursor, ":")
	for _, tc := range []struct {
		cursor string
		reset  string
	}{
		{oldest.Cursor, "cursor_expired"},
		{foreign.Cursor, "instance_changed"},
		{"nonsense", "invalid_cursor"},
		{strings.Repeat("z", len(instance)) + ":1", "invalid_cursor"},
		{instance + ":10000", "invalid_cursor"},
	} {
		batch, _ := log.Read(tc.cursor)
		if batch.Reset != tc.reset || len(batch.Events) != 0 || batch.Events == nil || batch.Cursor != retained.Cursor {
			t.Errorf("read %q = %+v, want reset %q at tail", tc.cursor, batch, tc.reset)
		}
	}
}

func TestEventLogConcurrentReadsAndAppends(t *testing.T) {
	log := NewEventLog()
	initial, _ := log.Read("")
	var wg sync.WaitGroup
	const workers = 16
	const writesPerWorker = 8
	for range workers {
		wg.Go(func() {
			for range writesPerWorker {
				log.Append("paused", nil)
				log.Read(initial.Cursor)
			}
		})
	}
	wg.Wait()
	batch, _ := log.Read(initial.Cursor)
	if batch.Reset != "" || len(batch.Events) != workers*writesPerWorker {
		t.Fatalf("concurrent appends should all be retained: %s (%d events)", batch.Reset, len(batch.Events))
	}
	for i, event := range batch.Events {
		if event.Seq != uint64(i+1) {
			t.Fatalf("event at %d has sequence %d", i, event.Seq)
		}
	}
}

func TestStandardEventConstants(t *testing.T) {
	if EventUIActivate != "ui.activate" {
		t.Fatalf("EventUIActivate = %q, want ui.activate", EventUIActivate)
	}
	if EventPlaybackSeeked != "playback.seeked" {
		t.Fatalf("EventPlaybackSeeked = %q, want playback.seeked", EventPlaybackSeeked)
	}
	if EventPlaybackFailed != "playback.failed" {
		t.Fatalf("EventPlaybackFailed = %q, want playback.failed", EventPlaybackFailed)
	}
	if EventTrackEnded != "track.ended" {
		t.Fatalf("EventTrackEnded = %q, want track.ended", EventTrackEnded)
	}
	if EventQueueEnded != "queue.ended" {
		t.Fatalf("EventQueueEnded = %q, want queue.ended", EventQueueEnded)
	}
	if EventActivePlaylistChanged != "active_playlist_changed" {
		t.Fatalf("EventActivePlaylistChanged = %q, want active_playlist_changed", EventActivePlaylistChanged)
	}
}
