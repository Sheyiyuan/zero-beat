package netease

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestParseComments(t *testing.T) {
	p, err := parseComments([]byte(`{"code":200,"more":true,"comments":[{"commentId":123,"content":" 第一行\n第二行 ","likedCount":12,"time":1700000000123,"user":{"nickname":"读者","avatarUrl":"//avatar"},"beReplied":[{"content":"父评论"}],"replyCount":5}]}`), 2)
	if err != nil || p.Page != 2 || !p.HasMore || len(p.Comments) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	c := p.Comments[0]
	if c.ID != "123" || c.Author != "读者" || c.Avatar != "https://avatar" || c.Content != "第一行\n第二行" || c.Likes != 12 || c.CreatedAt.UnixMilli() != 1700000000123 || c.ReplyCount != 5 {
		t.Fatalf("mapping: %+v", c)
	}
	p, err = parseComments([]byte(`{"code":200,"more":true,"comments":[{"commentId":1,"content":"回复","beReplied":[{}]}]}`), 1)
	if err != nil || p.Comments[0].ReplyCount != 0 || !p.Comments[0].CreatedAt.IsZero() {
		t.Fatalf("parent comment is not reply count: %+v %v", p, err)
	}
	for _, body := range []string{`{"code":200,"more":true,"comments":[]}`, `{"code":200,"comments":null}`} {
		p, err := parseComments([]byte(body), 1)
		if err != nil || p.HasMore || len(p.Comments) != 0 {
			t.Fatalf("empty: %+v %v", p, err)
		}
	}
}

func TestParseRelated(t *testing.T) {
	items, err := parseRelated([]byte(`{"code":200,"songs":[{"id":123,"name":"曲目","artists":[{"name":"歌手"}],"album":{"name":"专辑","picUrl":"//cover"},"duration":203500,"fee":1},{"name":"缺少 ID"}]}`))
	if err != nil || len(items) != 1 {
		t.Fatalf("%+v %v", items, err)
	}
	c := items[0]
	if c.Source != source.NetEase || c.ExternalID != "123" || c.Page != 1 || c.Title != "曲目" || c.Artist != "歌手" || c.Album != "专辑" || c.Cover != "https://cover" || c.Duration != 204 || !c.VIP {
		t.Fatalf("mapping: %+v", c)
	}
	if items, err := parseRelated([]byte(`{"code":200,"songs":[]}`)); err != nil || len(items) != 0 {
		t.Fatalf("empty: %+v %v", items, err)
	}
}

func TestContentErrorsAndCapabilities(t *testing.T) {
	for _, body := range []string{`{"code":301}`, `{"code":500}`, `{}`, `broken`} {
		if _, err := parseComments([]byte(body), 1); err == nil {
			t.Fatalf("comments swallowed: %s", body)
		}
		if _, err := parseRelated([]byte(body)); err == nil {
			t.Fatalf("related swallowed: %s", body)
		}
	}
	if _, err := parseComments([]byte(`{"code":301}`), 1); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("auth classification: %v", err)
	}
	c := New()
	if !c.Caps().Has(source.CapComments) || !c.Caps().Has(source.CapRelated) {
		t.Fatal("missing capabilities")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ref := source.Ref{Source: source.NetEase, ExternalID: "123"}
	if _, err := c.Comments(ctx, ref, 1); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := c.Related(ctx, ref); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, id := range []string{"", "x", "-1", "0"} {
		ref.ExternalID = id
		if _, err := c.Comments(context.Background(), ref, 1); err == nil {
			t.Fatal("invalid comment ref")
		}
		if _, err := c.Related(context.Background(), ref); err == nil {
			t.Fatal("invalid related ref")
		}
	}
}

