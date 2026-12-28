package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	neaservice "github.com/go-musicfox/netease-music/service"

	"github.com/sheyiyuan/zero-beat/core/source"
)

// Comments 实现 source.CommentReader，读取网易云歌曲评论。
func (c *Client) Comments(ctx context.Context, ref source.Ref, page int) (source.CommentPage, error) {
	if ref.Source != source.NetEase {
		return source.CommentPage{}, fmt.Errorf("netease: 评论引用来源不是网易云")
	}
	if err := validateContentID(strings.TrimPrefix(ref.ExternalID, programPrefix)); err != nil {
		return source.CommentPage{}, err
	}
	if page <= 0 {
		page = 1
	}
	if err := ctx.Err(); err != nil {
		return source.CommentPage{}, err
	}
	const limit = 20
	svc := &neaservice.CommentMusicService{ID: ref.ExternalID, Limit: strconv.Itoa(limit), Offset: strconv.Itoa((page - 1) * limit)}
	var code float64
	var body []byte
	var err error
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		dj := &neaservice.CommentDjService{ID: strings.TrimPrefix(ref.ExternalID, programPrefix), Limit: svc.Limit, Offset: svc.Offset}
		code, body, err = c.callCodeBody(ctx, "", dj.CommentDj)
	} else {
		code, body, err = c.callCodeBody(ctx, "", svc.CommentMusic)
	}
	if err != nil {
		return source.CommentPage{}, err
	}
	if code != 200 {
		return source.CommentPage{}, apiError(int(code), "评论不可用", "resource/comments")
	}
	return parseComments(body, page)
}

type commentFloorCursor struct {
	externalID string
	rootID     string
	page       int
	time       string
}

// CommentReplies 实现 source.CommentReplyReader，读取歌曲或电台节目的楼中楼。
func (c *Client) CommentReplies(ctx context.Context, ref source.Ref, rootID string, page int) (source.CommentPage, error) {
	if ref.Source != source.NetEase {
		return source.CommentPage{}, fmt.Errorf("netease: 评论引用来源不是网易云")
	}
	if err := validateContentID(strings.TrimPrefix(ref.ExternalID, programPrefix)); err != nil {
		return source.CommentPage{}, err
	}
	if n, err := strconv.ParseInt(rootID, 10, 64); err != nil || n <= 0 {
		return source.CommentPage{}, fmt.Errorf("netease: 根评论 ID 无效")
	}
	page = max(1, page)
	cur := commentFloorCursor{externalID: ref.ExternalID, rootID: rootID, page: 1, time: "0"}
	for {
		out, err := c.readCommentFloor(ctx, &cur, page)
		if err != nil || out.Page == page {
			return out, err
		}
		if !out.HasMore {
			return source.CommentPage{Page: page, Root: out.Root}, nil
		}
	}
}

// 平台只接受上一页末条回复的时间。顺序翻页复用游标，跳页时每次只锁住一次协议调用。
func (c *Client) readCommentFloor(ctx context.Context, cur *commentFloorCursor, page int) (source.CommentPage, error) {
	if err := ctx.Err(); err != nil {
		return source.CommentPage{}, err
	}
	c.opMu.Lock()
	if cached := c.floorCursor; cur.page == 1 && cached.externalID == cur.externalID && cached.rootID == cur.rootID && cached.page <= page {
		*cur = cached
	}
	c.opMu.Unlock()

	svc := cur.service()
	code, body, err := c.callCodeBody(ctx, "", svc.CommentFloor)
	if err != nil {
		return source.CommentPage{}, err
	}
	if code != 200 {
		return source.CommentPage{}, apiError(int(code), "楼中楼不可用", "resource/comment/floor/get")
	}
	out, err := parseCommentFloor(body, cur.page)
	if err != nil {
		return source.CommentPage{}, err
	}
	if out.Root == nil || out.Root.ID == "0" {
		if out.Root != nil {
			out.Root.ID = cur.rootID
		}
		for i := range out.Comments {
			out.Comments[i].RootID = cur.rootID
		}
	}
	c.opMu.Lock()
	c.floorCursor = commentFloorCursor{}
	if out.HasMore {
		last := out.Comments[len(out.Comments)-1].CreatedAt
		next := strconv.FormatInt(last.UnixMilli(), 10)
		if next == cur.time || (last.IsZero() && cur.page < page) {
			c.opMu.Unlock()
			return source.CommentPage{}, fmt.Errorf("netease: 楼中楼分页时间无效")
		}
		if last.IsZero() {
			c.opMu.Unlock()
			// 当前页仍按接口返回 hasMore，缺少时间时无法缓存下一页的游标。
			return out, nil
		}
		cur.page++
		cur.time = next
		c.floorCursor = *cur
	}
	c.opMu.Unlock()
	return out, nil
}

