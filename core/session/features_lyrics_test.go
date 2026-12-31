package session

import (
	"context"
	"errors"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestFeaturesLyricProviders(t *testing.T) {
	src := &floorSource{fakeSource: newFakeSource(), caps: source.CapSearch | source.CapOfficialLyrics}
	f := openTestSession(t, newFakeEngine(), src).Features()
	infos, err := f.LyricProviders(t.Context())
	if err != nil || len(infos) != 2 || infos[0].ID != string(src.ID()) || infos[1].ID != "lrclib" {
		t.Fatalf("歌词来源不符: %+v err=%v", infos, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.LyricProviders(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("应响应取消: %v", err)
	}
}
