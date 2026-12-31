package wire

import (
	"encoding/json"
	"errors"
	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/player"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCoreFixturesCoverAllDTOs(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range Fixtures() {
		t.Run(f.Name, func(t *testing.T) {
			seen[f.Type] = true
			b, err := Marshal(f.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !json.Valid(b) {
				t.Fatal("invalid JSON")
			}
		})
	}
	for _, typ := range Types {
		if !seen[typ.Name()] {
			t.Errorf("no core fixture for %s", typ.Name())
		}
	}
}
func TestCommentThreadProjection(t *testing.T) {
	author := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "17"}
	root := source.Comment{
		ID: "10", AuthorRef: author, Avatar: "avatar", Likes: math.MaxInt64,
		AuthorLevel: 6, AuthorBadges: []string{"UP主"}, Location: "北京", Hot: true, Pinned: true, UpLiked: true,
		Replies: []source.Comment{{
			ID: "12", ParentID: "11", RootID: "10",
			Quoted:  &source.CommentQuote{ID: "11", Author: "听众", AuthorRef: author, Content: "原文"},
			Replies: []source.Comment{{Content: "nested"}},
		}},
	}
	page := FromComments(source.CommentPage{Page: 2, Root: &root, Comments: []source.Comment{{
		ID: "13", Quoted: &source.CommentQuote{ID: "9", Deleted: true, Content: "private"},
	}}})
	root.AuthorBadges[0] = "changed"
	got := page.Root
	if got == nil || got.ID != "10" || got.Avatar != "avatar" || got.Likes != "9223372036854775807" || got.AuthorLevel != 6 ||
		strings.Join(got.AuthorBadges, ",") != "UP主" || got.Location != "北京" || !got.Hot || !got.Pinned || !got.UpLiked || len(got.Replies) != 1 {
		t.Fatalf("root: %+v", got)
	}
	reply := got.Replies[0]
	q := reply.Quoted
	if reply.ParentID != "11" || reply.RootID != "10" || q == nil || q.ID != "11" || q.Author != "听众" || q.AuthorRef == nil || q.AuthorRef.ID != "17" || q.Content != "原文" || q.Deleted {
		t.Fatalf("reply: %+v, quote: %+v", reply, q)
	}
	if q := page.Comments[0].Quoted; q == nil || !q.Deleted || q.Content != "" {
		t.Fatalf("deleted quote: %+v", q)
	}
	if b, err := Marshal(page); err != nil || strings.Contains(string(b), "nested") || strings.Contains(string(b), "private") {
		t.Fatalf("wire response: %s, %v", b, err)
	}
}

