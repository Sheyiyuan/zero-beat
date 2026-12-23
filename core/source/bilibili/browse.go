package bilibili

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
)

var _ source.Browser = (*Source)(nil)

var rankingTitles = map[int]string{
	0:   "全站排行榜",
	3:   "B 站音乐排行榜",
	1:   "动画排行榜",
	119: "鬼畜排行榜",
	129: "舞蹈排行榜",
	4:   "游戏排行榜",
	36:  "知识排行榜",
	188: "科技排行榜",
	160: "生活排行榜",
	181: "影视排行榜",
	5:   "娱乐排行榜",
}

var regionTitles = map[int]string{
	3:   "B 站音乐分区",
	28:  "原创音乐",
	31:  "翻唱",
	30:  "VOCALOID·UTAU",
	59:  "演奏",
	193: "MV",
	29:  "音乐现场",
	130: "音乐综合",
	1:   "动画",
	119: "鬼畜",
	129: "舞蹈",
	4:   "游戏",
	36:  "知识",
	188: "科技",
	160: "生活",
	181: "影视",
	5:   "娱乐",
}

type regionLink struct {
	rid      int
	title    string
	subtitle string
}

var musicSubRegions = []regionLink{
	{rid: 28, title: "原创音乐", subtitle: "音乐区子分区 · 原创音乐"},
	{rid: 31, title: "翻唱", subtitle: "音乐区子分区 · 翻唱"},
	{rid: 30, title: "VOCALOID·UTAU", subtitle: "音乐区子分区 · VOCALOID·UTAU"},
	{rid: 59, title: "演奏", subtitle: "音乐区子分区 · 演奏"},
	{rid: 193, title: "MV", subtitle: "音乐区子分区 · MV"},
	{rid: 29, title: "音乐现场", subtitle: "音乐区子分区 · 音乐现场"},
	{rid: 130, title: "音乐综合", subtitle: "音乐区子分区 · 音乐综合"},
}

var moreRegionRankings = []regionLink{
	{rid: 0, title: "全站总榜", subtitle: "全站热门排行榜"},
	{rid: 1, title: "动画", subtitle: "动画排行榜"},
	{rid: 119, title: "鬼畜", subtitle: "鬼畜排行榜"},
	{rid: 129, title: "舞蹈", subtitle: "舞蹈排行榜"},
	{rid: 4, title: "游戏", subtitle: "游戏排行榜"},
	{rid: 36, title: "知识", subtitle: "知识排行榜"},
	{rid: 188, title: "科技", subtitle: "科技排行榜"},
	{rid: 160, title: "生活", subtitle: "生活排行榜"},
	{rid: 181, title: "影视", subtitle: "影视排行榜"},
	{rid: 5, title: "娱乐", subtitle: "娱乐排行榜"},
}

func (s *Source) BrowseRoots() []source.BrowseEntry {
	return []source.BrowseEntry{
		{
			Title:    "B 站音乐排行榜",
			Subtitle: "音乐区全站热榜，支持加入曲库",
			Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: "3"},
		},
		{
			Title:    "B 站音乐分区",
			Subtitle: "原创、翻唱、VOCALOID、演奏、MV、现场、综合",
			Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: "3"},
		},
	}
}

func (s *Source) TrackProfiles(ctx context.Context, ref source.Ref) ([]source.BrowseEntry, error) {
	if ref.Source != source.Bilibili {
		return nil, fmt.Errorf("bilibili: 引用来源错误")
	}
	v, err := s.client.VideoInfo(ctx, ref.ExternalID)
	if err != nil {
		return nil, err
	}
	if v.OwnerID <= 0 {
		return nil, fmt.Errorf("bilibili: 视频缺少 UP 主信息")
	}
	return []source.BrowseEntry{{Title: v.Owner, Subtitle: "UP 主主页", Ref: source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: strconv.FormatInt(v.OwnerID, 10)}}}, nil
}

