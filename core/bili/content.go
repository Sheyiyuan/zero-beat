package bili

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Related 返回 B 站视频的相关推荐。
func (c *Client) Related(ctx context.Context, bvid string) ([]RelatedItem, error) {
	if strings.TrimSpace(bvid) == "" {
		return nil, fmt.Errorf("bilibili: BV 号不能为空")
	}
	var data []struct {
		BVID   string `json:"bvid"`
		Title  string `json:"title"`
		Pic    string `json:"pic"`
		Videos int    `json:"videos"`
		Owner  struct {
			Name string `json:"name"`
		} `json:"owner"`
		Duration json.RawMessage `json:"duration"`
		Stat     struct {
			View int64 `json:"view"`
		} `json:"stat"`
		Play int64 `json:"play"`
	}
	if err := c.getJSON(ctx, c.apiBase()+"/x/web-interface/archive/related?bvid="+url.QueryEscape(bvid), videoReferer(bvid), &data); err != nil {
		return nil, err
	}
	out := make([]RelatedItem, 0, len(data))
	for _, item := range data {
		if item.BVID == "" {
			continue
		}
		play := item.Play
		if play == 0 {
			play = item.Stat.View
		}
		out = append(out, RelatedItem{
			BVID: item.BVID, Title: stripEm(item.Title), Author: stripEm(item.Owner.Name),
			Cover: normalizeURL(item.Pic), Duration: parseDuration(item.Duration), Play: play,
			PartCount: item.Videos,
		})
	}
	return out, nil
}

type replyData struct {
	RPID   int64 `json:"rpid"`
	Parent int64 `json:"parent"`
	Root   int64 `json:"root"`
	Member struct {
		Uname     string          `json:"uname"`
		Mid       json.RawMessage `json:"mid"`
		Avatar    string          `json:"avatar"`
		LevelInfo struct {
			CurrentLevel int `json:"current_level"`
		} `json:"level_info"`
		OfficialVerify struct {
			Type *int   `json:"type"`
			Desc string `json:"desc"`
		} `json:"official_verify"`
	} `json:"member"`
	Content struct {
		Message string `json:"message"`
	} `json:"content"`
	ReplyControl struct {
		Location string `json:"location"`
	} `json:"reply_control"`
	UpAction struct {
		Like bool `json:"like"`
	} `json:"up_action"`
	Like   int64 `json:"like"`
	CTime  int64 `json:"ctime"`
	RCount int   `json:"rcount"`
}

// 只解码一层预览，避免递归展开楼中楼。
type replyWithPreview struct {
	replyData
	Replies []replyData `json:"replies"`
}

// Comments 返回 B 站视频评论的第 page 页。
func (c *Client) Comments(ctx context.Context, aid int64, page int) (CommentPage, error) {
	return c.commentPage(ctx, aid, 0, page)
}

// CommentReplies 返回指定根评论下的第 page 页回复。
func (c *Client) CommentReplies(ctx context.Context, aid int64, rootID string, page int) (CommentPage, error) {
	root, err := strconv.ParseInt(rootID, 10, 64)
	if err != nil || root <= 0 {
		return CommentPage{}, fmt.Errorf("bilibili: 根评论 ID 无效")
	}
	return c.commentPage(ctx, aid, root, page)
}

func (c *Client) commentPage(ctx context.Context, aid, root int64, page int) (CommentPage, error) {
	if aid <= 0 {
		return CommentPage{}, fmt.Errorf("bilibili: aid 无效")
	}
	page = max(1, page)
	path := "/x/v2/reply"
	params := url.Values{
		"type": {"1"}, "oid": {strconv.FormatInt(aid, 10)},
		"pn": {strconv.Itoa(page)}, "ps": {"20"},
	}
	if root > 0 {
		path += "/reply"
		params.Set("root", strconv.FormatInt(root, 10))
	} else {
		params.Set("sort", "2")
	}
	var data struct {
		Upper struct {
			Mid json.RawMessage   `json:"mid"`
			Top *replyWithPreview `json:"top"`
		} `json:"upper"`
		Root    *replyWithPreview  `json:"root"`
		Replies []replyWithPreview `json:"replies"`
		Page    struct {
			Num   int `json:"num"`
			Size  int `json:"size"`
			Count int `json:"count"`
		} `json:"page"`
	}
	if err := c.getJSON(ctx, withQuery(c.apiBase()+path, params), videoReferer("av"+strconv.FormatInt(aid, 10)), &data); err != nil {
		return CommentPage{}, err
	}
	out := CommentPage{Page: page}
	if data.Page.Num > 0 {
		out.Page = data.Page.Num
	}
	upper := commentMID(data.Upper.Mid)
	var pinnedID int64
	if top := data.Upper.Top; root == 0 && page == 1 && top != nil && top.RPID > 0 {
		pinnedID = top.RPID
		pinned := top.commentWithPreview(upper)
		pinned.Pinned = true
		out.Comments = append(out.Comments, pinned)
	}
	if root > 0 && data.Root != nil && data.Root.valid() {
		if data.Root.RPID <= 0 {
			data.Root.RPID = root
		}
		item := data.Root.commentWithPreview(upper)
		out.Root = &item
	}
	for _, reply := range data.Replies {
		if !reply.valid() || (pinnedID > 0 && reply.RPID == pinnedID) {
			continue
		}
		if root > 0 && reply.Root <= 0 {
			reply.Root = root
		}
		out.Comments = append(out.Comments, reply.commentWithPreview(upper))
	}
	if root > 0 {
		linkQuotes(out.Comments)
	}
	if data.Page.Size <= 0 {
		data.Page.Size = 20
	}
	out.HasMore = len(data.Replies) > 0 && len(out.Comments) > 0 && out.Page*data.Page.Size < data.Page.Count
	// 未登录接口只返回少量预览，下一页为空。不要把总数误当成可翻页结果。
	if !c.LoggedIn() && len(data.Replies) < data.Page.Size && data.Page.Count > len(data.Replies) {
		out.HasMore = false
		out.Notice = "登录 B 站后可查看完整评论"
	}
	return out, nil
}

