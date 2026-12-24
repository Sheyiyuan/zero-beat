package bili

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestFavoriteDealForm(t *testing.T) {
	form := favoriteDealForm(12345, 67890, "csrf-token")
	for key, want := range map[string]string{
		"rid":           "12345",
		"type":          "2",
		"add_media_ids": "67890",
		"del_media_ids": "",
		"csrf":          "csrf-token",
		"platform":      "web",
	} {
		if got := form.Get(key); got != want {
			t.Fatalf("%s = %q，期望 %q", key, got, want)
		}
	}
}

func TestFavoritePageWithTotalAndPartCount(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v3/fav/resource/list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"info":{"title":"我的歌单","cover":"//i0.hdslb.com/fav.jpg","media_count":42},
			"has_more":true,
			"medias":[
				{"bvid":"BV17x411w7KC","title":"多P歌曲","cover":"//i0.hdslb.com/m1.jpg","duration":240,"page":5,"upper":{"name":"UP主"}}
			]
		}}`))
	})

	res, err := c.FavoritePageWithTotal(context.Background(), 123, 1)
	if err != nil {
		t.Fatalf("FavoritePageWithTotal failed: %v", err)
	}
	if res.Title != "我的歌单" || res.Cover != "https://i0.hdslb.com/fav.jpg" || res.Total != 42 || !res.HasMore || len(res.Items) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Items[0].PartCount != 5 || res.Items[0].BVID != "BV17x411w7KC" {
		t.Fatalf("unexpected item: %+v", res.Items[0])
	}
}

func TestAllFavoritesSupportsBeyond50PagesAndCancellation(t *testing.T) {
	var pagesFetched atomic.Int32
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v3/fav/resource/list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		pn, _ := strconv.Atoi(r.URL.Query().Get("pn"))
		pagesFetched.Add(1)
		hasMore := pn < 55
		_, _ = fmt.Fprintf(w, `{"code":0,"data":{"info":{"media_count":55},"has_more":%t,"medias":[{"bvid":"BV1%09d","title":"Song %d","duration":120,"page":1,"upper":{"name":"UP"}}]}}`, hasMore, pn, pn)
	})

	items, err := c.AllFavorites(context.Background(), 999, 0)
	if err != nil {
		t.Fatalf("AllFavorites failed: %v", err)
	}
	if len(items) != 55 || pagesFetched.Load() != 55 {
		t.Fatalf("len=%d pages=%d, want 55", len(items), pagesFetched.Load())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.AllFavorites(ctx, 999, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestAllFavoritesSkipsEmptyInvalidPagesAndGuardsInfiniteEmpty(t *testing.T) {
	// 第 1 页和第 3 页全为失效视频（bvid=""），但 has_more=true，应跳过空页拉齐有效视频。
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		pn, _ := strconv.Atoi(r.URL.Query().Get("pn"))
		switch pn {
		case 1:
			_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"media_count":4},"has_more":true,"medias":[{"bvid":"","title":"已失效视频"}]}}`))
		case 2:
			_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"media_count":4},"has_more":true,"medias":[{"bvid":"BV17x411w7KC","title":"有效1","duration":120,"page":1,"upper":{"name":"UP"}}]}}`))
		case 3:
			_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"media_count":4},"has_more":true,"medias":[{"bvid":"","title":"已失效视频"}]}}`))
		case 4:
			_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"media_count":4},"has_more":false,"medias":[{"bvid":"BV1xx411c7mD","title":"有效2","duration":150,"page":1,"upper":{"name":"UP"}}]}}`))
		default:
			t.Fatalf("unexpected page: %d", pn)
		}
	})

	items, err := c.AllFavorites(context.Background(), 999, 0)
	if err != nil {
		t.Fatalf("AllFavorites failed: %v", err)
	}
	if len(items) != 2 || items[0].BVID != "BV17x411w7KC" || items[1].BVID != "BV1xx411c7mD" {
		t.Fatalf("unexpected items: %+v", items)
	}

	// 连续 3 页空且 has_more=true 时应触发保护中止，避免无限翻页。
	var emptyFetches atomic.Int32
	c2 := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		emptyFetches.Add(1)
		_, _ = w.Write([]byte(`{"code":0,"data":{"info":{"media_count":10},"has_more":true,"medias":[{"bvid":"","title":"已失效视频"}]}}`))
	})
	items2, err := c2.AllFavorites(context.Background(), 999, 0)
	if err != nil {
		t.Fatalf("AllFavorites consecutive empty guard failed: %v", err)
	}
	if len(items2) != 0 || emptyFetches.Load() != maxConsecutiveEmptyFavoritePages {
		t.Fatalf("len=%d fetches=%d, want 0 and %d", len(items2), emptyFetches.Load(), maxConsecutiveEmptyFavoritePages)
	}
}
