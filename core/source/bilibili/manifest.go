package bilibili

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func (s *Source) Manifest() source.SourceManifest {
	const loginURL = "https://passport.bilibili.com/login"
	const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
	m := source.DefaultManifest(s)
	m.Brand = source.BrandMeta{AccentHex: "#FB7299", BadgeText: s.Mark(), IconKey: string(s.ID())}
	m.WebLogin = &source.WebLoginPolicy{
		MobileURL: loginURL, WideURL: loginURL,
		MobileUserAgent: userAgent, WideUserAgent: userAgent,
		WideViewportOnMobile: true,
		CookieURLs:           []string{"https://bilibili.com", "https://passport.bilibili.com", "https://www.bilibili.com", "https://m.bilibili.com"},
		AllowedDomains:       []string{"bilibili.com"},
		AllowedCookies:       []string{"SESSDATA", "bili_jct", "DedeUserID", "DedeUserID__ckMd5", "sid", "buvid3", "buvid4", "b_nut"},
		RequiredCookie:       "SESSDATA",
	}
	m.CoverHeaders = s.CoverHeaders()
	m.NonWritableRemotePrefixes = []string{"season:", "series:", "watchlater"}
	m.URLHints = []string{"bilibili.com", "b23.tv", "bilibili:"}
	return m
}

func (*Source) TrackKind(source.Ref) source.TrackKind { return source.TrackKindMusic }

func (s *Source) OpenTrackLink(ref source.Ref, positionSec int) (source.ExternalLink, bool) {
	id := strings.TrimSpace(ref.ExternalID)
	if ref.Source != s.ID() || id == "" || id == "." || id == ".." || strings.ContainsAny(id, "/\\") {
		return source.ExternalLink{}, false
	}
	web, app := url.Values{}, url.Values{}
	if ref.Page > 1 {
		web.Set("p", strconv.Itoa(ref.Page))
		app.Set("page", strconv.Itoa(ref.Page))
	}
	if positionSec > 0 {
		web.Set("t", strconv.Itoa(positionSec))
		app.Set("start_progress", strconv.Itoa(positionSec)+"000")
	}
	webURL := url.URL{Scheme: "https", Host: "www.bilibili.com", Path: "/video/" + id, RawQuery: web.Encode()}
	appURL := url.URL{Scheme: "bilibili", Host: "video", Path: "/" + id, RawQuery: app.Encode()}
	return source.ExternalLink{
		WebURL: webURL.String(), AppURL: appURL.String(), Label: s.Name(),
		AndroidPackages: []string{"tv.danmaku.bili", "com.bilibili.app.in", "com.bilibili.app.blue", "tv.danmaku.bilibilihd"},
	}, true
}