func TestHotCommentsAndQuotes(t *testing.T) {
	body := []byte(`{"code":200,"more":true,
		"hotComments":[{"commentId":9,"user":{"userId":71,"nickname":"甲","authStatus":4,"avatarDetail":{"identityIconUrl":"https://icon"}},"content":"热评","ipLocation":{"location":" 北京 "}},
			{"commentId":9},{"commentId":8,"content":"热评二"}],
		"comments":[{"commentId":9,"content":"普通列表中的热评"},
			{"commentId":6,"parentCommentId":2,"content":"回复","beReplied":[{},{"beRepliedCommentId":2,"content":" 原文 ","status":0,"user":{"userId":73,"nickname":"乙"}},{"content":"忽略"}]},
			{"commentId":5,"parentCommentId":3,"beReplied":[{"commentId":3,"user":{"nickname":"丙"},"status":1,"content":"已删原文"}]},
			{"commentId":4,"parentCommentId":0,"beReplied":[{"beRepliedCommentId":1,"content":"  "}],"user":{"authStatus":8,"vipRights":{"associator":{"iconUrl":"https://icon","vipCode":100}}}}
		]}`)
	p, err := parseComments(body, 1)
	if err != nil || !p.HasMore || len(p.Comments) != 5 {
		t.Fatalf("page: %+v %v", p, err)
	}
	hot := p.Comments[0]
	if !hot.Hot || hot.ID != "9" || hot.Content != "热评" || hot.Location != "北京" || strings.Join(hot.AuthorBadges, ",") != "网易音乐人" || !p.Comments[1].Hot || p.Comments[1].ID != "8" {
		t.Fatalf("hot comments: %+v", p.Comments)
	}
	reply := p.Comments[2]
	if reply.Hot || reply.ParentID != "2" || reply.Quoted == nil || *reply.Quoted != (source.CommentQuote{
		ID: "2", Author: "乙", AuthorRef: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: "73"}, Content: "原文",
	}) {
		t.Fatalf("reply: %+v quote=%+v", reply, reply.Quoted)
	}
	if q := p.Comments[3].Quoted; q == nil || !q.Deleted || q.Content != "" || q.ID != "3" || q.Author != "丙" {
		t.Fatalf("deleted: %+v", q)
	}
	empty := p.Comments[4]
	if empty.Quoted == nil || !empty.Quoted.Deleted || empty.Quoted.ID != "1" || empty.ParentID != "" || len(empty.AuthorBadges) != 0 {
		t.Fatalf("empty quote: %+v", empty)
	}
	p, err = parseComments(body, 2)
	if err != nil || len(p.Comments) != 4 || p.Comments[0].Hot || p.Comments[0].Content != "普通列表中的热评" {
		t.Fatalf("second page: %+v %v", p, err)
	}
}

const floorFirstPage = `{"code":200,"data":{"ownerComment":{"commentId":7,"content":"楼主","replyCount":3,"user":{"userId":8,"authStatus":4}},
	"comments":[{"commentId":10,"time":1001,"parentCommentId":7,"content":"一楼"},
		{"commentId":11,"time":1002,"parentCommentId":10,"content":"二楼","beReplied":[{"beRepliedCommentId":10,"content":"一楼"}]}],
	"hasMore":true}}`

func TestParseCommentFloor(t *testing.T) {
	p, err := parseCommentFloor([]byte(floorFirstPage), 1)
	if err != nil || p.Page != 1 || p.Root == nil || p.Root.ID != "7" || p.Root.AuthorRef.ID != "8" || p.Root.ReplyCount != 3 || !p.HasMore || len(p.Comments) != 2 {
		t.Fatalf("floor: %+v %v", p, err)
	}
	if reply := p.Comments[1]; reply.ParentID != "10" || reply.RootID != "7" || reply.Quoted == nil || reply.Quoted.Content != "一楼" {
		t.Fatalf("reply: %+v", reply)
	}
	p, err = parseCommentFloor([]byte(`{"code":200,"data":{"comments":[],"hasMore":true}}`), 2)
	if err != nil || p.Page != 2 || p.Root != nil || len(p.Comments) != 0 || p.HasMore {
		t.Fatalf("empty floor: %+v %v", p, err)
	}
	if _, err := parseCommentFloor([]byte(`{"code":301}`), 1); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("auth classification: %v", err)
	}
	if _, err := parseCommentFloor([]byte("broken"), 1); err == nil {
		t.Fatal("missing parse error")
	}
}

