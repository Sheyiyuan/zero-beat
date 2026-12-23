package tui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

func invokePlayerRPC(t *testing.T, model *Model, method string, params any) control.Outcome {
	t.Helper()
	var raw json.RawMessage
	if params != nil {
		var err error
		raw, err = json.Marshal(params)
		if err != nil {
			t.Fatal(err)
		}
	}
	reply := make(chan control.Outcome, 1)
	model.Update(control.Invocation{Method: method, Params: raw, Reply: reply})
	select {
	case outcome := <-reply:
		return outcome
	default:
		t.Fatalf("%s did not respond on the TUI event loop", method)
		return control.Outcome{}
	}
}

func acceptedRequest(t *testing.T, outcome control.Outcome) int {
	t.Helper()
	accepted, ok := outcome.Result.(playerAccepted)
	if outcome.Error != nil || !ok || !accepted.Started || accepted.RequestID <= 0 {
		t.Fatalf("expected a playback request, got %+v (error: %v)", outcome.Result, outcome.Error)
	}
	return accepted.RequestID
}

type playerRPCMetadataSource struct {
	*fakeSource
	details func(context.Context, source.Ref) (source.Track, error)
}

func (s playerRPCMetadataSource) Track(ctx context.Context, ref source.Ref) (source.Track, error) {
	return s.details(ctx, ref)
}

func TestPlayerRPCTrackRefHydratesQueuedSongBeforePlayback(t *testing.T) {
	const id = "netease:34:1"
	for _, method := range []string{"player.play", "player.enqueue", "player.insert_next"} {
		t.Run(method, func(t *testing.T) {
			m := testLibraryRPCModel(t)
			target := source.Track{Source: source.NetEase, ExternalID: "34", Page: 1}
			m.sources = source.NewRegistry(playerRPCMetadataSource{
				fakeSource: &fakeSource{id: source.NetEase, resolved: source.Resolved{
					Track: target, Stream: source.Stream{URL: "test"},
				}},
				details: func(_ context.Context, ref source.Ref) (source.Track, error) {
					if ref.Key() != id {
						return source.Track{}, errors.New("unexpected track reference")
					}
					details := target
					details.Title, details.Artist, details.Duration = "推荐曲", "歌手", 242
					return details, nil
				},
			})
			m.loadQueue([]store.Song{app.SongFromTrack(source.Track{Source: source.NetEase, ExternalID: "12"})}, 0)
			req := libraryRPCRequest(t, t.Context(), method, map[string]any{"track_ref": publicContentTrackRef(target.Ref())})
			_, lookup := m.Update(req)
			if lookup == nil || len(m.queue) != 1 || len(req.Reply) != 0 {
				t.Fatal("metadata lookup must finish before committing the command")
			}
			_, playback := m.Update(lookup())
			if reply := libraryRPCReply(t, req); reply.Error != nil {
				t.Fatal(reply.Error)
			}
			if method != "player.play" {
				playback = m.playQueueIndex(m.queueCursor)
			}
			m.Update(playback())
			snapshot := m.playerRPCSnapshot().(map[string]any)
			current := snapshot["current"].(*controlSong)
			stored, err := m.store.Song(id)
			if current.ID != id || current.Title != "推荐曲" || current.Artist != "歌手" ||
				snapshot["duration_ms"] != int64(242000) || err != nil || stored.Title != current.Title || stored.Duration != 242 {
				t.Fatalf("current = %+v, duration = %v, stored = %+v, error = %v", current, snapshot["duration_ms"], stored, err)
			}
		})
	}
}

