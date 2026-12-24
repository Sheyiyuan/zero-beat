package source

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// BrowseKind 区分主页、集合和发现页；集合引用不能作为歌曲引用播放。
type BrowseKind string

const (
	BrowseArtist          BrowseKind = "artist"
	BrowseUser            BrowseKind = "user"
	BrowseUserPrograms    BrowseKind = "user-programs"
	BrowseRadio           BrowseKind = "radio"
	BrowseRadios          BrowseKind = "radios"
	BrowsePlaylist        BrowseKind = "playlist"
	BrowseDaily           BrowseKind = "daily"
	BrowseRadar           BrowseKind = "radar"
	BrowseToplist         BrowseKind = "toplist"
	BrowseFM              BrowseKind = "fm"
	BrowseRadioSub        BrowseKind = "radio-sub"
	BrowseRadioRecommend  BrowseKind = "radio-recommend"
	BrowseRadioCategories BrowseKind = "radio-categories"
	BrowseRadioCategory   BrowseKind = "radio-category"
	BrowseRadioPrograms   BrowseKind = "radio-programs"
	BrowsePopular         BrowseKind = "popular"
	BrowseRanking         BrowseKind = "ranking"
	BrowseRegion          BrowseKind = "region"
	BrowseRegions         BrowseKind = "regions"
	BrowseVideoParts      BrowseKind = "video-parts"
	BrowseSeason          BrowseKind = "season"
	BrowseSeries          BrowseKind = "series"
	BrowseFavorite        BrowseKind = "favorite"
	BrowseWatchLater      BrowseKind = "watch-later"
	BrowseCollected       BrowseKind = "collected"
	BrowseUserCollections BrowseKind = "user-collections"
)

// AllBrowseKinds 按稳定顺序返回全部受支持的浏览页面类型。
func AllBrowseKinds() []BrowseKind {
	return []BrowseKind{
		BrowseArtist,
		BrowseUser,
		BrowseUserPrograms,
		BrowseRadio,
		BrowseRadios,
		BrowsePlaylist,
		BrowseDaily,
		BrowseRadar,
		BrowseToplist,
		BrowseFM,
		BrowseRadioSub,
		BrowseRadioRecommend,
		BrowseRadioCategories,
		BrowseRadioCategory,
		BrowseRadioPrograms,
		BrowsePopular,
		BrowseRanking,
		BrowseRegion,
		BrowseRegions,
		BrowseVideoParts,
		BrowseSeason,
		BrowseSeries,
		BrowseFavorite,
		BrowseWatchLater,
		BrowseCollected,
		BrowseUserCollections,
	}
}

type BrowseRef struct {
	Source ID
	Kind   BrowseKind
	ID     string
}

// String 返回规范化的文本引用（如 netease:daily 或 bilibili:ranking:3）。
func (r BrowseRef) String() string {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Sprintf("%s:%s", r.Source, r.Kind)
	}
	return fmt.Sprintf("%s:%s:%s", r.Source, r.Kind, r.ID)
}

// BrowseEntry 是可进入的页面，或可播放的曲目；两种引用互斥。
type BrowseEntry struct {
	Title, Subtitle, Cover string
	Ref                    BrowseRef
	Track                  *Track
}
type BrowsePage struct {
	Title, Description, Cover, Notice string
	Entries                           []BrowseEntry
	Page                              int
	HasMore                           bool
}

// Browser 是可选的只读内容浏览能力，GUI 与 TUI 共用。
type Browser interface {
	BrowseRoots() []BrowseEntry
	TrackProfiles(context.Context, Ref) ([]BrowseEntry, error)
	Browse(context.Context, BrowseRef, int) (BrowsePage, error)
}

