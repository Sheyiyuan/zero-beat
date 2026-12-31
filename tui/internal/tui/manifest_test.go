package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type festivalSource struct{ *browseSourceFake }

func newFestivalSource() *festivalSource {
	return &festivalSource{&browseSourceFake{
		contentSource: &contentSource{fakeSource: &fakeSource{
			id: "festival", name: "Live Stage", mark: "F", logged: true,
			lyricSrc: "Stage captions", lyricLines: []lyrics.Line{{Text: "Live", StartMS: 1000}},
		}},
		browseFn: func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
			return source.BrowsePage{Title: ref.ID, Page: page}, nil
		},
	}}
}

func (s *festivalSource) Caps() source.Capability {
	return s.browseSourceFake.Caps() | source.CapMultiPart
}

func (s *festivalSource) Manifest() source.SourceManifest {
	return source.SourceManifest{
		Brand: source.BrandMeta{BadgeText: "Stage"}, WebLogin: &source.WebLoginPolicy{MobileURL: "https://live.example/login"},
		URLHints: []string{"Live.Example", "  "}, NonWritableRemotePrefixes: []string{"curated:"},
		SupportsFM: true, SupportsLike: true, SupportsFMTrash: true, SupportsPlaylistManage: true,
	}
}

func (s *festivalSource) TrackKind(ref source.Ref) source.TrackKind {
	if ref.ExternalID == "talk" {
		return source.TrackKindEpisode
	}
	return source.TrackKindMusic
}

func (s *festivalSource) ParseTarget(raw string, _ int) (source.Ref, bool, error) {
	if raw != "https://live.example/set" && raw != "festival://set" {
		return source.Ref{}, false, nil
	}
	return source.Ref{Source: s.ID(), ExternalID: "set", Page: 3, CID: 45}, true, nil
}

func (s *festivalSource) OpenTrackLink(ref source.Ref, pos int) (source.ExternalLink, bool) {
	return source.ExternalLink{
		WebURL: fmt.Sprintf("https://live.example/%s/%d/%d?t=%d", ref.ExternalID, ref.Page, ref.CID, pos),
		AppURL: "festival://show", Label: s.Name(),
	}, ref.ExternalID != "unavailable"
}

func TestManifestLinkDetection(t *testing.T) {
	m := New(source.NewRegistry(newFestivalSource()), nil, nil, nil)
	for raw, want := range map[string]bool{
		"  FESTIVAL:show ": true, "play LIVE.example/set": true, "http://new.example": true,
		"HTTPS://new.example": true, "artist:show": false, "an ordinary query": false,
		"b23.tv/abc": false, "netease:1234": false, "": false,
	} {
		if got := m.looksLikeSourceLink(raw); got != want {
			t.Errorf("looksLikeSourceLink(%q) = %t, want %t", raw, got, want)
		}
	}
	for _, raw := range []string{"https://live.example/set", "festival://set"} {
		cand, err := m.candidateFromInput(raw)
		if err != "" || cand.Source != "festival" || cand.ExternalID != "set" || cand.Page != 3 || cand.CID != 45 {
			t.Fatalf("parsed %q candidate = %+v, %s", raw, cand, err)
		}
	}
}

func TestManifestSourceRendering(t *testing.T) {
	src := newFestivalSource()
	m := New(source.NewRegistry(src), nil, nil, nil)
	m.width, m.height = 110, 30
	m.openBrowseRoots()
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "测试电台") || len(m.allBrowseRoots()) != 1 {
		t.Fatalf("unexpected discovery view:\n%s", view)
	}
	m.history.statsLoaded = true
	m.history.stats = store.ListeningStats{TotalPlays: 4, BySource: map[string]int{"festival": 4}}
	rows := m.historyStatsRows(90)
	if !strings.Contains(rows[len(rows)-1].plain, "Live Stage") {
		t.Fatalf("source label missing: %+v", rows)
	}
	song := store.NormalizeSong(store.Song{Source: "festival", RemoteID: "set", PartCount: 2})
	if !m.canOpenVideoParts(song) || !m.canOpenInSource(song) || !m.canWriteTrack(song) ||
		!m.supportsContent(song, contentRelated) || len(m.feedbackMenuItems(song, true)) != 2 {
		t.Fatal("missing third-party track actions")
	}
	if cmd := m.openVideoParts(song); cmd == nil || m.discover.ref.Source != src.ID() || m.discover.ref.Kind != source.BrowseVideoParts {
		t.Fatalf("wrong multipart target: %+v", m.discover.ref)
	} else {
		m.Update(cmd())
	}
	episode := store.NormalizeSong(store.Song{Source: "festival", RemoteID: "talk"})
	if m.canWriteTrack(episode) || m.supportsContent(episode, contentRelated) || len(m.feedbackMenuItems(episode, true)) != 0 {
		t.Fatal("episode offered unsupported actions")
	}
	if cmd := m.openAddSongsPicker([]store.Song{song, episode}); cmd != nil {
		t.Fatal("mixed batch containing an episode requested cloud targets")
	}
	if !m.nonWritableRemoteID(src.ID(), "curated:1") || m.nonWritableRemoteID(src.ID(), "season:1") {
		t.Fatal("read-only prefixes must be source-specific")
	}
}

