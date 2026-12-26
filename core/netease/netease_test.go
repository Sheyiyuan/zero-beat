package netease

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestAPIErrorMarksExpiredSession(t *testing.T) {
	if err := apiError(301, "需要登录", "user/playlist"); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("301 应标记登录过期: %v", err)
	}
	if err := apiError(404, "不存在", "playlist/detail"); errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("404 不应标记登录过期: %v", err)
	}
}

func TestCapsIncludePlaylistWrite(t *testing.T) {
	c := New()
	if !c.Caps().Has(source.CapPlaylistWrite) || !c.Caps().Has(source.CapRemotePlaylists) {
		t.Fatalf("网易云能力位不完整: %v", c.Caps())
	}
}

func TestParseSearch(t *testing.T) {
	body := []byte(`{"code":200,"result":{"songCount":31,"songs":[
		{"id":1431292823,"name":"夜航星 (Night Voyager)","dt":303701,"fee":8,
		 "ar":[{"name":"蔡明希（不才）"},{"name":"三体宇宙"}],
		 "al":{"name":"我的三体之章北海传 原声音乐集","picUrl":"//p1/x.jpg"}},
		{"id":2,"name":"VIP 曲目","dt":1000,"fee":1,"ar":[{"name":"A"}],"al":{"name":"B"}}
	]}}`)
	page, err := parseSearch(body, 2, 30)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if page.Page != 2 || page.Pages != 2 || len(page.Candidates) != 2 {
		t.Fatalf("分页结果不符: %+v", page)
	}
	item := page.Candidates[0]
	if item.ExternalID != "1431292823" || item.Duration != 304 || item.VIP {
		t.Fatalf("条目字段不符: %+v", item)
	}
	if !page.Candidates[1].VIP {
		t.Fatalf("fee=1 应标记为 VIP: %+v", page.Candidates[1])
	}
	if item.Artist != "蔡明希（不才） / 三体宇宙" || item.Album == "" || item.Cover != "https://p1/x.jpg" {
		t.Fatalf("艺术家/专辑/封面不符: %+v", item.Track)
	}
}

func TestParseResolved(t *testing.T) {
	const path = "song/enhance/player/url/v1"
	body := []byte(`{"code":200,"data":[
		{"id":1,"url":"https://cdn.example/unrelated.mp3","code":200}, {
		"id":1431292823,"url":"http://cdn.example/song.mp3","br":320000,
		"code":200,"expi":1200,"type":"mp3","encodeType":"mp3","level":"exhigh","fee":8
	}]}`)
	res, err := parseResolved(body, "1431292823", 1431292823, path)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if res.Stream.URL != "https://cdn.example/song.mp3" || res.Stream.Quality != "320k" || res.Stream.Codec != "mp3" {
		t.Fatalf("流字段不符: %+v", res.Stream)
	}
	if time.Until(res.Stream.ExpiresAt) < 15*time.Minute {
		t.Fatalf("expi 未生效: %v", res.Stream.ExpiresAt)
	}

	if _, err := parseResolved([]byte(`{"code":200,"data":[{"id":1,"url":"","fee":1,"code":-110}]}`), "1", 1, path); err == nil {
		t.Fatal("空地址应报错")
	}
	if _, err := parseResolved([]byte(`{"code":200,"data":[]}`), "1", 1, path); err == nil {
		t.Fatal("空 data 应报错")
	}
	if _, err := parseResolved([]byte(`{"code":200,"data":[{"id":1,"url":"http://x","freeTrialInfo":{"start":0}}]}`), "1", 1, path); err == nil {
		t.Fatal("试听片段应报错")
	}
	if res, err := parseResolved(body, "77", 77, path); err == nil || !strings.Contains(err.Error(), "音轨 ID 77") || res.Stream.URL != "" {
		t.Fatalf("不应接受其他 ID 的音轨: %+v, %v", res, err)
	}
}

