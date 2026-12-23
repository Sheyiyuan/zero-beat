package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

func beginContentRPCTest(t *testing.T, model *Model, ctx context.Context, method, params string) (tea.Cmd, <-chan control.Outcome) {
	t.Helper()
	reply := make(chan control.Outcome, 1)
	_, cmd := model.Update(control.Invocation{Context: ctx, Method: method, Params: json.RawMessage(params), Reply: reply})
	return cmd, reply
}

func finishContentRPCTest(t *testing.T, cmd tea.Cmd, reply <-chan control.Outcome) control.Outcome {
	t.Helper()
	if cmd != nil {
		cmd()
	}
	select {
	case outcome := <-reply:
		return outcome
	default:
		t.Fatal("missing content RPC response")
		return control.Outcome{}
	}
}

func TestContentRPCCommentsSnapshotAndProjection(t *testing.T) {
	m, src := contentFixture()
	m.current = &store.Song{Source: string(source.Bilibili), RemoteID: "BVfirst", Page: 3}
	src.comments = func(_ context.Context, ref source.Ref, page int) (source.CommentPage, error) {
		if ref.ExternalID != "BVfirst" || ref.Page != 3 || page != 2 {
			t.Fatalf("request did not use the snapshotted ref: %+v page %d", ref, page)
		}
		return source.CommentPage{Page: page, HasMore: true, Notice: "预览", Comments: []source.Comment{{
			ID: "38", Author: "作者", AuthorRef: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "10"},
			Content: "一条评论", Avatar: "https://example.invalid/private", Likes: 9007199254740993, ReplyCount: 3,
		}}}, nil
	}
	cmd, reply := beginContentRPCTest(t, m, nil, "content.comments", `{"page":2}`)
	if cmd == nil {
		t.Fatal("network request should run outside the TUI update")
	}
	m.current = &store.Song{Source: string(source.Bilibili), RemoteID: "BVsecond", Page: 1}
	outcome := finishContentRPCTest(t, cmd, reply)
	result := outcome.Result.(map[string]any)
	comments := result["comments"].([]contentRPCComment)
	if len(comments) != 1 || comments[0].Likes != "9007199254740993" || comments[0].AuthorRef.ID != "10" || result["page"] != 2 || result["notice"] != "预览" {
		t.Fatalf("result = %+v", result)
	}
	encoded, err := json.Marshal(result)
	if err != nil || strings.Contains(string(encoded), "private") || m.content != nil {
		t.Fatalf("projection changed UI or exposed avatar: %s, %v", encoded, err)
	}
}

type replySource struct {
	*contentSource
	root source.Comment
}

func (s *replySource) CommentReplies(_ context.Context, ref source.Ref, id string, page int) (source.CommentPage, error) {
	if ref.ExternalID != "BVfirst" || id != s.root.ID {
		return source.CommentPage{}, errors.New("楼层引用错误")
	}
	return source.CommentPage{Page: page, Root: &s.root, Comments: s.root.Replies}, nil
}

