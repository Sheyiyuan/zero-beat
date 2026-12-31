package source

import (
	"context"
	"fmt"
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

// SupportsMultiPart 同时要求音源声明分 P 能力并能读取分 P 页面。
func (r *Registry) SupportsMultiPart(id ID) bool {
	src := r.Get(id)
	_, ok := AsBrowser(src)
	return ok && src.Caps().Has(CapMultiPart)
}

// BrowseValidator 由音源定义页面引用的约束及哪些页面可作为歌单导入。
type BrowseValidator interface {
	ValidateBrowseRef(ref BrowseRef) error
	BrowseImporter
}

type BrowseImporter interface {
	CanImportBrowseRef(ref BrowseRef) bool
}

// BrowseTargetParser 返回 matched=false 时注册表会继续尝试下一个音源。
type BrowseTargetParser interface {
	ParseBrowseTarget(input string) (ref BrowseRef, matched bool, err error)
}

func (r *Registry) ValidateBrowseRef(ref BrowseRef) error {
	src := r.Get(ref.Source)
	if src == nil {
		return ValidateBrowseRef(ref)
	}
	if v, ok := AsBrowseValidator(src); ok {
		return v.ValidateBrowseRef(ref)
	}
	if _, ok := AsBrowser(src); !ok {
		// 每日推荐也可以只通过 DailyRecommender 提供。
		if _, daily := AsDailyRecommender(src); daily && ref.Kind == BrowseDaily && strings.TrimSpace(ref.ID) == "" {
			return nil
		}
		return fmt.Errorf("%s 不支持内容浏览", src.Name())
	}
	if strings.TrimSpace(string(ref.Kind)) == "" {
		return fmt.Errorf("缺少浏览页面类型")
	}
	return nil
}

func (r *Registry) CanImportBrowseRef(ref BrowseRef) bool {
	src := r.Get(ref.Source)
	if src == nil {
		return CanImportBrowseRef(ref)
	}
	if v, ok := AsBrowseImporter(src); ok {
		return v.CanImportBrowseRef(ref)
	}
	if r.ValidateBrowseRef(ref) != nil {
		return false
	}
	// 旧内置音源的替身没有声明规则，写入曲库时仍需保留原有约束。
	if v := legacyBrowseValidator(ref.Source); v != nil {
		return v.CanImportBrowseRef(ref)
	}
	return DefaultCanImportBrowseRef(ref)
}

// DefaultCanImportBrowseRef applies the default kind rules after validation.
func DefaultCanImportBrowseRef(ref BrowseRef) bool {
	switch ref.Kind {
	case BrowseDaily:
		return strings.TrimSpace(ref.ID) == ""
	case BrowsePlaylist:
		return strings.TrimSpace(ref.ID) != ""
	}
	return importableKind(ref.Kind)
}

func importableKind(kind BrowseKind) bool {
	switch kind {
	case BrowseDaily, BrowsePlaylist, BrowseRadio, BrowseUser, BrowseArtist,
		BrowseUserPrograms, BrowsePopular, BrowseRanking, BrowseRegion,
		BrowseVideoParts, BrowseSeason, BrowseSeries, BrowseFavorite, BrowseWatchLater:
		return true
	}
	return false
}

func explicitBrowseRef(raw string) (BrowseRef, bool) {
	id, rest, ok := strings.Cut(raw, ":")
	if !ok {
		return BrowseRef{}, false
	}
	kind, externalID, _ := strings.Cut(rest, ":")
	return BrowseRef{Source: ID(id), Kind: BrowseKind(kind), ID: externalID}, true
}

// ParseBrowseTarget 优先识别已注册音源的显式引用，保留 ID 内的冒号。
func (r *Registry) ParseBrowseTarget(input string) (BrowseRef, error) {
	raw := strings.TrimSpace(input)
	if ref, ok := explicitBrowseRef(raw); ok && r.Get(ref.Source) != nil {
		return r.checkedBrowseRef(ref)
	}
	for _, src := range r.All() {
		p, ok := AsBrowseTargetParser(src)
		if !ok {
			continue
		}
		ref, matched, err := p.ParseBrowseTarget(raw)
		if !matched {
			continue
		}
		if err != nil {
			return BrowseRef{}, err
		}
		if ref.Source != src.ID() {
			return BrowseRef{}, fmt.Errorf("浏览引用与音源不匹配")
		}
		return r.checkedBrowseRef(ref)
	}
	ref, err := ParseBrowseTarget(raw)
	if err != nil {
		return BrowseRef{}, err
	}
	return r.checkedBrowseRef(ref)
}

func (r *Registry) checkedBrowseRef(ref BrowseRef) (BrowseRef, error) {
	if err := r.ValidateBrowseRef(ref); err != nil {
		return BrowseRef{}, err
	}
	return ref, nil
}

// PluginPlaylistID separates the restricted plugin ID from an opaque remote ID.
func PluginPlaylistID(id ID, remoteID string) string {
	return "plugin:" + string(id) + ":" + remoteID
}