func TestParseLyrics(t *testing.T) {
	body := []byte(`{"code":200,"lrc":{"lyric":"[00:01.00]第一句\n[00:05.50]第二句"}}`)
	lines, err := parseLyrics(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(lines) != 2 || lines[1].StartMS != 5500 {
		t.Fatalf("歌词解析不符: %+v", lines)
	}
}

func TestParseLyricsTranslation(t *testing.T) {
	body := []byte(`{"code":200,
		"lrc":{"lyric":"[00:01.00]Hello\n[00:05.50]World\n[00:09.00]No translation"},
		"tlyric":{"lyric":"[00:01.00]你好\n[00:05.50]世界\n[00:20.00]时间对不上"}}`)
	lines, err := parseLyrics(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(lines) != 3 {
		t.Fatalf("歌词行数不符: %+v", lines)
	}
	if lines[0].Translation != "你好" || lines[1].Translation != "世界" {
		t.Fatalf("译文未按时间戳挂到原文: %+v", lines)
	}
	if lines[2].Translation != "" {
		t.Fatalf("时间戳对不上的译文不应强行匹配: %+v", lines[2])
	}
}

func TestParseLyricsSkipsPlaceholders(t *testing.T) {
	cases := map[string][]byte{
		"uncollected": []byte(`{"uncollected":true,"code":200,"lrc":{"lyric":"[00:00.00]暂无歌词"}}`),
		"nolyric":     []byte(`{"nolyric":true,"code":200,"lrc":{"lyric":"[00:00.00]暂无歌词"}}`),
		"placeholder": []byte(`{"code":200,"lrc":{"lyric":"[00:00.00]暂无歌词"}}`),
	}
	for name, body := range cases {
		lines, err := parseLyrics(body)
		if err != nil {
			t.Fatalf("%s: 解析失败: %v", name, err)
		}
		if len(lines) != 0 {
			t.Fatalf("%s: 占位歌词应视为没有歌词，实际 %+v", name, lines)
		}
	}

	// 纯音乐保留平台给的一句提示，避免去 LRCLIB 误配成别的版本。
	body := []byte(`{"pureMusic":true,"code":200,"lrc":{"lyric":"[00:00.00] 作曲 : 呱唧\n[00:05.00]纯音乐，请欣赏"}}`)
	lines, err := parseLyrics(body)
	if err != nil || len(lines) != 2 {
		t.Fatalf("纯音乐歌词解析失败: %+v %v", lines, err)
	}
}

func TestParseSongDetail(t *testing.T) {
	body := []byte(`{"code":200,"songs":[{"id":1,"name":"A","ar":[{"name":"歌手"}],"al":{"name":"专辑","picUrl":"//p"},"dt":223000}]}`)
	track, err := parseSongDetail(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if track.ExternalID != "1" || track.Title != "A" || track.Artist != "歌手" || track.Album != "专辑" || track.Duration != 223 || track.Cover != "https://p" {
		t.Fatalf("歌曲信息不符: %+v", track)
	}
	if _, err := parseSongDetail([]byte(`{"code":200,"songs":[]}`)); err == nil {
		t.Fatal("空 songs 应报错")
	}
}

func TestParsePlaylists(t *testing.T) {
	body := []byte(`{"code":200,"playlist":[
		{"id":123,"name":"我喜欢的音乐","trackCount":2},
		{"id":456,"name":"通勤","trackCount":1}
	]}`)
	lists, err := parsePlaylists(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(lists) != 2 || lists[0].ID != "netease-pl-123" || lists[0].Source != source.NetEase {
		t.Fatalf("歌单映射不符: %+v", lists)
	}
}

func TestParsePlaylistTracksSupportsBothShapes(t *testing.T) {
	resultShape := []byte(`{"code":200,"result":{"tracks":[
		{"id":1,"name":"A","duration":100000,"fee":0,"ar":[{"name":"歌手"}],"al":{"name":"专辑"}}
	]}}`)
	tracks, err := parsePlaylistTracks(resultShape)
	if err != nil || len(tracks) != 1 || tracks[0].Duration != 100 {
		t.Fatalf("result.tracks 解析失败: %+v %v", tracks, err)
	}
	playlistShape := []byte(`{"code":200,"playlist":{"tracks":[
		{"id":2,"name":"B","dt":223000,"artists":[{"name":"歌手2"}],"album":{"name":"专辑2"}}
	]}}`)
	tracks, err = parsePlaylistTracks(playlistShape)
	if err != nil || len(tracks) != 1 || tracks[0].Duration != 223 || tracks[0].Artist != "歌手2" {
		t.Fatalf("playlist.tracks 解析失败: %+v %v", tracks, err)
	}
	ordered := []byte(`{"code":200,"playlist":{
		"tracks":[
			{"id":1,"name":"A","dt":1000,"al":{"name":"x"}},
			{"id":2,"name":"B","dt":1000,"al":{"name":"y"}}
		],
		"trackIds":[{"id":2},{"id":3},{"id":1}]
	}}`)
	parsed, err := parsePlaylistDetail(ordered)
	if err != nil {
		t.Fatalf("解析 trackIds 失败: %v", err)
	}
	if len(parsed.Order) != 3 || parsed.Order[0] != "2" || parsed.Order[1] != "3" || len(parsed.Missing) != 1 || parsed.Missing[0] != "3" {
		t.Fatalf("应跟 trackIds 而不是缓存的 tracks: %+v", parsed)
	}
}

func TestParseAccount(t *testing.T) {
	u, err := parseAccount([]byte(`{"code":200,"account":{"id":42},"profile":{"userId":42,"nickname":"云村用户","avatarUrl":"https://a"}}`))
	if err != nil || !u.LoggedIn || u.Name != "云村用户" || u.ID != "42" {
		t.Fatalf("账号解析不符: %+v %v", u, err)
	}
	u, err = parseAccount([]byte(`{"code":200,"account":null,"profile":null}`))
	if err != nil || u.LoggedIn {
		t.Fatalf("未登录应返回空用户: %+v %v", u, err)
	}
}

func TestLoginStatus(t *testing.T) {
	cases := map[int]struct {
		message string
		logged  bool
		expired bool
	}{
		800:  {"二维码已失效", false, true},
		801:  {"等待扫码", false, false},
		802:  {"已扫码，等待确认", false, false},
		803:  {"登录成功", true, false},
		8821: {"触发风控，请稍后再试", false, false},
	}
	for code, want := range cases {
		got := loginStatus(code, nil)
		if got.Message != want.message || got.LoggedIn != want.logged || got.Expired != want.expired {
			t.Fatalf("loginStatus(%d) = %+v，期望 %+v", code, got, want)
		}
	}
}

func TestQualityMapping(t *testing.T) {
	if levelFor(source.QualityAuto) != "exhigh" || levelFor(source.QualityLossless) != "lossless" {
		t.Fatal("音质档位映射不符")
	}
	if encodeTypeFor(source.QualityHigh) != "mp3" || encodeTypeFor(source.QualityLossless) != "flac" {
		t.Fatal("编码类型映射不符")
	}
	if qualityLabel("exhigh", 0) != "320k" || qualityLabel("lossless", 0) != "无损" {
		t.Fatal("音质标签不符")
	}
}

func TestReloadingSameSessionKeepsProfile(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "token-1"})
	c.setUser(source.User{ID: "42", Name: "云村用户", LoggedIn: true})

	c.SetSession(map[string]string{"MUSIC_U": "token-1", "os": "ios"})
	got := c.User()
	if !got.LoggedIn || got.Name != "云村用户" || got.ID != "42" {
		t.Fatalf("同一 MUSIC_U 回填后应保持已登录和昵称: %+v", got)
	}

	c.setUser(source.User{})
	if got = c.User(); !got.LoggedIn || got.Name != "" {
		t.Fatalf("昵称缓存为空时，有 MUSIC_U 仍应显示已登录: %+v", got)
	}

	c.SetSession(map[string]string{"MUSIC_U": "token-2"})
	if got = c.User(); !got.LoggedIn || got.Name != "" {
		t.Fatalf("换了 MUSIC_U 应丢掉旧昵称，但仍是已登录: %+v", got)
	}

	c.Logout()
	if got = c.User(); got.LoggedIn || got.Name != "" {
		t.Fatalf("退出后不应再显示已登录: %+v", got)
	}
}

func TestSessionRoundTripAndLogout(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "token-1", "__csrf": "csrf-1"})
	if !c.LoggedIn() {
		t.Fatal("MUSIC_U 应视为已登录")
	}
	session := c.Session()
	if session["MUSIC_U"] != "token-1" || session["__csrf"] != "csrf-1" {
		t.Fatalf("会话未恢复: %+v", session)
	}
	c.Logout()
	if c.LoggedIn() || c.Session()["MUSIC_U"] != "" {
		t.Fatalf("退出后应清空凭证: %+v", c.Session())
	}
}

