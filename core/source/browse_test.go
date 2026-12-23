package source

import "testing"

func TestParseBrowseTarget(t *testing.T) {
	cases := map[string]BrowseRef{
		"netease:artist:6452":                             {NetEase, BrowseArtist, "6452"},
		"https://music.163.com/#/user/home?id=12":         {NetEase, BrowseUser, "12"},
		"https://music.163.com/djradio?id=8":              {NetEase, BrowseRadio, "8"},
		"https://music.163.com/#/podcast?id=99":           {NetEase, BrowseRadio, "99"},
		"https://music.163.com/#/discover/toplist?id=197": {NetEase, BrowsePlaylist, "197"},
		"https://music.163.com/#/discover/toplist":        {NetEase, BrowseToplist, ""},
		"netease:daily":                                   {NetEase, BrowseDaily, ""},
		"netease:radar":                                   {NetEase, BrowseRadar, ""},
		"netease:fm":                                      {NetEase, BrowseFM, ""},
		"https://space.bilibili.com/122541/video":         {Bilibili, BrowseUser, "122541"},
		"https://www.bilibili.com/v/popular/rank/music":   {Bilibili, BrowseRanking, "3"},
		"https://www.bilibili.com/v/popular/all":          {Bilibili, BrowsePopular, ""},
		"bilibili:ranking:0":                              {Bilibili, BrowseRanking, "0"},
		"bilibili:region:31":                              {Bilibili, BrowseRegion, "31"},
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
	}
	for _, ref := range notImportable {
		if CanImportBrowseRef(ref) {
			t.Fatalf("expected non-importable: %+v", ref)
		}
	}
}
