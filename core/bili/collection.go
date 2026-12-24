package bili

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// SpaceCollections 读取 UP 主创建的合集（season）与视频列表/系列（series）。
func (c *Client) SpaceCollections(ctx context.Context, mid int64, page int) ([]Collection, bool, error) {
	if mid <= 0 {
		return nil, false, fmt.Errorf("bilibili: 用户 ID 无效")
	}
	if page <= 0 {
		page = 1
	}
	const pageSize = 20
	params := url.Values{
		"mid":       {strconv.FormatInt(mid, 10)},
		"page_num":  {strconv.Itoa(page)},
		"page_size": {strconv.Itoa(pageSize)},
	}
	var data struct {
		ItemsLists struct {
			Page struct {
				PageNum  int `json:"page_num"`
				PageSize int `json:"page_size"`
				Total    int `json:"total"`
			} `json:"page"`
			SeasonsList []struct {
				Meta struct {
					SeasonID    int64  `json:"season_id"`
					Mid         int64  `json:"mid"`
					Name        string `json:"name"`
					Cover       string `json:"cover"`
					Description string `json:"description"`
					Total       int    `json:"total"`
				} `json:"meta"`
			} `json:"seasons_list"`
			SeriesList []struct {
				Meta struct {
					SeriesID    int64  `json:"series_id"`
					Mid         int64  `json:"mid"`
					Name        string `json:"name"`
					Cover       string `json:"cover"`
					Description string `json:"description"`
					Total       int    `json:"total"`
				} `json:"meta"`
				Archives []struct {
					Pic string `json:"pic"`
				} `json:"archives"`
			} `json:"series_list"`
		} `json:"items_lists"`
	}
	endpoint := withQuery(c.apiBase()+"/x/polymer/web-space/seasons_series_list", params)
	referer := "https://space.bilibili.com/" + strconv.FormatInt(mid, 10)
	if err := c.getJSON(ctx, endpoint, referer, &data); err != nil {
		return nil, false, err
	}

	out := make([]Collection, 0, len(data.ItemsLists.SeasonsList)+len(data.ItemsLists.SeriesList))
	for _, s := range data.ItemsLists.SeasonsList {
		if s.Meta.SeasonID <= 0 {
			continue
		}
		colMid := s.Meta.Mid
		if colMid <= 0 {
			colMid = mid
		}
		out = append(out, Collection{
			Kind:        "season",
			ID:          s.Meta.SeasonID,
			Mid:         colMid,
			Title:       strings.TrimSpace(s.Meta.Name),
			Cover:       normalizeURL(strings.TrimSpace(s.Meta.Cover)),
			Total:       s.Meta.Total,
			Description: strings.TrimSpace(s.Meta.Description),
		})
	}
	for _, s := range data.ItemsLists.SeriesList {
		if s.Meta.SeriesID <= 0 {
			continue
		}
		colMid := s.Meta.Mid
		if colMid <= 0 {
			colMid = mid
		}
		cover := strings.TrimSpace(s.Meta.Cover)
		if cover == "" && len(s.Archives) > 0 {
			cover = strings.TrimSpace(s.Archives[0].Pic)
		}
		out = append(out, Collection{
			Kind:        "series",
			ID:          s.Meta.SeriesID,
			Mid:         colMid,
			Title:       strings.TrimSpace(s.Meta.Name),
			Cover:       normalizeURL(cover),
			Total:       s.Meta.Total,
			Description: strings.TrimSpace(s.Meta.Description),
		})
	}
	ps := data.ItemsLists.Page.PageSize
	if ps <= 0 {
		ps = pageSize
	}
	hasMore := len(out) > 0 && page*ps < data.ItemsLists.Page.Total
	return out, hasMore, nil
}

type collectionArchive struct {
	Aid      int64  `json:"aid"`
	BVID     string `json:"bvid"`
	Title    string `json:"title"`
	Pic      string `json:"pic"`
	Duration int64  `json:"duration"`
	Videos   int    `json:"videos"`
	Author   string `json:"author"`
	Owner    struct {
		Mid  int64  `json:"mid"`
		Name string `json:"name"`
	} `json:"owner"`
	Stat struct {
		View int64 `json:"view"`
	} `json:"stat"`
}

