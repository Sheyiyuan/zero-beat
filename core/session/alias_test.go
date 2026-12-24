package session

import (
	"context"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestFeaturesCustomTitleAndLocalSearch(t *testing.T) {
	s := openTestSession(t, newFakeEngine(), newFakeSource())
	f := s.Features()
	ctx := context.Background()

	pl, err := f.CreatePlaylist(ctx, PlaylistEdit{Title: "别名测试歌单"})
	if err != nil {
		t.Fatal(err)
	}
	song := testSong("alias-1", "【搬运】原始标题")
	if _, err := f.Batch(ctx, "add", pl.ID, Selection{Songs: []store.Song{song}}); err != nil {
		t.Fatal(err)
	}
	songID := store.NormalizeSong(song).ID

	// 起播该曲目，验证 SetCustomTitle 同时更新正在播放的队列与当前曲目内存副本。
	if _, err := s.Play(ctx, PlayInput{SongID: songID, QueueIndex: -1}); err != nil {
		t.Fatal(err)
	}

	events, unsub := f.Subscribe()
	defer unsub()

	// 空 songID 返回错误。
	if err := f.SetCustomTitle("  ", "星晴"); err == nil {
		t.Fatal("空 songID 应返回错误")
	}

	if err := f.SetCustomTitle(songID, "  星晴  "); err != nil {
		t.Fatal(err)
	}
	if got := f.CustomTitle(songID); got != "星晴" {
		t.Fatalf("CustomTitle = %q, want %q", got, "星晴")
	}

	// 验证触发了 library.changed 通知。
	select {
	case kind := <-events:
		if kind != "library.changed" {
			t.Fatalf("收到意外事件 %q，期望 library.changed", kind)
		}
	case <-time.After(time.Second):
		t.Fatal("SetCustomTitle 后未收到 library.changed 通知")
	}

	// 验证内存播放快照中的 Current 与 Queue 已更新 CustomTitle。
	snap := s.Snapshot().Player
	if snap.Current == nil || snap.Current.CustomTitle != "星晴" || snap.Current.DisplayTitle() != "星晴" {
		t.Fatalf("Current 未刷新别名: %+v", snap.Current)
	}
	if len(snap.Queue) == 0 || snap.Queue[0].CustomTitle != "星晴" {
		t.Fatalf("Queue 未刷新别名: %+v", snap.Queue)
	}

	// LocalSearch 全库与歌单内过滤都能命中别名。
	globalHits, err := f.LocalSearch(ctx, "星晴", "")
	if err != nil || len(globalHits) != 1 || globalHits[0].ID != songID || globalHits[0].CustomTitle != "星晴" {
		t.Fatalf("全库 LocalSearch 未命中别名: %+v %v", globalHits, err)
	}
	plHits, err := f.LocalSearch(ctx, "星晴", pl.ID)
	if err != nil || len(plHits) != 1 || plHits[0].ID != songID || plHits[0].CustomTitle != "星晴" {
		t.Fatalf("歌单内 LocalSearch 未命中别名: %+v %v", plHits, err)
	}

	// 清空别名。
	if err := f.SetCustomTitle(songID, " "); err != nil {
		t.Fatal(err)
	}
	if got := f.CustomTitle(songID); got != "" {
		t.Fatalf("清空后 CustomTitle 应为空，实际 %q", got)
	}
	if cur := s.Snapshot().Player.Current; cur == nil || cur.CustomTitle != "" || cur.Title == "" || cur.DisplayTitle() != cur.Title {
		t.Fatalf("清空后 Current 应回落原始标题: %+v", cur)
	}
}
