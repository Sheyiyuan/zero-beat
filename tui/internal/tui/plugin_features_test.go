package tui

import (
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/plugin"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestUnexportedPluginMethodsStayHidden(t *testing.T) {
	reg := source.NewRegistry()
	manager := plugin.NewManager(plugin.ManagerOptions{Dir: t.TempDir(), Sources: reg})
	defer manager.Close()
	code := []byte(`exports.manifest={id:"partial",capabilities:["browse","comments","related","playlist_write"]};exports.likeTrack=()=>{}`)
	if _, err := manager.InstallFromBytes(t.Context(), "partial.js", code, ""); err != nil {
		t.Fatal(err)
	}
	reg.Get("partial").SetSession(map[string]string{"sid": "yes"})
	m := &Model{sources: reg}
	song := store.NormalizeSong(store.Song{Source: "partial", RemoteID: "a", Page: 1})
	pl := store.Playlist{ID: "p", Kind: store.PlaylistKindRemote, Source: "partial", RemoteID: "playlist"}
	if m.browseSource("partial") != nil || isPagedRemoteSync(pl, reg) || m.sourceSupportsTypedSearch("") || m.sourceSupportsTypedSearch("partial") {
		t.Fatal("unexpected browsing or paging")
	}
	if reader, _ := playerTrackDetailsReader(reg, song); reader != nil {
		t.Fatal("unexpected track reader")
	}
	if m.refreshLikeStatusCmd(song) != nil || m.canCloudRemoveSong(pl, song) {
		t.Fatal("unexpected like reader or remover")
	}
	for _, kind := range []contentKind{contentComments, contentRelated} {
		if m.supportsContent(song, kind) || m.openContent(song, kind) != nil || m.content.busy || m.content.err == "" {
			t.Fatal(kind)
		}
	}
}

// Drop the capability between the menu check and capturing the command.
type changingContentSource struct {
	*plugin.PluginSource
	checks int
}

func (s *changingContentSource) SupportsFeature(name string) bool {
	if name == source.FeatureCommentReader || name == source.FeatureRelatedRecommender {
		s.checks++
		return s.checks == 1
	}
	return s.PluginSource.SupportsFeature(name)
}
func TestContentRechecksBeforeDispatch(t *testing.T) {
	reg := source.NewRegistry()
	manager := plugin.NewManager(plugin.ManagerOptions{Dir: t.TempDir(), Sources: reg})
	defer manager.Close()
	code := []byte(`exports.manifest={id:"changing",capabilities:["comments","related"]}`)
	if _, err := manager.InstallFromBytes(t.Context(), "changing.js", code, ""); err != nil {
		t.Fatal(err)
	}
	src := &changingContentSource{PluginSource: reg.Get("changing").(*plugin.PluginSource)}
	reg.Register(src)
	m := &Model{sources: reg}
	for _, kind := range []contentKind{contentComments, contentRelated} {
		src.checks = 0
		if cmd := m.openContent(store.Song{Source: "changing", RemoteID: "a"}, kind); cmd != nil || src.checks != 2 || m.content.busy || m.content.err == "" {
			t.Fatal(kind, src.checks)
		}
	}
}