func convertCollectionArchives(mid int64, items []collectionArchive) []Video {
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
		if ownerID <= 0 {
			ownerID = mid
		}
		out = append(out, Video{
			Aid:       it.Aid,
			BVID:      bvid,
			Title:     stripEm(it.Title),
			Cover:     normalizeURL(strings.TrimSpace(it.Pic)),
			OwnerID:   ownerID,
			Owner:     owner,
			Duration:  it.Duration,
			Play:      it.Stat.View,
			PartCount: it.Videos,
		})
	}
	return out
}

// SeasonArchives 分页读取指定合集内的视频列表。
func (c *Client) SeasonArchives(ctx context.Context, mid, seasonID int64, page int) (CollectionPage, error) {
	if mid <= 0 || seasonID <= 0 {
		return CollectionPage{}, fmt.Errorf("bilibili: 合集参数无效")
	}
	if page <= 0 {
		page = 1
	}
	const pageSize = 30
	params := url.Values{
		"mid":          {strconv.FormatInt(mid, 10)},
		"season_id":    {strconv.FormatInt(seasonID, 10)},
		"sort_reverse": {"false"},
		"page_num":     {strconv.Itoa(page)},
		"page_size":    {strconv.Itoa(pageSize)},
	}
	var data struct {
		Meta struct {
			Name        string `json:"name"`
			Cover       string `json:"cover"`
			Description string `json:"description"`
			Total       int    `json:"total"`
		} `json:"meta"`
		Page struct {
			PageNum  int `json:"page_num"`
			PageSize int `json:"page_size"`
			Total    int `json:"total"`
		} `json:"page"`
		Archives []collectionArchive `json:"archives"`
	}
	endpoint := withQuery(c.apiBase()+"/x/polymer/web-space/seasons_archives_list", params)
	referer := "https://space.bilibili.com/" + strconv.FormatInt(mid, 10)
	if err := c.getJSON(ctx, endpoint, referer, &data); err != nil {
		return CollectionPage{}, err
	}
	videos := convertCollectionArchives(mid, data.Archives)
	total := data.Page.Total
	if total <= 0 {
		total = data.Meta.Total
	}
	ps := data.Page.PageSize
	if ps <= 0 {
		ps = pageSize
	}
	cover := normalizeURL(strings.TrimSpace(data.Meta.Cover))
	if cover == "" && len(videos) > 0 {
		cover = videos[0].Cover
	}
	return CollectionPage{
		Title:       strings.TrimSpace(data.Meta.Name),
		Description: strings.TrimSpace(data.Meta.Description),
		Cover:       cover,
		Total:       total,
		HasMore:     len(videos) > 0 && page*ps < total,
		Videos:      videos,
	}, nil
}

// SeriesArchives 分页读取指定系列/视频列表内的视频。
func (c *Client) SeriesArchives(ctx context.Context, mid, seriesID int64, page int) (CollectionPage, error) {
	if mid <= 0 || seriesID <= 0 {
		return CollectionPage{}, fmt.Errorf("bilibili: 系列参数无效")
	}
	if page <= 0 {
		page = 1
	}
	const pageSize = 30
	params := url.Values{
		"mid":         {strconv.FormatInt(mid, 10)},
		"series_id":   {strconv.FormatInt(seriesID, 10)},
		"only_normal": {"true"},
		"sort":        {"desc"},
		"pn":          {strconv.Itoa(page)},
		"ps":          {strconv.Itoa(pageSize)},
	}
	var data struct {
		Meta struct {
			Name        string `json:"name"`
			Cover       string `json:"cover"`
			Description string `json:"description"`
		} `json:"meta"`
		Page struct {
			Num   int `json:"num"`
			Size  int `json:"size"`
			Total int `json:"total"`
		} `json:"page"`
		Archives []collectionArchive `json:"archives"`
	}
	endpoint := withQuery(c.apiBase()+"/x/series/archives", params)
	referer := "https://space.bilibili.com/" + strconv.FormatInt(mid, 10)
	if err := c.getJSON(ctx, endpoint, referer, &data); err != nil {
		return CollectionPage{}, err
	}
	videos := convertCollectionArchives(mid, data.Archives)
	ps := data.Page.Size
	if ps <= 0 {
		ps = pageSize
	}
	cover := normalizeURL(strings.TrimSpace(data.Meta.Cover))
	if cover == "" && len(videos) > 0 {
		cover = videos[0].Cover
	}
	return CollectionPage{
		Title:       strings.TrimSpace(data.Meta.Name),
		Description: strings.TrimSpace(data.Meta.Description),
		Cover:       cover,
		Total:       data.Page.Total,
		HasMore:     len(videos) > 0 && page*ps < data.Page.Total,
		Videos:      videos,
	}, nil
}