func TestContentRPCCommentThreads(t *testing.T) {
	m, src := contentFixture()
	m.current = &store.Song{Source: string(source.Bilibili), RemoteID: "BVfirst"}
	author := source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "17"}
	root := source.Comment{
		ID: "7", Author: "甲", AuthorRef: author, ReplyCount: 8, CreatedAt: time.Unix(1700000000, 0),
		AuthorLevel: 6, AuthorBadges: []string{"UP主"}, Location: "上海", Pinned: true, Hot: true, UpLiked: true,
		Quoted: &source.CommentQuote{ID: "6", Deleted: true, Content: "private"},
		Replies: []source.Comment{{
			ID: "9", RootID: "7", ParentID: "8", AuthorRef: author, Avatar: "private",
			Quoted:  &source.CommentQuote{ID: "8", Author: "乙", Content: "原文", AuthorRef: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: "private"}},
			Replies: []source.Comment{{Content: "nested"}},
		}},
	}
	src.comments = func(context.Context, source.Ref, int) (source.CommentPage, error) {
		return source.CommentPage{Comments: []source.Comment{root}, Page: 1}, nil
	}
	cmd, reply := beginContentRPCTest(t, m, nil, "content.comments", `{"comment_id":"7"}`)
	if got := finishContentRPCTest(t, cmd, reply); cmd != nil || got.Error == nil || got.Error.Code != -32010 {
		t.Fatalf("missing reply capability: %+v", got)
	}
	m.sources = source.NewRegistry(&replySource{contentSource: src, root: root})
	call := func(params string) map[string]any {
		t.Helper()
		cmd, reply := beginContentRPCTest(t, m, nil, "content.comments", params)
		got := finishContentRPCTest(t, cmd, reply)
		if cmd == nil || got.Error != nil {
			t.Fatalf("params=%s: %+v", params, got.Error)
		}
		raw, err := json.Marshal(got.Result)
		if err != nil || strings.Contains(string(raw), "private") || strings.Contains(string(raw), "nested") {
			t.Fatalf("projection: %s %v", raw, err)
		}
		return got.Result.(map[string]any)
	}
	page := call(`{"comment_id":" "}`)
	item := page["comments"].([]contentRPCComment)[0]
	if page["root_comment"] != nil || item.AuthorRef == nil || !item.Pinned || !item.Hot || !item.UpLiked || item.AuthorLevel != 6 ||
		item.Location != "上海" || strings.Join(item.AuthorBadges, ",") != "UP主" || item.CreatedAt != "2023-11-14T22:13:20Z" || len(item.Replies) != 1 {
		t.Fatalf("metadata: %+v", item)
	}
	if item.Quoted == nil || !item.Quoted.Deleted || item.Quoted.Content != "" {
		t.Fatalf("deleted quote: %+v", item.Quoted)
	}
	preview := item.Replies[0]
	if preview.ParentID != "8" || preview.RootID != "7" || preview.AuthorRef == nil || preview.Quoted == nil ||
		*preview.Quoted != (contentRPCCommentQuote{ID: "8", Author: "乙", Content: "原文"}) {
		t.Fatalf("preview: %+v", preview)
	}
	item = call(`{"compact":true,"include_replies":true}`)["comments"].([]contentRPCComment)[0]
	if item.AuthorRef != nil || len(item.Replies) != 1 || item.Replies[0].AuthorRef != nil {
		t.Fatalf("compact preview: %+v", item)
	}
	page = call(`{"comment_id":" 7 ","page":2,"compact":true,"include_replies":false}`)
	item = page["root_comment"].(contentRPCComment)
	thread := page["comments"].([]contentRPCComment)
	if page["page"] != 2 || item.ID != "7" || item.ReplyCount != 8 || item.AuthorRef != nil || len(item.Replies) != 0 ||
		len(thread) != 1 || thread[0].ID != "9" || thread[0].AuthorRef != nil || len(thread[0].Replies) != 0 {
		t.Fatalf("compact thread: %+v", page)
	}
}

func TestContentRPCRelatedRecommendationRefAndUnsupportedProgram(t *testing.T) {
	m, src := contentFixture()
	src.fakeSource.id = source.NetEase
	m.sources = source.NewRegistry(src)
	src.related = func(_ context.Context, ref source.Ref) ([]source.Candidate, error) {
		if ref.ExternalID != "12" {
			t.Fatalf("unexpected ref: %+v", ref)
		}
		return []source.Candidate{{Track: source.Track{Source: source.NetEase, ExternalID: "34", Page: 1, CID: 9007199254740993, Title: "下一首", Cover: "private"}, VIP: true}, {Track: source.Track{Source: source.NetEase, ExternalID: "56"}}}, nil
	}
	cmd, reply := beginContentRPCTest(t, m, nil, "content.related", `{"track_ref":{"source":"netease","external_id":"12"},"size":1}`)
	result := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)
	candidates := result["candidates"].([]contentRPCRecommendation)
	if len(candidates) != 1 || candidates[0].Track.TrackRef.ExternalID != "34" || !candidates[0].VIP {
		t.Fatalf("recommendations = %+v", candidates)
	}
	encoded, err := json.Marshal(result)
	if err != nil || !strings.Contains(string(encoded), `"cid":"9007199254740993"`) || strings.Contains(string(encoded), "private") {
		t.Fatalf("projection = %s, %v", encoded, err)
	}
	cmd, reply = beginContentRPCTest(t, m, nil, "content.related", `{"track_ref":{"source":"netease","external_id":"program:99"}}`)
	if got := finishContentRPCTest(t, cmd, reply); cmd != nil || got.Error == nil || got.Error.Code != -32010 {
		t.Fatalf("unsupported program = %+v", got)
	}
}

