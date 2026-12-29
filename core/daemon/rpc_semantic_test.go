package daemon

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type fakeLyricsSource struct {
	fakeSource
	lyricsByID map[string][]lyrics.Line
	calls      atomic.Int32
}

func (f *fakeLyricsSource) Lyrics(_ context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	f.calls.Add(1)
	if lines, ok := f.lyricsByID[ref.ExternalID]; ok {
		return lines, "fake-netease", nil
	}
	return nil, "", nil
}

func TestDaemonSemanticAndLyricsRPC(t *testing.T) {
	src := &fakeLyricsSource{
		fakeSource: fakeSource{id: source.NetEase},
		lyricsByID: map[string][]lyrics.Line{
			"1001": {
				{StartMS: 1000, Text: "夜色温柔洒满江岸"},
				{StartMS: 5500, Text: "一盏孤灯照亮雨后的长街"},
				{StartMS: 11200, Text: "风吹过旧书店的屋檐"},
			},
		},
	}
	d, dir, _ := startTestDaemon(t, Options{
		Sources: source.NewRegistry(src),
	})

	songA := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1001",
		Title:    "雨夜长街",
		Artist:   "林夕乐队",
		Album:    "深夜电台",
		Duration: 210,
	})
	songB := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1002",
		Title:    "晨光钢琴曲",
		Artist:   "白噪音室",
		Album:    "专注时刻",
		Duration: 185,
	})
	songC := store.NormalizeSong(store.Song{
		Source:   string(source.NetEase),
		RemoteID: "1003",
		Title:    "未打标曲目",
		Artist:   "独立音乐人",
		Album:    "草稿集",
		Duration: 160,
	})
	seedSongs(t, d, songA, songB, songC)

	pl, err := d.Session().Store().CreatePlaylist("夜间清单")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := d.Session().Store().AddSongToPlaylist(pl.ID, songA); err != nil {
		t.Fatalf("AddSongToPlaylist songA: %v", err)
	}
	if err := d.Session().Store().AddSongToPlaylist(pl.ID, songC); err != nil {
		t.Fatalf("AddSongToPlaylist songC: %v", err)
	}

	// 1. library.lyrics.get: fetch=false 未命中缓存时不触发拉取。
	var lyrResp rpcLyricsGetResult
	raw := callJSONRPC(t, dir, "library.lyrics.get", map[string]any{
		"song_id": songA.ID,
		"fetch":   false,
	})
	if err := json.Unmarshal(raw, &lyrResp); err != nil {
		t.Fatalf("unmarshal lyrics.get(fetch=false): %v", err)
	}
	if lyrResp.Cached || lyrResp.SongID != songA.ID || src.calls.Load() != 0 {
		t.Fatalf("expected cache miss without fetch, got %+v calls=%d", lyrResp, src.calls.Load())
	}

	// 2. library.lyrics.get: 默认 fetch=true 触发 Read-Through 缓存并落库。
	raw = callJSONRPC(t, dir, "library.lyrics.get", map[string]any{
		"song_id": songA.ID,
	})
	if err := json.Unmarshal(raw, &lyrResp); err != nil {
		t.Fatalf("unmarshal lyrics.get(fetch=true): %v", err)
	}
	if !lyrResp.Cached || !strings.Contains(lyrResp.PlainText, "雨后的长街") || !strings.Contains(lyrResp.SyncedLRC, "[00:05.500]") || lyrResp.FetchedAt == "" {
		t.Fatalf("unexpected Read-Through lyrics result: %+v", lyrResp)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("expected 1 source Lyrics call, got %d", src.calls.Load())
	}

	// 再次查询应直接命中缓存，不再请求音源。
	raw = callJSONRPC(t, dir, "library.lyrics.get", map[string]any{
		"song_id": songA.ID,
	})
	if err := json.Unmarshal(raw, &lyrResp); err != nil {
		t.Fatalf("unmarshal lyrics.get(cached): %v", err)
	}
	if !lyrResp.Cached || src.calls.Load() != 1 {
		t.Fatalf("expected cache hit without refetch, got %+v calls=%d", lyrResp, src.calls.Load())
	}

	// 3. library.tags.untagged: 初始全部未打标；支持歌单过滤与分页。
	var untaggedResp struct {
		Items  []rpcLibraryTrack `json:"items"`
		Offset int               `json:"offset"`
		Limit  int               `json:"limit"`
		Total  int               `json:"total"`
	}
	raw = callJSONRPC(t, dir, "library.tags.untagged", map[string]any{
		"limit":  2,
		"offset": 0,
	})
	if err := json.Unmarshal(raw, &untaggedResp); err != nil {
		t.Fatalf("unmarshal tags.untagged: %v", err)
	}
	if untaggedResp.Total != 3 || len(untaggedResp.Items) != 2 || untaggedResp.Limit != 2 {
		t.Fatalf("unexpected untagged page: %+v", untaggedResp)
	}

	// 4. library.tags.set: 批量打标 songA 与 songB，并验证递增曲库版本与触发 library.changed 事件。
	revBefore := app.LibraryRevision()
	initBatch, _ := d.Events().Read("")
	isVocal := false
	isInstrumental := true
	raw = callJSONRPC(t, dir, "library.tags.set", map[string]any{
		"items": []map[string]any{
			{
				"song_id":      songA.ID,
				"tags":         []string{"深夜", "民谣", "雨天"},
				"summary":      "雨夜漫步听的温柔民谣",
				"instrumental": isVocal,
				"energy":       "low",
			},
			{
				"song_id":      songB.ID,
				"tags":         []string{"专注", "钢琴"},
				"summary":      "适合编程与阅读的轻快钢琴曲",
				"instrumental": isInstrumental,
				"energy":       "medium",
			},
		},
	})
	var setResp struct {
		Updated int `json:"updated"`
	}
	if err := json.Unmarshal(raw, &setResp); err != nil || setResp.Updated != 2 {
		t.Fatalf("unexpected tags.set batch response: %s (%v)", raw, err)
	}
	if app.LibraryRevision() <= revBefore {
		t.Fatalf("expected library.tags.set to bump LibraryRevision (before=%d after=%d)", revBefore, app.LibraryRevision())
	}
	sawLibChanged := false
	evDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(evDeadline) && !sawLibChanged {
		batch, _ := d.Events().Read(initBatch.Cursor)
		for _, ev := range batch.Events {
			if ev.Type == control.EventLibraryChanged {
				sawLibChanged = true
				break
			}
		}
		if !sawLibChanged {
			time.Sleep(15 * time.Millisecond)
		}
	}
	if !sawLibChanged {
		t.Fatalf("expected library.tags.set to emit library.changed event")
	}

	// 4.5 library.tags.list: 聚合全库与指定歌单内的标签词频与属性统计。
	var facets store.TagFacets
	raw = callJSONRPC(t, dir, "library.tags.list", map[string]any{"limit": 10})
	if err := json.Unmarshal(raw, &facets); err != nil {
		t.Fatalf("unmarshal tags.list: %v", err)
	}
	if facets.TotalCount != 3 || facets.TaggedCount != 2 || facets.InstrumentalCount != 1 || facets.VocalCount != 1 || len(facets.Tags) != 5 {
		t.Fatalf("unexpected global tags.list facets: %+v", facets)
	}
	raw = callJSONRPC(t, dir, "library.tags.list", map[string]any{"playlist_id": pl.ID, "limit": 2})
	if err := json.Unmarshal(raw, &facets); err != nil {
		t.Fatalf("unmarshal tags.list(playlist): %v", err)
	}
	if facets.TotalCount != 2 || facets.TaggedCount != 1 || facets.VocalCount != 1 || facets.InstrumentalCount != 0 || len(facets.Tags) != 2 {
		t.Fatalf("unexpected playlist tags.list facets: %+v", facets)
	}

	// 5. library.tags.get: 查询已打标与未打标曲目。
	var tagsResp rpcTagsGetResult
	raw = callJSONRPC(t, dir, "library.tags.get", map[string]any{"song_id": songA.ID})
	if err := json.Unmarshal(raw, &tagsResp); err != nil {
		t.Fatalf("unmarshal tags.get: %v", err)
	}
	if !tagsResp.Found || tagsResp.Energy != "low" || tagsResp.Instrumental == nil || *tagsResp.Instrumental != false ||
		!slices.Contains(tagsResp.Tags, "深夜") || tagsResp.UpdatedAt == "" {
		t.Fatalf("unexpected tags.get for songA: %+v", tagsResp)
	}

	raw = callJSONRPC(t, dir, "library.tags.get", map[string]any{"song_id": songC.ID})
	if err := json.Unmarshal(raw, &tagsResp); err != nil {
		t.Fatalf("unmarshal tags.get(untagged): %v", err)
	}
	if tagsResp.Found || len(tagsResp.Tags) != 0 {
		t.Fatalf("expected found=false for songC, got %+v", tagsResp)
	}

	// 6. library.tags.untagged: 打标后仅剩 songC（歌单范围内同样只剩 songC）。
	raw = callJSONRPC(t, dir, "library.tags.untagged", map[string]any{
		"playlist_id": pl.ID,
	})
	if err := json.Unmarshal(raw, &untaggedResp); err != nil {
		t.Fatalf("unmarshal tags.untagged(playlist): %v", err)
	}
	if untaggedResp.Total != 1 || len(untaggedResp.Items) != 1 || untaggedResp.Items[0].ID != songC.ID {
		t.Fatalf("expected only songC untagged in playlist, got %+v", untaggedResp)
	}

	// 7. search.semantic: 中文歌词命中返回 lyric_snippet 与可播放的 song_id / track_ref。
	var semResp struct {
		Items  []rpcSemanticSearchHit `json:"items"`
		Offset int                    `json:"offset"`
		Limit  int                    `json:"limit"`
		Total  int                    `json:"total"`
	}
	hasLyrics := true
	raw = callJSONRPC(t, dir, "search.semantic", map[string]any{
		"query":      "雨后的长街",
		"has_lyrics": hasLyrics,
		"energy":     "low",
	})
	if err := json.Unmarshal(raw, &semResp); err != nil {
		t.Fatalf("unmarshal search.semantic: %v", err)
	}
	if semResp.Total != 1 || len(semResp.Items) != 1 {
		t.Fatalf("expected 1 semantic hit for Chinese lyrics, got %+v", semResp)
	}
	hit := semResp.Items[0]
	if hit.SongID != songA.ID || hit.Song.ID != songA.ID || hit.TrackRef.ExternalID != "1001" {
		t.Fatalf("unexpected hit track identity: %+v", hit)
	}
	if !hit.HasLyrics || !slices.Contains(hit.MatchedFields, "lyrics") || !strings.Contains(hit.LyricSnippet, "雨后的长街") {
		t.Fatalf("expected lyrics match with Chinese snippet, got %+v", hit)
	}

	// 验证 search.semantic 返回的 track_ref 可直接交给 player.play 播放，
	// 并且播放后省略 song_id 的 library.lyrics.get / library.tags.get 会默认命中当前曲目。
	callJSONRPC(t, dir, "player.play", map[string]any{
		"track_ref": hit.TrackRef,
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cur := d.Session().Snapshot().Player.Current; cur != nil && store.NormalizeSong(*cur).ID == songA.ID {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	raw = callJSONRPC(t, dir, "library.lyrics.get", nil)
	if err := json.Unmarshal(raw, &lyrResp); err != nil {
		t.Fatalf("unmarshal current lyrics.get: %v", err)
	}
	if lyrResp.SongID != songA.ID || !lyrResp.Cached {
		t.Fatalf("expected current song lyrics cache hit, got %+v", lyrResp)
	}

	raw = callJSONRPC(t, dir, "library.tags.get", nil)
	if err := json.Unmarshal(raw, &tagsResp); err != nil {
		t.Fatalf("unmarshal current tags.get: %v", err)
	}
	if tagsResp.SongID != songA.ID || !tagsResp.Found {
		t.Fatalf("expected current song tags hit, got %+v", tagsResp)
	}

	// 8. search.semantic: 纯音乐 + 标签过滤命中 songB。
	raw = callJSONRPC(t, dir, "search.semantic", map[string]any{
		"tags":          []string{"钢琴", "不存在的标签"},
		"match_any_tag": true,
		"instrumental":  true,
	})
	if err := json.Unmarshal(raw, &semResp); err != nil {
		t.Fatalf("unmarshal search.semantic(instrumental): %v", err)
	}
	if semResp.Total != 1 || len(semResp.Items) != 1 || semResp.Items[0].SongID != songB.ID {
		t.Fatalf("expected songB for instrumental+match_any_tag search, got %+v", semResp)
	}

	// 9. library.tags.set: 单条模式写入 songC 标签，之后 untagged 清零。
	raw = callJSONRPC(t, dir, "library.tags.set", map[string]any{
		"song_id": songC.ID,
		"tags":    []string{"独立"},
		"summary": "独立音乐草稿",
	})
	if err := json.Unmarshal(raw, &setResp); err != nil || setResp.Updated != 1 {
		t.Fatalf("unexpected single tags.set response: %s (%v)", raw, err)
	}
	raw = callJSONRPC(t, dir, "library.tags.untagged", nil)
	if err := json.Unmarshal(raw, &untaggedResp); err != nil {
		t.Fatalf("unmarshal final tags.untagged: %v", err)
	}
	if untaggedResp.Total != 0 || len(untaggedResp.Items) != 0 {
		t.Fatalf("expected 0 untagged songs after tagging songC, got %+v", untaggedResp)
	}

	// 10. 参数校验：library.tags.set 缺少 song_id 与 items 应返回错误。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := control.CallRPC(ctx, dir, "library.tags.set", json.RawMessage(`{}`), func(json.RawMessage) error { return nil }); err == nil {
		t.Fatalf("expected error for empty library.tags.set params")
	}

	// 11. library.lyrics.get format 裁剪（plain / synced / invalid）。
	var plainResp rpcLyricsGetResult
	raw = callJSONRPC(t, dir, "library.lyrics.get", map[string]any{
		"song_id": songA.ID,
		"format":  "plain",
	})
	if err := json.Unmarshal(raw, &plainResp); err != nil {
		t.Fatalf("unmarshal lyrics.get(plain): %v", err)
	}
	if !plainResp.Cached || plainResp.PlainText == "" || plainResp.SyncedLRC != "" {
		t.Fatalf("expected plain_text only for format=plain, got %+v", plainResp)
	}

	var syncedResp rpcLyricsGetResult
	raw = callJSONRPC(t, dir, "library.lyrics.get", map[string]any{
		"song_id": songA.ID,
		"format":  "synced",
	})
	if err := json.Unmarshal(raw, &syncedResp); err != nil {
		t.Fatalf("unmarshal lyrics.get(synced): %v", err)
	}
	if !syncedResp.Cached || syncedResp.SyncedLRC == "" || syncedResp.PlainText != "" {
		t.Fatalf("expected synced_lrc only for format=synced, got %+v", syncedResp)
	}
	if err := control.CallRPC(ctx, dir, "library.lyrics.get", json.RawMessage(`{"format":"xml"}`), func(json.RawMessage) error { return nil }); err == nil {
		t.Fatalf("expected invalid format error")
	}

	// 12. player.play 与 player.insert_next 返回曲目摘要、play_mode 与 effective_next。
	raw = callJSONRPC(t, dir, "player.play", map[string]any{"song_id": songA.ID})
	var playResp playerAccepted
	if err := json.Unmarshal(raw, &playResp); err != nil {
		t.Fatalf("unmarshal player.play: %v", err)
	}
	if !playResp.Started || playResp.Track == nil || playResp.Track.ID != songA.ID || playResp.State == "" {
		t.Fatalf("expected player.play to include track and state, got %+v", playResp)
	}

	callJSONRPC(t, dir, "player.mode", map[string]any{"mode": "shuffle"})
	raw = callJSONRPC(t, dir, "player.insert_next", map[string]any{"song_id": songB.ID})
	var insResp struct {
		Index         int             `json:"index"`
		Changed       bool            `json:"changed"`
		Track         *rpcControlSong `json:"track"`
		PlayMode      string          `json:"play_mode"`
		EffectiveNext bool            `json:"effective_next"`
	}
	if err := json.Unmarshal(raw, &insResp); err != nil {
		t.Fatalf("unmarshal player.insert_next(shuffle): %v", err)
	}
	if insResp.Track == nil || insResp.Track.ID != songB.ID || insResp.PlayMode != "shuffle" || !insResp.EffectiveNext {
		t.Fatalf("expected shuffle insert_next effective_next=true with track, got %+v", insResp)
	}

	callJSONRPC(t, dir, "player.mode", map[string]any{"mode": "loop_one"})
	raw = callJSONRPC(t, dir, "player.insert_next", map[string]any{"song_id": songC.ID})
	if err := json.Unmarshal(raw, &insResp); err != nil {
		t.Fatalf("unmarshal player.insert_next(loop_one): %v", err)
	}
	if insResp.Track == nil || insResp.Track.ID != songC.ID || insResp.PlayMode != "loop_one" || insResp.EffectiveNext {
		t.Fatalf("expected loop_one insert_next effective_next=false, got %+v", insResp)
	}

	// 13. 批量 player.insert_next（按传入正序插在 current+1, current+2）与 player.queue from_current=true。
	callJSONRPC(t, dir, "player.mode", map[string]any{"mode": "shuffle"})
	raw = callJSONRPC(t, dir, "player.insert_next", map[string]any{
		"items": []map[string]any{
			{"song_id": songC.ID},
			{"song_id": songB.ID},
		},
	})
	var batchInsResp struct {
		Index           int               `json:"index"`
		Changed         bool              `json:"changed"`
		Tracks          []*rpcControlSong `json:"tracks"`
		InsertedCount   int               `json:"inserted_count"`
		EffectiveNext   bool              `json:"effective_next"`
		ConsecutiveNext bool              `json:"consecutive_next"`
	}
	if err := json.Unmarshal(raw, &batchInsResp); err != nil {
		t.Fatalf("unmarshal batch player.insert_next: %v", err)
	}
	if batchInsResp.InsertedCount != 2 || len(batchInsResp.Tracks) != 2 ||
		batchInsResp.Tracks[0].ID != songC.ID || batchInsResp.Tracks[1].ID != songB.ID ||
		!batchInsResp.EffectiveNext || !batchInsResp.ConsecutiveNext {
		t.Fatalf("unexpected batch insert_next response: %+v", batchInsResp)
	}

	raw = callJSONRPC(t, dir, "player.queue", map[string]any{
		"from_current": true,
		"limit":        3,
	})
	var qResp playerQueuePage
	if err := json.Unmarshal(raw, &qResp); err != nil {
		t.Fatalf("unmarshal player.queue(from_current): %v", err)
	}
	if len(qResp.Items) < 3 || qResp.Items[0].Track.ID != songA.ID ||
		qResp.Items[1].Track.ID != songC.ID || qResp.Items[2].Track.ID != songB.ID {
		t.Fatalf("expected [songA, songC, songB] from_current, got %+v", qResp.Items)
	}

	// 14. library.songs compact=true 与 sample=true（全库随机抽样与歌单抽样）。
	raw = callJSONRPC(t, dir, "library.songs", map[string]any{
		"sample":  true,
		"compact": true,
		"limit":   2,
	})
	var sampleResp struct {
		Songs   []map[string]any `json:"songs"`
		Total   int              `json:"total"`
		Compact bool             `json:"compact"`
		Sampled bool             `json:"sampled"`
	}
	if err := json.Unmarshal(raw, &sampleResp); err != nil {
		t.Fatalf("unmarshal library.songs(sample,compact): %v", err)
	}
	if !sampleResp.Compact || !sampleResp.Sampled || sampleResp.Total != 3 || len(sampleResp.Songs) != 2 {
		t.Fatalf("unexpected sample+compact response: %+v", sampleResp)
	}
	if _, hasTrackRef := sampleResp.Songs[0]["track_ref"]; hasTrackRef {
		t.Fatalf("compact mode should omit track_ref, got %+v", sampleResp.Songs[0])
	}
	if sampleResp.Songs[0]["id"] == "" || sampleResp.Songs[0]["title"] == "" {
		t.Fatalf("compact mode should include id/title, got %+v", sampleResp.Songs[0])
	}

	raw = callJSONRPC(t, dir, "library.songs", map[string]any{
		"playlist_id": pl.ID,
		"sample":      true,
		"compact":     true,
		"limit":       5,
	})
	if err := json.Unmarshal(raw, &sampleResp); err != nil {
		t.Fatalf("unmarshal playlist sample: %v", err)
	}
	if !sampleResp.Sampled || sampleResp.Total != 2 || len(sampleResp.Songs) != 2 {
		t.Fatalf("expected 2 sampled songs from playlist %s, got %+v", pl.ID, sampleResp)
	}
}