func TestSetSessionAppliesClientIdentity(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "token-1", "os": "ios"})
	session := c.Session()
	if session["os"] != sessionOS || session["appver"] != sessionAppVer {
		t.Fatalf("会话应统一成 PC 身份: %+v", session)
	}
	if session["__remember_me"] != "true" {
		t.Fatalf("会话应带 __remember_me: %+v", session)
	}
	c.Logout()
	if session := c.Session(); session["os"] != "" || session["appver"] != "" {
		t.Fatalf("退出后不应残留请求身份: %+v", session)
	}
}

func TestRefreshSessionWithoutLoginIsNoop(t *testing.T) {
	c := New()
	if err := c.RefreshSession(context.Background()); err != nil {
		t.Fatalf("未登录时续期应是 no-op: %v", err)
	}
}

func TestRefreshErrorClassifiesAuthCodes(t *testing.T) {
	if err := refreshError(200); err != nil {
		t.Fatalf("200 应视为续期成功: %v", err)
	}
	for _, code := range []int{301, 302, 401} {
		if err := refreshError(code); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("code=%d 应标记登录过期: %v", code, err)
		}
	}
	err := refreshError(502)
	if err == nil || errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("502 不应标记登录过期: %v", err)
	}
}

func TestNormalizeURL(t *testing.T) {
	if normalizeURL("//p1/x.jpg") != "https://p1/x.jpg" || normalizeURL("http://p1/x.jpg") != "https://p1/x.jpg" {
		t.Fatal("URL 归一化不符")
	}
}

