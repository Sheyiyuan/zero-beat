package bili

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type popularItem struct {
	Aid      json.RawMessage `json:"aid"`
	BVID     string          `json:"bvid"`
	Title    string          `json:"title"`
	Pic      string          `json:"pic"`
	Duration json.RawMessage `json:"duration"`
	TName    string          `json:"tname"`
	TypeName string          `json:"typename"`
	Mid      int64           `json:"mid"`
	Author   string          `json:"author"`
	Owner    struct {
		Mid  int64  `json:"mid"`
		Name string `json:"name"`
	} `json:"owner"`
	Stat struct {
		View int64 `json:"view"`
	} `json:"stat"`
	Play       int64 `json:"play"`
	Videos     int   `json:"videos"`
	RcmdReason struct {
		Content string `json:"content"`
	} `json:"rcmd_reason"`
}

func parseInt64Raw(raw json.RawMessage) int64 {
	if len(raw) == 0 || string(raw) == "null" {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
			return v
		}
	}
	return 0
}

func convertPopularItems(items []popularItem) []Video {
	out := make([]Video, 0, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		owner := strings.TrimSpace(it.Owner.Name)
		if owner == "" {
			owner = strings.TrimSpace(it.Author)
		}
		ownerID := it.Owner.Mid
		if ownerID == 0 {
			ownerID = it.Mid
		}
		zone := strings.TrimSpace(it.TName)
		if zone == "" {
			zone = strings.TrimSpace(it.TypeName)
		}
		play := it.Stat.View
		if play == 0 {
			play = it.Play
		}
		out = append(out, Video{
			Aid:       parseInt64Raw(it.Aid),
			BVID:      bvid,
			Title:     stripEm(it.Title),
			Cover:     normalizeURL(strings.TrimSpace(it.Pic)),
			OwnerID:   ownerID,
			Owner:     owner,
			Duration:  int64(parseDuration(it.Duration)),
			Play:      play,
			Zone:      zone,
			Reason:    strings.TrimSpace(it.RcmdReason.Content),
			PartCount: it.Videos,
		})
	}
	return out
}

// Popular 拉取 B 站全站综合热门视频。
func (c *Client) Popular(ctx context.Context, page int) ([]Video, bool, error) {
	if page <= 0 {
		page = 1
	}
	c.ensureBuvid(ctx)
	params := url.Values{
		"pn": {strconv.Itoa(page)},
		"ps": {"20"},
	}
	var data struct {
		List   []popularItem `json:"list"`
		NoMore bool          `json:"no_more"`
	}
	endpoint := withQuery(c.apiBase()+"/x/web-interface/popular", params)
	if err := c.getJSON(ctx, endpoint, "https://www.bilibili.com/v/popular/all", &data); err != nil {
		return nil, false, err
	}
	videos := convertPopularItems(data.List)
	hasMore := !data.NoMore && len(videos) > 0
	return videos, hasMore, nil
}

// Ranking 拉取 B 站全站或指定分区的排行榜视频（WBI 签名）。
func (c *Client) Ranking(ctx context.Context, rid int) ([]Video, error) {
	if rid < 0 {
		return nil, fmt.Errorf("bilibili: 分区 ID 无效")
	}
	c.ensureBuvid(ctx)
	params := url.Values{
		"rid":  {strconv.Itoa(rid)},
		"type": {"all"},
	}
	signed, err := c.signedQuery(ctx, params)
	if err != nil {
		return nil, err
	}
	var data struct {
		List []popularItem `json:"list"`
	}
	endpoint := withQuery(c.apiBase()+"/x/web-interface/ranking/v2", signed)
	if err := c.getJSON(ctx, endpoint, "https://www.bilibili.com/v/popular/rank/all", &data); err != nil {
		return nil, err
	}
	return convertPopularItems(data.List), nil
}

// RegionDynamic 拉取 B 站指定分区的近期热门视频（/x/web-interface/ranking/region）。
// 原 /x/web-interface/dynamic/region 接口已被上游下线（-404），ranking/region
// 同时支持一级分区（如 rid=3 音乐）与二级子分区（如 rid=28/31/30/59/193/29/130）。
func (c *Client) RegionDynamic(ctx context.Context, rid, page int) ([]Video, bool, error) {
	if rid <= 0 {
		return nil, false, fmt.Errorf("bilibili: 分区 ID 无效")
	}
	c.ensureBuvid(ctx)
	params := url.Values{
		"rid": {strconv.Itoa(rid)},
		"day": {"7"},
	}
	var items []popularItem
	endpoint := withQuery(c.apiBase()+"/x/web-interface/ranking/region", params)
	if err := c.getJSON(ctx, endpoint, "https://www.bilibili.com/", &items); err != nil {
		return nil, false, err
	}
	return convertPopularItems(items), false, nil
}