func TestProgramAndLegacySongIdentity(t *testing.T) {
	program := FromTrack(source.Track{Source: source.NetEase, ExternalID: "program:2066770638", Duration: 245})
	if program.ID != "netease:program:2066770638:1" || program.ExternalID != "program:2066770638" || program.DurationMS != 245000 {
		t.Fatalf("program identity/unit corrupted: %+v", program)
	}
	legacy := FromSong(store.Song{Source: "bilibili", BVID: "BV1legacy", CID: math.MaxInt64})
	if legacy.ID != "bilibili:BV1legacy:1" || legacy.RemoteID != "BV1legacy" || legacy.CID != "9223372036854775807" || legacy.AddedAt != nil {
		t.Fatalf("legacy normalization: %+v", legacy)
	}
}
func TestTimeUnitsAndNullable(t *testing.T) {
	now := time.Date(2026, 11, 17, 8, 9, 10, 123456789, time.FixedZone("UTC+8", 28800))
	s := FromSong(store.Song{AddedAt: now})
	if string(*s.AddedAt) != "2026-11-17T00:09:10.123Z" {
		t.Fatal(*s.AddedAt)
	}
	p := FromPlayer(player.State{Position: 1234567 * time.Microsecond, Duration: 2 * time.Second})
	if p.PositionMS != 1234 || p.DurationMS != 2000 || p.Current != nil || p.SleepUntil != nil || p.Queue == nil {
		t.Fatalf("player units/null: %+v", p)
	}
	if FromQueue(store.QueueState{Position: 1234}).PositionMS != 1234 {
		t.Fatal("queue ms was scaled")
	}
	if FromPlaylist(store.Playlist{CreatedAt: now.Unix()}).CreatedAt == nil {
		t.Fatal("Unix seconds omitted")
	}
}
func TestEnumAndCapabilityForwardCompatibility(t *testing.T) {
	p := FromPlayer(player.State{PlaybackState: media.State(99), Mode: player.Mode(99), Quality: source.Quality(99)})
	if p.State != "unknown:99" || p.Mode != "unknown:99" || p.Quality != "unknown:99" {
		t.Fatal(p)
	}
	c := FromCapabilities(source.CapComments | source.CapRelated | source.CapBrowse | source.Capability(1<<31))
	if strings.Join(c.Names, ",") != "comments,related,browse" || c.UnknownBits != "2147483648" {
		t.Fatal(c)
	}
}
func TestNoSecretsInPresentationProjection(t *testing.T) {
	cfg := FromSyncConfig(coresync.Config{Remote: "https://user:SECRET@example.invalid/r.git?token=SECRET#SECRET", SSHKey: "SECRET", KnownHosts: "SECRET"})
	status := FromSyncStatus(coresync.Status{Remote: "https://user:SECRET@example.invalid/r.git", Auth: "SECRET", AuthHint: "SECRET", LastError: "SECRET", Warnings: []string{"SECRET"}, KeyIssue: "SECRET"})
	stream := FromStream(media.Stream{URL: "https://example.invalid?token=SECRET", Headers: map[string]string{"Authorization": "SECRET", "Cookie": "SECRET"}})
	for _, v := range []any{cfg, status, stream, FromPlaylist(store.Playlist{ScanError: "SECRET"})} {
		b, err := Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "SECRET") {
			t.Fatalf("secret exposed: %T", v)
		}
	}
	if cfg.Remote != "https://example.invalid/r.git" || !status.HasError || status.WarningCount != 1 {
		t.Fatal("safe status lost")
	}
	for _, unsafe := range []string{"https://invalid%secret/r", "user:SECRET@host:repo", "host:repo?SECRET"} {
		if PublicRemote(unsafe) != "" {
			t.Fatalf("unsafe remote retained: %q", unsafe)
		}
	}
}
func TestEngineProjectionCopiesHeaders(t *testing.T) {
	h := map[string]string{"Referer": "https://example.invalid"}
	e := FromEngineStream(media.Stream{Headers: h})
	h["Cookie"] = "SECRET"
	if _, exists := e.Headers["Cookie"]; exists {
		t.Fatal("engine stream aliases mutable core headers")
	}
}
func TestMarshalRejectsLossyAndMalformedValues(t *testing.T) {
	bad := []any{Track{CID: "9223372036854775808"}, Track{CID: "01"}, QueueSnapshot{IDs: []string{}, PositionMS: math.MaxInt64}, PlaybackSnapshot{Queue: []Song{}, Volume: math.NaN()}, BrowseEntry{}, BrowseEntry{Ref: &BrowseRef{}, Track: &Track{}}, QueueSnapshot{IDs: nil}, Timestamp("2026-02-31T00:00:00.000Z")}
	for _, v := range bad {
		if _, err := Marshal(v); err == nil {
			t.Errorf("accepted invalid %T", v)
		}
	}
}

