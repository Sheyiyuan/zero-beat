package netease

import (
	"strings"

	"github.com/sheyiyuan/zero-beat/core/source"
)

var _ source.TrackReader = (*Client)(nil)

func (c *Client) Manifest() source.SourceManifest {
	m := source.DefaultManifest(c)
	m.Brand = source.BrandMeta{AccentHex: "#E60026", BadgeText: c.Mark(), IconKey: string(c.ID())}
	m.WebLogin = &source.WebLoginPolicy{
		MobileURL:       musicHost + "/m/login",
		WideURL:         musicHost + "/",
		MobileUserAgent: "Mozilla/5.0 (Linux; Android 10; Mobile) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Mobile Safari/537.36",
		WideUserAgent:   "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36",
		CookieURLs:      []string{musicHost, "https://y.music.163.com", "https://interface.music.163.com", "https://interface3.music.163.com"},
		AllowedDomains:  []string{"163.com", "126.net", "126.com"},
		AllowedCookies:  []string{"MUSIC_U", "MUSIC_A", "__csrf", "NMTID", "__remember_me", "os", "appver", "sDeviceId", "WNMCID", "WEVNSM"},
		RequiredCookie:  "MUSIC_U",
	}
	m.URLHints = []string{"music.163.com", "y.music.163.com", "netease:"}
	return m
}

func (*Client) TrackKind(ref source.Ref) source.TrackKind {
	if strings.HasPrefix(strings.TrimSpace(ref.ExternalID), programPrefix) {
		return source.TrackKindEpisode
	}
	return source.TrackKindMusic
}

func (c *Client) OpenTrackLink(ref source.Ref, _ int) (source.ExternalLink, bool) {
	kind := "song"
	id := strings.TrimSpace(ref.ExternalID)
	if programID, ok := strings.CutPrefix(id, programPrefix); ok {
		kind, id = "program", strings.TrimSpace(programID)
	}
	if ref.Source != c.ID() || validateContentID(id) != nil {
		return source.ExternalLink{}, false
	}
	return source.ExternalLink{
		WebURL:          musicHost + "/#/" + kind + "?id=" + id,
		AppURL:          "orpheus://" + kind + "/" + id,
		AndroidPackages: []string{"com.netease.cloudmusic", "com.netease.cloudmusic.lite"},
		Label:           c.Name(),
	}, true
}
