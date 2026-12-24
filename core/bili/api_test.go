package bili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func sampleDash() dashData {
	var d dashData
	d.Duration = 213
	d.Audio = []dashAudio{
		{ID: 30216, BaseURL: "https://cdn/64.m4s", Bandwidth: 43962, Codecs: "mp4a.40.5", MimeType: "audio/mp4"},
		{ID: 30232, BaseURL: "https://cdn/132.m4s", Bandwidth: 102931, Codecs: "mp4a.40.2", MimeType: "audio/mp4"},
		{ID: 30280, BaseURL: "https://cdn/192.m4s", Bandwidth: 203786, Codecs: "mp4a.40.2", MimeType: "audio/mp4"},
	}
	return d
}

func TestPickAudioPrefersHighestAACLC(t *testing.T) {
	track, err := pickAudio(sampleDash(), QualityAuto)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if track.ID != 30280 {
		t.Fatalf("应选 192k 的 30280，实际 %d", track.ID)
	}
	if track.Quality != "192k" {
		t.Fatalf("档位标签应为 192k，实际 %q", track.Quality)
	}
}

func TestPickAudioPrefersFLACWhenAvailable(t *testing.T) {
	d := sampleDash()
	d.Flac = &struct {
		Display bool       `json:"display"`
		Audio   *dashAudio `json:"audio"`
	}{Display: true, Audio: &dashAudio{ID: 32000, BaseURL: "https://cdn/hires.flac", Bandwidth: 1400000, Codecs: "fLaC"}}
	track, err := pickAudio(d, QualityAuto)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if track.Quality != "FLAC" || track.URL != "https://cdn/hires.flac" {
		t.Fatalf("应优先 FLAC，实际 %+v", track)
	}
}

func TestPickAudioFallsBackToHEAAC(t *testing.T) {
	d := dashData{Audio: []dashAudio{
		{ID: 30216, BaseURL: "https://cdn/64.m4s", Bandwidth: 43962, Codecs: "mp4a.40.5"},
	}}
	track, err := pickAudio(d, QualityAuto)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if track.ID != 30216 || track.Quality != "64k HE-AAC" {
		t.Fatalf("应回退到 HE-AAC，实际 %+v", track)
	}
}

func TestPickAudioErrorsWithoutTracks(t *testing.T) {
	if _, err := pickAudio(dashData{}, QualityAuto); err == nil {
		t.Fatal("没有音轨时应报错")
	}
}

func TestParseBVID(t *testing.T) {
	cases := map[string]string{
		"BV1GJ411x7h7": "BV1GJ411x7h7",
		"https://www.bilibili.com/video/BV1GJ411x7h7":      "BV1GJ411x7h7",
		"https://www.bilibili.com/video/BV1GJ411x7h7/?p=2": "BV1GJ411x7h7",
		"  BV1GJ411x7h7  ": "BV1GJ411x7h7",
		"av170001":         "BV17x411w7KC",
		"AV2":              "BV1xx411c7mD",
		"  av455017605  ":  "BV1Q541167Qg",
		"https://www.bilibili.com/video/av170001":      "BV17x411w7KC",
		"https://www.bilibili.com/video/av170001/?p=2": "BV17x411w7KC",
		"https://m.bilibili.com/video/AV2":             "BV1xx411c7mD",
	}
	for input, want := range cases {
		got, err := ParseBVID(input)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", input, err)
		}
		if got != want {
			t.Fatalf("%q -> %q，期望 %q", input, got, want)
		}
	}
	for _, bad := range []string{
		"https://example.com/nothing",
		"av0",
		"av-1",
		"avabc",
		"",
		"bilibili:video-parts:BV1GJ411x7h7",
		"bilibili:season:123:456",
		"netease:playlist:12345",
	} {
		if _, err := ParseBVID(bad); err == nil {
			t.Fatalf("非法输入 %q 应报错", bad)
		}
	}
}