func TestPlayerRPCTrackRefUpdatesRestoredMetadataWithoutRestart(t *testing.T) {
	m := testLibraryRPCModel(t)
	ref := source.Ref{Source: source.NetEase, ExternalID: "34", Page: 1}
	m.sources = source.NewRegistry(playerRPCMetadataSource{
		fakeSource: &fakeSource{id: source.NetEase},
		details: func(context.Context, source.Ref) (source.Track, error) {
			return source.Track{Source: source.NetEase, ExternalID: "34", Title: "平台曲名", Artist: "歌手", Duration: 242}, nil
		},
	})
	song, err := m.store.UpsertSong(app.SongFromTrack(source.Track{Source: ref.Source, ExternalID: ref.ExternalID}))
	if err != nil {
		t.Fatal(err)
	}
	m.loadQueue([]store.Song{song}, 0)
	m.current, m.state, m.position = &song, audio.StatePaused, 12*time.Second
	revision := m.queueRevision()
	req := libraryRPCRequest(t, t.Context(), "player.insert_next", map[string]any{"track_ref": publicContentTrackRef(ref)})
	_, lookup := m.Update(req)
	if lookup == nil {
		t.Fatal("an incomplete existing row still needs lookup")
	}
	latest := song
	latest.Title = "已保存曲名"
	if _, err := m.store.UpsertSong(latest); err != nil {
		t.Fatal(err)
	}
	_, playback := m.Update(lookup())
	reply := libraryRPCReply(t, req)
	stored, err := m.store.Song(song.ID)
	if reply.Error != nil || reply.Result.(map[string]any)["changed"] != false || playback != nil ||
		m.queueRevision() != revision || m.state != audio.StatePaused || m.position != 12*time.Second ||
		m.current.Title != latest.Title || m.queue[0].Artist != "歌手" || m.duration != 242*time.Second ||
		err != nil || stored.Title != latest.Title || stored.Duration != 242 {
		t.Fatalf("restored state = %+v, reply = %+v, stored = %+v, error = %v", m.playerState(), reply, stored, err)
	}
}

func TestPlayerRPCTrackRefFallbackAndSupersededCommands(t *testing.T) {
	for _, method := range []string{"player.enqueue", "player.play", "player.insert_next"} {
		t.Run(method, func(t *testing.T) {
			m := testLibraryRPCModel(t)
			m.sources = source.NewRegistry(playerRPCMetadataSource{
				fakeSource: &fakeSource{id: source.NetEase},
				details: func(context.Context, source.Ref) (source.Track, error) {
					return source.Track{Source: source.NetEase, ExternalID: "99", Title: "另一首歌"}, nil
				},
			})
			a := app.SongFromTrack(source.Track{Source: source.NetEase, ExternalID: "12", Title: "A", Artist: "歌手", Duration: 30})
			m.loadQueue([]store.Song{a}, 0)
			ref := source.Ref{Source: source.NetEase, ExternalID: "34"}
			req := libraryRPCRequest(t, t.Context(), method, map[string]any{"track_ref": publicContentTrackRef(ref)})
			_, lookup := m.Update(req)
			if lookup == nil {
				t.Fatal("expected async lookup")
			}
			result := lookup()
			if method != "player.enqueue" {
				acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]string{"song_id": a.ID}))
			}
			m.Update(result)
			reply := libraryRPCReply(t, req)
			if method == "player.enqueue" {
				if reply.Error != nil || len(m.queue) != 2 || m.queue[1].ID != "netease:34:1" || m.queue[1].Title != "" {
					t.Fatalf("expected successful command without mismatched metadata, got %+v, queue %+v", reply, m.queue)
				}
			} else if reply.Error == nil || reply.Error.Code != -32009 || len(m.queue) != 1 || m.current.ID != a.ID {
				t.Fatalf("stale command affected playback: reply %+v, state %+v", reply, m.playerState())
			}
		})
	}
}

func TestPlayerRPCTrackRefLookupCancellationDoesNotQueue(t *testing.T) {
	m := testLibraryRPCModel(t)
	started := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.sources = source.NewRegistry(playerRPCMetadataSource{
		fakeSource: &fakeSource{id: source.NetEase},
		details: func(ctx context.Context, _ source.Ref) (source.Track, error) {
			close(started)
			<-ctx.Done()
			return source.Track{}, ctx.Err()
		},
	})
	ref := source.Ref{Source: source.NetEase, ExternalID: "34"}
	req := libraryRPCRequest(t, ctx, "player.enqueue", map[string]any{"track_ref": publicContentTrackRef(ref)})
	_, lookup := m.Update(req)
	if lookup == nil {
		t.Fatal("expected async lookup")
	}
	resolved := make(chan tea.Msg, 1)
	go func() { resolved <- lookup() }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("provider lookup did not start")
	}
	cancel()
	select {
	case metadata := <-resolved:
		m.Update(metadata)
	case <-time.After(2 * time.Second):
		t.Fatal("canceled lookup did not finish")
	}
	if reply := libraryRPCReply(t, req); reply.Error == nil || len(m.queue) != 0 {
		t.Fatalf("canceled command altered queue: reply %+v, queue %+v", reply, m.queue)
	}
}