func (cur commentFloorCursor) service() neaservice.CommentFloorService {
	id, program := strings.CutPrefix(cur.externalID, programPrefix)
	svc := neaservice.CommentFloorService{Id: id, Type: "0", ParentCommentId: cur.rootID, Limit: "20", Time: cur.time}
	if program {
		svc.Type = "4"
	}
	return svc
}

// Related 实现 source.RelatedRecommender，使用网易云「相似歌曲」接口。
func (c *Client) Related(ctx context.Context, ref source.Ref) ([]source.Candidate, error) {
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		return nil, fmt.Errorf("netease: 播客暂无相似歌曲，请在主页入口浏览所属电台")
	}
	if ref.Source != source.NetEase {
		return nil, fmt.Errorf("netease: 推荐引用来源不是网易云")
	}
	if err := validateContentID(ref.ExternalID); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	svc := &neaservice.SimiSongService{ID: ref.ExternalID, Limit: "30"}
	code, body, err := c.callCodeBody(ctx, "", svc.SimiSong)
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError(int(code), "相关推荐不可用", "discovery/simiSong")
	}
	return parseRelated(body)
}

type neCommentUser struct {
	UserID     int64  `json:"userId"`
	Nickname   string `json:"nickname"`
	Avatar     string `json:"avatarUrl"`
	AuthStatus int    `json:"authStatus"`
}

func (u neCommentUser) ref() source.BrowseRef {
	if u.UserID <= 0 {
		return source.BrowseRef{}
	}
	return source.BrowseRef{Source: source.NetEase, Kind: source.BrowseUser, ID: strconv.FormatInt(u.UserID, 10)}
}

type neComment struct {
	CommentID       int64         `json:"commentId"`
	ParentCommentID int64         `json:"parentCommentId"`
	Content         string        `json:"content"`
	Liked           int64         `json:"likedCount"`
	Time            int64         `json:"time"`
	User            neCommentUser `json:"user"`
	ReplyCount      int           `json:"replyCount"`
	IPLocation      struct {
		Location string `json:"location"`
	} `json:"ipLocation"`
	BeReplied []struct {
		BeRepliedCommentID int64         `json:"beRepliedCommentId"`
		CommentID          int64         `json:"commentId"`
		User               neCommentUser `json:"user"`
		Content            string        `json:"content"`
		Status             int           `json:"status"`
	} `json:"beReplied"`
}

func (item *neComment) valid() bool {
	return item.CommentID != 0 || strings.TrimSpace(item.Content) != ""
}

