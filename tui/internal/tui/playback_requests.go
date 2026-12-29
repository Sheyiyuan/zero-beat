package tui

import (
	"context"
	"errors"
	"time"

	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/audio"
)

// A logical request survives a retry, while the controller's attempt number
// changes to reject late resolver results.
type playbackRequest struct {
	id       int
	pending  bool
	quiet    bool
	reason   string
	seekFrom *time.Duration
}

func (m *Model) releasePlaybackResolver() {
	if m.resolveCancel != nil {
		m.resolveCancel()
		m.resolveCancel = nil
	}
}

func (m *Model) cancelPlaybackRequest(reason string) {
	m.cancelPendingPlayerRPCPlay()
	m.releasePlaybackResolver()
	if request := m.playbackRequest; request.pending && !request.quiet {
		m.PlaybackEvents().Append("playback_cancelled", struct {
			RequestID int    `json:"request_id"`
			Reason    string `json:"reason"`
		}{RequestID: request.id, Reason: reason})
	}
	m.playbackRequest = playbackRequest{}
}

func (m *Model) beginPlaybackRequest(song store.Song, attempt, retry int, buffering bool) {
	alreadyPending := m.playbackRequest.pending
	if retry == 0 || m.playbackRequest.id == 0 {
		m.playbackRequest = playbackRequest{
			id: attempt, quiet: m.clip != nil && m.clip.songID == song.ID,
		}
	}
	m.playbackRequest.pending = true
	if buffering && !alreadyPending && !m.playbackRequest.quiet {
		m.PlaybackEvents().Append("playback_buffering", trackEventData{
			Track: songInfo(song), PlaylistID: m.playingPlaylistID, RequestID: m.playbackRequest.id,
		})
	}
}

func (m *Model) recordPlaybackFailure(song *store.Song, code string, err error) {
	request := m.playbackRequest
	m.playbackRequest.pending = false
	m.playbackRequest.seekFrom = nil
	if request.quiet {
		m.playbackRequest = playbackRequest{}
		return
	}
	message := "播放失败"
	if errors.Is(err, context.DeadlineExceeded) {
		code, message = "timeout", "等待音源响应超时"
	} else if code == "resolve_failed" {
		message = "无法取得可播放的音频"
	}
	var track *controlSong
	if song != nil {
		track = songInfo(*song)
	}
	m.activityFail(err)
	m.PlaybackEvents().Append("playback_failed", struct {
		RequestID int          `json:"request_id,omitempty"`
		Track     *controlSong `json:"track,omitempty"`
		Code      string       `json:"code"`
		Message   string       `json:"message"`
	}{RequestID: request.id, Track: track, Code: code, Message: message})
}

func (m *Model) stopPlayback(reason string) {
	track := m.eventTrack
	if track == nil && m.current != nil {
		track = songInfo(*m.current)
	}
	wasActive := m.state != audio.StateIdle || m.current != nil || m.awaitingStream
	m.cancelPlaybackRequest("stopped")
	if m.awaitingStream {
		// Stop leaves the controller attempt number unchanged. Advance it here
		// so an already delivered resolver result cannot restart this track.
		m.playRequest++
	}
	m.withController(func(c *player.Controller) { c.Stop() })
	m.persistQueue()
	if wasActive {
		m.activityStop(reason)
		m.PlaybackEvents().Append("playback_stopped", struct {
			Track  *controlSong `json:"track,omitempty"`
			Reason string       `json:"reason"`
		}{Track: track, Reason: reason})
	}
}

func (m *Model) recordPlaybackSeek(previous time.Duration, requestID int) {
	if m.current == nil || (requestID == 0 && previous.Milliseconds() == m.position.Milliseconds()) || (m.clip != nil && m.clip.previewing) {
		return
	}
	m.activitySeek(previous.Milliseconds(), m.position.Milliseconds())
	m.PlaybackEvents().Append("playback_seeked", struct {
		Track      *controlSong `json:"track"`
		PreviousMS int64        `json:"previous_position_ms"`
		PositionMS int64        `json:"position_ms"`
		RequestID  int          `json:"request_id,omitempty"`
	}{Track: songInfo(*m.current), PreviousMS: previous.Milliseconds(), PositionMS: m.position.Milliseconds(), RequestID: requestID})
}
