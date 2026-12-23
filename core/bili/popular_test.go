package bili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestEnsureBuvidBootstrapAndCache(t *testing.T) {
	var spiCalls atomic.Int32
	var seenCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			spiCalls.Add(1)
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3-anon-1","b_4":"b4-anon-1"}}`))
		case "/x/web-interface/popular":
			seenCookie = r.Header.Get("Cookie")
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"bvid":"BV1aa41117a1","title":"热门测试","pic":"//i0.hdslb.com/1.jpg","duration":180,"owner":{"mid":10,"name":"UP1"},"stat":{"view":1000}}],"no_more":true}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New()
	c.baseURL = srv.URL

	if _, _, err := c.Popular(context.Background(), 1); err != nil {
		t.Fatalf("Popular 1 failed: %v", err)
	}
	if _, _, err := c.Popular(context.Background(), 2); err != nil {
		t.Fatalf("Popular 2 failed: %v", err)
	}
	if got := spiCalls.Load(); got != 1 {
		t.Fatalf("spi calls = %d, want 1", got)
	}
	if !strings.Contains(seenCookie, "buvid3=b3-anon-1") || !strings.Contains(seenCookie, "buvid4=b4-anon-1") {
		t.Fatalf("expected buvid cookies on request, got %q", seenCookie)
	}
	cookies := c.Cookies()
	if cookies["buvid3"] != "b3-anon-1" || cookies["buvid4"] != "b4-anon-1" {
		t.Fatalf("unexpected stored cookies: %+v", cookies)
	}
}