func TestCoverURLUsesSmallHTTPSRendition(t *testing.T) {
	got := coverURL("http://p2.music.126.net/abc==/1.jpg")
	if got != "https://p2.music.126.net/abc==/1.jpg?param=640y640" {
		t.Fatalf("封面应升到 HTTPS 小图，实际 %s", got)
	}
	if again := coverURL(got); again != got {
		t.Fatalf("已带尺寸参数时不应重复追加: %s", again)
	}
}

func TestDailyCoverFallsBackToPicStr(t *testing.T) {
	body := []byte(`{"code":200,"data":{"dailySongs":[
		{"id":101,"name":"日推","dt":180000,"ar":[{"name":"歌手"}],"al":{"name":"专辑","pic_str":"109951164366754363"}}
	]}}`)
	tracks, err := parseDailySongs(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	const want = "https://p1.music.126.net/2wqbcI0jhhalPlLbJnSZdA==/109951164366754363.jpg?param=640y640"
	if len(tracks) != 1 || tracks[0].Cover != want {
		t.Fatalf("缺少 picUrl 时应由 pic_str 补封面: %+v", tracks)
	}
}

func TestParseDailySongs(t *testing.T) {
	body := []byte(`{"code":200,"data":{"dailySongs":[
		{"id":101,"name":"日推一","dt":180000,"fee":0,"ar":[{"name":"歌手"}],"al":{"name":"专辑"}},
		{"id":102,"name":"日推二","duration":200000,"fee":8,"artists":[{"name":"歌手2"}],"album":{"name":"专辑2"}}
	]}}`)
	tracks, err := parseDailySongs(body)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(tracks) != 2 || tracks[0].ExternalID != "101" || tracks[0].Duration != 180 || tracks[1].Duration != 200 {
		t.Fatalf("日推解析不符: %+v", tracks)
	}
	if tracks[1].Artist != "歌手2" || tracks[1].Album != "专辑2" {
		t.Fatalf("日推元数据不符: %+v", tracks[1])
	}
}

func TestParsePlaylistWriteResponse(t *testing.T) {
	if err := parsePlaylistWriteResponse([]byte(`{"code":200}`)); err != nil {
		t.Fatalf("code=200 应成功: %v", err)
	}
	if err := parsePlaylistWriteResponse([]byte(`{"code":0}`)); err != nil {
		t.Fatalf("code=0 应成功: %v", err)
	}
	if err := parsePlaylistWriteResponse([]byte(`{"code":502,"message":"歌单不存在"}`)); err == nil {
		t.Fatal("非成功 code 应报错")
	}
}

func TestEnsureCsrf(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "test-session"})
	c.ensureCsrf()
	first := c.Session()["__csrf"]
	if first == "" {
		t.Fatal("缺少 __csrf 时应自动补一个")
	}
	c.ensureCsrf()
	if second := c.Session()["__csrf"]; second != first {
		t.Fatalf("已有 __csrf 时不应重新生成: %q -> %q", first, second)
	}
}