func TestBrowseRPCRootsPagesProgramsAndProfiles(t *testing.T) {
	m, src := browseFixture()
	src.fakeSource.id = source.NetEase
	m.sources = source.NewRegistry(src)
	src.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		if ref.Source != source.NetEase || ref.Kind != source.BrowseRadios || ref.ID != "" || page != 2 {
			t.Fatalf("browse target = %+v, page %d", ref, page)
		}
		return source.BrowsePage{Title: "电台", Page: page, Entries: []source.BrowseEntry{{
			Title: "节目", Track: &source.Track{Source: source.NetEase, ExternalID: "program:10", Title: "节目"},
		}}}, nil
	}
	cmd, reply := beginContentRPCTest(t, m, nil, "browse.roots", `{"source":"netease"}`)
	roots := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)["entries"].([]contentBrowseEntry)
	params, err := json.Marshal(map[string]any{"browse_ref": roots[0].BrowseRef, "page": 2})
	if err != nil {
		t.Fatal(err)
	}
	cmd, reply = beginContentRPCTest(t, m, nil, "browse.page", string(params))
	page := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)
	entries := page["entries"].([]contentBrowseEntry)
	if len(entries) != 1 || entries[0].Track.TrackRef.ExternalID != "program:10" || entries[0].Track.ID != "netease:program:10:1" {
		t.Fatalf("browse entries = %+v", entries)
	}
	cmd, reply = beginContentRPCTest(t, m, nil, "browse.parse", `{"text":"https://music.163.com/#/djradio?id=42"}`)
	ref := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)["ref"].(*contentBrowseRef)
	if ref.Source != source.NetEase || ref.Kind != source.BrowseRadio || ref.ID != "42" {
		t.Fatalf("link = %+v", ref)
	}
	src.profilesFn = func(_ context.Context, ref source.Ref) ([]source.BrowseEntry, error) {
		if ref.ExternalID != "program:10" {
			t.Fatalf("profile target = %+v", ref)
		}
		author := source.BrowseEntry{Title: "主播", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: "12"}}
		return []source.BrowseEntry{author, author, {Title: "电台", Ref: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseRadio, ID: "42"}}}, nil
	}
	cmd, reply = beginContentRPCTest(t, m, nil, "browse.profiles", `{"track_ref":{"source":"netease","external_id":"program:10"},"authors_only":true}`)
	profiles := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)["entries"].([]contentBrowseEntry)
	if len(profiles) != 1 || profiles[0].BrowseRef.ID != "12" {
		t.Fatalf("profiles = %+v", profiles)
	}
}

func TestContentRPCCancellationAndProviderErrors(t *testing.T) {
	m, src := contentFixture()
	m.current = &store.Song{Source: string(source.Bilibili), RemoteID: "BVfirst"}
	ctx, cancel := context.WithCancel(context.Background())
	called := 0
	src.comments = func(_ context.Context, _ source.Ref, _ int) (source.CommentPage, error) {
		called++
		return source.CommentPage{}, errors.New("https://example.invalid?token=private")
	}
	cmd, reply := beginContentRPCTest(t, m, ctx, "content.comments", "")
	cancel()
	if got := finishContentRPCTest(t, cmd, reply); got.Error == nil || called != 0 {
		t.Fatalf("canceled outcome = %+v, calls = %d", got, called)
	}
	cmd, reply = beginContentRPCTest(t, m, nil, "content.comments", "")
	if got := finishContentRPCTest(t, cmd, reply); got.Error == nil || called != 1 || strings.Contains(got.Error.Message, "private") {
		t.Fatalf("provider error = %+v, calls = %d", got, called)
	}
}