func TestEnsureBuvidPreservesExistingCookies(t *testing.T) {
	var spiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/frontend/finger/spi" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		spiCalls.Add(1)
		w.Header().Add("Set-Cookie", "SESSDATA=hijacked; Path=/")
		_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"spi-b3","b_4":"spi-b4"}}`))
	}))
	defer srv.Close()

	// 已有 buvid3 时不请求 /spi，且完整保留登录态。
	c1 := New()
	c1.baseURL = srv.URL
	c1.SetCookies(map[string]string{
		"SESSDATA": "user-sess",
		"bili_jct": "user-csrf",
		"buvid3":   "user-b3",
	})
	c1.ensureBuvid(context.Background())
	if spiCalls.Load() != 0 {
		t.Fatalf("expected 0 spi calls when buvid3 exists, got %d", spiCalls.Load())
	}
	got1 := c1.Cookies()
	if got1["SESSDATA"] != "user-sess" || got1["bili_jct"] != "user-csrf" || got1["buvid3"] != "user-b3" {
		t.Fatalf("existing cookies modified: %+v", got1)
	}

	// 已登录但缺少 buvid3 时仅补齐缺失项，绝不覆盖已有 SESSDATA 或 buvid4。
	c2 := New()
	c2.baseURL = srv.URL
	c2.SetCookies(map[string]string{
		"SESSDATA": "user-sess",
		"bili_jct": "user-csrf",
		"buvid4":   "user-b4",
	})
	c2.ensureBuvid(context.Background())
	if spiCalls.Load() != 1 {
		t.Fatalf("expected 1 spi call, got %d", spiCalls.Load())
	}
	got2 := c2.Cookies()
	if got2["SESSDATA"] != "user-sess" || got2["bili_jct"] != "user-csrf" || got2["buvid4"] != "user-b4" || got2["buvid3"] != "spi-b3" {
		t.Fatalf("cookies after bootstrap: %+v", got2)
	}
}

func TestEnsureBuvidGracefulDegradation(t *testing.T) {
	var spiCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			spiCalls.Add(1)
			http.Error(w, "upstream down", http.StatusInternalServerError)
		case "/x/web-interface/popular":
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[{"bvid":"BV1xx411c7mD","title":"ok","pic":"https://i0.hdslb.com/ok.jpg","duration":60,"owner":{"mid":1,"name":"UP"},"stat":{"view":99}}],"no_more":true}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New()
	c.baseURL = srv.URL

	for i := 0; i < 2; i++ {
		videos, hasMore, err := c.Popular(context.Background(), 1)
		if err != nil || len(videos) != 1 || hasMore {
			t.Fatalf("call %d: videos=%+v hasMore=%v err=%v", i, videos, hasMore, err)
		}
	}
	if got := spiCalls.Load(); got != 1 {
		t.Fatalf("expected spi attempt cached after failure, got %d calls", got)
	}
}

func TestPopularParsingAndPagination(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3-pop","b_4":"b4-pop"}}`))
		case "/x/web-interface/popular":
			q := r.URL.Query()
			if q.Get("ps") != "20" {
				t.Fatalf("ps = %q, want 20", q.Get("ps"))
			}
			switch q.Get("pn") {
			case "1":
				_, _ = w.Write([]byte(`{"code":0,"data":{"no_more":false,"list":[
					{"aid":101,"bvid":"BV1pop0000001","title":"<em>夜曲</em> &amp; Live","pic":"//i0.hdslb.com/p1.jpg","duration":245,"owner":{"mid":501,"name":"周董"},"stat":{"view":123456},"tname":"音乐现场","rcmd_reason":{"content":"百万播放"}},
					{"aid":102,"bvid":"BV1pop0000002","title":"翻唱作品","pic":"http://i0.hdslb.com/p2.jpg","duration":190,"owner":{"mid":502,"name":"歌手B"},"stat":{"view":888},"tname":"翻唱","rcmd_reason":{"content":"编辑推荐"}},
					{"title":"缺少BVID应跳过"}
				]}}`))
			case "2":
				_, _ = w.Write([]byte(`{"code":0,"data":{"no_more":true,"list":[
					{"bvid":"BV1pop0000003","title":"末页","pic":"https://i0.hdslb.com/p3.jpg","duration":120,"owner":{"mid":503,"name":"歌手C"},"stat":{"view":10}}
				]}}`))
			default:
				t.Fatalf("unexpected pn: %s", q.Get("pn"))
			}
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New()
	c.baseURL = srv.URL

	v1, more1, err := c.Popular(context.Background(), 0)
	if err != nil {
		t.Fatalf("Popular page 1 error: %v", err)
	}
	if !more1 || len(v1) != 2 {
		t.Fatalf("page 1: len=%d hasMore=%v", len(v1), more1)
	}
	if v1[0].BVID != "BV1pop0000001" || v1[0].Title != "夜曲 & Live" || v1[0].Cover != "https://i0.hdslb.com/p1.jpg" ||
		v1[0].Owner != "周董" || v1[0].OwnerID != 501 || v1[0].Duration != 245 || v1[0].Play != 123456 ||
		v1[0].Zone != "音乐现场" || v1[0].Reason != "百万播放" {
		t.Fatalf("unexpected video[0]: %+v", v1[0])
	}
	if v1[1].Cover != "https://i0.hdslb.com/p2.jpg" {
		t.Fatalf("http cover not normalized: %q", v1[1].Cover)
	}

	v2, more2, err := c.Popular(context.Background(), 2)
	if err != nil {
		t.Fatalf("Popular page 2 error: %v", err)
	}
	if more2 || len(v2) != 1 {
		t.Fatalf("page 2: len=%d hasMore=%v", len(v2), more2)
	}
}