// ValidateBrowseRef 统一校验 (Source, Kind, ID) 组合是否合法；core/daemon/tui/mobile 共用。
func ValidateBrowseRef(ref BrowseRef) error {
	id := strings.TrimSpace(ref.ID)
	switch ref.Source {
	case NetEase:
		switch ref.Kind {
		case BrowseRadios, BrowseDaily, BrowseRadar, BrowseToplist, BrowseFM,
			BrowseRadioSub, BrowseRadioRecommend, BrowseRadioCategories, BrowseRadioPrograms:
			if id != "" {
				return fmt.Errorf("netease:%s 不接受额外 ID", ref.Kind)
			}
			return nil
		case BrowseArtist, BrowseUser, BrowseUserPrograms, BrowseRadio, BrowsePlaylist, BrowseRadioCategory:
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 {
				return fmt.Errorf("netease:%s 需要正整数 ID", ref.Kind)
			}
			return nil
		default:
			return fmt.Errorf("网易云不支持页面类型 %q", ref.Kind)
		}
	case Bilibili:
		switch ref.Kind {
		case BrowsePopular, BrowseRegions, BrowseWatchLater, BrowseCollected:
			if id != "" {
				return fmt.Errorf("bilibili:%s 不接受额外 ID", ref.Kind)
			}
			return nil
		case BrowseRanking:
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n < 0 {
				return fmt.Errorf("bilibili:ranking 需要非负整数分区 ID")
			}
			return nil
		case BrowseUser, BrowseRegion, BrowseFavorite, BrowseUserCollections:
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 {
				return fmt.Errorf("bilibili:%s 需要正整数 ID", ref.Kind)
			}
			return nil
		case BrowseVideoParts:
			if !isValidBVID(id) {
				return fmt.Errorf("bilibili:video-parts 需要有效的 BV 号")
			}
			return nil
		case BrowseSeason, BrowseSeries:
			if !isCompositePositiveID(id) {
				return fmt.Errorf("bilibili:%s 需要 <mid>:<id> 格式的正整数 ID", ref.Kind)
			}
			return nil
		default:
			return fmt.Errorf("哔哩哔哩不支持页面类型 %q", ref.Kind)
		}
	default:
		return fmt.Errorf("不支持的来源 %q", ref.Source)
	}
}

func isValidBVID(id string) bool {
	if len(id) != 12 || !strings.HasPrefix(id, "BV") {
		return false
	}
	for i := 2; i < len(id); i++ {
		c := id[i]
		isDigit := c >= '0' && c <= '9'
		isUpper := c >= 'A' && c <= 'Z'
		isLower := c >= 'a' && c <= 'z'
		if !isDigit && !isUpper && !isLower {
			return false
		}
	}
	return true
}

func isCompositePositiveID(id string) bool {
	parts := strings.Split(id, ":")
	if len(parts) != 2 {
		return false
	}
	a, err1 := strconv.ParseInt(parts[0], 10, 64)
	b, err2 := strconv.ParseInt(parts[1], 10, 64)
	return err1 == nil && err2 == nil && a > 0 && b > 0
}

// CanImportBrowseRef 判断一个浏览页面是否可作为动态/远端歌单加入曲库。
func CanImportBrowseRef(ref BrowseRef) bool {
	if ValidateBrowseRef(ref) != nil {
		return false
	}
	switch ref.Kind {
	case BrowseDaily, BrowsePlaylist, BrowseRadio, BrowseUser, BrowseArtist,
		BrowseUserPrograms, BrowsePopular, BrowseRanking,
		BrowseVideoParts, BrowseSeason, BrowseSeries, BrowseFavorite, BrowseWatchLater:
		return true
	case BrowseRegion:
		// B 站音乐主区 (rid=3) 仅展示子分区目录，各子分区才包含曲目列表。
		return !(ref.Source == Bilibili && strings.TrimSpace(ref.ID) == "3")
	default:
		return false
	}
}