func TestManifestIndependentActions(t *testing.T) {
	m := &Model{daemon: &DaemonClient{}, sourceInfos: []daemonSourceInfo{{
		ID: "festival", Brand: source.BrandMeta{BadgeText: "F"},
		CapsMask: source.CapBrowse, SupportsFMTrash: true,
	}}}
	song := store.Song{Source: "festival", RemoteID: "show"}
	if m.sourceMark("festival") != "F" || m.canOpenVideoParts(song) {
		t.Fatal("expected the brand badge and no multipart action for a browse-only source")
	}
	if like, trash := m.feedbackCapabilities(song); like || !trash {
		t.Fatalf("trash-only source reported like=%t trash=%t", like, trash)
	}
	info := &m.sourceInfos[0]
	info.SupportsLike, info.SupportsFMTrash = true, false
	info.CapsMask = source.CapMultiPart
	if like, trash := m.feedbackCapabilities(song); !like || trash {
		t.Fatalf("like-only source reported like=%t trash=%t", like, trash)
	}
	if m.canOpenVideoParts(song) {
		t.Fatal("multipart action requires browsing")
	}
	info.CapsMask |= source.CapBrowse
	if !m.canOpenVideoParts(song) {
		t.Fatal("multipart capability bit should also enable the action")
	}
}

func TestLyricProviderFilterCycle(t *testing.T) {
	m := New(source.NewRegistry(newFestivalSource()), nil, nil, nil)
	m.width, m.height = 100, 30
	m.lyricProviders = []lyrics.ProviderInfo{
		{ID: "first", Name: "First", SupportsSearch: true},
		{ID: "files", Name: "Manual", Kind: "plugin", Mark: "M"},
		{ID: "last", Name: "Last", SupportsSearch: true},
	}
	m.current = &store.Song{ID: "festival:a:1", Title: "Demo"}
	m.openLyricBind()
	firstRequest := m.lyricBindRequest
	m.Update(keyPress("u", 'u'))
	m.Update(keyPress("", tea.KeyEscape))
	if m.lyricBind == nil || m.lyricBindRequest != firstRequest || !m.lyricBind.busy {
		t.Fatal("leaving manual input cancelled the pending candidate search")
	}
	for i, want := range []string{"first", "last", ""} {
		_, cmd := m.Update(keyPress("", tea.KeyTab))
		line := m.filterTabs(60)
		label := []string{"First", "Last", "全部"}[i]
		if cmd == nil || m.lyricBind.filter != want || !strings.Contains(line, "["+label+"]") || strings.Contains(line, "Manual") {
			t.Fatalf("tab %d: filter=%q, %s", i, m.lyricBind.filter, line)
		}
	}
	m.Update(lyricCandidatesMsg{songID: m.current.ID, request: firstRequest, filter: "stale"})
	if m.lyricBind.filter != "" || !m.lyricBind.busy {
		t.Fatal("late response replaced the active search")
	}
	for _, prefix := range []string{"files", "festival"} {
		cand, err := m.candidateFromInput(prefix + ":part:7")
		if err != "" || cand.Kind != store.BindingKindSource || cand.Source != source.ID(prefix) || cand.ExternalID != "part:7" {
			t.Fatalf("manual candidate = %+v, %s", cand, err)
		}
	}
	for _, invalid := range []string{"unknown:7", "festival: "} {
		if _, err := m.candidateFromInput(invalid); err == "" {
			t.Errorf("accepted %q", invalid)
		}
	}
}

type festivalLyrics struct{ lyrics.Provider }

func (festivalLyrics) Info() lyrics.ProviderInfo {
	return lyrics.ProviderInfo{ID: "captions", Name: "Captions", Kind: "plugin", Mark: "C", SupportsWordSync: true}
}