func TestLyricsUsesWeapiAndHandlesNonJSON(t *testing.T) {
	c := New()
	ref := source.Ref{Source: source.NetEase, ExternalID: "12345"}

	t.Run("weapi success", func(t *testing.T) {
		mockBrowseHTTP(t, func(r *http.Request) string {
			if r.Method != http.MethodPost || r.URL.Path != "/weapi/song/lyric/v1" {
				t.Fatalf("应走 POST /weapi/song/lyric/v1，实际 %s %s", r.Method, r.URL.Path)
			}
			if err := r.ParseForm(); err != nil {
				t.Fatalf("解析表单失败: %v", err)
			}
			if r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
				t.Fatalf("缺少 weapi 加密参数: %v", r.Form)
			}
			return `{"code":200,"lrc":{"lyric":"[00:01.00]第一句"}}`
		})
		lines, label, err := c.Lyrics(context.Background(), ref)
		if err != nil {
			t.Fatalf("获取歌词失败: %v", err)
		}
		if label != "网易云歌词" || len(lines) != 1 || lines[0].Text != "第一句" {
			t.Fatalf("歌词结果不符: label=%q lines=%+v", label, lines)
		}
	})

	t.Run("http error status", func(t *testing.T) {
		old := http.DefaultTransport
		t.Cleanup(func() { http.DefaultTransport = old })
		http.DefaultTransport = browseTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusForbidden,
				Header:     http.Header{"Content-Type": []string{"text/html"}},
				Body:       io.NopCloser(strings.NewReader("<html><body>403 Forbidden</body></html>")),
				Request:    r,
			}, nil
		})
		_, _, err := c.Lyrics(context.Background(), ref)
		if err == nil || !strings.Contains(err.Error(), "HTTP 403") {
			t.Fatalf("非 200 状态码应直接报错，实际: %v", err)
		}
	})

	t.Run("html body with 200", func(t *testing.T) {
		_, err := parseLyrics([]byte("  <!DOCTYPE html><html><body>blocked</body></html>"))
		if err == nil || !strings.Contains(err.Error(), "非 JSON 页面") {
			t.Fatalf("HTML 响应应给出明确提示，实际: %v", err)
		}
	})
}