func TestPlayerRPCRejectsStaleQueueIndex(t *testing.T) {
	m := &Model{}
	a := store.Song{ID: "netease:12:1"}
	b := store.Song{ID: "netease:34:1"}
	m.loadQueue([]store.Song{a, b}, 0)
	page := invokePlayerRPC(t, m, "player.queue", map[string]int{"offset": 1, "limit": 1})
	before := page.Result.(playerQueuePage)
	if page.Error != nil || before.Total != 2 || len(before.Items) != 1 || before.Items[0].Index != 1 {
		t.Fatalf("unexpected queue page: %+v", page)
	}
	m.queueCursor = 0
	m.moveQueueItem(1) // A keyboard operation invalidates externally observed indexes.
	for _, tc := range []struct{ method, index string }{{"player.play", "queue_index"}, {"player.queue_remove", "index"}, {"player.queue_move", "index"}} {
		outcome := invokePlayerRPC(t, m, tc.method, map[string]any{tc.index: 0, "queue_revision": before.QueueRevision, "delta": 1})
		if outcome.Error == nil || outcome.Error.Code != -32009 {
			t.Fatalf("%s with stale revision: %+v", tc.method, outcome)
		}
	}
	if m.current != nil || len(m.queue) != 2 || m.queue[0].ID != b.ID {
		t.Fatalf("stale command changed queue/playback: %+v", m.playerState())
	}
}

func TestPlayerRPCPendingRemovalCancelsWithoutAcknowledgingPlayback(t *testing.T) {
	m := &Model{}
	a := store.Song{ID: "netease:12:1", Title: "A"}
	m.loadQueue([]store.Song{a}, 0)
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	id := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": a.ID}))
	outcome := invokePlayerRPC(t, m, "player.queue_remove", map[string]any{"index": 0, "queue_revision": m.queueRevision()})
	if accepted, ok := outcome.Result.(playerAccepted); outcome.Error != nil || !ok || accepted.Started || accepted.RequestID != 0 {
		t.Fatalf("removing the only track cannot start playback: %+v", outcome)
	}
	m.Update(streamMsg{song: a, request: id, stream: source.Stream{URL: "discarded"}})
	got, _ := log.Read(start.Cursor)
	want := []string{"playback_buffering", "queue_changed", "playback_cancelled", "playback_stopped"}
	if types := eventTypes(got.Events); !slices.Equal(types, want) || m.state != audio.StateIdle || m.current != nil {
		t.Fatalf("events = %v, state = %v, current = %+v", types, m.state, m.current)
	}
	var cancelled struct {
		RequestID int `json:"request_id"`
	}
	if err := json.Unmarshal(got.Events[2].Data, &cancelled); err != nil || cancelled.RequestID != id {
		t.Fatalf("cancellation = %+v, err = %v", cancelled, err)
	}
}

func TestPlayerRPCConfirmsSameTrackAndPrefetchWithRequestIDs(t *testing.T) {
	m := &Model{}
	a := store.Song{ID: "netease:12:1", Title: "A"}
	b := store.Song{ID: "netease:34:1", Title: "B"}
	m.loadQueue([]store.Song{a, b}, 0)
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	audioStream := source.Stream{URL: "test"}
	first := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": a.ID}))
	m.Update(streamMsg{song: a, request: first, stream: audioStream})
	repeated := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": a.ID}))
	m.Update(streamMsg{song: a, request: repeated, stream: audioStream})
	m.prefetch.Set(b.ID, audioStream)
	prefetched := acceptedRequest(t, invokePlayerRPC(t, m, "player.next", nil))
	if first == repeated || repeated == prefetched || m.current == nil || m.current.ID != b.ID {
		t.Fatalf("request ids = %d, %d, %d, current = %+v", first, repeated, prefetched, m.current)
	}
	var confirmed []int
	var trackChanges []string
	batch, _ := log.Read(start.Cursor)
	for _, event := range batch.Events {
		var data trackEventData
		if err := json.Unmarshal(event.Data, &data); err != nil {
			t.Fatal(err)
		}
		if event.Type == "playback_playing" {
			confirmed = append(confirmed, data.RequestID)
		}
		if event.Type == "track_changed" {
			trackChanges = append(trackChanges, data.Track.ID)
		}
	}
	if !slices.Equal(confirmed, []int{first, repeated, prefetched}) || !slices.Equal(trackChanges, []string{a.ID, b.ID}) {
		t.Fatalf("confirmed = %v, changed = %v", confirmed, trackChanges)
	}
}