func TestDaemonOpenTrackLinkAndProviders(t *testing.T) {
	src := newFestivalSource()
	d := startControllableTestDaemon(t, "", source.NewRegistry(src))
	if err := d.daemon.Session().Service().RegisterLyricProvider(festivalLyrics{}); err != nil {
		t.Fatal(err)
	}
	client := NewDaemonClient(d.dir)
	t.Cleanup(client.Close)
	m := NewThinDaemonModel(client)
	m.Update(m.daemonFetchSourcesCmd()())
	info, ok := m.sourceInfo(src.ID())
	if !ok || info.Brand.BadgeText != "Stage" || info.WebLogin == nil || !info.SupportsFM || !info.SupportsLike ||
		!info.SupportsFMTrash || !info.SupportsPlaylistManage || !info.SupportsMultiPart || !info.SupportsOfficialLyrics ||
		!m.nonWritableRemoteID(src.ID(), "curated:4") || !m.looksLikeSourceLink("live.example/s") || m.historySourceLabel("festival") != src.Name() {
		t.Fatalf("incomplete daemon manifest: %+v", info)
	}
	// A daemon without the method in core.hello exposes only the manifest fallback.
	_, rpcErr := client.LyricsProviders(t.Context())
	var methodErr *control.RPCError
	if errors.As(rpcErr, &methodErr) && methodErr.Code == -32601 {
		t.Logf("lyrics.providers returned %d (%s), verifying fallback", methodErr.Code, methodErr.Message)
		if len(m.lyricProviders) != 2 || m.lyricProviders[0].ID != "festival" || m.lyricProviders[1].ID != "lrclib" {
			t.Fatalf("fallback providers = %+v", m.lyricProviders)
		}
	} else if rpcErr != nil || len(m.lyricProviders) != 3 || !m.lyricProviders[0].SupportsSearch || m.lyricProviders[2] != (festivalLyrics{}).Info() {
		t.Fatalf("providers = %+v, %v", m.lyricProviders, rpcErr)
	}
	page := source.BrowseRef{Source: src.ID(), Kind: source.BrowsePlaylist, ID: "summer"}
	runSingleCmd(m, m.openBrowse(page))
	if got, _, ok := m.browseImportTarget(); !ok || got != page {
		t.Fatalf("daemon importable page %v not offered: %+v", page, m.browse)
	}
	m.closeBrowse()
	ref := source.Ref{Source: src.ID(), ExternalID: "show", Page: 2, CID: 9876543210}
	link, err := client.OpenTrackLink(t.Context(), ref, 32)
	if err != nil || link.WebURL != "https://live.example/show/2/9876543210?t=32" || link.AppURL != "festival://show" || link.Label != src.Name() {
		t.Fatalf("OpenTrackLink = %+v, %v", link, err)
	}
	var opened string
	old := openExternalURL
	openExternalURL = func(url string) error { opened = url; return nil }
	t.Cleanup(func() { openExternalURL = old })
	song := store.NormalizeSong(store.Song{Source: string(src.ID()), RemoteID: "show", Page: 2, CID: ref.CID})
	m.current, m.position = &song, 32*time.Second
	runSingleCmd(m, m.openInSource(song))
	if opened != link.WebURL {
		t.Fatalf("opened %q, want %q", opened, link.WebURL)
	}
	opened = ""
	runSingleCmd(m, m.openInSource(store.Song{Source: string(src.ID()), RemoteID: "unavailable"}))
	if opened != "" || !m.note.isErr {
		t.Fatalf("unsupported link opened %q, notice %+v", opened, m.note)
	}

	st := d.daemon.Session().Store()
	download, err := st.UpsertSong(store.Song{Source: string(src.ID()), RemoteID: "unavailable"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(d.dir, "track.mp3")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDownload(store.Download{SongID: download.ID, Path: path}); err != nil {
		t.Fatal(err)
	}
	target, err := client.resolveSourceTarget(t.Context(), download, 0)
	if err != nil || target.kind != sourceOpenLocalFile || target.target != path {
		t.Fatalf("download fallback = %+v, %v", target, err)
	}

	// A manual URL must preview and bind its own target, even with a different row highlighted.
	m.lyricBind = &lyricBindState{song: song, stage: bindStageInput, input: "https://live.example/set",
		cands: []app.LyricCandidate{{Kind: store.BindingKindNone}}}
	_, preview := m.Update(keyPress("", tea.KeyEnter))
	runSingleCmd(m, preview)
	if m.lyricBind.stage != bindStagePreview || m.lyricBind.previewCandidate.CID != 45 {
		t.Fatalf("manual preview: %+v", m.lyricBind)
	}
	_, bind := m.Update(keyPress("", tea.KeyEnter))
	runSingleCmd(m, bind)
	binding, _, err := d.daemon.Session().Store().LyricBinding(song.ID)
	if err != nil || binding.ExternalID != "set" || binding.Page != 3 || binding.CID != 45 {
		t.Fatalf("binding = %+v, %v, notice %+v", binding, err, m.note)
	}
}
