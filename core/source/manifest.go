package source

import (
	"maps"
	"slices"
	"strings"
)

// FeatureChecker 让动态音源按实际导出的方法声明可选接口。未实现它的音源沿用 Go 接口判断。
type FeatureChecker interface {
	SupportsFeature(feature string) bool
}

const (
	FeatureBrowser              = "browser"
	FeatureBrowseValidator      = "browse_validator"
	FeatureBrowseImporter       = "browse_importer"
	FeatureBrowseTargetParser   = "browse_target_parser"
	FeatureCommentReader        = "comment_reader"
	FeatureCommentReplyReader   = "comment_reply_reader"
	FeatureRelatedRecommender   = "related_recommender"
	FeatureTypedSearcher        = "typed_searcher"
	FeatureFMProvider           = "fm_provider"
	FeatureTrackLiker           = "track_liker"
	FeatureLikedTracksReader    = "liked_tracks_reader"
	FeatureFMTrasher            = "fm_trasher"
	FeatureDailyRecommender     = "daily_recommender"
	FeaturePlaylistWriter       = "playlist_writer"
	FeaturePlaylistRemover      = "playlist_remover"
	FeatureCloudPlaylistManager = "cloud_playlist_manager"
	FeaturePagedPlaylistReader  = "paged_playlist_reader"
	FeatureCoverHeadersProvider = "cover_headers_provider"
	FeatureTargetParser         = "target_parser"
	FeatureTrackReader          = "track_reader"
	FeatureLinkOpener           = "link_opener"
	FeatureSessionRefresher     = "session_refresher"
	FeatureTrackClassifier      = "track_classifier"
	FeatureTrackCapabilities    = "track_capabilities"
)

// TrackKind 区分普通曲目与单集。零值表示音源未声明类型，不影响稳定 ID。
type TrackKind string

const (
	TrackKindDefault TrackKind = ""
	TrackKindMusic   TrackKind = "track"
	TrackKindEpisode TrackKind = "episode"
)

// TrackClassifier 也适用于从旧曲库恢复的引用，无需请求曲目详情。
type TrackClassifier interface {
	TrackKind(ref Ref) TrackKind
}

// TrackCapabilities 允许音源覆盖单集默认的操作限制。音源级接口仍由调用方检查。
type TrackCapabilities interface {
	SupportsPlaylistWrite(ref Ref) bool
	SupportsFeedback(ref Ref) bool
	SupportsRelated(ref Ref) bool
}

type BrandMeta struct {
	AccentHex string `json:"accent_hex,omitempty"`
	BadgeText string `json:"badge_text,omitempty"`
	IconKey   string `json:"icon_key,omitempty"`
	IconSVG   string `json:"icon_svg,omitempty"`
}

// WebLoginPolicy 只描述登录页面和允许的 cookie 名称，不含账号或会话值。
type WebLoginPolicy struct {
	MobileURL            string   `json:"mobile_url"`
	WideURL              string   `json:"wide_url"`
	MobileUserAgent      string   `json:"mobile_user_agent"`
	WideUserAgent        string   `json:"wide_user_agent"`
	WideViewportOnMobile bool     `json:"wide_viewport_on_mobile"`
	CookieURLs           []string `json:"cookie_urls"`
	AllowedDomains       []string `json:"allowed_domains"`
	AllowedCookies       []string `json:"allowed_cookies"`
	RequiredCookie       string   `json:"required_cookie"`
}

type ExternalLink struct {
	WebURL          string   `json:"web_url"`
	AppURL          string   `json:"app_url,omitempty"`
	AndroidPackages []string `json:"android_packages,omitempty"`
	Label           string   `json:"label,omitempty"`
}

type LinkOpener interface {
	OpenTrackLink(ref Ref, positionSec int) (ExternalLink, bool)
}