func TestValidatedInputConversions(t *testing.T) {
	ref := source.Ref{Source: source.NetEase, ExternalID: "program:2066770638", Page: 1, CID: math.MaxInt64}
	if got, err := FromRef(ref).Core(); err != nil || got != ref {
		t.Fatalf("ref roundtrip: %+v %v", got, err)
	}
	for _, v := range []TrackRef{{Source: "netease", ExternalID: "program:1", Page: 0, CID: "0"}, {Source: "netease", ExternalID: "program:1", Page: 1, CID: "01"}, {Source: "netease", ExternalID: "program:1", Page: 1, CID: "-1"}, {Source: "", ExternalID: "1", Page: 1, CID: "0"}} {
		if _, err := v.Core(); err == nil {
			t.Errorf("accepted invalid ref: %+v", v)
		}
	}
	validBrowseRefs := []BrowseRef{
		{Source: "netease", Kind: "radios"},
		{Source: "netease", Kind: "daily"},
		{Source: "netease", Kind: "radar"},
		{Source: "netease", Kind: "toplist"},
		{Source: "netease", Kind: "fm"},
		{Source: "netease", Kind: "radio-sub"},
		{Source: "netease", Kind: "radio-recommend"},
		{Source: "netease", Kind: "radio-categories"},
		{Source: "netease", Kind: "radio-category", ID: "2001"},
		{Source: "netease", Kind: "radio-programs"},
		{Source: "netease", Kind: "artist", ID: "6452"},
		{Source: "netease", Kind: "user", ID: "32953014"},
		{Source: "netease", Kind: "user-programs", ID: "32953014"},
		{Source: "netease", Kind: "radio", ID: "99"},
		{Source: "netease", Kind: "playlist", ID: "100"},
		{Source: "bilibili", Kind: "popular"},
		{Source: "bilibili", Kind: "ranking", ID: "0"},
		{Source: "bilibili", Kind: "ranking", ID: "3"},
		{Source: "bilibili", Kind: "region", ID: "31"},
		{Source: "bilibili", Kind: "regions"},
		{Source: "bilibili", Kind: "user", ID: "17"},
	}
	for _, v := range validBrowseRefs {
		got, err := v.Core()
		if err != nil {
			t.Errorf("rejected valid browse ref %+v: %v", v, err)
			continue
		}
		if string(got.Source) != string(v.Source) || string(got.Kind) != string(v.Kind) || got.ID != v.ID {
			t.Errorf("browse ref mismatch: got %+v want %+v", got, v)
		}
	}
	invalidBrowseRefs := []BrowseRef{
		{Source: "netease", Kind: "radios", ID: "1"},
		{Source: "netease", Kind: "daily", ID: "1"},
		{Source: "netease", Kind: "radar", ID: "1"},
		{Source: "netease", Kind: "toplist", ID: "1"},
		{Source: "netease", Kind: "fm", ID: "1"},
		{Source: "netease", Kind: "artist"},
		{Source: "netease", Kind: "artist", ID: "0"},
		{Source: "netease", Kind: "artist", ID: "-5"},
		{Source: "netease", Kind: "artist", ID: "abc"},
		{Source: "netease", Kind: "radio-category"},
		{Source: "netease", Kind: "popular"},
		{Source: "netease", Kind: "future", ID: "1"},
		{Source: "bilibili", Kind: "popular", ID: "1"},
		{Source: "bilibili", Kind: "regions", ID: "1"},
		{Source: "bilibili", Kind: "ranking"},
		{Source: "bilibili", Kind: "ranking", ID: "-1"},
		{Source: "bilibili", Kind: "ranking", ID: "music"},
		{Source: "bilibili", Kind: "region"},
		{Source: "bilibili", Kind: "region", ID: "0"},
		{Source: "bilibili", Kind: "region", ID: "-3"},
		{Source: "bilibili", Kind: "region", ID: "abc"},
		{Source: "bilibili", Kind: "daily"},
		{Source: "local", Kind: "daily"},
		{Source: "", Kind: "daily"},
	}
	for _, v := range invalidBrowseRefs {
		if _, err := v.Core(); err == nil {
			t.Errorf("accepted invalid browse ref: %+v", v)
		}
	}
	if got, err := Quality("lossless").Core(); err != nil || got != source.QualityLossless {
		t.Fatal(got, err)
	}
	if _, err := Quality("unknown:99").Core(); err == nil {
		t.Fatal("unknown quality accepted as command")
	}
	if got, err := PlaybackMode("ordered").Core(); err != nil || got != player.ModeOrdered {
		t.Fatal(got, err)
	}
	if _, err := PlaybackMode("future").Core(); err == nil {
		t.Fatal("unknown mode accepted as command")
	}
	if got, err := (Clip{StartMS: 1234}).Core(); err != nil || got.EndMS != 0 {
		t.Fatal(got, err)
	}
	for _, v := range []Clip{{StartMS: -1}, {StartMS: 10, EndMS: 9}, {StartMS: 10, EndMS: 10}, {EndMS: math.MaxInt64}} {
		if _, err := v.Core(); err == nil {
			t.Errorf("accepted invalid clip: %+v", v)
		}
	}
}

func TestSchemaEnumsBrowseAndSearchKinds(t *testing.T) {
	wantBrowse := []string{
		"artist", "user", "user-programs", "radio", "radios", "playlist",
		"daily", "radar", "toplist", "fm",
		"radio-sub", "radio-recommend", "radio-categories", "radio-category", "radio-programs",
		"popular", "ranking", "region", "regions",
		"video-parts", "season", "series", "favorite", "watch-later", "collected", "user-collections",
	}
	wantSearch := []string{"track", "radio", "program"}
	found := map[string][]string{}
	for _, e := range Enums {
		found[e.Name] = e.Values
	}
	if !reflect.DeepEqual(found["BrowseKind"], wantBrowse) {
		t.Fatalf("BrowseKind enum = %v, want %v", found["BrowseKind"], wantBrowse)
	}
	if !reflect.DeepEqual(found["SearchKind"], wantSearch) {
		t.Fatalf("SearchKind enum = %v, want %v", found["SearchKind"], wantSearch)
	}
}

