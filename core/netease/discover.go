package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	neaservice "github.com/go-musicfox/netease-music/service"
	"github.com/sheyiyuan/zero-beat/core/source"
)

var (
	_ source.FMProvider    = (*Client)(nil)
	_ source.TypedSearcher = (*Client)(nil)
)

// PersonalFM 实现 source.FMProvider，拉取一批私人漫游 / 私人 FM 推荐曲目。
func (c *Client) PersonalFM(ctx context.Context) ([]source.Track, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.LoggedIn() {
		return nil, fmt.Errorf("netease: 请先登录网易云音乐")
	}
	return c.personalFMLocked(ctx)
}

func (c *Client) personalFMLocked(ctx context.Context) ([]source.Track, error) {
	svc := &neaservice.PersonalFmService{}
	body, err := callBrowseBody(ctx, "radio/get", svc.PersonalFm)
	if err != nil {
		return nil, err
	}
	return parsePersonalFM(body)
}

func parsePersonalFM(body []byte) ([]source.Track, error) {
	var resp struct {
		Code int      `json:"code"`
		Data []neSong `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析私人漫游: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "私人漫游不可用", "radio/get")
	}
	out := make([]source.Track, 0, len(resp.Data))
	for _, s := range resp.Data {
		if s.ID <= 0 {
			continue
		}
		out = append(out, s.track())
	}
	return out, nil
}

// SearchTyped 实现 source.TypedSearcher，支持按播客电台或声音节目搜索。
func (c *Client) SearchTyped(ctx context.Context, keyword string, kind source.SearchKind, page int) (source.TypedSearchResult, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return source.TypedSearchResult{}, nil
	}
	if page <= 0 {
		page = 1
	}
	if err := ctx.Err(); err != nil {
		return source.TypedSearchResult{}, err
	}
	limit := browseLimit
	offset := (page - 1) * limit
	switch kind {
	case "", source.SearchTracks:
		svc := &neaservice.SearchService{
			S:      keyword,
			Type:   "1",
			Limit:  strconv.Itoa(limit),
			Offset: strconv.Itoa(offset),
		}
		body, err := callBrowseBody(ctx, "cloudsearch", svc.Search)
		if err != nil {
			return source.TypedSearchResult{}, err
		}
		sp, err := parseSearch(body, page, limit)
		if err != nil {
			return source.TypedSearchResult{}, err
		}
		entries := make([]source.BrowseEntry, 0, len(sp.Candidates))
		for _, cand := range sp.Candidates {
			t := cand.Track
			entries = append(entries, source.BrowseEntry{
				Title:    t.Title,
				Subtitle: t.Artist,
				Cover:    t.Cover,
				Track:    &t,
			})
		}
		return source.TypedSearchResult{
			Entries: entries,
			HasMore: len(entries) > 0 && page < sp.Pages,
		}, nil
	case source.SearchRadios:
		svc := &neaservice.SearchService{
			S:      keyword,
			Type:   "1009",
			Limit:  strconv.Itoa(limit),
			Offset: strconv.Itoa(offset),
		}
		body, err := callBrowseBody(ctx, "cloudsearch/radios", svc.Search)
		if err != nil {
			return source.TypedSearchResult{}, err
		}
		return parseSearchRadios(body, page, limit)
	case source.SearchPrograms:
		svc := &neaservice.SearchService{
			S:      keyword,
			Type:   "2000",
			Limit:  strconv.Itoa(limit),
			Offset: strconv.Itoa(offset),
		}
		body, err := callBrowseBody(ctx, "search/voice", svc.Search)
		if err != nil {
			return source.TypedSearchResult{}, err
		}
		return parseSearchPrograms(body, page, limit)
	default:
		return source.TypedSearchResult{}, fmt.Errorf("netease: 不支持的搜索类型 %q", kind)
	}
}

func parseSearchRadios(body []byte, page, limit int) (source.TypedSearchResult, error) {
	var resp struct {
		Code   int `json:"code"`
		Result struct {
			DJRadiosCount int       `json:"djRadiosCount"`
			DJRadios      []neRadio `json:"djRadios"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return source.TypedSearchResult{}, fmt.Errorf("netease: 解析播客搜索: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return source.TypedSearchResult{}, apiError(resp.Code, "播客搜索失败", "cloudsearch/radios")
	}
	entries := make([]source.BrowseEntry, 0, len(resp.Result.DJRadios))
	for _, r := range resp.Result.DJRadios {
		if r.ID <= 0 {
			continue
		}
		entries = append(entries, neCoverLink(source.BrowseRadio, r.ID, r.Name, formatRadioSubtitle(r), r.PicURL))
	}
	return source.TypedSearchResult{
		Entries: entries,
		HasMore: len(entries) > 0 && page*limit < resp.Result.DJRadiosCount,
	}, nil
}

type voiceSearchResource struct {
	ResourceID json.RawMessage `json:"resourceId"`
	BaseInfo   neProgram       `json:"baseInfo"`
}

type voiceSearchBucket struct {
	TotalCount int                   `json:"totalCount"`
	More       bool                  `json:"more"`
	HasMore    bool                  `json:"hasMore"`
	Resources  []voiceSearchResource `json:"resources"`
}

func parseSearchPrograms(body []byte, page, limit int) (source.TypedSearchResult, error) {
	var resp struct {
		Code   int               `json:"code"`
		Data   voiceSearchBucket `json:"data"`
		Result voiceSearchBucket `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return source.TypedSearchResult{}, fmt.Errorf("netease: 解析声音节目搜索: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return source.TypedSearchResult{}, apiError(resp.Code, "声音搜索失败", "search/voice")
	}
	bucket := resp.Data
	if len(bucket.Resources) == 0 && len(resp.Result.Resources) > 0 {
		bucket = resp.Result
	}
	entries := make([]source.BrowseEntry, 0, len(bucket.Resources))
	for _, item := range bucket.Resources {
		p := item.BaseInfo
		if p.ID <= 0 {
			p.ID = parseFlexID(item.ResourceID)
		}
		if p.ID <= 0 {
			continue
		}
		t := p.track()
		if t.Title == "" {
			continue
		}
		entries = append(entries, source.BrowseEntry{
			Title:    t.Title,
			Subtitle: programSubtitle(t),
			Cover:    t.Cover,
			Track:    &t,
		})
	}
	hasMore := len(entries) > 0 && (bucket.More || bucket.HasMore || page*limit < bucket.TotalCount)
	return source.TypedSearchResult{Entries: entries, HasMore: hasMore}, nil
}

// browseRadarLocked 必须持有 opMu。
func (c *Client) browseRadarLocked(ctx context.Context, out *source.BrowsePage) error {
	if !c.LoggedIn() {
		svc := &neaservice.PersonalizedService{Limit: "30"}
		body, err := callBrowseBody(ctx, "personalized/playlist", svc.Personalized)
		if err != nil {
			return err
		}
		entries, err := parsePersonalizedPlaylists(body)
		if err != nil {
			return err
		}
		out.Notice = "登录后可查看你的私人雷达与个性推荐歌单"
		out.Entries = entries
		return nil
	}

	seen := map[string]bool{}
	appendUnique := func(items []source.BrowseEntry) {
		for _, item := range items {
			if item.Ref.ID == "" || seen[item.Ref.ID] {
				continue
			}
			seen[item.Ref.ID] = true
			out.Entries = append(out.Entries, item)
		}
	}

	var firstErr error
	homeSvc := &neaservice.HomepageBlockPageService{Refresh: "false"}
	if body, err := callBrowseBody(ctx, "homepage/block/page", homeSvc.HomepageBlockPage); err == nil {
		if items, perr := parseHomepageRadar(body); perr == nil {
			appendUnique(items)
		} else if firstErr == nil {
			firstErr = perr
		}
	} else {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		firstErr = err
	}

	recSvc := &neaservice.RecommendResourceService{}
	if body, err := callBrowseBody(ctx, "discovery/recommend/resource", recSvc.RecommendResource); err == nil {
		if items, perr := parseRecommendPlaylists(body); perr == nil {
			appendUnique(items)
		} else if firstErr == nil {
			firstErr = perr
		}
	} else {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if firstErr == nil {
			firstErr = err
		}
	}

	if len(out.Entries) == 0 {
		persSvc := &neaservice.PersonalizedService{Limit: "30"}
		body, err := callBrowseBody(ctx, "personalized/playlist", persSvc.Personalized)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if firstErr != nil {
				return firstErr
			}
			return err
		}
		items, err := parsePersonalizedPlaylists(body)
		if err != nil {
			return err
		}
		appendUnique(items)
	}
	return nil
}

type neHomepageUIElement struct {
	MainTitle struct {
		Title string `json:"title"`
	} `json:"mainTitle"`
	SubTitle struct {
		Title string `json:"title"`
	} `json:"subTitle"`
	Image struct {
		ImageURL string `json:"imageUrl"`
	} `json:"image"`
}

func parseHomepageRadar(body []byte) ([]source.BrowseEntry, error) {
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Blocks []struct {
				BlockCode string              `json:"blockCode"`
				UIElement neHomepageUIElement `json:"uiElement"`
				Creatives []struct {
					CreativeType string              `json:"creativeType"`
					CreativeID   json.RawMessage     `json:"creativeId"`
					UIElement    neHomepageUIElement `json:"uiElement"`
					Resources    []struct {
						ResourceType string              `json:"resourceType"`
						ResourceID   json.RawMessage     `json:"resourceId"`
						UIElement    neHomepageUIElement `json:"uiElement"`
					} `json:"resources"`
				} `json:"creatives"`
			} `json:"blocks"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析首页雷达模块: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "首页雷达不可用", "homepage/block/page")
	}

	var out []source.BrowseEntry
	seen := map[int64]bool{}
	add := func(id int64, title, subtitle, cover string) {
		title = strings.TrimSpace(title)
		if id <= 0 || title == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, neCoverLink(source.BrowsePlaylist, id, title, subtitle, cover))
	}

	for _, block := range resp.Data.Blocks {
		blockRadar := mentionsRadar(block.BlockCode) ||
			mentionsRadar(block.UIElement.MainTitle.Title) ||
			mentionsRadar(block.UIElement.SubTitle.Title)
		for _, creative := range block.Creatives {
			if len(creative.Resources) > 0 {
				for _, res := range creative.Resources {
					rt := strings.ToUpper(strings.TrimSpace(res.ResourceType))
					if rt != "" && rt != "LIST" && rt != "PLAYLIST" {
						continue
					}
					id := parseFlexID(res.ResourceID)
					if id <= 0 {
						id = parseFlexID(creative.CreativeID)
					}
					title := firstNonEmpty(res.UIElement.MainTitle.Title, creative.UIElement.MainTitle.Title)
					subtitle := firstNonEmpty(res.UIElement.SubTitle.Title, creative.UIElement.SubTitle.Title)
					cover := firstNonEmpty(res.UIElement.Image.ImageURL, creative.UIElement.Image.ImageURL)
					if blockRadar || mentionsRadar(title) || mentionsRadar(subtitle) || mentionsRadar(creative.CreativeType) {
						add(id, title, subtitle, cover)
					}
				}
				continue
			}
			ct := strings.ToUpper(strings.TrimSpace(creative.CreativeType))
			if ct != "" && !strings.Contains(ct, "LIST") {
				continue
			}
			id := parseFlexID(creative.CreativeID)
			title := creative.UIElement.MainTitle.Title
			subtitle := creative.UIElement.SubTitle.Title
			cover := creative.UIElement.Image.ImageURL
			if blockRadar || mentionsRadar(title) || mentionsRadar(subtitle) {
				add(id, title, subtitle, cover)
			}
		}
	}
	return out, nil
}