func (s *Source) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	out := source.BrowsePage{Page: max(1, page)}
	if ref.Source != source.Bilibili {
		return out, fmt.Errorf("bilibili: 不支持的来源")
	}
	if err := source.ValidateBrowseRef(ref); err != nil {
		return out, err
	}
	id := strings.TrimSpace(ref.ID)

	switch ref.Kind {
	case source.BrowseUser:
		p, err := s.client.Space(ctx, id)
		if err != nil {
			return out, spaceError(err)
		}
		out.Title, out.Description, out.Cover = p.Name, p.Sign, p.Face
		items, more, err := s.client.SpaceVideos(ctx, id, out.Page)
		if err != nil {
			return out, spaceError(err)
		}
		out.HasMore = more
		for _, v := range items {
			t := source.Track{
				Source:     source.Bilibili,
				ExternalID: v.BVID,
				Page:       1,
				Title:      v.Title,
				Artist:     v.Author,
				Cover:      v.Cover,
				Duration:   v.Duration,
			}
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    t.Title,
				Subtitle: videoSubtitle(t.Artist, v.Play),
				Cover:    t.Cover,
				Track:    &t,
			})
		}
		return out, nil

	case source.BrowsePopular:
		videos, hasMore, err := s.client.Popular(ctx, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = "B 站全站热门"
		out.Description = "哔哩哔哩全站综合热门视频"
		out.HasMore = hasMore
		appendVideos(&out, videos)
		return out, nil

	case source.BrowseRanking:
		rid, err := strconv.Atoi(id)
		if err != nil {
			return out, fmt.Errorf("bilibili: 分区 ID 无效")
		}
		videos, err := s.client.Ranking(ctx, rid)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = rankingTitle(rid)
		out.Description = "哔哩哔哩分区热门排行榜"
		out.HasMore = false
		appendVideos(&out, videos)
		return out, nil

	case source.BrowseRegion:
		rid, err := strconv.Atoi(id)
		if err != nil {
			return out, fmt.Errorf("bilibili: 分区 ID 无效")
		}
		out.Title = regionTitle(rid)
		if rid == 3 {
			// 音乐主区热门内容与「B 站音乐排行榜」重合，这里仅展示 7 个音乐子分区入口。
			out.Description = "按音乐子分区浏览近期热门视频，各子分区均支持加入曲库"
			out.HasMore = false
			for _, sub := range musicSubRegions {
				out.Entries = append(out.Entries, source.BrowseEntry{
					Title:    sub.title,
					Subtitle: sub.subtitle,
					Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRegion, ID: strconv.Itoa(sub.rid)},
				})
			}
			return out, nil
		}
		videos, hasMore, err := s.client.RegionDynamic(ctx, rid, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Description = "哔哩哔哩音乐子分区近期热门视频"
		out.HasMore = hasMore
		appendVideos(&out, videos)
		return out, nil

	case source.BrowseRegions:
		out.Title = "B 站更多分区"
		out.Description = "选择任意分区浏览热门排行，也可将分区添加为曲库歌单"
		out.HasMore = false
		for _, item := range moreRegionRankings {
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    item.title,
				Subtitle: item.subtitle,
				Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseRanking, ID: strconv.Itoa(item.rid)},
			})
		}
		return out, nil

	default:
		return out, fmt.Errorf("bilibili: 不支持的页面")
	}
}

func appendVideos(out *source.BrowsePage, videos []bili.Video) {
	for _, v := range videos {
		t := source.Track{
			Source:     source.Bilibili,
			ExternalID: v.BVID,
			Page:       1,
			Title:      v.Title,
			Artist:     v.Owner,
			Cover:      v.Cover,
			Duration:   int(v.Duration),
		}
		if out.Cover == "" && t.Cover != "" {
			out.Cover = t.Cover
		}
		out.Entries = append(out.Entries, source.BrowseEntry{
			Title:    t.Title,
			Subtitle: videoSubtitle(t.Artist, v.Play),
			Cover:    t.Cover,
			Track:    &t,
		})
	}
}

func rankingTitle(rid int) string {
	if title, ok := rankingTitles[rid]; ok {
		return title
	}
	return fmt.Sprintf("B 站分区排行榜 (#%d)", rid)
}

func regionTitle(rid int) string {
	if title, ok := regionTitles[rid]; ok {
		return title
	}
	return fmt.Sprintf("B 站分区热门 (#%d)", rid)
}

func videoSubtitle(artist string, play int64) string {
	artist = strings.TrimSpace(artist)
	playText := formatPlayCount(play)
	switch {
	case artist != "" && playText != "":
		return artist + " · " + playText
	case artist != "":
		return artist
	default:
		return playText
	}
}

func formatPlayCount(n int64) string {
	if n <= 0 {
		return ""
	}
	if n >= 100000000 {
		return fmt.Sprintf("%.1f亿播放", float64(n)/1e8)
	}
	if n >= 10000 {
		return fmt.Sprintf("%.1f万播放", float64(n)/1e4)
	}
	return fmt.Sprintf("%d播放", n)
}

func spaceError(err error) error {
	var api *bili.APIError
	if errors.As(err, &api) {
		return fmt.Errorf("B 站主页 code=%d：%s；请稍后重试（%w）", api.Code, api.Message, err)
	}
	return err
}

func browseError(err error) error {
	var api *bili.APIError
	if errors.As(err, &api) {
		return fmt.Errorf("B 站热门接口 code=%d：%s；请稍后重试（%w）", api.Code, api.Message, err)
	}
	return err
}