func TestRankingWBISigningAndParsing(t *testing.T) {
	var spiCalled, navCalled, rankCalled bool
	var navCookie, rankCookie string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			spiCalled = true
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3-rank","b_4":"b4-rank"}}`))
		case "/x/web-interface/nav":
			navCalled = true
			navCookie = r.Header.Get("Cookie")
			_, _ = w.Write([]byte(`{"code":-101,"message":"账号未登录","data":{"isLogin":false,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/web-interface/ranking/v2":
			rankCalled = true
			rankCookie = r.Header.Get("Cookie")
			q := r.URL.Query()
			if q.Get("rid") != "3" || q.Get("type") != "all" {
				t.Fatalf("unexpected ranking query: %s", r.URL.RawQuery)
			}
			if len(q.Get("w_rid")) != 32 || q.Get("wts") == "" {
				t.Fatalf("missing WBI signature: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"list":[
				{"aid":201,"bvid":"BV1rnk0000001","title":"原创金曲","pic":"http://i0.hdslb.com/r1.jpg","duration":210,"owner":{"mid":701,"name":"音乐人A"},"stat":{"view":540000},"tname":"原创音乐","rcmd_reason":{"content":"热门飙升"}}
			]}}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New()
	c.baseURL = srv.URL

	if _, err := c.Ranking(context.Background(), -1); err == nil {
		t.Fatal("expected error for negative rid")
	}

	videos, err := c.Ranking(context.Background(), 3)
	if err != nil {
		t.Fatalf("Ranking failed: %v", err)
	}
	if !spiCalled || !navCalled || !rankCalled {
		t.Fatalf("expected spi=%v nav=%v rank=%v all true", spiCalled, navCalled, rankCalled)
	}
	if !strings.Contains(navCookie, "buvid3=b3-rank") || !strings.Contains(rankCookie, "buvid3=b3-rank") {
		t.Fatalf("missing buvid3 on nav(%q) or rank(%q)", navCookie, rankCookie)
	}
	if len(videos) != 1 {
		t.Fatalf("len(videos) = %d, want 1", len(videos))
	}
	v := videos[0]
	if v.BVID != "BV1rnk0000001" || v.Title != "原创金曲" || v.Owner != "音乐人A" || v.OwnerID != 701 ||
		v.Cover != "https://i0.hdslb.com/r1.jpg" || v.Duration != 210 || v.Play != 540000 ||
		v.Zone != "原创音乐" || v.Reason != "热门飙升" {
		t.Fatalf("unexpected ranking video: %+v", v)
	}
}

func TestRegionDynamicPaginationAndParsing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"b3-reg","b_4":"b4-reg"}}`))
		case "/x/web-interface/ranking/region":
			q := r.URL.Query()
			if q.Get("rid") != "28" || q.Get("day") != "7" {
				t.Fatalf("unexpected region query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":[
				{"aid":"301","bvid":"BV1reg0000001","title":"原创曲 1","pic":"//i0.hdslb.com/reg1.jpg","duration":"3:20","mid":801,"author":"创作者","play":25000,"typename":"原创音乐"},
				{"aid":302,"bvid":"BV1reg0000002","title":"原创曲 2","pic":"http://i0.hdslb.com/reg2.jpg","duration":150,"owner":{"mid":802,"name":"创作者2"},"stat":{"view":1200},"tname":"原创音乐"}
			]}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := New()
	c.baseURL = srv.URL

	if _, _, err := c.RegionDynamic(context.Background(), 0, 1); err == nil {
		t.Fatal("expected error for rid=0")
	}

	v1, more1, err := c.RegionDynamic(context.Background(), 28, 1)
	if err != nil || more1 || len(v1) != 2 {
		t.Fatalf("page 1: v=%+v more=%v err=%v", v1, more1, err)
	}
	if v1[0].Aid != 301 || v1[0].BVID != "BV1reg0000001" || v1[0].Cover != "https://i0.hdslb.com/reg1.jpg" || v1[0].Owner != "创作者" || v1[0].OwnerID != 801 || v1[0].Duration != 200 || v1[0].Play != 25000 || v1[0].Zone != "原创音乐" {
		t.Fatalf("unexpected video[0]: %+v", v1[0])
	}
	if v1[1].Aid != 302 || v1[1].Cover != "https://i0.hdslb.com/reg2.jpg" || v1[1].Owner != "创作者2" {
		t.Fatalf("unexpected video[1]: %+v", v1[1])
	}
}