func TestPlayerRPCFailureKeepsLogicalRequestAndRedactsError(t *testing.T) {
	m := &Model{}
	a := store.Song{ID: "netease:12:1"}
	m.loadQueue([]store.Song{a}, 0)
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	id := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": a.ID}))
	err := errors.New("https://example.invalid/media?token=private")
	m.Update(streamMsg{song: a, request: id, err: err})
	if m.playRequest == id || m.playbackRequest.id != id {
		t.Fatalf("retry did not preserve logical request: attempt = %d, request = %+v", m.playRequest, m.playbackRequest)
	}
	m.Update(streamMsg{song: a, request: m.playRequest, retry: 1, err: err})
	batch, _ := log.Read(start.Cursor)
	if types := eventTypes(batch.Events); !slices.Equal(types, []string{"playback_buffering", "playback_failed"}) {
		t.Fatalf("events = %v", types)
	}
	var failed struct {
		RequestID int `json:"request_id"`
		Code      string
	}
	data := batch.Events[1].Data
	if err := json.Unmarshal(data, &failed); err != nil || failed.RequestID != id || failed.Code != "resolve_failed" || strings.Contains(string(data), "private") {
		t.Fatalf("failure = %s, err = %v", data, err)
	}
}

func TestPlayerRPCNewRequestWinsOverRestoreAndPreviousResolution(t *testing.T) {
	m := &Model{}
	a := store.Song{ID: "netease:12:1"}
	b := store.Song{ID: "netease:34:1"}
	m.loadQueue([]store.Song{a, b}, 0)
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	first := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": a.ID}))
	second := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": b.ID}))
	m.Update(queueRestoredMsg{songs: []store.Song{a}, index: 0})
	m.Update(streamMsg{song: a, request: first, stream: source.Stream{URL: "stale"}})
	m.Update(streamMsg{song: b, request: second, stream: source.Stream{URL: "active"}})
	m.Update(streamMsg{song: b, request: second, err: errors.New("duplicate")})
	batch, _ := log.Read(start.Cursor)
	want := []string{"playback_buffering", "playback_cancelled", "playback_buffering", "track_changed", "playback_playing"}
	if events := eventTypes(batch.Events); !slices.Equal(events, want) || m.state != audio.StatePlaying || len(m.queue) != 2 || m.current.ID != b.ID {
		t.Fatalf("state = %+v, events = %v", m.playerState(), events)
	}
}

func TestPlayerRPCOrderedQueueEndsAfterTerminalTrackEvent(t *testing.T) {
	m := &Model{mode: modeOrdered}
	song := store.Song{ID: "netease:12:1"}
	m.loadQueue([]store.Song{song}, 0)
	id := acceptedRequest(t, invokePlayerRPC(t, m, "player.play", map[string]any{"song_id": song.ID}))
	m.Update(streamMsg{song: song, request: id, stream: source.Stream{URL: "test"}})
	m.engine = &audio.Engine{}
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	terminal := engineEventMsg{ev: audio.Event{Type: audio.EventEnded}}
	m.Update(terminal)
	m.Update(terminal)
	batch, _ := log.Read(start.Cursor)
	if events := eventTypes(batch.Events); !slices.Equal(events, []string{"track_ended", "queue_ended"}) {
		t.Fatalf("terminal events = %v", events)
	}
}

func TestPlayerRPCSettingsAndSeekProduceEventsBeforeSnapshot(t *testing.T) {
	a := store.Song{ID: "netease:12:1", Duration: 120}
	m := &Model{current: &a, state: audio.StatePaused, duration: 120 * time.Second, position: time.Second}
	log := m.PlaybackEvents()
	start, _ := log.Read("")
	for _, action := range []struct {
		method string
		params map[string]any
	}{
		{"player.seek", map[string]any{"position_ms": 2500}},
		{"player.volume", map[string]any{"volume": 0.5}},
		{"settings.set", map[string]any{"key": "quality", "value": "lossless"}},
		{"settings.set", map[string]any{"key": "quality", "value": "lossless"}},
	} {
		if outcome := invokePlayerRPC(t, m, action.method, action.params); outcome.Error != nil {
			t.Fatalf("%s: %v", action.method, outcome.Error)
		}
	}
	snapshot := invokePlayerRPC(t, m, "player.state", nil).Result.(map[string]any)
	batch, _ := log.Read(start.Cursor)
	if events := eventTypes(batch.Events); snapshot["cursor"] != batch.Cursor || snapshot["state"] != "paused" || snapshot["position_ms"] != int64(2500) || !slices.Equal(events, []string{"playback_seeked", "playback_settings_changed", "playback_settings_changed"}) {
		t.Fatalf("snapshot = %+v, events = %v", snapshot, events)
	}
}