// SourceManifest 是可以公开给各端的静态音源信息。
type SourceManifest struct {
	ID                        ID                `json:"id"`
	Name                      string            `json:"name"`
	Mark                      string            `json:"mark"`
	Aliases                   []string          `json:"aliases,omitempty"`
	Caps                      Capability        `json:"caps"`
	CapNames                  []string          `json:"cap_names"`
	LoginAppName              string            `json:"login_app_name,omitempty"`
	LyricName                 string            `json:"lyric_name,omitempty"`
	Brand                     BrandMeta         `json:"brand"`
	WebLogin                  *WebLoginPolicy   `json:"web_login,omitempty"`
	SupportsTypedSearch       bool              `json:"supports_typed_search"`
	SupportsFM                bool              `json:"supports_fm"`
	SupportsLike              bool              `json:"supports_like"`
	SupportsFMTrash           bool              `json:"supports_fm_trash"`
	SupportsPlaylistManage    bool              `json:"supports_playlist_manage"`
	SupportsMultiPart         bool              `json:"supports_multi_part"`
	SupportsOfficialLyrics    bool              `json:"supports_official_lyrics"`
	CoverHeaders              map[string]string `json:"cover_headers,omitempty"`
	NonWritableRemotePrefixes []string          `json:"non_writable_remote_prefixes,omitempty"`
	URLHints                  []string          `json:"url_hints,omitempty"`
}

type ManifestProvider interface {
	Manifest() SourceManifest
}

// Names 使用现有 RPC 的稳定名称和顺序。
func (caps Capability) Names() []string {
	known := []struct {
		bit  Capability
		name string
	}{
		{CapSearch, "search"},
		{CapMultiPart, "multi_part"},
		{CapRemotePlaylists, "remote_playlists"},
		{CapOfficialLyrics, "official_lyrics"},
		{CapQualitySelect, "quality_select"},
		{CapLossless, "lossless"},
		{CapDailyRecommendations, "daily_recommendations"},
		{CapPlaylistWrite, "playlist_write"},
		{CapAccount, "account"},
		{CapComments, "comments"},
		{CapRelated, "related"},
		{CapBrowse, "browse"},
	}
	names := make([]string, 0, len(known))
	for _, item := range known {
		if caps.Has(item.bit) {
			names = append(names, item.name)
		}
	}
	return names
}

// DefaultManifest 从音源已有能力构造清单，供旧音源和自定义清单的适配器共用。
func DefaultManifest(src Source) SourceManifest {
	return SourceManifest{}.withDefaults(src)
}

func (m SourceManifest) withDefaults(src Source) SourceManifest {
	m.ID, m.Name, m.Mark = src.ID(), src.Name(), src.Mark()
	m.Caps = src.Caps()
	if m.CapNames == nil {
		m.CapNames = m.Caps.Names()
	}
	if m.LoginAppName == "" {
		m.LoginAppName = loginAppName(src)
	}
	if m.LyricName == "" {
		m.LyricName = lyricName(src)
	}
	if a, ok := src.(Aliased); ok && m.Aliases == nil {
		m.Aliases = a.Aliases()
	}
	// CoverHeadersProvider 的动态请求头可能含会话信息，只有显式声明的静态请求头才可公开。
	_, typed := AsTypedSearcher(src)
	_, fm := AsFMProvider(src)
	_, like := AsTrackLiker(src)
	_, trash := AsFMTrasher(src)
	_, manage := AsCloudPlaylistManager(src)
	m.SupportsTypedSearch = m.SupportsTypedSearch || typed
	m.SupportsFM = m.SupportsFM || fm
	m.SupportsLike = m.SupportsLike || like
	m.SupportsFMTrash = m.SupportsFMTrash || trash
	m.SupportsPlaylistManage = m.SupportsPlaylistManage || manage
	m.SupportsMultiPart = m.Caps.Has(CapMultiPart)
	m.SupportsOfficialLyrics = m.Caps.Has(CapOfficialLyrics)
	return m
}

// 注册时固定公开元数据，避免每次检查写权限都重新构造登录策略等信息。
func manifestFor(src Source) SourceManifest {
	var m SourceManifest
	if p, ok := src.(ManifestProvider); ok {
		m = p.Manifest()
	} else {
		m.NonWritableRemotePrefixes = legacyNonWritablePrefixes(src.ID())
	}
	return m.withDefaults(src).clone()
}