func TestBrowseCoverImportableAndTypedSearchProjection(t *testing.T) {
	track := source.Track{Source: source.NetEase, ExternalID: "program:42", Title: "声音", Cover: "https://example.invalid/track.jpg"}
	ref := source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "99"}
	entry := FromBrowseEntry(source.BrowseEntry{Title: "电台", Subtitle: "主播", Cover: "https://example.invalid/radio.jpg", Ref: ref})
	if entry.Cover != "https://example.invalid/radio.jpg" || entry.Ref == nil || entry.Ref.Kind != "radio" {
		t.Fatalf("browse entry cover/ref: %+v", entry)
	}
	playable := FromBrowseEntry(source.BrowseEntry{Title: track.Title, Cover: track.Cover, Track: &track})
	if playable.Cover != track.Cover || playable.Track == nil {
		t.Fatalf("playable entry cover/track: %+v", playable)
	}

	rawPage := source.BrowsePage{
		Title: "排行榜",
		Entries: []source.BrowseEntry{
			{Title: "电台", Cover: "https://example.invalid/radio.jpg", Ref: ref},
		},
		Page:    1,
		HasMore: true,
	}
	if p := FromBrowsePage(rawPage); p.Importable {
		t.Fatalf("FromBrowsePage default Importable = true, want false")
	}
	for _, tc := range []struct {
		ref  source.BrowseRef
		want bool
	}{
		{source.BrowseRef{Source: source.NetEase, Kind: source.BrowseDaily}, true},
		{source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "99"}, true},
		{source.BrowseRef{Source: source.Bilibili, Kind: source.BrowsePopular}, true},
		{source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "0"}, true},
		{source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "31"}, true},
		{source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadar}, false},
		{source.BrowseRef{Source: source.NetEase, Kind: source.BrowseToplist}, false},
		{source.BrowseRef{Source: source.NetEase, Kind: source.BrowseFM}, false},
		{source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegions}, false},
	} {
		got := FromBrowsePageFor(rawPage, tc.ref)
		if got.Importable != tc.want {
			t.Errorf("FromBrowsePageFor(%s).Importable = %v, want %v", tc.ref, got.Importable, tc.want)
		}
		if _, err := Marshal(got); err != nil {
			t.Errorf("Marshal(BrowsePage for %s): %v", tc.ref, err)
		}
	}

	ts := FromTypedSearch(app.TypedSearchResult{
		Entries: []source.BrowseEntry{
			{Title: "电台", Cover: "https://example.invalid/radio.jpg", Ref: ref},
			{Title: track.Title, Cover: track.Cover, Track: &track},
		},
		HasMore: true,
		Warn:    errors.New("部分音源搜索失败"),
	})
	if len(ts.Entries) != 2 || ts.Entries[0].Cover != "https://example.invalid/radio.jpg" || !ts.HasMore || ts.Warning != "部分音源搜索失败" {
		t.Fatalf("typed search projection: %+v", ts)
	}
	if _, err := Marshal(ts); err != nil {
		t.Fatalf("Marshal(TypedSearchPage): %v", err)
	}

	emptyTS := FromTypedSearch(app.TypedSearchResult{})
	if emptyTS.Entries == nil || len(emptyTS.Entries) != 0 || emptyTS.HasMore || emptyTS.Warning != "" {
		t.Fatalf("empty typed search projection: %+v", emptyTS)
	}
	if _, err := Marshal(emptyTS); err != nil {
		t.Fatalf("Marshal(empty TypedSearchPage): %v", err)
	}
}

func TestLyricLineWordsProjection(t *testing.T) {
	plain := FromLyricLine(lyrics.Line{StartMS: 1200, Text: "普通行"})
	if plain.StartMS != 1200 || plain.EndMS != 0 || plain.Words == nil || len(plain.Words) != 0 {
		t.Fatalf("plain lyric projection: %+v", plain)
	}
	if _, err := Marshal(plain); err != nil {
		t.Fatalf("Marshal(plain LyricLine): %v", err)
	}

	yrc := FromLyricLine(lyrics.Line{
		StartMS:     1234,
		EndMS:       2234,
		Text:        "你好",
		Translation: "Hello",
		Words: []lyrics.Word{
			{StartMS: 1234, DurationMS: 450, Text: "你"},
			{StartMS: 1684, DurationMS: 550, Text: "好"},
		},
	})
	if yrc.EndMS != 2234 || len(yrc.Words) != 2 || yrc.Words[0].DurationMS != 450 || yrc.Words[1].Text != "好" {
		t.Fatalf("yrc lyric projection: %+v", yrc)
	}
	if _, err := Marshal(yrc); err != nil {
		t.Fatalf("Marshal(yrc LyricLine): %v", err)
	}
}

