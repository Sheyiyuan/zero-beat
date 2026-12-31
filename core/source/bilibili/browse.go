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
	roots := []source.BrowseEntry{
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
	if s != nil && s.LoggedIn() {
		roots = append(roots,
			source.BrowseEntry{
				Title:    "B 站订阅合集 / 收藏夹",
				Subtitle: "已订阅的合集与收藏夹，支持只读导入",
				Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseCollected},
			},
			source.BrowseEntry{
				Title:    "B 站稍后再看",
				Subtitle: "账号内的稍后再看列表",
				Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseWatchLater},
			},
		)
	}
	return roots
}

func (s *Source) TrackProfiles(ctx context.Context, ref source.Ref) ([]source.BrowseEntry, error) {
	if ref.Source != source.Bilibili {
		return nil, fmt.Errorf("bilibili: 引用来源错误")
	}
	v, err := s.client.VideoInfo(ctx, ref.ExternalID)
	if err != nil {
		return nil, err
	}
	var entries []source.BrowseEntry
	if v.OwnerID > 0 {
		entries = append(entries, source.BrowseEntry{
			Title:    v.Owner,
			Subtitle: "UP 主主页",
			Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUser, ID: strconv.FormatInt(v.OwnerID, 10)},
		})
	}
	if len(v.Pages) > 1 {
		bvid := strings.TrimSpace(v.BVID)
		if bvid == "" {
			bvid = strings.TrimSpace(ref.ExternalID)
		}
		entries = append(entries, source.BrowseEntry{
			Title:    "查看全部分 P",
			Subtitle: fmt.Sprintf("共 %d 个分 P", len(v.Pages)),
			Cover:    v.Cover,
			Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseVideoParts, ID: bvid},
		})
	}
	if v.Season != nil && v.Season.SeasonID > 0 {
		seasonMid := v.Season.Mid
		if seasonMid <= 0 {
			seasonMid = v.OwnerID
		}
		if seasonMid > 0 {
			title := strings.TrimSpace(v.Season.Title)
			if title == "" {
				title = "所属合集"
			}
			epCount := v.Season.EpCount
			if epCount <= 0 {
				for _, sec := range v.Season.Sections {
					epCount += len(sec.Episodes)
				}
			}
			subtitle := "合集"
			if epCount > 0 {
				subtitle = fmt.Sprintf("合集 · 共 %d 集", epCount)
			}
			entries = append(entries, source.BrowseEntry{
				Title:    title,
				Subtitle: subtitle,
				Cover:    v.Season.Cover,
				Ref: source.BrowseRef{
					Source: source.Bilibili,
					Kind:   source.BrowseSeason,
					ID:     fmt.Sprintf("%d:%d", seasonMid, v.Season.SeasonID),
				},
			})
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("bilibili: 视频缺少 UP 主信息")
	}
	return entries, nil
}