// upper.mid 和 member.mid 可能分别是数字和字符串。
func commentMID(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	id := string(raw)
	if raw[0] == '"' && json.Unmarshal(raw, &id) != nil {
		return ""
	}
	if n, err := strconv.ParseInt(strings.TrimSpace(id), 10, 64); err == nil && n > 0 {
		return strconv.FormatInt(n, 10)
	}
	return ""
}

func (r *replyData) valid() bool {
	return r.RPID != 0 || strings.TrimSpace(r.Content.Message) != ""
}

func (r *replyData) comment(upper string) Comment {
	location := strings.TrimSpace(r.ReplyControl.Location)
	location = strings.TrimPrefix(strings.TrimPrefix(location, "IP属地："), "IP属地:")
	item := Comment{
		ID: strconv.FormatInt(r.RPID, 10), Author: r.Member.Uname, AuthorID: commentMID(r.Member.Mid),
		Avatar: normalizeURL(r.Member.Avatar), Content: html.UnescapeString(strings.TrimSpace(r.Content.Message)),
		Likes: r.Like, ReplyCount: r.RCount,
		AuthorLevel: r.Member.LevelInfo.CurrentLevel, Location: strings.TrimSpace(location), UpLiked: r.UpAction.Like,
	}
	if r.CTime > 0 {
		item.CreatedAt = time.Unix(r.CTime, 0)
	}
	if r.Parent > 0 {
		item.ParentID = strconv.FormatInt(r.Parent, 10)
	}
	if r.Root > 0 {
		item.RootID = strconv.FormatInt(r.Root, 10)
	}
	if upper != "" && item.AuthorID == upper {
		item.AuthorBadges = append(item.AuthorBadges, "UP主")
	}
	if verify := r.Member.OfficialVerify; verify.Type != nil && *verify.Type >= 0 {
		desc := strings.TrimSpace(verify.Desc)
		if desc == "" || strings.Contains(desc, "://") || strings.HasPrefix(desc, "//") {
			desc = "认证用户"
		}
		item.AuthorBadges = append(item.AuthorBadges, desc)
	}
	return item
}

func (r *replyWithPreview) commentWithPreview(upper string) Comment {
	item := r.comment(upper)
	root := r.Root
	if root <= 0 {
		root = r.RPID
	}
	for _, reply := range r.Replies {
		if reply.valid() {
			if reply.Root <= 0 {
				reply.Root = root
			}
			item.Replies = append(item.Replies, reply.comment(upper))
		}
	}
	linkQuotes(item.Replies)
	return item
}

// 根评论已单独展示，只引用同页能找到的其他回复，支持父评论排在子评论之后。
func linkQuotes(replies []Comment) {
	if len(replies) < 2 {
		return
	}
	byID := make(map[string]*Comment, len(replies))
	for i := range replies {
		byID[replies[i].ID] = &replies[i]
	}
	for i := range replies {
		reply := &replies[i]
		if parent := byID[reply.ParentID]; parent != nil && parent != reply && reply.ParentID != reply.RootID {
			reply.Quoted = &CommentQuote{ID: parent.ID, Author: parent.Author, AuthorID: parent.AuthorID, Content: parent.Content}
		}
	}
}

func parseDuration(raw json.RawMessage) int {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return parseClock(text)
	}
	var seconds int
	if json.Unmarshal(raw, &seconds) == nil {
		return seconds
	}
	return 0
}