func (m SourceManifest) clone() SourceManifest {
	m.Aliases = slices.Clone(m.Aliases)
	m.CapNames = slices.Clone(m.CapNames)
	m.CoverHeaders = maps.Clone(m.CoverHeaders)
	m.NonWritableRemotePrefixes = slices.Clone(m.NonWritableRemotePrefixes)
	m.URLHints = slices.Clone(m.URLHints)
	if m.WebLogin != nil {
		w := *m.WebLogin
		w.CookieURLs = slices.Clone(w.CookieURLs)
		w.AllowedDomains = slices.Clone(w.AllowedDomains)
		w.AllowedCookies = slices.Clone(w.AllowedCookies)
		m.WebLogin = &w
	}
	return m
}

func (r *Registry) Manifest(id ID) SourceManifest {
	if r == nil {
		return SourceManifest{}
	}
	return r.metadata(id).clone()
}

func (r *Registry) Manifests() []SourceManifest {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SourceManifest, 0, len(r.order))
	for _, id := range r.order {
		out = append(out, r.manifests[id].clone())
	}
	return out
}

func (r *Registry) OpenTrackLink(ref Ref, positionSec int) (ExternalLink, bool) {
	opener, ok := AsLinkOpener(r.Get(ref.Source))
	if !ok || strings.TrimSpace(ref.ExternalID) == "" {
		return ExternalLink{}, false
	}
	return opener.OpenTrackLink(ref, max(0, positionSec))
}

func (r *Registry) TrackKind(ref Ref) TrackKind {
	if classifier, ok := AsTrackClassifier(r.Get(ref.Source)); ok {
		return classifier.TrackKind(ref)
	}
	return legacyTrackKind(ref)
}

func (r *Registry) IsEpisode(ref Ref) bool {
	return r.TrackKind(ref) == TrackKindEpisode
}

// CanWriteTrack 判断曲目本身是否可写入或移出，添加和移除分别检查对应音源接口。
func (r *Registry) CanWriteTrack(ref Ref) bool {
	src := r.Get(ref.Source)
	if src == nil || strings.TrimSpace(ref.ExternalID) == "" {
		return false
	}
	if c, ok := AsTrackCapabilities(src); ok {
		return c.SupportsPlaylistWrite(ref)
	}
	return !r.IsEpisode(ref)
}

func (r *Registry) SupportsFeedback(ref Ref) bool {
	if c, ok := AsTrackCapabilities(r.Get(ref.Source)); ok {
		return c.SupportsFeedback(ref)
	}
	return !r.IsEpisode(ref)
}

func (r *Registry) SupportsRelated(ref Ref) bool {
	if c, ok := AsTrackCapabilities(r.Get(ref.Source)); ok {
		return c.SupportsRelated(ref)
	}
	return !r.IsEpisode(ref)
}

// IsNonWritableRemoteID 先排除播放器生成的动态歌单，再应用该音源的限制。
func (r *Registry) IsNonWritableRemoteID(id ID, remoteID string) bool {
	remoteID = strings.TrimSpace(remoteID)
	if remoteID == "daily" || strings.HasPrefix(remoteID, "browse:") {
		return true
	}
	if r == nil {
		return false
	}
	for _, prefix := range r.metadata(id).NonWritableRemotePrefixes {
		if prefix != "" && strings.HasPrefix(remoteID, prefix) {
			return true
		}
	}
	return false
}

// CoverHeaders 优先使用音源按需提供的请求头，其次使用清单中的静态请求头。
func (r *Registry) CoverHeaders(id ID, rawURL string) map[string]string {
	src := r.Get(id)
	if p, ok := AsCoverHeadersProvider(src); ok {
		if headers := p.CoverHeaders(); len(headers) > 0 {
			return headers
		}
	}
	if headers := r.metadata(id).CoverHeaders; len(headers) != 0 {
		return maps.Clone(headers)
	}
	return legacyCoverHeaders(rawURL)
}
