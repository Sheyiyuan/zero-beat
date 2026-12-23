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
		case BrowsePopular, BrowseRegions:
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
		case BrowseUser, BrowseRegion:
			n, err := strconv.ParseInt(id, 10, 64)
			if err != nil || n <= 0 {
				return fmt.Errorf("bilibili:%s 需要正整数 ID", ref.Kind)
			}
			return nil
		default:
			return fmt.Errorf("哔哩哔哩不支持页面类型 %q", ref.Kind)
		}
	default:
		return fmt.Errorf("不支持的来源 %q", ref.Source)
	}
}

// CanImportBrowseRef 判断一个浏览页面是否可作为动态/远端歌单加入曲库。
func CanImportBrowseRef(ref BrowseRef) bool {
	if ValidateBrowseRef(ref) != nil {
		return false
	}
	switch ref.Kind {
	case BrowseDaily, BrowsePlaylist, BrowseRadio, BrowseUser, BrowseArtist,
		BrowseUserPrograms, BrowsePopular, BrowseRanking:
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
	parts := strings.Split(raw, ":")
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
			ref = BrowseRef{Source: Bilibili, Kind: BrowseUser, ID: strings.Split(strings.Trim(u.Path, "/"), "/")[0]}
		case "www.bilibili.com", "bilibili.com", "m.bilibili.com":
			trimmed := strings.Trim(u.Path, "/")
			switch {
			case strings.HasPrefix(trimmed, "v/popular/rank/music"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowseRanking, ID: "3"}
			case strings.HasPrefix(trimmed, "v/popular/rank"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowseRanking, ID: "0"}
			case strings.HasPrefix(trimmed, "v/popular"):
				ref = BrowseRef{Source: Bilibili, Kind: BrowsePopular}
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
