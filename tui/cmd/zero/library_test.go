package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/local"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type cliLyricsSource struct{ *local.Source }

func (*cliLyricsSource) ID() source.ID { return "festival" }
func (*cliLyricsSource) Lyrics(context.Context, source.Ref) ([]lyrics.Line, string, error) {
	return []lyrics.Line{{StartMS: 1000, Text: "Stage"}}, "Festival", nil
}

func TestBindLyricsRegisteredSource(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "zero.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := app.New(source.NewRegistry(&cliLyricsSource{local.New(st, lyrics.LocalConfig{})}), st, nil)
	song, err := st.UpsertSong(store.Song{Source: "festival", RemoteID: "show", Title: "Live"})
	if err != nil {
		t.Fatal(err)
	}
	if err := bindLyrics(svc, song, "festival:stage:2"); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"unregistered:1", "festival:", "festival"} {
		if err := bindLyrics(svc, song, target); err == nil {
			t.Fatalf("accepted invalid target %q", target)
		}
	}
	bound, _, err := st.LyricBinding(song.ID)
	if err != nil || bound.Kind != store.BindingKindSource || bound.Source != "festival" || bound.ExternalID != "stage:2" {
		t.Fatalf("binding = %+v, %v", bound, err)
	}
}