func TestCheckedBrowseRefNewKindsAndPageMetadata(t *testing.T) {
	validRefs := []contentBrowseRef{
		{Source: source.NetEase, Kind: source.BrowseDaily},
		{Source: source.NetEase, Kind: source.BrowseRadar},
		{Source: source.NetEase, Kind: source.BrowseToplist},
		{Source: source.NetEase, Kind: source.BrowseFM},
		{Source: source.NetEase, Kind: source.BrowseRadioSub},
		{Source: source.NetEase, Kind: source.BrowseRadioRecommend},
		{Source: source.NetEase, Kind: source.BrowseRadioCategories},
		{Source: source.NetEase, Kind: source.BrowseRadioCategory, ID: "12"},
		{Source: source.NetEase, Kind: source.BrowseRadioPrograms},
		{Source: source.NetEase, Kind: source.BrowsePlaylist, ID: "19723756"},
		{Source: source.Bilibili, Kind: source.BrowsePopular},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "0"},
		{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "28"},
		{Source: source.Bilibili, Kind: source.BrowseRegions},
		{Source: source.Bilibili, Kind: source.BrowseUser, ID: "42"},
	}
	for _, in := range validRefs {
		got, err := checkedBrowseRef(&in)
		if err != nil || got.Source != in.Source || got.Kind != in.Kind || got.ID != in.ID {
			t.Fatalf("checkedBrowseRef(%+v) = %+v, %v", in, got, err)
		}
	}
	invalidRefs := []contentBrowseRef{
		{Source: source.NetEase, Kind: source.BrowseDaily, ID: "1"},
		{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "0"},
		{Source: source.Bilibili, Kind: source.BrowseRadio, ID: "10"},
	}
	for _, in := range invalidRefs {
		if _, err := checkedBrowseRef(&in); err == nil {
			t.Fatalf("checkedBrowseRef(%+v) 应拒绝非法引用", in)
		}
	}

	m, src := browseFixture()
	src.fakeSource.id = source.Bilibili
	m.sources = source.NewRegistry(src)
	src.browseFn = func(_ context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
		return source.BrowsePage{
			Title: "B 站音乐排行榜",
			Cover: "https://example.invalid/page.jpg",
			Page:  page,
			Entries: []source.BrowseEntry{{
				Title:    "热门视频",
				Subtitle: "UP主",
				Cover:    "https://example.invalid/entry.jpg",
				Track:    &source.Track{Source: source.Bilibili, ExternalID: "BV1xx", Page: 1, Title: "热门视频"},
			}},
		}, nil
	}
	cmd, reply := beginContentRPCTest(t, m, nil, "browse.page", `{"browse_ref":{"source":"bilibili","kind":"ranking","id":"3"},"page":1}`)
	page := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)
	if page["importable"] != true || page["cover"] != "https://example.invalid/page.jpg" {
		t.Fatalf("browse.page metadata = %+v", page)
	}
	entries := page["entries"].([]contentBrowseEntry)
	if len(entries) != 1 || entries[0].Cover != "https://example.invalid/entry.jpg" {
		t.Fatalf("browse.page entry cover = %+v", entries)
	}

	cmd, reply = beginContentRPCTest(t, m, nil, "browse.page", `{"browse_ref":{"source":"bilibili","kind":"regions"},"page":1}`)
	regionsPage := finishContentRPCTest(t, cmd, reply).Result.(map[string]any)
	if regionsPage["importable"] != false {
		t.Fatalf("regions page should not be importable: %+v", regionsPage)
	}
}
