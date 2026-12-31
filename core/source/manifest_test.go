package source_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/netease"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
	"github.com/sheyiyuan/zero-beat/core/source/local"
)

func TestBuiltinManifests(t *testing.T) {
	r := source.NewRegistry(bilibili.New(nil), &netease.Client{}, &local.Source{})
	all := r.Manifests()
	if len(all) != 3 || all[0].ID != source.Bilibili || all[1].ID != source.NetEase || all[2].ID != source.Local {
		t.Fatalf("manifest order: %+v", all)
	}
	b, n, l := all[0], all[1], all[2]
	if b.Brand.AccentHex != "#FB7299" || b.WebLogin == nil || !b.WebLogin.WideViewportOnMobile ||
		b.WebLogin.RequiredCookie != "SESSDATA" || b.WebLogin.MobileURL != "https://passport.bilibili.com/login" ||
		!b.SupportsMultiPart || !b.SupportsPlaylistManage || b.SupportsFM || !slices.Contains(b.URLHints, "b23.tv") ||
		b.CoverHeaders["Referer"] != "https://www.bilibili.com/" {
		t.Fatalf("bilibili: %+v", b)
	}
	if n.Brand.AccentHex != "#E60026" || n.WebLogin == nil || n.WebLogin.WideViewportOnMobile ||
		n.WebLogin.RequiredCookie != "MUSIC_U" || n.WebLogin.MobileURL != "https://music.163.com/m/login" ||
		!n.SupportsTypedSearch || !n.SupportsFM || !n.SupportsLike || !n.SupportsFMTrash || !n.SupportsPlaylistManage ||
		!n.SupportsOfficialLyrics || n.SupportsMultiPart || !slices.Contains(n.URLHints, "netease:") {
		t.Fatalf("netease: %+v", n)
	}
	if l.WebLogin != nil || l.Caps != 0 || l.LyricName != "本地歌词" || l.Brand.BadgeText != local.Mark {
		t.Fatalf("local: %+v", l)
	}
	data, err := json.Marshal(all)
	var decoded []source.SourceManifest
	if err != nil || json.Unmarshal(data, &decoded) != nil || !reflect.DeepEqual(decoded, all) {
		t.Fatalf("manifest round trip: %s (%v)", data, err)
	}
	b.CoverHeaders["Referer"] = "changed"
	b.WebLogin.AllowedCookies[0] = "changed"
	b.NonWritableRemotePrefixes[0] = "changed"
	if !reflect.DeepEqual(r.Manifest(source.Bilibili), decoded[0]) {
		t.Fatal("returned manifest aliases registry data")
	}
	for _, id := range []string{"daily", "browse:playlist:123", "season:1:2", "series:1:2", "watchlater"} {
		if !r.IsNonWritableRemoteID(source.Bilibili, id) {
			t.Errorf("writable: %s", id)
		}
	}
	if r.IsNonWritableRemoteID(source.NetEase, "season:1:2") || r.IsNonWritableRemoteID(source.Bilibili, "123") {
		t.Fatal("unexpected playlist restriction")
	}
}

func TestBuiltinTrackLinksAndKinds(t *testing.T) {
	r := source.NewRegistry(bilibili.New(nil), &netease.Client{}, &local.Source{})
	for _, tc := range []struct {
		ref           source.Ref
		seconds       int
		web, app, pkg string
		episode       bool
	}{
		{source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC", Page: 2}, 47, "https://www.bilibili.com/video/BV17x411w7KC?p=2&t=47", "bilibili://video/BV17x411w7KC?page=2&start_progress=47000", "tv.danmaku.bili", false},
		{source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC"}, -1, "https://www.bilibili.com/video/BV17x411w7KC", "bilibili://video/BV17x411w7KC", "tv.danmaku.bili", false},
		{source.Ref{Source: source.NetEase, ExternalID: "42"}, 47, "https://music.163.com/#/song?id=42", "orpheus://song/42", "com.netease.cloudmusic", false},
		{source.Ref{Source: source.NetEase, ExternalID: "program:42"}, 47, "https://music.163.com/#/program?id=42", "orpheus://program/42", "com.netease.cloudmusic", true},
	} {
		link, ok := r.OpenTrackLink(tc.ref, tc.seconds)
		if !ok || link.WebURL != tc.web || link.AppURL != tc.app || !slices.Contains(link.AndroidPackages, tc.pkg) || link.Label == "" {
			t.Errorf("link(%s): %+v, %v", tc.ref.Key(), link, ok)
		}
		if r.IsEpisode(tc.ref) != tc.episode || r.CanWriteTrack(tc.ref) == tc.episode ||
			r.SupportsFeedback(tc.ref) == tc.episode || r.SupportsRelated(tc.ref) == tc.episode {
			t.Errorf("unexpected policy for %s", tc.ref.Key())
		}
	}
	for _, ref := range []source.Ref{{Source: source.Local, ExternalID: "file"}, {Source: source.NetEase, ExternalID: "program:"}, {Source: source.Bilibili}, {Source: "missing", ExternalID: "1"}} {
		if _, ok := r.OpenTrackLink(ref, 0); ok {
			t.Errorf("unexpected link for %+v", ref)
		}
	}
}

func TestTrackExtraPreservesIdentity(t *testing.T) {
	track := source.Track{Source: "podcast", ExternalID: "feed:42", CID: 123, PartCount: 3, Kind: source.TrackKindEpisode, Extra: map[string]string{"feed": "x"}}
	ref := track.Ref()
	if ref.Key() != "podcast:feed:42:1" || track.Key() != ref.Key() || ref.CID != track.CID || ref.Extra == nil || (*ref.Extra)["feed"] != "x" {
		t.Fatalf("lost reference: %+v", ref)
	}
	data, err := json.Marshal(ref)
	var got source.Ref
	if err != nil || json.Unmarshal(data, &got) != nil || !reflect.DeepEqual(got, ref) {
		t.Fatalf("ref round trip: %s (%v)", data, err)
	}
}