func (item *neComment) comment() source.Comment {
	out := source.Comment{
		ID: strconv.FormatInt(item.CommentID, 10), Author: item.User.Nickname, AuthorRef: item.User.ref(),
		Avatar: normalizeURL(item.User.Avatar), Content: strings.TrimSpace(item.Content),
		Likes: item.Liked, ReplyCount: item.ReplyCount, Location: strings.TrimSpace(item.IPLocation.Location),
	}
	if item.Time > 0 {
		out.CreatedAt = time.UnixMilli(item.Time)
	}
	if item.ParentCommentID > 0 {
		out.ParentID = strconv.FormatInt(item.ParentCommentID, 10)
	}
	if item.User.AuthStatus == 4 {
		out.AuthorBadges = []string{"网易音乐人"}
	}
	for i, parent := range item.BeReplied {
		id := parent.BeRepliedCommentID
		if id <= 0 {
			id = parent.CommentID
		}
		content := strings.TrimSpace(parent.Content)
		// 跳过前面的空占位。仅剩空项时仍标记原评论已删除。
		if i+1 < len(item.BeReplied) && id <= 0 && parent.User.UserID <= 0 && parent.User.Nickname == "" && parent.Status == 0 && content == "" {
			continue
		}
		quote := &source.CommentQuote{
			ID:     out.ParentID,
			Author: parent.User.Nickname, AuthorRef: parent.User.ref(),
			Deleted: parent.Status != 0 || content == "",
		}
		if id > 0 {
			quote.ID = strconv.FormatInt(id, 10)
		}
		if !quote.Deleted {
			quote.Content = content
		}
		out.Quoted = quote
		break
	}
	return out
}

func parseComments(body []byte, page int) (source.CommentPage, error) {
	var data struct {
		Code        int         `json:"code"`
		More        bool        `json:"more"`
		HotComments []neComment `json:"hotComments"`
		Comments    []neComment `json:"comments"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return source.CommentPage{}, fmt.Errorf("netease: 解析评论响应: %w", err)
	}
	if data.Code != 200 {
		return source.CommentPage{}, apiError(data.Code, "评论不可用", "resource/comments")
	}
	out := source.CommentPage{Page: page}
	seen := make(map[int64]bool)
	add := func(items []neComment, hot bool) {
		for _, item := range items {
			if !item.valid() || seen[item.CommentID] {
				continue
			}
			if item.CommentID > 0 {
				seen[item.CommentID] = true
			}
			comment := item.comment()
			comment.Hot = hot
			out.Comments = append(out.Comments, comment)
		}
	}
	if page == 1 {
		add(data.HotComments, true)
	}
	add(data.Comments, false)
	out.HasMore = data.More && len(data.Comments) > 0 && len(out.Comments) > 0
	return out, nil
}

func parseCommentFloor(body []byte, page int) (source.CommentPage, error) {
	var resp struct {
		Code int `json:"code"`
		Data struct {
			OwnerComment *neComment  `json:"ownerComment"`
			Comments     []neComment `json:"comments"`
			HasMore      bool        `json:"hasMore"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return source.CommentPage{}, fmt.Errorf("netease: 解析楼中楼响应: %w", err)
	}
	if resp.Code != 200 {
		return source.CommentPage{}, apiError(resp.Code, "楼中楼不可用", "resource/comment/floor/get")
	}
	out := source.CommentPage{Page: page}
	if owner := resp.Data.OwnerComment; owner != nil && owner.valid() {
		root := owner.comment()
		out.Root = &root
	}
	for _, item := range resp.Data.Comments {
		if !item.valid() {
			continue
		}
		comment := item.comment()
		if out.Root != nil {
			comment.RootID = out.Root.ID
		}
		out.Comments = append(out.Comments, comment)
	}
	out.HasMore = resp.Data.HasMore && len(out.Comments) > 0
	return out, nil
}

func parseRelated(body []byte) ([]source.Candidate, error) {
	var data struct {
		Code         int      `json:"code"`
		Songs        []neSong `json:"songs"`
		SimilarSongs []neSong `json:"similarSongs"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("netease: 解析相关推荐: %w", err)
	}
	if data.Code != 200 {
		return nil, apiError(data.Code, "相关推荐不可用", "discovery/simiSong")
	}
	if len(data.Songs) == 0 {
		data.Songs = data.SimilarSongs
	}
	out := make([]source.Candidate, 0, len(data.Songs))
	for _, item := range data.Songs {
		if item.ID == 0 {
			continue
		}
		out = append(out, source.Candidate{Track: item.track(), VIP: item.Fee == 1 || item.Fee == 4})
	}
	return out, nil
}

func validateContentID(raw string) error {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return fmt.Errorf("netease: 歌曲 ID 无效: %s", raw)
	}
	return nil
}
