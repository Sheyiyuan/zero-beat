package bili

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type contentTransport func(*http.Request) (*http.Response, error)

func (f contentTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func contentClient(body string, check func(*http.Request)) *Client {
	c := New()
	c.SetSchedulerOptions(SchedulerOptions{Disabled: true})
	c.http.Transport = contentTransport(func(r *http.Request) (*http.Response, error) {
		if check != nil {
			check(r)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	return c
}

func TestRelatedRequestAndMapping(t *testing.T) {
	c := contentClient(`{"code":0,"data":[{"bvid":"BVtest","title":"<em>测试</em> &amp; 音乐","videos":3,"owner":{"name":"UP"},"pic":"//cover","duration":123,"stat":{"view":456}},{"bvid":"BVtwo","duration":"03:04","play":789},{"title":"失效"}]}`, func(r *http.Request) {
		if r.URL.Path != "/x/web-interface/archive/related" || r.URL.Query().Get("bvid") != "BVinput" {
			t.Fatalf("wrong related request: %s", r.URL)
		}
		if r.Header.Get("Referer") != "https://www.bilibili.com/video/BVinput" {
			t.Fatal("missing video referer")
		}
	})
	items, err := c.Related(context.Background(), "BVinput")
	if err != nil || len(items) != 2 {
		t.Fatalf("%+v %v", items, err)
	}
	if items[0].Title != "测试 & 音乐" || items[0].Author != "UP" || items[0].Cover != "https://cover" || items[0].Duration != 123 || items[0].Play != 456 || items[0].PartCount != 3 || items[1].Duration != 184 || items[1].Play != 789 || items[1].PartCount != 0 {
		t.Fatalf("mapping: %+v", items)
	}
}

func TestCommentsPaginationAndMapping(t *testing.T) {
	body := `{"code":0,"data":{"page":{"num":2,"size":20,"count":41},"replies":[{"rpid":123,"member":{"uname":"读者","avatar":"//avatar"},"content":{"message":"一行 &amp; 二行\n保留 <3>"},"like":4,"ctime":1700000000,"rcount":6}]}}`
	c := contentClient(body, func(r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/x/v2/reply" || q.Get("oid") != "170001" || q.Get("pn") != "2" || q.Get("ps") != "20" || q.Get("type") != "1" || q.Get("sort") != "2" {
			t.Fatalf("wrong comments request: %s", r.URL)
		}
		if r.Header.Get("Cookie") != "SESSDATA=test-session" {
			t.Fatal("session not sent")
		}
	})
	c.SetCookies(map[string]string{"SESSDATA": "test-session"})
	p, err := c.Comments(context.Background(), 170001, 2)
	if err != nil || p.Page != 2 || !p.HasMore || len(p.Comments) != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	item := p.Comments[0]
	if item.ID != "123" || item.Content != "一行 & 二行\n保留 <3>" || item.Author != "读者" || item.Avatar != "https://avatar" || item.Likes != 4 || item.CreatedAt.Unix() != 1700000000 || item.ReplyCount != 6 {
		t.Fatalf("mapping: %+v", item)
	}
	for _, body := range []string{
		`{"code":0,"data":{"page":{"num":1,"size":20,"count":1},"replies":[{"rpid":1,"content":{"message":"末页"}}]}}`,
		`{"code":0,"data":{"page":{"num":1,"size":20,"count":999},"replies":null}}`,
		`{"code":0,"data":{"replies":[]}}`,
	} {
		p, err := contentClient(body, nil).Comments(context.Background(), 170001, 0)
		if err != nil || p.HasMore || p.Page != 1 {
			t.Fatalf("empty/final page: %+v %v", p, err)
		}
	}
	preview, err := contentClient(body, nil).Comments(context.Background(), 170001, 2)
	if err != nil || preview.HasMore || preview.Notice == "" {
		t.Fatalf("anonymous preview: %+v %v", preview, err)
	}
}

func TestContentAPIErrors(t *testing.T) {
	for _, body := range []string{`{"code":-101,"message":"需要登录"}`, `{"code":12002,"message":"评论区关闭"}`, `not-json`} {
		c := contentClient(body, nil)
		if _, err := c.Comments(context.Background(), 1, 1); err == nil {
			t.Fatalf("comments swallowed %s", body)
		}
		if _, err := c.Related(context.Background(), "BV1"); err == nil {
			t.Fatalf("related swallowed %s", body)
		}
	}
	c := contentClient(`{"code":0,"data":[]}`, nil)
	if items, err := c.Related(context.Background(), "BV1"); err != nil || len(items) != 0 {
		t.Fatalf("empty related: %+v %v", items, err)
	}
	if _, err := c.Comments(context.Background(), 0, 1); err == nil {
		t.Fatal("invalid aid")
	}
	if _, err := c.Related(context.Background(), ""); err == nil {
		t.Fatal("empty bvid")
	}
	c.http.Transport = contentTransport(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Related(ctx, "BV1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestCommentsPinnedAndPreview(t *testing.T) {
	body := `{"code":0,"data":{
		"upper":{"mid":42,"top":{"rpid":10,"content":{"message":"置顶"},"rcount":9,
			"member":{"mid":"42","uname":"作者","level_info":{"current_level":6},"official_verify":{"type":0,"desc":" 音乐创作者 "}},
			"reply_control":{"location":" IP属地： 上海 "},"up_action":{"like":true},
			"replies":[{"rpid":11,"root":10,"parent":10,"content":{"message":"预览 &amp; 回复"},
				"member":{"mid":7,"uname":"甲","level_info":{"current_level":3},"official_verify":{"type":1}},
				"reply_control":{"location":"IP属地:北京"},"up_action":{"like":true},
				"replies":[{"rpid":999,"content":{"message":"不应展开"}}]},
				{"rpid":12,"root":10,"parent":11,"member":{"mid":"42"},"content":{"message":"谢谢"}}]}},
		"page":{"size":2,"count":3},
		"replies":[{"rpid":10},{"rpid":20,"member":{"official_verify":{"type":-1,"desc":"未认证"}}}]
	}}`
	c := contentClient(body, nil)
	p, err := c.Comments(context.Background(), 123, 0)
	if err != nil || p.Page != 1 || !p.HasMore || len(p.Comments) != 2 {
		t.Fatalf("pinned page: %+v %v", p, err)
	}
	top, regular := p.Comments[0], p.Comments[1]
	if top.ID != "10" || !top.Pinned || top.AuthorID != "42" || top.AuthorLevel != 6 || strings.Join(top.AuthorBadges, ",") != "UP主,音乐创作者" || !top.UpLiked || top.Location != "上海" || top.ReplyCount != 9 || len(top.Replies) != 2 {
		t.Fatalf("pinned: %+v", top)
	}
	if regular.ID != "20" || regular.Pinned || len(regular.AuthorBadges) != 0 {
		t.Fatalf("regular: %+v", regular)
	}
	preview := top.Replies[0]
	if preview.ID != "11" || preview.ParentID != "10" || preview.RootID != "10" || preview.AuthorLevel != 3 || strings.Join(preview.AuthorBadges, ",") != "认证用户" || preview.Location != "北京" || !preview.UpLiked || len(preview.Replies) != 0 {
		t.Fatalf("preview: %+v", preview)
	}
	reply := top.Replies[1]
	if reply.Quoted == nil || reply.Quoted.ID != "11" || reply.Quoted.Author != "甲" || reply.Quoted.AuthorID != "7" || reply.Quoted.Content != "预览 & 回复" || strings.Join(reply.AuthorBadges, ",") != "UP主" {
		t.Fatalf("reply: %+v", reply)
	}
	p, err = c.Comments(context.Background(), 123, 2)
	if err != nil || len(p.Comments) != 2 || p.Comments[0].Pinned || p.HasMore {
		t.Fatalf("second page: %+v %v", p, err)
	}
}

func TestCommentReplies(t *testing.T) {
	body := `{"code":0,"data":{"page":{"num":2,"size":20,"count":41},
		"upper":{"mid":"42","top":{"rpid":80}},
		"root":{"rpid":90,"member":{"mid":"42"},"content":{"message":"楼主"},"rcount":41},
		"replies":[
			{"rpid":93,"parent":92,"root":90,"content":{"message":"子回复"}},
			{"rpid":92,"parent":90,"member":{"mid":"6","uname":"甲"},"content":{"message":" 原文 &amp; 原文 "}},
			{"rpid":94,"parent":91,"root":90,"content":{"message":"跨页回复"}}
		]}}`
	c := contentClient(body, func(r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/x/v2/reply/reply" || q.Get("oid") != "123" || q.Get("root") != "90" || q.Get("pn") != "2" || q.Get("ps") != "20" || q.Get("type") != "1" || q.Has("sort") {
			t.Fatalf("wrong floor request: %s", r.URL)
		}
	})
	c.SetCookies(map[string]string{"SESSDATA": "test"})
	p, err := c.CommentReplies(context.Background(), 123, "90", 2)
	if err != nil || p.Page != 2 || !p.HasMore || p.Notice != "" || p.Root == nil || p.Root.ID != "90" || p.Root.ReplyCount != 41 || strings.Join(p.Root.AuthorBadges, ",") != "UP主" || len(p.Comments) != 3 {
		t.Fatalf("floor: %+v %v", p, err)
	}
	reply := p.Comments[0]
	if reply.ParentID != "92" || reply.RootID != "90" || reply.Quoted == nil || reply.Quoted.AuthorID != "6" || reply.Quoted.Content != "原文 & 原文" {
		t.Fatalf("quote: %+v", reply)
	}
	if p.Comments[1].RootID != "90" || p.Comments[1].ParentID != "90" || p.Comments[2].ParentID != "91" || p.Comments[2].Quoted != nil {
		t.Fatalf("parents: %+v", p.Comments)
	}
	preview, err := contentClient(body, func(r *http.Request) {
		if r.URL.Query().Get("pn") != "1" {
			t.Fatal("expected first page")
		}
	}).CommentReplies(context.Background(), 123, "90", 0)
	if err != nil || preview.Page != 2 || preview.HasMore || preview.Notice == "" {
		t.Fatalf("anonymous preview: %+v %v", preview, err)
	}
}

func TestCommentRepliesMissingMetadata(t *testing.T) {
	body := `{"code":0,"data":{
		"root":{"content":{"message":"楼主"},"member":{"mid":" 0 "},"replies":[{"rpid":11}]},
		"replies":[{"rpid":11,"member":{"mid":"bad"},"replies":[{"rpid":12}]}]}}`
	p, err := contentClient(body, nil).CommentReplies(t.Context(), 123, "10", 1)
	if err != nil || p.Root == nil || p.Root.ID != "10" || len(p.Comments) != 1 {
		t.Fatalf("floor: %+v %v", p, err)
	}
	for _, item := range []Comment{*p.Root, p.Comments[0]} {
		if item.AuthorID != "" || !item.CreatedAt.IsZero() || len(item.Replies) != 1 || item.Replies[0].RootID != "10" {
			t.Fatalf("missing metadata: %+v", item)
		}
	}
}

func TestCommentRepliesErrors(t *testing.T) {
	c := contentClient("", func(*http.Request) { t.Fatal("invalid input sent to API") })
	for _, id := range []string{"", "invalid", "-1", "0", "1.5", "9223372036854775808"} {
		if _, err := c.CommentReplies(context.Background(), 1, id, 1); err == nil {
			t.Fatalf("accepted root %q", id)
		}
	}
	if _, err := c.CommentReplies(context.Background(), 0, "1", 1); err == nil {
		t.Fatal("accepted invalid aid")
	}
	if _, err := contentClient(`{"code":12002}`, nil).CommentReplies(context.Background(), 1, "1", 1); err == nil {
		t.Fatal("missing API error")
	}
}