func TestVideoInfoParsesPartCountAndUGCSeason(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/web-interface/view" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"aid":170001,"bvid":"BV17x411w7KC","videos":2,"title":"现场全集","pic":"//i0.hdslb.com/v.jpg","duration":500,
			"owner":{"mid":42,"name":"乐队"},
			"pages":[
				{"cid":1001,"page":1,"part":"开场曲","duration":200},
				{"cid":1002,"page":2,"part":"安可曲","duration":300}
			],
			"ugc_season":{
				"id":888,"title":"巡演合集","cover":"//i0.hdslb.com/season.jpg","intro":"巡演记录","mid":42,"ep_count":5,
				"sections":[{
					"id":999,"title":"正片",
					"episodes":[{
						"aid":170001,"bvid":"BV17x411w7KC","cid":1001,"title":"上海站",
						"arc":{"pic":"http://i0.hdslb.com/ep1.jpg","duration":200},
						"page":{"cid":1001,"page":1,"duration":200}
					}]
				}]
			}
		}}`))
	})

	v, err := c.VideoInfo(context.Background(), "BV17x411w7KC")
	if err != nil {
		t.Fatalf("VideoInfo failed: %v", err)
	}
	if v.PartCount != 2 || len(v.Pages) != 2 {
		t.Fatalf("PartCount=%d pages=%d, want 2", v.PartCount, len(v.Pages))
	}
	if v.Season == nil || v.Season.SeasonID != 888 || v.Season.Title != "巡演合集" || v.Season.Cover != "https://i0.hdslb.com/season.jpg" || v.Season.EpCount != 5 || len(v.Season.Sections) != 1 || len(v.Season.Sections[0].Episodes) != 1 {
		t.Fatalf("unexpected season: %+v", v.Season)
	}
	ep := v.Season.Sections[0].Episodes[0]
	if ep.BVID != "BV17x411w7KC" || ep.CID != 1001 || ep.Page != 1 || ep.Duration != 200 || ep.Cover != "https://i0.hdslb.com/ep1.jpg" {
		t.Fatalf("unexpected episode: %+v", ep)
	}
}

func TestWBISignedQueryRespectsCanceledContext(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("canceled ctx should not send HTTP request: %s", r.URL.Path)
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.signedQuery(ctx, nil); err == nil {
		t.Fatal("expected error for canceled context")
	}
}

func TestParseClock(t *testing.T) {
	cases := map[string]int{
		"3:45":    225,
		"03:45":   225,
		"1:02:03": 3723,
		"":        0,
		"bad":     0,
	}
	for in, want := range cases {
		if got := parseClock(in); got != want {
			t.Fatalf("parseClock(%q) = %d，期望 %d", in, got, want)
		}
	}
}

func TestStripEm(t *testing.T) {
	in := `<em class="keyword">周杰伦</em> 稻香 &amp; 现场`
	want := `周杰伦 稻香 & 现场`
	if got := stripEm(in); got != want {
		t.Fatalf("stripEm = %q，期望 %q", got, want)
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"//i0.hdslb.com/a.jpg":      "https://i0.hdslb.com/a.jpg",
		"http://i0.hdslb.com/a.jpg": "https://i0.hdslb.com/a.jpg",
		"https://x/y":               "https://x/y",
	}
	for in, want := range cases {
		if got := normalizeURL(in); got != want {
			t.Fatalf("normalizeURL(%q) = %q，期望 %q", in, got, want)
		}
	}
}

func flacDash() dashData {
	d := sampleDash()
	d.Flac = &struct {
		Display bool       `json:"display"`
		Audio   *dashAudio `json:"audio"`
	}{Display: true, Audio: &dashAudio{ID: 32000, BaseURL: "https://cdn/hires.flac", Bandwidth: 1400000, Codecs: "fLaC"}}
	return d
}

func TestPickAudioQualityHighSkipsFLAC(t *testing.T) {
	track, err := pickAudio(flacDash(), QualityHigh)
	if err != nil {
		t.Fatalf("不应报错: %v", err)
	}
	if track.ID != 30280 || track.Quality != "192k" {
		t.Fatalf("AAC 优先应跳过 FLAC，实际 %+v", track)
	}
}

func TestPickAudioLosslessRequiresFLAC(t *testing.T) {
	if _, err := pickAudio(sampleDash(), QualityLossless); err == nil {
		t.Fatal("没有 FLAC 时无损模式应报错")
	}
	track, err := pickAudio(flacDash(), QualityLossless)
	if err != nil {
		t.Fatalf("有无损轨时应成功: %v", err)
	}
	if track.Quality != "FLAC" || track.URL != "https://cdn/hires.flac" {
		t.Fatalf("应选 FLAC，实际 %+v", track)
	}
}

func TestStreamExpiry(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	want := now.Add(30 * time.Minute)
	got := streamExpiry("https://cdn/x.m4s?deadline=1700001800&upsig=x", now)
	if !got.Equal(want) {
		t.Fatalf("应读取 deadline，得到 %v 期望 %v", got, want)
	}
	got = streamExpiry("https://cdn/x.m4s?expires=1700001800", now)
	if !got.Equal(want) {
		t.Fatalf("应读取 expires，得到 %v 期望 %v", got, want)
	}
	got = streamExpiry("https://cdn/x.m4s", now)
	if !got.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("无参数应回退 2 小时，得到 %v", got)
	}
	// 明显不合理的过期时间（过去或太远）应忽略。
	got = streamExpiry("https://cdn/x.m4s?deadline=1", now)
	if !got.Equal(now.Add(2 * time.Hour)) {
		t.Fatalf("过去时间应回退，得到 %v", got)
	}
}

func TestSearchFallsBackOnVoucher(t *testing.T) {
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"test-b3","b_4":"test-b4"}}`))
		case "/x/web-interface/nav":
			_, _ = w.Write([]byte(`{"code":-101,"data":{"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case wbiSearchPath:
			_, _ = w.Write([]byte(`{"code":0,"message":"0","data":{"v_voucher":"voucher_test"}}`))
		case legacySearchPath:
			_, _ = w.Write([]byte(`{"code":0,"message":"0","data":{"numPages":2,"result":[{"type":"video","bvid":"BV1xx411c7mD","title":"<em class=\"keyword\">洛天依</em> 测试曲","author":"UP主","pic":"//i0.hdslb.com/a.jpg","duration":"3:20","play":1234}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := New()
	client.SetBaseURL(srv.URL)
	items, pages, err := client.Search(context.Background(), "洛天依", 1)
	if err != nil {
		t.Fatalf("Search 应回退成功，却返回错误: %v", err)
	}
	if len(items) != 1 || items[0].BVID != "BV1xx411c7mD" || items[0].Title != "洛天依 测试曲" || pages != 2 {
		t.Fatalf("Search 回退结果异常: items=%+v pages=%d", items, pages)
	}
	var sawWbi, sawLegacy bool
	for _, h := range hits {
		if h == wbiSearchPath {
			sawWbi = true
		}
		if h == legacySearchPath {
			sawLegacy = true
		}
	}
	if !sawWbi || !sawLegacy {
		t.Fatalf("应先试 WBI 再回退常规搜索，实际路径: %v", hits)
	}
}