// CollectedFolders 分页读取用户订阅/收藏的他人收藏夹与合集。
func (c *Client) CollectedFolders(ctx context.Context, mid int64, page int) ([]CollectedFolder, bool, error) {
	if mid <= 0 {
		return nil, false, fmt.Errorf("bilibili: 用户 ID 无效")
	}
	if page <= 0 {
		page = 1
	}
	params := url.Values{
		"pn":       {strconv.Itoa(page)},
		"ps":       {"20"},
		"up_mid":   {strconv.FormatInt(mid, 10)},
		"platform": {"web"},
	}
	var data struct {
		Count   int  `json:"count"`
		HasMore bool `json:"has_more"`
		List    []struct {
			ID         int64  `json:"id"`
			FID        int64  `json:"fid"`
			Mid        int64  `json:"mid"`
			Attr       int    `json:"attr"`
			Title      string `json:"title"`
			Cover      string `json:"cover"`
			MediaCount int    `json:"media_count"`
			Type       int    `json:"type"`
			Upper      struct {
				Mid  int64  `json:"mid"`
				Name string `json:"name"`
			} `json:"upper"`
		} `json:"list"`
	}
	endpoint := withQuery(c.apiBase()+"/x/v3/fav/folder/collected/list", params)
	referer := "https://space.bilibili.com/" + strconv.FormatInt(mid, 10)
	if err := c.getJSON(ctx, endpoint, referer, &data); err != nil {
		return nil, false, err
	}
	out := make([]CollectedFolder, 0, len(data.List))
	for _, f := range data.List {
		if f.ID <= 0 {
			continue
		}
		ownerMid := f.Mid
		if ownerMid <= 0 {
			ownerMid = f.Upper.Mid
		}
		out = append(out, CollectedFolder{
			ID:         f.ID,
			FID:        f.FID,
			Mid:        ownerMid,
			Attr:       f.Attr,
			Title:      strings.TrimSpace(f.Title),
			Cover:      normalizeURL(strings.TrimSpace(f.Cover)),
			MediaCount: f.MediaCount,
			Type:       f.Type,
			UpperName:  strings.TrimSpace(f.Upper.Name),
		})
	}
	return out, data.HasMore && len(out) > 0, nil
}

// WatchLater 读取当前登录账号的「稍后再看」视频列表。
func (c *Client) WatchLater(ctx context.Context) ([]Video, error) {
	var data struct {
		Count int `json:"count"`
		List  []struct {
			Aid      int64  `json:"aid"`
			BVID     string `json:"bvid"`
			Videos   int    `json:"videos"`
			Title    string `json:"title"`
			Pic      string `json:"pic"`
			Duration int64  `json:"duration"`
			Owner    struct {
				Mid  int64  `json:"mid"`
				Name string `json:"name"`
			} `json:"owner"`
			Stat struct {
				View int64 `json:"view"`
			} `json:"stat"`
		} `json:"list"`
	}
	if err := c.getJSON(ctx, c.apiBase()+"/x/v2/history/toview", "https://www.bilibili.com/watchlater/", &data); err != nil {
		return nil, err
	}
	out := make([]Video, 0, len(data.List))
	for _, it := range data.List {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		out = append(out, Video{
			Aid:       it.Aid,
			BVID:      bvid,
			Title:     stripEm(it.Title),
			Cover:     normalizeURL(strings.TrimSpace(it.Pic)),
			OwnerID:   it.Owner.Mid,
			Owner:     strings.TrimSpace(it.Owner.Name),
			Duration:  it.Duration,
			Play:      it.Stat.View,
			PartCount: it.Videos,
		})
	}
	return out, nil
}