type nePlaylistCard struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Copywriter  string `json:"copywriter"`
	PicURL      string `json:"picUrl"`
	CoverImgURL string `json:"coverImgUrl"`
	TrackCount  int    `json:"trackCount"`
}

func (p nePlaylistCard) entry() source.BrowseEntry {
	cover := firstNonEmpty(p.PicURL, p.CoverImgURL)
	sub := strings.TrimSpace(p.Copywriter)
	if sub == "" && p.TrackCount > 0 {
		sub = fmt.Sprintf("%d 首", p.TrackCount)
	}
	return neCoverLink(source.BrowsePlaylist, p.ID, p.Name, sub, cover)
}

func parseRecommendPlaylists(body []byte) ([]source.BrowseEntry, error) {
	var resp struct {
		Code      int              `json:"code"`
		Recommend []nePlaylistCard `json:"recommend"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析个性推荐歌单: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "推荐歌单不可用", "discovery/recommend/resource")
	}
	out := make([]source.BrowseEntry, 0, len(resp.Recommend))
	for _, p := range resp.Recommend {
		if p.ID <= 0 {
			continue
		}
		out = append(out, p.entry())
	}
	return out, nil
}

func parsePersonalizedPlaylists(body []byte) ([]source.BrowseEntry, error) {
	var resp struct {
		Code   int              `json:"code"`
		Result []nePlaylistCard `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析精选推荐歌单: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "推荐歌单不可用", "personalized/playlist")
	}
	out := make([]source.BrowseEntry, 0, len(resp.Result))
	for _, p := range resp.Result {
		if p.ID <= 0 {
			continue
		}
		out = append(out, p.entry())
	}
	return out, nil
}

