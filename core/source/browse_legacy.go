package source

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// 两个内置适配器嵌入各自的无状态规则。无注册表的旧入口也能复用同一份规则，
// 无需初始化客户端或让 source 依赖具体的网络实现。
type NetEaseBrowseRules struct{}
type BilibiliBrowseRules struct{}

func (NetEaseBrowseRules) ValidateBrowseRef(ref BrowseRef) error {
	if ref.Source != NetEase {
		return fmt.Errorf("netease: 页面来源错误")
	}
	id := strings.TrimSpace(ref.ID)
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
}

func (BilibiliBrowseRules) ValidateBrowseRef(ref BrowseRef) error {
	if ref.Source != Bilibili {
		return fmt.Errorf("bilibili: 不支持的来源")
	}
	id := strings.TrimSpace(ref.ID)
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

func (rules NetEaseBrowseRules) CanImportBrowseRef(ref BrowseRef) bool {
	return rules.ValidateBrowseRef(ref) == nil && importableKind(ref.Kind)
}

func (rules BilibiliBrowseRules) CanImportBrowseRef(ref BrowseRef) bool {
	// 音乐主区仅展示子分区目录。
	if ref.Kind == BrowseRegion && strings.TrimSpace(ref.ID) == "3" {
		return false
	}
	return rules.ValidateBrowseRef(ref) == nil && importableKind(ref.Kind)
}

func (rules BilibiliBrowseRules) ParseBrowseTarget(input string) (BrowseRef, bool, error) {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return BrowseRef{}, false, nil
	}
	var ref BrowseRef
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
	}
	if ref.Source == "" {
		return BrowseRef{}, false, nil
	}
	return ref, true, rules.ValidateBrowseRef(ref)
}

func (rules NetEaseBrowseRules) ParseBrowseTarget(input string) (BrowseRef, bool, error) {
	u, err := url.Parse(strings.TrimSpace(input))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return BrowseRef{}, false, nil
	}
	host := strings.ToLower(u.Hostname())
	if host != "music.163.com" && host != "y.music.163.com" {
		return BrowseRef{}, false, nil
	}
	if strings.HasPrefix(u.Fragment, "/") {
		var err error
		u, err = url.Parse(u.Fragment)
		if err != nil {
			return BrowseRef{}, true, fmt.Errorf("主页链接无效: %w", err)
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

	ref := BrowseRef{Source: NetEase, Kind: kind, ID: u.Query().Get("id")}
	return ref, true, rules.ValidateBrowseRef(ref)
}

func legacyBrowseValidator(id ID) BrowseValidator {
	switch id {
	case Bilibili:
		return BilibiliBrowseRules{}
	case NetEase:
		return NetEaseBrowseRules{}
	}
	return nil
}

// ValidateBrowseRef 保留无注册表的旧客户端入口。
func ValidateBrowseRef(ref BrowseRef) error {
	if v := legacyBrowseValidator(ref.Source); v != nil {
		return v.ValidateBrowseRef(ref)
	}
	return fmt.Errorf("不支持的来源 %q", ref.Source)
}

func CanImportBrowseRef(ref BrowseRef) bool {
	v := legacyBrowseValidator(ref.Source)
	return v != nil && v.CanImportBrowseRef(ref)
}

func ParseBrowseTarget(input string) (BrowseRef, error) {
	raw := strings.TrimSpace(input)
	if ref, ok := explicitBrowseRef(raw); ok && ValidateBrowseRef(ref) == nil {
		return ref, nil
	}
	for _, parser := range []BrowseTargetParser{BilibiliBrowseRules{}, NetEaseBrowseRules{}} {
		if ref, ok, err := parser.ParseBrowseTarget(raw); ok && err == nil {
			return ref, nil
		}
	}
	return BrowseRef{}, fmt.Errorf("请输入主页/电台/栏目链接，或 netease:artist:6452、netease:radio:ID、netease:radar、bilibili:user:ID、bilibili:ranking:3")
}