func TestCustomTitlePartCountAndReadOnlyProjection(t *testing.T) {
	song := FromSong(store.Song{
		Source:      "bilibili",
		RemoteID:    "BV1alias",
		Page:        1,
		Title:       "【搬运】原始标题",
		CustomTitle: "歌名别名",
	})
	if song.CustomTitle != "歌名别名" {
		t.Fatalf("FromSong CustomTitle = %q, want %q", song.CustomTitle, "歌名别名")
	}
	b, err := Marshal(song)
	if err != nil {
		t.Fatalf("Marshal(Song): %v", err)
	}
	if !strings.Contains(string(b), `"custom_title":"歌名别名"`) {
		t.Fatalf("Song JSON missing custom_title: %s", b)
	}

	ann := FromSongAnnotation(store.SongAnnotation{
		SongID:      song.ID,
		CustomTitle: "注释别名",
	})
	if ann.CustomTitle != "注释别名" {
		t.Fatalf("FromSongAnnotation CustomTitle = %q, want %q", ann.CustomTitle, "注释别名")
	}
	if b, err := Marshal(ann); err != nil || !strings.Contains(string(b), `"custom_title":"注释别名"`) {
		t.Fatalf("Marshal(SongAnnotation): %s %v", b, err)
	}

	track := FromTrack(source.Track{
		Source:     source.Bilibili,
		ExternalID: "BV1parts",
		Page:       2,
		PartCount:  7,
		Title:      "多P视频",
	})
	if track.PartCount != 7 {
		t.Fatalf("FromTrack PartCount = %d, want 7", track.PartCount)
	}
	if b, err := Marshal(track); err != nil || !strings.Contains(string(b), `"part_count":7`) {
		t.Fatalf("Marshal(Track): %s %v", b, err)
	}

	cand := FromCandidate(source.Candidate{
		Track: source.Track{
			Source:     source.Bilibili,
			ExternalID: "BV1parts",
			PartCount:  4,
			Title:      "搜索多P",
		},
	})
	if cand.Track.PartCount != 4 {
		t.Fatalf("FromCandidate Track.PartCount = %d, want 4", cand.Track.PartCount)
	}

	ro := FromRemotePlaylist(source.Playlist{
		ID:       "bili-season-1",
		Source:   source.Bilibili,
		RemoteID: "season:1:2",
		Title:    "订阅合集",
		Count:    12,
		ReadOnly: true,
	})
	if !ro.ReadOnly {
		t.Fatalf("FromRemotePlaylist ReadOnly = false, want true")
	}
	if b, err := Marshal(ro); err != nil || !strings.Contains(string(b), `"read_only":true`) {
		t.Fatalf("Marshal(RemotePlaylist): %s %v", b, err)
	}

	multiSong := FromSong(store.Song{
		Source:    "bilibili",
		RemoteID:  "BV1songparts",
		Page:      1,
		PartCount: 4,
		Title:     "多P歌曲",
	})
	if multiSong.PartCount != 4 {
		t.Fatalf("FromSong PartCount = %d, want 4", multiSong.PartCount)
	}
	if b, err := Marshal(multiSong); err != nil || !strings.Contains(string(b), `"part_count":4`) {
		t.Fatalf("Marshal(Song): %s %v", b, err)
	}
}

func TestOptionalPluginExtra(t *testing.T) {
	track := source.Track{Source: "concert", ExternalID: "7", Extra: map[string]any{"variant": "live"}}
	song := FromSong(app.SongFromTrack(track))
	view := FromTrack(track)
	ref := FromRef(track.Ref())
	track.Extra["variant"] = "changed"
	for _, dto := range []any{song, view, ref} {
		b, err := Marshal(dto)
		if err != nil || !strings.Contains(string(b), `"extra":{"variant":"live"}`) {
			t.Fatalf("%T: %s %v", dto, b, err)
		}
	}
	core, err := ref.Core()
	if err != nil || core.Extra == nil || (*core.Extra)["variant"] != "live" || core.Key() != song.ID {
		t.Fatal(core, err)
	}
	b, err := Marshal(FromRef(source.Ref{Source: "local", ExternalID: "file"}))
	if err != nil || strings.Contains(string(b), "extra") {
		t.Fatalf("legacy: %s %v", b, err)
	}
}