func (s *Source) Browse(ctx context.Context, ref source.BrowseRef, page int) (source.BrowsePage, error) {
	out := source.BrowsePage{Page: max(1, page)}
	if err := s.ValidateBrowseRef(ref); err != nil {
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
		if out.Page == 1 {
			if mid, err := strconv.ParseInt(id, 10, 64); err == nil && mid > 0 {
				if cols, moreCols, cerr := s.client.SpaceCollections(ctx, mid, 1); cerr == nil && len(cols) > 0 {
					subtitle := fmt.Sprintf("共 %d 个合集/系列", len(cols))
					if moreCols {
						subtitle = fmt.Sprintf("%d+ 个合集/系列", len(cols))
					}
					out.Entries = append(out.Entries, source.BrowseEntry{
						Title:    "合集与系列",
						Subtitle: subtitle,
						Cover:    cols[0].Cover,
						Ref:      source.BrowseRef{Source: source.Bilibili, Kind: source.BrowseUserCollections, ID: id},
					})
				}
			}
		}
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

	case source.BrowseVideoParts:
		v, err := s.client.VideoInfo(ctx, id)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = v.Title
		out.Cover = v.Cover
		if v.Owner != "" {
			out.Description = fmt.Sprintf("%s · 共 %d 个分 P", v.Owner, len(v.Pages))
		} else {
			out.Description = fmt.Sprintf("共 %d 个分 P", len(v.Pages))
		}
		out.HasMore = false
		totalPages := len(v.Pages)
		bvid := strings.TrimSpace(v.BVID)
		if bvid == "" {
			bvid = id
		}
		for _, p := range v.Pages {
			title, album := formatPartTitle(v.Title, p.Part, p.Page, totalPages)
			t := source.Track{
				Source:     source.Bilibili,
				ExternalID: bvid,
				Page:       p.Page,
				CID:        p.CID,
				PartCount:  totalPages,
				Title:      title,
				Artist:     v.Owner,
				Album:      album,
				Cover:      v.Cover,
				Duration:   int(p.Duration),
			}
			subtitle := fmt.Sprintf("P%d", p.Page)
			if v.Owner != "" {
				subtitle = fmt.Sprintf("P%d · %s", p.Page, v.Owner)
			}
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    title,
				Subtitle: subtitle,
				Cover:    v.Cover,
				Track:    &t,
			})
		}
		return out, nil

	case source.BrowseSeason:
		mid, sid, ok := parseCompositeID(id)
		if !ok {
			return out, fmt.Errorf("bilibili: 合集 ID 无效")
		}
		cp, err := s.client.SeasonArchives(ctx, mid, sid, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = cp.Title
		if out.Title == "" {
			out.Title = fmt.Sprintf("合集 #%d", sid)
		}
		out.Description = cp.Description
		out.Cover = cp.Cover
		out.HasMore = cp.HasMore
		appendVideos(&out, cp.Videos)
		return out, nil

	case source.BrowseSeries:
		mid, sid, ok := parseCompositeID(id)
		if !ok {
			return out, fmt.Errorf("bilibili: 系列 ID 无效")
		}
		cp, err := s.client.SeriesArchives(ctx, mid, sid, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = cp.Title
		if out.Title == "" {
			out.Title = fmt.Sprintf("系列 #%d", sid)
		}
		out.Description = cp.Description
		out.Cover = cp.Cover
		out.HasMore = cp.HasMore
		appendVideos(&out, cp.Videos)
		return out, nil

	case source.BrowseFavorite:
		mediaID, err := strconv.ParseInt(id, 10, 64)
		if err != nil || mediaID <= 0 {
			return out, fmt.Errorf("bilibili: 收藏夹 ID 无效")
		}
		res, err := s.client.FavoritePageWithTotal(ctx, mediaID, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = strings.TrimSpace(res.Title)
		if out.Title == "" {
			out.Title = fmt.Sprintf("收藏夹 #%d", mediaID)
		}
		out.Cover = res.Cover
		if res.Total > 0 {
			out.Description = fmt.Sprintf("共 %d 个视频", res.Total)
		}
		out.HasMore = res.HasMore
		for _, f := range res.Items {
			t := source.Track{
				Source:     source.Bilibili,
				ExternalID: f.BVID,
				Page:       1,
				PartCount:  f.PartCount,
				Title:      f.Title,
				Artist:     f.Artist,
				Cover:      f.Cover,
				Duration:   f.Duration,
			}
			if out.Cover == "" && t.Cover != "" {
				out.Cover = t.Cover
			}
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    t.Title,
				Subtitle: t.Artist,
				Cover:    t.Cover,
				Track:    &t,
			})
		}
		return out, nil

	case source.BrowseWatchLater:
		videos, err := s.client.WatchLater(ctx)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = "稍后再看"
		out.Description = fmt.Sprintf("共 %d 个视频", len(videos))
		out.HasMore = false
		appendVideos(&out, videos)
		return out, nil

	case source.BrowseCollected:
		user := s.client.User()
		if !user.LoggedIn || user.Mid <= 0 {
			nav, err := s.client.Nav(ctx)
			if err != nil {
				return out, browseError(err)
			}
			if !nav.LoggedIn || nav.Mid <= 0 {
				return out, fmt.Errorf("bilibili: 需要登录后才能查看订阅收藏夹")
			}
			user = nav
		}
		folders, hasMore, err := s.client.CollectedFolders(ctx, user.Mid, out.Page)
		if err != nil {
			return out, browseError(err)
		}
		out.Title = "订阅的收藏夹与合集"
		out.Description = "B 站订阅的他人收藏夹与合集"
		out.HasMore = hasMore
		for _, cf := range folders {
			var entryRef source.BrowseRef
			var kindLabel string
			if cf.Type == 21 {
				if cf.Mid <= 0 || cf.ID <= 0 {
					continue
				}
				entryRef = source.BrowseRef{
					Source: source.Bilibili,
					Kind:   source.BrowseSeason,
					ID:     fmt.Sprintf("%d:%d", cf.Mid, cf.ID),
				}
				kindLabel = "合集"
			} else {
				if cf.ID <= 0 {
					continue
				}
				entryRef = source.BrowseRef{
					Source: source.Bilibili,
					Kind:   source.BrowseFavorite,
					ID:     strconv.FormatInt(cf.ID, 10),
				}
				kindLabel = "收藏夹"
			}
			subtitle := fmt.Sprintf("%s · %d 个视频", kindLabel, cf.MediaCount)
			if cf.UpperName != "" {
				subtitle = fmt.Sprintf("%s · %s", cf.UpperName, subtitle)
			}
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    cf.Title,
				Subtitle: subtitle,
				Cover:    cf.Cover,
				Ref:      entryRef,
			})
		}
		return out, nil

	case source.BrowseUserCollections:
		mid, err := strconv.ParseInt(id, 10, 64)
		if err != nil || mid <= 0 {
			return out, fmt.Errorf("bilibili: 用户 ID 无效")
		}
		cols, hasMore, err := s.client.SpaceCollections(ctx, mid, out.Page)
		if err != nil {
			return out, spaceError(err)
		}
		out.Title = "合集与系列"
		out.Description = "UP 主创建的合集与视频列表"
		out.HasMore = hasMore
		for _, col := range cols {
			kind := source.BrowseSeason
			kindLabel := "合集"
			if col.Kind == "series" {
				kind = source.BrowseSeries
				kindLabel = "系列"
			}
			colMid := col.Mid
			if colMid <= 0 {
				colMid = mid
			}
			out.Entries = append(out.Entries, source.BrowseEntry{
				Title:    col.Title,
				Subtitle: fmt.Sprintf("%s · %d 个视频", kindLabel, col.Total),
				Cover:    col.Cover,
				Ref: source.BrowseRef{
					Source: source.Bilibili,
					Kind:   kind,
					ID:     fmt.Sprintf("%d:%d", colMid, col.ID),
				},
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
			PartCount:  v.PartCount,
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
