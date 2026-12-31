package session

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type playlistPlugin struct {
	*fakeSource
	writes []string
}

func (*playlistPlugin) Caps() source.Capability { return source.CapPlaylistWrite }
func (*playlistPlugin) Manifest() source.SourceManifest {
	return source.SourceManifest{NonWritableRemotePrefixes: []string{"locked:"}}
}
func (*playlistPlugin) TrackKind(ref source.Ref) source.TrackKind {
	if ref.ExternalID == "spoken" {
		return source.TrackKindEpisode
	}
	return source.TrackKindMusic
}
func (p *playlistPlugin) AddToPlaylist(_ context.Context, remoteID string, ref source.Ref) error {
	p.writes = append(p.writes, remoteID+"/"+ref.ExternalID)
	return nil
}

func TestPluginBatchWritesUseSameRulesForCloudAndMirror(t *testing.T) {
	src := &playlistPlugin{fakeSource: newFakeSource()}
	s := openTestSession(t, newFakeEngine(), src)
	ctx := t.Context()
	music := store.NormalizeSong(testSong("program:7", "Music"))
	episode := store.NormalizeSong(testSong("spoken", "Episode"))
	for _, remote := range []string{"list", "locked:1"} {
		mirror, err := s.Service().ImportRemotePlaylist(source.Playlist{
			ID: "mirror-" + remote, Source: src.ID(), RemoteID: remote, Title: remote,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{"cloud:fake:" + remote, mirror.ID} {
			result, err := s.Features().Batch(ctx, "add", target, Selection{Songs: []store.Song{music, episode}})
			if err != nil {
				t.Fatal(err)
			}
			if remote == "list" {
				if !slices.Equal(result.Succeeded, []string{music.ID}) || len(result.Failed) != 1 || result.Failed[0].SongID != episode.ID {
					t.Fatalf("%s: %+v", target, result)
				}
			} else if len(result.Failed) != 2 {
				t.Fatalf("read-only %s: %+v", target, result)
			}
		}
	}
	if !slices.Equal(src.writes, []string{"list/program:7", "list/program:7"}) {
		t.Fatalf("unexpected cloud writes: %v", src.writes)
	}
}

type podcastSource struct{ *durationFakeSource }

func (*podcastSource) TrackKind(source.Ref) source.TrackKind { return source.TrackKindEpisode }
func (p *podcastSource) Manifest() source.SourceManifest {
	m := source.DefaultManifest(p)
	m.Brand.BadgeText = "Podcast"
	return m
}
func (p *podcastSource) OpenTrackLink(ref source.Ref, _ int) (source.ExternalLink, bool) {
	return source.ExternalLink{WebURL: "https://example.org/" + ref.ExternalID}, true
}

func TestPluginManifestAndShortEpisodeResume(t *testing.T) {
	src := &podcastSource{newDurationFakeSource("podcast", map[string]time.Duration{"talk": 180 * time.Second}, time.Time{})}
	eng := newFakeEngine()
	s := openTestSession(t, eng, src)
	ctx := t.Context()
	status, err := s.Sources(ctx)
	if err != nil || len(status) != 1 || status[0].Manifest.Brand.BadgeText != "Podcast" {
		t.Fatalf("sources: %+v, %v", status, err)
	}
	manifests, err := s.Features().SourceManifests(ctx)
	if err != nil || len(manifests) != 1 || manifests[0].ID != src.ID() {
		t.Fatalf("manifests: %+v, %v", manifests, err)
	}
	link, err := s.Features().OpenTrackLink(ctx, source.Ref{Source: src.ID(), ExternalID: "talk"}, 0)
	if err != nil || link.WebURL != "https://example.org/talk" {
		t.Fatalf("link: %+v, %v", link, err)
	}
	if _, err := s.Features().OpenTrackLink(ctx, source.Ref{Source: "missing", ExternalID: "talk"}, 0); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("missing source: %v", err)
	}
	song := store.NormalizeSong(store.Song{Source: "podcast", RemoteID: "talk", Duration: 180})
	in := PlayInput{Song: &song, QueueIndex: -1}
	if _, err := s.Play(ctx, in); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 1)
	eng.emit(EngineEvent{PlaybackID: s.Snapshot().PlaybackID, Seq: 1, Type: media.EventStateChanged, State: media.StatePlaying, Position: 45 * time.Second})
	waitEventsSeen(t, s, 1)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if prog, ok, err := s.Store().GetPlaybackProgress(song.ID); err != nil || !ok || prog.PositionMS != 45000 {
		t.Fatalf("progress: %+v, %v, %v", prog, ok, err)
	}
	if _, err := s.Play(ctx, in); err != nil {
		t.Fatal(err)
	}
	waitResolvesDone(t, s, 2)
	if loads := eng.snapshotLoads(); len(loads) < 2 || loads[len(loads)-1].at != 45*time.Second {
		t.Fatalf("did not resume plugin episode: %+v", loads)
	}
}
