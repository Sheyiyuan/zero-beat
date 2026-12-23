package tui

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

func eventTypes(events []control.Event) []string {
	types := make([]string, 0, len(events))
	for _, event := range events {
		types = append(types, event.Type)
	}
	return types
}

func TestPlaybackEventsSeparateTrackChangesFromRestarts(t *testing.T) {
	m := &Model{engine: &audio.Engine{}}
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	a := store.Song{ID: "netease:12:1", Title: "A"}
	b := store.Song{ID: "netease:34:1", Title: "B"}

	m.recordPlaybackStart(a)
	m.recordPlaybackStart(a) // A technical restart or refreshed stream.
	m.recordPlaybackPause("user")
	m.recordPlaybackPause("sleep_timer") // A duplicate paused state.
	m.recordPlaybackResume()
	m.clip = &clipState{songID: a.ID, previewing: true}
	_, _ = m.handleEngineEvent(audio.Event{Type: audio.EventEnded})
	m.clip = nil
	_, _ = m.handleEngineEvent(audio.Event{Type: audio.EventEnded})
	m.recordPlaybackStart(a) // Loop-one starts the same track again.
	m.recordPlaybackStart(b)

	batch, _ := log.Read(start.Cursor)
	want := []string{"track_changed", "playback_playing", "playback_paused", "playback_playing", "track_ended", "playback_playing", "track_changed", "playback_playing"}
	if got := eventTypes(batch.Events); !slices.Equal(got, want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	var ended trackEventData
	if err := json.Unmarshal(batch.Events[4].Data, &ended); err != nil || ended.Track == nil || ended.Track.ID != a.ID || ended.Reason != "natural_end" {
		t.Fatalf("terminal event = %+v, err = %v", ended, err)
	}
}

func TestQueueEventsTrackMembershipAndOrder(t *testing.T) {
	m := &Model{}
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	queue := []store.Song{{ID: "netease:12:1"}, {ID: "netease:34:1"}}

	m.loadQueue(queue, 0)
	m.loadQueue(queue, 1) // Choose a different index in the same queue.
	m.moveQueueItem(-1)
	m.clearQueue()
	m.clearQueue() // Already empty.
	m.setMode(modeOrdered)
	m.setMode(modeOrdered)

	batch, _ := log.Read(start.Cursor)
	if got := eventTypes(batch.Events); !slices.Equal(got, []string{"queue_changed", "queue_changed", "queue_changed", "play_mode_changed"}) {
		t.Fatalf("event types = %v", got)
	}
	for i, action := range []string{"replace", "reorder", "clear"} {
		var event struct{ Action string }
		if err := json.Unmarshal(batch.Events[i].Data, &event); err != nil || event.Action != action {
			t.Fatalf("event %d = %+v, err = %v", i, event, err)
		}
	}
}

func TestPlaylistEventsCompareSuccessfulLoadsAndPlayingSource(t *testing.T) {
	m := &Model{}
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	p := store.Playlist{ID: "local-example", Title: "Example", Count: 2}
	q := store.Playlist{ID: "local-extra", Title: "Extra"}
	a := store.Song{ID: "netease:12:1"}
	b := store.Song{ID: "netease:34:1"}

	m.Update(playlistsMsg{items: []store.Playlist{p, q}})
	m.Update(songsMsg{playlistID: p.ID, items: []store.Song{a, b}})
	m.selectPlaylist(1)
	m.selectPlaylist(0)
	m.Update(songsMsg{playlistID: p.ID, items: []store.Song{a, b}})
	m.setPlayingPlaylist(p.ID)
	m.setPlayingPlaylist(p.ID)
	m.Update(songsMsg{playlistID: p.ID, items: []store.Song{b, a}})
	p.Title = "Renamed"
	m.Update(playlistsMsg{items: []store.Playlist{p}})
	replies := make(chan control.Reply, 1)
	_, refresh := m.Update(control.Request{Kind: control.KindLibraryChanged, PlaylistID: p.ID, Reply: replies})
	if reply := <-replies; reply.Err != "" || reply.Frame != "" || refresh == nil {
		t.Fatalf("library change acknowledgment = %+v, refresh = %v", reply, refresh != nil)
	}
	m.Update(playlistsMsg{items: []store.Playlist{p}})
	m.Update(songsMsg{playlistID: p.ID, items: []store.Song{a, b}})

	batch, _ := log.Read(start.Cursor)
	want := []string{"active_playlist_changed", "playlist_changed", "playlist_changed", "playlist_changed", "playlist_changed"}
	if got := eventTypes(batch.Events); !slices.Equal(got, want) {
		t.Fatalf("event types = %v, want %v", got, want)
	}
	for i, action := range []string{"tracks_changed", "updated", "deleted", "tracks_changed"} {
		var event playlistEventData
		if err := json.Unmarshal(batch.Events[i+1].Data, &event); err != nil || event.Action != action {
			t.Fatalf("event %d = %+v, err = %v", i+1, event, err)
		}
	}
}
