package source

import "testing"

func TestParseBrowseTarget(t *testing.T) {
	cases := map[string]BrowseRef{
		"netease:artist:6452":                                             {NetEase, BrowseArtist, "6452"},
		"https://music.163.com/#/user/home?id=12":                         {NetEase, BrowseUser, "12"},
		"https://music.163.com/djradio?id=8":                              {NetEase, BrowseRadio, "8"},
		"https://music.163.com/#/podcast?id=99":                           {NetEase, BrowseRadio, "99"},
		"https://music.163.com/#/discover/toplist?id=197":                 {NetEase, BrowsePlaylist, "197"},
		"https://music.163.com/#/discover/toplist":                        {NetEase, BrowseToplist, ""},
		"netease:daily":                                                   {NetEase, BrowseDaily, ""},
		"netease:radar":                                                   {NetEase, BrowseRadar, ""},
		"netease:fm":                                                      {NetEase, BrowseFM, ""},
		"https://space.bilibili.com/122541/video":                         {Bilibili, BrowseUser, "122541"},
		"https://www.bilibili.com/v/popular/rank/music":                   {Bilibili, BrowseRanking, "3"},
		"https://www.bilibili.com/v/popular/all":                          {Bilibili, BrowsePopular, ""},
		"bilibili:ranking:0":                                              {Bilibili, BrowseRanking, "0"},
		"bilibili:region:31":                                              {Bilibili, BrowseRegion, "31"},
		"bilibili:video-parts:BV17x411w7KC":                               {Bilibili, BrowseVideoParts, "BV17x411w7KC"},
		"bilibili:season:123:456":                                         {Bilibili, BrowseSeason, "123:456"},
		"bilibili:series:123:789":                                         {Bilibili, BrowseSeries, "123:789"},
		"bilibili:favorite:987654":                                        {Bilibili, BrowseFavorite, "987654"},
		"bilibili:watch-later":                                            {Bilibili, BrowseWatchLater, ""},
		"bilibili:collected":                                              {Bilibili, BrowseCollected, ""},
		"bilibili:user-collections:12345":                                 {Bilibili, BrowseUserCollections, "12345"},
		"https://space.bilibili.com/123/channel/collectiondetail?sid=456": {Bilibili, BrowseSeason, "123:456"},
		"https://space.bilibili.com/123/lists/456?type=season":            {Bilibili, BrowseSeason, "123:456"},
		"https://space.bilibili.com/123/channel/seriesdetail?sid=789":     {Bilibili, BrowseSeries, "123:789"},
		"https://space.bilibili.com/123/lists/789?type=series":            {Bilibili, BrowseSeries, "123:789"},
		"https://space.bilibili.com/123/favlist?fid=987654":               {Bilibili, BrowseFavorite, "987654"},
		"https://www.bilibili.com/medialist/detail/ml987654":              {Bilibili, BrowseFavorite, "987654"},
		"https://www.bilibili.com/list/ml987654":                          {Bilibili, BrowseFavorite, "987654"},
		"https://www.bilibili.com/list/watchlater":                        {Bilibili, BrowseWatchLater, ""},
		"https://www.bilibili.com/list/watchlater/?bvid=BV17x411w7KC":     {Bilibili, BrowseWatchLater, ""},
	}
	for raw, want := range cases {
		got, err := ParseBrowseTarget(raw)
		if err != nil || got != want {
			t.Fatalf("%s: %+v %v", raw, got, err)
		}
	}
	for _, raw := range []string{
		"6452",
		"netease:user:-1",
		"netease:daily:1",
		"bilibili:artist:1",
		"bilibili:region:0",
		"bilibili:ranking:-1",
		"bilibili:video-parts:av170001",
		"bilibili:video-parts:BV123",
		"bilibili:season:123",
		"bilibili:season:123:0",
		"bilibili:series:0:456",
		"bilibili:favorite:0",
		"bilibili:user-collections:-5",
		"bilibili:watch-later:1",
		"bilibili:collected:1",
		"https://space.bilibili.com/123/lists/456?type=unknown",
		"https://music.163.com.evil/artist?id=1",
		"https://music.163.com/song?id=1",
	} {
		if _, err := ParseBrowseTarget(raw); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}

func TestCanImportBrowseRef(t *testing.T) {
	importable := []BrowseRef{
		{NetEase, BrowseDaily, ""},
		{NetEase, BrowsePlaylist, "3136952023"},
		{NetEase, BrowseRadio, "794580425"},
		{NetEase, BrowseArtist, "6452"},
		{NetEase, BrowseUser, "12"},
		{NetEase, BrowseUserPrograms, "12"},
		{Bilibili, BrowsePopular, ""},
		{Bilibili, BrowseRanking, "3"},
		{Bilibili, BrowseRanking, "0"},
		{Bilibili, BrowseRegion, "31"},
		{Bilibili, BrowseUser, "122541"},
		{Bilibili, BrowseVideoParts, "BV17x411w7KC"},
		{Bilibili, BrowseSeason, "123:456"},
		{Bilibili, BrowseSeries, "123:789"},
		{Bilibili, BrowseFavorite, "987654"},
		{Bilibili, BrowseWatchLater, ""},
	}
	for _, ref := range importable {
		if !CanImportBrowseRef(ref) {
			t.Fatalf("expected importable: %+v", ref)
		}
	}
	notImportable := []BrowseRef{
		{NetEase, BrowseRadios, ""},
		{NetEase, BrowseRadar, ""},
		{NetEase, BrowseToplist, ""},
		{NetEase, BrowseFM, ""},
		{NetEase, BrowseRadioCategories, ""},
		{Bilibili, BrowseRegions, ""},
		{Bilibili, BrowseCollected, ""},
		{Bilibili, BrowseUserCollections, "123"},
	}
	for _, ref := range notImportable {
		if CanImportBrowseRef(ref) {
			t.Fatalf("expected non-importable: %+v", ref)
		}
	}
}

func TestAllBrowseKindsIncludesNewBilibiliKinds(t *testing.T) {
	seen := make(map[BrowseKind]bool)
	for _, k := range AllBrowseKinds() {
		seen[k] = true
	}
	for _, want := range []BrowseKind{
		BrowseVideoParts,
		BrowseSeason,
		BrowseSeries,
		BrowseFavorite,
		BrowseWatchLater,
		BrowseCollected,
		BrowseUserCollections,
	} {
		if !seen[want] {
			t.Fatalf("AllBrowseKinds missing %q", want)
		}
	}
}
