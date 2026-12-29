package tui

import (
	"crypto/sha256"

	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

// PlaybackEvents returns the event log shared with the local control server.
func (m *Model) PlaybackEvents() *control.EventLog {
	if m.playbackEvents == nil {
		m.playbackEvents = control.NewEventLog()
	}
	return m.playbackEvents
}

type trackEventData struct {
	Track      *controlSong `json:"track"`
	PlaylistID string       `json:"playlist_id"`
	Reason     string       `json:"reason,omitempty"`
	RequestID  int          `json:"request_id,omitempty"`
}

func (m *Model) appendTrackEvent(kind, reason string) {
	m.PlaybackEvents().Append(kind, trackEventData{
		Track: m.eventTrack, PlaylistID: m.eventTrackPlaylistID, Reason: reason, RequestID: m.playbackRequest.id,
	})
}

func (m *Model) recordPlaybackStart(song store.Song) {
	request := m.playbackRequest
	m.playbackRequest.pending = false
	m.playbackRequest.seekFrom = nil
	if request.quiet || (m.clip != nil && m.clip.previewing) {
		m.playbackRequest = playbackRequest{}
		return
	}
	changed := m.eventTrack == nil || m.eventTrack.ID != song.ID
	m.eventTrack = songInfo(song)
	m.eventTrackPlaylistID = m.playingPlaylistID
	if changed {
		m.appendTrackEvent("track_changed", "")
	}
	if request.seekFrom != nil {
		m.recordPlaybackSeek(*request.seekFrom, request.id)
	}
	if changed || m.eventPlaybackState != audio.StatePlaying || (request.pending && request.seekFrom == nil) {
		m.appendTrackEvent("playback_playing", request.reason)
	}
	m.eventPlaybackState = audio.StatePlaying
}

func (m *Model) recordPlaybackPause(reason string) {
	if m.eventPlaybackState != audio.StatePlaying || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.eventPlaybackState = audio.StatePaused
	m.activityPause(reason)
	m.appendTrackEvent("playback_paused", reason)
}

func (m *Model) recordPlaybackResume() {
	if m.eventTrack == nil || m.eventPlaybackState == audio.StatePlaying || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.eventPlaybackState = audio.StatePlaying
	m.activityResume()
	m.appendTrackEvent("playback_playing", "resumed")
}

func (m *Model) recordPlaybackEnd() bool {
	if m.eventTrack == nil || m.eventPlaybackState == audio.StateEnded {
		return false
	}
	m.eventPlaybackState = audio.StateEnded
	reason := "natural_end"
	if m.activeClip().EndMS > 0 {
		reason = "clip_end"
	}
	m.activityComplete(reason)
	m.appendTrackEvent("track_ended", reason)
	return true
}

func eventPlayMode(mode playMode) string {
	switch mode {
	case modeListLoop:
		return "list_loop"
	case modeLoopOne:
		return "loop_one"
	case modeShuffle:
		return "shuffle"
	case modeOrdered:
		return "ordered"
	default:
		return "unknown"
	}
}

// withQueueChange checks membership and order around an operation that may
// mutate the queue in place. Changes to the cursor and track metadata are ignored.
func (m *Model) withQueueChange(action string, update func(*player.Controller)) {
	before := make([]string, len(m.queue))
	for i, song := range m.queue {
		before[i] = store.NormalizeSong(song).ID
	}
	m.withController(update)
	if len(before) == len(m.queue) {
		same := true
		for i, song := range m.queue {
			if before[i] != store.NormalizeSong(song).ID {
				same = false
				break
			}
		}
		if same {
			return
		}
	}
	m.queueVersion++
	m.PlaybackEvents().Append("queue_changed", struct {
		Action string `json:"action"`
		Length int    `json:"length"`
	}{Action: action, Length: len(m.queue)})
}

type playlistEventData struct {
	Action     string `json:"action"`
	PlaylistID string `json:"playlist_id"`
	Title      string `json:"title"`
	Count      int    `json:"count"`
}

type playlistTrackHash [sha256.Size]byte

func (m *Model) appendPlaylistEvent(action string, playlist store.Playlist) {
	m.PlaybackEvents().Append("playlist_changed", playlistEventData{
		Action: action, PlaylistID: playlist.ID, Title: playlist.Title, Count: playlist.Count,
	})
}

func (m *Model) recordExternalPlaylistTracks(id string) {
	delete(m.playlistTracks, id)
	for _, playlist := range m.playlists {
		if playlist.ID == id {
			m.appendPlaylistEvent("tracks_changed", playlist)
			return
		}
	}
	m.PlaybackEvents().Append("playlist_changed", struct {
		Action     string `json:"action"`
		PlaylistID string `json:"playlist_id"`
	}{Action: "tracks_changed", PlaylistID: id})
}

func playlistEventMetadata(p store.Playlist) playlistMetadata {
	return playlistMetadata{
		title: p.Title, kind: p.Kind, source: p.Source, remoteID: p.RemoteID,
		rootPath: p.RootPath, frozen: p.Frozen, syncExcluded: p.SyncExcluded,
	}
}

type playlistMetadata struct {
	title, kind, source, remoteID, rootPath string
	frozen, syncExcluded                    bool
}

func (m *Model) recordPlaylistListChanges(next []store.Playlist) {
	if m.playlistTracks == nil {
		// The first successful load establishes the baseline for this instance.
		m.playlistTracks = make(map[string]playlistTrackHash)
		return
	}
	old := make(map[string]store.Playlist, len(m.playlists))
	for _, playlist := range m.playlists {
		old[playlist.ID] = playlist
	}
	for _, playlist := range next {
		previous, found := old[playlist.ID]
		delete(old, playlist.ID)
		if !found {
			m.appendPlaylistEvent("created", playlist)
			continue
		}
		// A count change already accounts for changed membership. The next
		// songs response establishes its new detailed baseline.
		if previous.Count != playlist.Count {
			delete(m.playlistTracks, playlist.ID)
		}
		switch {
		case playlistEventMetadata(previous) != playlistEventMetadata(playlist):
			m.appendPlaylistEvent("updated", playlist)
		case previous.Count != playlist.Count:
			m.appendPlaylistEvent("tracks_changed", playlist)
		}
	}
	for _, playlist := range m.playlists {
		if _, deleted := old[playlist.ID]; deleted {
			delete(m.playlistTracks, playlist.ID)
			m.appendPlaylistEvent("deleted", playlist)
		}
	}
}

func (m *Model) recordPlaylistTracks(id string, songs []store.Song) {
	if m.playlistTracks == nil {
		return
	}
	for _, playlist := range m.playlists {
		if playlist.ID != id {
			continue
		}
		hash := sha256.New()
		for _, song := range songs {
			hash.Write([]byte(store.NormalizeSong(song).ID))
			hash.Write([]byte{0})
		}
		var current playlistTrackHash
		hash.Sum(current[:0])
		previous, known := m.playlistTracks[id]
		m.playlistTracks[id] = current
		if playlist.Count != len(songs) || (known && previous != current) {
			playlist.Count = len(songs)
			m.appendPlaylistEvent("tracks_changed", playlist)
		}
		return
	}
}
