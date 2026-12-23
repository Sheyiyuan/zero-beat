package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
)

type fakeCommentSource struct {
	fakeSource
	root source.Comment
}

func (s *fakeCommentSource) Caps() source.Capability { return source.CapComments }

func (s *fakeCommentSource) Comments(_ context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	if ref.ExternalID != "123" {
		return source.CommentPage{}, errors.New("曲目引用错误")
	}
	return source.CommentPage{Page: page, HasMore: true, Notice: "预览", Comments: []source.Comment{s.root}}, nil
}

type fakeFloorSource struct{ fakeCommentSource }

func (s *fakeFloorSource) CommentReplies(_ context.Context, ref source.Ref, rootID string, page int) (source.CommentPage, error) {
	if ref.ExternalID != "123" || rootID != s.root.ID {
		return source.CommentPage{}, errors.New("楼层引用错误")
	}
	return source.CommentPage{Page: page, Root: &s.root, Comments: s.root.Replies}, nil
}

// 通过共享 JSON-RPC 入口验证请求解码、分发和音源能力检查。
func commentRPC(t *testing.T, src source.Source) func(map[string]any) control.RPCResponse {
	t.Helper()
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(), Engine: newFakeEngine(), Sources: source.NewRegistry(src),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	d := &Daemon{session: s, ctx: t.Context()}
	rpc := control.NewRPC(d.dispatchRPC, nil)
	return func(params map[string]any) control.RPCResponse {
		t.Helper()
		params["track_ref"] = map[string]string{"source": "netease", "external_id": "123"}
		request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "content.comments", "params": params})
		if err != nil {
			t.Fatal(err)
		}
		resp, _ := rpc.Handle(t.Context(), request, control.AccessQuery)
		return resp
	}
}

func TestDaemonCommentsRPC(t *testing.T) {
	author := source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: "42"}
	root := source.Comment{
		ID: "7", Author: "作者", AuthorRef: author, Avatar: "https://private/root",
		Content: "正文", CreatedAt: time.Unix(1700000000, 0), Likes: 9007199254740993, ReplyCount: 12,
		AuthorLevel: 6, AuthorBadges: []string{"UP主", "认证用户"}, Location: "北京", Hot: true, Pinned: true, UpLiked: true,
		Quoted: &source.CommentQuote{ID: "6", Author: "甲", Deleted: true, Content: "private-deleted"},
		Replies: []source.Comment{{
			ID: "9", ParentID: "8", RootID: "7", Author: "读者", AuthorRef: author, Avatar: "https://private/reply", Content: "回复",
			Quoted:  &source.CommentQuote{ID: "8", Author: "乙", Content: "原文", AuthorRef: source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: "private-quote"}},
			Replies: []source.Comment{{ID: "10", Content: "不应展开"}},
		}},
	}
	src := &fakeFloorSource{fakeCommentSource{fakeSource: fakeSource{id: source.NetEase}, root: root}}
	invoke := commentRPC(t, src)
	params := map[string]any{"comment_id": " "}
	call := func() string {
		t.Helper()
		resp := invoke(params)
		if resp.Error != nil {
			t.Fatal(resp.Error)
		}
		body, err := json.Marshal(resp.Result)
		if err != nil {
			t.Fatal(err)
		}
		raw := string(body)
		if strings.Contains(raw, "avatar") || strings.Contains(raw, "private") || strings.Contains(raw, "不应展开") {
			t.Fatalf("unexpected data: %s", raw)
		}
		return raw
	}
	raw := call()
	var result struct {
		Page     int                 `json:"page"`
		HasMore  bool                `json:"has_more"`
		Notice   string              `json:"notice"`
		Comments []contentRPCComment `json:"comments"`
		Root     *contentRPCComment  `json:"root_comment"`
	}
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Page != 1 || !result.HasMore || result.Notice != "预览" || len(result.Comments) != 1 || strings.Contains(raw, "root_comment") {
		t.Fatalf("page: %s %v", raw, err)
	}
	item := result.Comments[0]
	if item.Quoted == nil || !item.Quoted.Deleted || item.Quoted.ID != "6" || item.Quoted.Author != "甲" || item.Quoted.Content != "" {
		t.Fatalf("deleted quote: %s", raw)
	}
	if item.ID != "7" || item.Author != "作者" || item.AuthorRef == nil || item.AuthorRef.ID != "42" || item.Content != "正文" || item.Likes != "9007199254740993" || item.CreatedAt != "2023-11-14T22:13:20Z" || item.ReplyCount != 12 {
		t.Fatalf("original fields: %s", raw)
	}
	if !item.Hot || !item.Pinned || !item.UpLiked || item.Location != "北京" || item.AuthorLevel != 6 || strings.Join(item.AuthorBadges, ",") != "UP主,认证用户" || len(item.Replies) != 1 {
		t.Fatalf("metadata: %s", raw)
	}
	reply := item.Replies[0]
	if reply.ID != "9" || reply.ParentID != "8" || reply.RootID != "7" || reply.AuthorRef == nil || reply.Quoted == nil || *reply.Quoted != (contentRPCCommentQuote{ID: "8", Author: "乙", Content: "原文"}) || len(reply.Replies) != 0 {
		t.Fatalf("preview: %s", raw)
	}

	params["compact"] = true
	params["include_replies"] = true
	if raw = call(); strings.Contains(raw, "author_ref") || !strings.Contains(raw, `"replies"`) || !strings.Contains(raw, `"quoted"`) {
		t.Fatalf("compact: %s", raw)
	}
	params["compact"] = false
	params["include_replies"] = false
	if raw = call(); !strings.Contains(raw, "author_ref") || strings.Contains(raw, `"replies"`) || !strings.Contains(raw, `"reply_count":12`) {
		t.Fatalf("without preview: %s", raw)
	}
	params["compact"] = true
	params["comment_id"] = " 7 "
	params["page"] = 2
	raw = call()
	if err := json.Unmarshal([]byte(raw), &result); err != nil || result.Page != 2 || result.HasMore || result.Root == nil || result.Root.ID != "7" || len(result.Comments) != 1 || result.Comments[0].ID != "9" || strings.Contains(raw, "author_ref") || strings.Contains(raw, `"replies"`) {
		t.Fatalf("floor: %s %v", raw, err)
	}
}

func TestDaemonCommentErrors(t *testing.T) {
	src := &fakeCommentSource{fakeSource: fakeSource{id: source.NetEase}}
	invoke := commentRPC(t, src)
	for _, tc := range []struct {
		params map[string]any
		code   int
	}{
		{map[string]any{"comment_id": "7"}, -32010},
		{map[string]any{"comment_id": "7", "size": 10}, -32602},
		{map[string]any{"sort": "hot"}, -32602},
	} {
		rpcErr := invoke(tc.params).Error
		if rpcErr == nil || rpcErr.Code != tc.code {
			t.Fatalf("params=%v error=%v", tc.params, rpcErr)
		}
		if tc.code == -32010 {
			if data, ok := rpcErr.Data.(map[string]string); !ok || data["reason"] != "unsupported_content" {
				t.Fatalf("missing unsupported reason: %+v", rpcErr.Data)
			}
		}
	}
}