func TestParseLyricsYRCWithYTLyricAndTLyricFuzzyMerge(t *testing.T) {
	t.Run("prefers yrc and ytlrc over lrc and tlyric", func(t *testing.T) {
		body := []byte(`{"code":200,
			"lrc":{"lyric":"[00:12.00]旧行"},
			"tlyric":{"lyric":"[00:12.00]旧译文"},
			"yrc":{"lyric":"{\"t\":0,\"c\":[{\"tx\":\"作词: \"},{\"tx\":\"唐恬\"}]}\n[12340,2100](12340,500,0)你(12840,600,0)好"},
			"ytlrc":{"lyric":"[00:12.340]Hello"}}`)
		lines, err := parseLyrics(body)
		if err != nil {
			t.Fatalf("解析 YRC 失败: %v", err)
		}
		if len(lines) != 2 {
			t.Fatalf("期望 2 行，实际 %d: %+v", len(lines), lines)
		}
		if lines[0].Text != "作词: 唐恬" || len(lines[0].Words) != 0 {
			t.Fatalf("制作信息行错误: %+v", lines[0])
		}
		if lines[1].StartMS != 12340 || lines[1].EndMS != 14440 || lines[1].Text != "你好" || lines[1].Translation != "Hello" {
			t.Fatalf("YRC 正文或 ytlrc 译文错误: %+v", lines[1])
		}
		if len(lines[1].Words) != 2 || lines[1].Words[0].Text != "你" || lines[1].Words[1].DurationMS != 600 {
			t.Fatalf("YRC 逐字切分错误: %+v", lines[1].Words)
		}
	})

	t.Run("falls back to tlyric with 300ms fuzzy tolerance", func(t *testing.T) {
		body := []byte(`{"code":200,
			"yrc":{"lyric":"[10000,1500](10000,500,0)Exact\n[15000,1500](15000,500,0)Within\n[20000,1500](20000,500,0)TooFar\n[25000,1000](25000,400,0)First\n[25250,1000](25250,400,0)Closer"},
			"tlyric":{"lyric":"[00:10.000]精确\n[00:14.750]误差250ms\n[00:20.301]误差301ms\n[00:25.200]更近的译文"}}`)
		lines, err := parseLyrics(body)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if len(lines) != 5 {
			t.Fatalf("期望 5 行，实际 %d: %+v", len(lines), lines)
		}
		if lines[0].Translation != "精确" {
			t.Fatalf("精确匹配失败: %+v", lines[0])
		}
		if lines[1].Translation != "误差250ms" {
			t.Fatalf("±300ms 内译文应匹配成功: %+v", lines[1])
		}
		if lines[2].Translation != "" {
			t.Fatalf("超过 300ms 的译文不应匹配: %+v", lines[2])
		}
		if lines[3].Translation != "" || lines[4].Translation != "更近的译文" {
			t.Fatalf("竞争译文应归属时间差更近的行: line3=%+v line4=%+v", lines[3], lines[4])
		}
	})

	t.Run("falls back to lrc when yrc is empty or has no words", func(t *testing.T) {
		cases := map[string][]byte{
			"empty yrc":       []byte(`{"code":200,"yrc":{"lyric":""},"lrc":{"lyric":"[00:01.00]普通歌词"},"tlyric":{"lyric":"[00:01.00]Plain"}}`),
			"credit only yrc": []byte(`{"code":200,"yrc":{"lyric":"{\"t\":0,\"c\":[{\"tx\":\"作词: 某人\"}]}"},"lrc":{"lyric":"[00:01.00]普通歌词"},"tlyric":{"lyric":"[00:01.00]Plain"}}`),
		}
		for name, body := range cases {
			lines, err := parseLyrics(body)
			if err != nil {
				t.Fatalf("%s: 解析失败: %v", name, err)
			}
			if len(lines) != 1 || lines[0].Text != "普通歌词" || lines[0].Translation != "Plain" || lines[0].EndMS != 0 || len(lines[0].Words) != 0 {
				t.Fatalf("%s: 应回退到 LRC: %+v", name, lines)
			}
		}
	})
}

func TestSilenceDefaultLogPreservesCustomWriter(t *testing.T) {
	prev := log.Writer()
	t.Cleanup(func() { log.SetOutput(prev) })

	log.SetOutput(os.Stderr)
	silenceDefaultLog()
	if log.Writer() != io.Discard {
		t.Fatalf("stderr logger should be silenced to io.Discard, got %T", log.Writer())
	}

	var custom bytes.Buffer
	log.SetOutput(&custom)
	silenceDefaultLog()
	if log.Writer() != &custom {
		t.Fatalf("custom log writer should be preserved, got %T", log.Writer())
	}
}