// ParseBrowseTarget 接受明确类型的引用或平台主页链接，不把歌手/电台 ID 当成歌曲。
func ParseBrowseTarget(input string) (BrowseRef, error) {
	raw := strings.TrimSpace(input)
	parts := strings.SplitN(raw, ":", 3)
	var ref BrowseRef
	if (len(parts) == 2 || len(parts) == 3) && (parts[0] == string(NetEase) || parts[0] == string(Bilibili)) {
		id := ""
		if len(parts) == 3 {
			id = parts[2]
		}
		ref = BrowseRef{Source: ID(parts[0]), Kind: BrowseKind(parts[1]), ID: id}
	} else if u, err := url.Parse(raw); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
		switch strings.ToLower(u.Hostname()) {
		case "space.bilibili.com":
			segs := strings.Split(strings.Trim(u.Path, "/"), "/")
			mid := ""
			if len(segs) > 0 {
				mid = strings.TrimSpace(segs[0])
			}
			switch {
			case len(segs) >= 3 && segs[1] == "channel" && segs[2] == "collectiondetail":
				if sid := strings.TrimSpace(u.Query().Get("sid")); mid != "" && sid != "" {
					ref = BrowseRef{Source: Bilibili, Kind: BrowseSeason, ID: mid + ":" + sid}
				}
			case len(segs) >= 3 && segs[1] == "channel" && segs[2] == "seriesdetail":
				if sid := strings.TrimSpace(u.Query().Get("sid")); mid != "" && sid != "" {
					ref = BrowseRef{Source: Bilibili, Kind: BrowseSeries, ID: mid + ":" + sid}
				}
			case len(segs) >= 3 && segs[1] == "lists":
				sid := strings.TrimSpace(segs[2])
				switch strings.ToLower(strings.TrimSpace(u.Query().Get("type"))) {
				case "season":
					ref = BrowseRef{Source: Bilibili, Kind: BrowseSeason, ID: mid + ":" + sid}
				case "series":
					ref = BrowseRef{Source: Bilibili, Kind: BrowseSeries, ID: mid + ":" + sid}
				}
			case len(segs) >= 2 && segs[1] == "favlist" && strings.TrimSpace(u.Query().Get("fid")) != "":
				ref = BrowseRef{Source: Bilibili, Kind: BrowseFavorite, ID: strings.TrimSpace(u.Query().Get("fid"))}
			default:
				ref = BrowseRef{Source: Bilibili, Kind: BrowseUser, ID: mid}
			}
		case "www.bilibili.com", "bilibili.com", "m.bilibili.com":
			trimmed := strings.Trim(u.Path, "/")
			switch {
			case strings.HasPrefix(trimmed, "v/popular/rank/music"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowseRanking, ID: "3"}
			case strings.HasPrefix(trimmed, "v/popular/rank"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowseRanking, ID: "0"}
			case strings.HasPrefix(trimmed, "v/popular"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowsePopular}
			case strings.HasPrefix(trimmed, "medialist/detail/ml"):
				fid := strings.SplitN(strings.TrimPrefix(trimmed, "medialist/detail/ml"), "/", 2)[0]
				ref = BrowseRef{Source: Bilibili, Kind: BrowseFavorite, ID: fid}
			case strings.HasPrefix(trimmed, "list/ml"):
				fid := strings.SplitN(strings.TrimPrefix(trimmed, "list/ml"), "/", 2)[0]
				ref = BrowseRef{Source: Bilibili, Kind: BrowseFavorite, ID: fid}
			case trimmed == "list/watchlater" || strings.HasPrefix(trimmed, "list/watchlater/"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowseWatchLater}
			}
		case "music.163.com", "y.music.163.com":
			if strings.HasPrefix(u.Fragment, "/") {
				var err error
				u, err = url.Parse(u.Fragment)
				if err != nil {
					return BrowseRef{}, fmt.Errorf("主页链接无效: %w", err)
				}
			}
			path := strings.Trim(u.Path, "/")
			kind := BrowseKind(path)
			switch path {
			case "djradio", "podcast", "voicelist":
				kind = BrowseRadio
			case "user/home":
				kind = BrowseUser
			case "discover/toplist":
				if u.Query().Get("id") != "" {
					kind = BrowsePlaylist
				} else {
					kind = BrowseToplist
				}
			}
			ref = BrowseRef{Source: NetEase, Kind: kind, ID: u.Query().Get("id")}
		}
	}
	if err := ValidateBrowseRef(ref); err != nil {
		return BrowseRef{}, fmt.Errorf("请输入主页/电台/栏目链接，或 netease:artist:6452、netease:radio:ID、netease:radar、bilibili:user:ID、bilibili:ranking:3")
	}
	return ref, nil
}