func parseToplist(body []byte) ([]source.BrowseEntry, error) {
	var resp struct {
		Code int `json:"code"`
		List []struct {
			ID              int64  `json:"id"`
			Name            string `json:"name"`
			CoverImgURL     string `json:"coverImgUrl"`
			UpdateFrequency string `json:"updateFrequency"`
			TrackCount      int    `json:"trackCount"`
		} `json:"list"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析排行榜: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "排行榜不可用", "toplist/detail")
	}
	out := make([]source.BrowseEntry, 0, len(resp.List))
	for _, item := range resp.List {
		if item.ID <= 0 {
			continue
		}
		sub := strings.TrimSpace(item.UpdateFrequency)
		if sub == "" && item.TrackCount > 0 {
			sub = fmt.Sprintf("%d 首", item.TrackCount)
		}
		out = append(out, neCoverLink(source.BrowsePlaylist, item.ID, item.Name, sub, item.CoverImgURL))
	}
	return out, nil
}

func parseRadioCategories(body []byte) ([]source.BrowseEntry, error) {
	var resp struct {
		Code       int `json:"code"`
		Categories []struct {
			ID            int64  `json:"id"`
			Name          string `json:"name"`
			Pic56x56URL   string `json:"pic56x56Url"`
			PicIPadURL    string `json:"picIPadUrl"`
			Pic84x84IDURL string `json:"pic84x84IdUrl"`
		} `json:"categories"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("netease: 解析播客分类: %w", err)
	}
	if resp.Code != 0 && resp.Code != 200 {
		return nil, apiError(resp.Code, "播客分类不可用", "djradio/category/get")
	}
	out := make([]source.BrowseEntry, 0, len(resp.Categories))
	for _, cat := range resp.Categories {
		if cat.ID <= 0 || strings.TrimSpace(cat.Name) == "" {
			continue
		}
		cover := firstNonEmpty(cat.Pic56x56URL, cat.PicIPadURL, cat.Pic84x84IDURL)
		out = append(out, neCoverLink(source.BrowseRadioCategory, cat.ID, cat.Name, "", cover))
	}
	return out, nil
}

func mentionsRadar(s string) bool {
	upper := strings.ToUpper(s)
	return strings.Contains(s, "雷达") || strings.Contains(upper, "MGC") || strings.Contains(upper, "RADAR")
}

func parseFlexID(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, `"`)
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