func TestCommentRepliesPagination(t *testing.T) {
	const lastPage = `{"code":200,"data":{"comments":[{"commentId":12,"content":"三楼","time":1003}],"hasMore":false}}`
	c := New()
	calls := 0
	mockBrowseHTTP(t, func(r *http.Request) string {
		if r.URL.Path != "/weapi/resource/comment/floor/get" || r.Method != http.MethodPost {
			t.Fatalf("unexpected request %s", r.URL)
		}
		calls++
		switch calls {
		case 1, 3, 5:
			return floorFirstPage
		case 2, 4, 6:
			return lastPage
		default:
			t.Fatal("unexpected extra request")
			return ""
		}
	})
	ctx := context.Background()
	ref := source.Ref{Source: source.NetEase, ExternalID: "123"}
	p, err := c.CommentReplies(ctx, ref, "7", 0)
	if err != nil || p.Page != 1 || !p.HasMore || calls != 1 {
		t.Fatalf("first page: %+v %v calls=%d", p, err, calls)
	}
	svc := c.floorCursor.service()
	if svc.Id != "123" || svc.Type != "0" || svc.Limit != "20" || svc.ParentCommentId != "7" || svc.Time != "1002" {
		t.Fatalf("next request: %+v", svc)
	}
	p, err = c.CommentReplies(ctx, ref, "7", 2)
	if err != nil || p.Page != 2 || p.HasMore || len(p.Comments) != 1 || p.Comments[0].RootID != "7" || p.Comments[0].ID != "12" || calls != 2 {
		t.Fatalf("next page: %+v %v calls=%d", p, err, calls)
	}
	ref.ExternalID = "program:123"
	p, err = c.CommentReplies(ctx, ref, "7", 1)
	if err != nil || !p.HasMore || calls != 3 {
		t.Fatalf("program: %+v %v calls=%d", p, err, calls)
	}
	if svc := c.floorCursor.service(); svc.Id != "123" || svc.Type != "4" || svc.Time != "1002" {
		t.Fatalf("program request: %+v", svc)
	}
	// 重新读取首页后，旧游标应失效。
	p, err = c.CommentReplies(ctx, ref, "7", 1)
	if err != nil || p.HasMore || c.floorCursor.page != 0 || calls != 4 {
		t.Fatalf("refresh: %+v %v calls=%d", p, err, calls)
	}
	p, err = c.CommentReplies(ctx, ref, "7", 3)
	if err != nil || p.Page != 3 || len(p.Comments) != 0 || p.HasMore || calls != 6 {
		t.Fatalf("past last page: %+v %v calls=%d", p, err, calls)
	}
}

func TestCommentRepliesErrors(t *testing.T) {
	c := New()
	ref := source.Ref{Source: source.NetEase, ExternalID: "123"}
	calls := 0
	mockBrowseHTTP(t, func(*http.Request) string {
		calls++
		return floorFirstPage
	})
	for _, id := range []string{"", "x", "0", "-1", "1.5", "9223372036854775808"} {
		if _, err := c.CommentReplies(context.Background(), ref, id, 1); err == nil {
			t.Fatalf("accepted root %q", id)
		}
	}
	for _, invalid := range []source.Ref{
		{Source: source.Bilibili, ExternalID: "123"},
		{Source: source.NetEase, ExternalID: "program:"},
		{Source: source.NetEase, ExternalID: "program:-1"},
		{Source: source.NetEase, ExternalID: "x"},
	} {
		if _, err := c.CommentReplies(context.Background(), invalid, "7", 1); err == nil {
			t.Fatalf("accepted ref %+v", invalid)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.CommentReplies(ctx, ref, "7", 1); !errors.Is(err, context.Canceled) || calls != 0 {
		t.Fatalf("cancel: %v calls=%d", err, calls)
	}
	if _, err := c.CommentReplies(context.Background(), ref, "7", 10); err == nil || calls != 2 {
		t.Fatalf("stalled cursor: %v calls=%d", err, calls)
	}
}

func TestCommentRepliesMissingTimeAndDeletedParent(t *testing.T) {
	c := New()
	mockBrowseHTTP(t, func(*http.Request) string {
		return `{"code":200,"data":{"hasMore":true,"ownerComment":{"content":"楼主"},"comments":[{"commentId":9,"parentCommentId":8,"beReplied":[{"content":null}]}]}}`
	})
	ref := source.Ref{Source: source.NetEase, ExternalID: "123"}
	p, err := c.CommentReplies(t.Context(), ref, "7", 1)
	if err != nil || !p.HasMore || len(p.Comments) != 1 || c.floorCursor.page != 0 {
		t.Fatalf("missing time: %+v %v", p, err)
	}
	if p.Root == nil || p.Root.ID != "7" || p.Comments[0].RootID != "7" {
		t.Fatalf("missing owner ID: %+v", p)
	}
	if q := p.Comments[0].Quoted; q == nil || !q.Deleted || q.ID != "8" {
		t.Fatalf("parent: %+v", q)
	}
	if _, err := c.CommentReplies(t.Context(), ref, "7", 2); err == nil {
		t.Fatal("missing cursor must not repeat page one")
	}
}
