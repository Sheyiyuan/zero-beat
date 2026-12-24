package bili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newMockBiliClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(SchedulerOptions{Disabled: true})
	return c
}

func TestSpaceCollections(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/polymer/web-space/seasons_series_list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("mid") != "42" || q.Get("page_num") != "1" || q.Get("page_size") != "20" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"items_lists":{
			"page":{"page_num":1,"page_size":20,"total":25},
			"seasons_list":[{"meta":{"season_id":101,"mid":42,"name":"精选翻唱","cover":"//i0.hdslb.com/s1.jpg","description":"翻唱合集","total":12}}],
			"series_list":[{"meta":{"series_id":202,"mid":42,"name":"演出实录","description":"Live合集","total":8},"archives":[{"pic":"http://i0.hdslb.com/s2.jpg"}]}]
		}}}`))
	})

	if _, _, err := c.SpaceCollections(context.Background(), 0, 1); err == nil {
		t.Fatal("expected error for invalid mid")
	}

	cols, hasMore, err := c.SpaceCollections(context.Background(), 42, 0)
	if err != nil {
		t.Fatalf("SpaceCollections failed: %v", err)
	}
	if !hasMore || len(cols) != 2 {
		t.Fatalf("cols=%+v hasMore=%v", cols, hasMore)
	}
	if cols[0].Kind != "season" || cols[0].ID != 101 || cols[0].Mid != 42 || cols[0].Title != "精选翻唱" || cols[0].Cover != "https://i0.hdslb.com/s1.jpg" || cols[0].Total != 12 || cols[0].Description != "翻唱合集" {
		t.Fatalf("unexpected season: %+v", cols[0])
	}
	if cols[1].Kind != "series" || cols[1].ID != 202 || cols[1].Mid != 42 || cols[1].Title != "演出实录" || cols[1].Cover != "https://i0.hdslb.com/s2.jpg" || cols[1].Total != 8 {
		t.Fatalf("unexpected series: %+v", cols[1])
	}
}

func TestSeasonArchives(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/polymer/web-space/seasons_archives_list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("mid") != "42" || q.Get("season_id") != "101" || q.Get("page_num") != "1" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"meta":{"season_id":101,"mid":42,"name":"精选翻唱","cover":"//i0.hdslb.com/sc.jpg","description":"合集说明","total":35},
			"page":{"page_num":1,"page_size":30,"total":35},
			"archives":[
				{"aid":1,"bvid":"BV17x411w7KC","title":"第一首","pic":"//i0.hdslb.com/v1.jpg","duration":210,"stat":{"view":8888},"videos":2},
				{"aid":2,"bvid":"","title":"无效"}
			]
		}}`))
	})

	if _, err := c.SeasonArchives(context.Background(), 0, 101, 1); err == nil {
		t.Fatal("expected error for invalid mid")
	}
	page, err := c.SeasonArchives(context.Background(), 42, 101, 1)
	if err != nil {
		t.Fatalf("SeasonArchives failed: %v", err)
	}
	if page.Title != "精选翻唱" || page.Cover != "https://i0.hdslb.com/sc.jpg" || page.Total != 35 || !page.HasMore || len(page.Videos) != 1 {
		t.Fatalf("unexpected season page: %+v", page)
	}
	v := page.Videos[0]
	if v.BVID != "BV17x411w7KC" || v.OwnerID != 42 || v.Duration != 210 || v.Play != 8888 || v.PartCount != 2 {
		t.Fatalf("unexpected video: %+v", v)
	}
}

func TestSeriesArchives(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/series/archives" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("mid") != "42" || q.Get("series_id") != "202" || q.Get("pn") != "2" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"page":{"num":2,"size":30,"total":31},
			"archives":[
				{"aid":10,"bvid":"BV1xx411c7mD","title":"末页曲目","pic":"http://i0.hdslb.com/ser.jpg","duration":180,"stat":{"view":100}}
			]
		}}`))
	})

	if _, err := c.SeriesArchives(context.Background(), 42, 0, 1); err == nil {
		t.Fatal("expected error for invalid seriesID")
	}
	page, err := c.SeriesArchives(context.Background(), 42, 202, 2)
	if err != nil {
		t.Fatalf("SeriesArchives failed: %v", err)
	}
	if page.HasMore || page.Total != 31 || page.Cover != "https://i0.hdslb.com/ser.jpg" || len(page.Videos) != 1 {
		t.Fatalf("unexpected series page: %+v", page)
	}
}

func TestCollectedFolders(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v3/fav/folder/collected/list" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("up_mid") != "99" || q.Get("pn") != "1" {
			t.Fatalf("unexpected query: %s", r.URL.RawQuery)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{
			"count":3,
			"has_more":true,
			"list":[
				{"id":1001,"fid":10,"mid":500,"attr":0,"title":"订阅合集","cover":"//i0.hdslb.com/c1.jpg","media_count":15,"type":21,"upper":{"mid":500,"name":"UP甲"}},
				{"id":2002,"fid":20,"mid":600,"attr":0,"title":"订阅收藏夹","cover":"http://i0.hdslb.com/c2.jpg","media_count":30,"type":11,"upper":{"mid":600,"name":"UP乙"}},
				{"id":0,"title":"已失效"}
			]
		}}`))
	})

	if _, _, err := c.CollectedFolders(context.Background(), 0, 1); err == nil {
		t.Fatal("expected error for invalid mid")
	}
	folders, hasMore, err := c.CollectedFolders(context.Background(), 99, 1)
	if err != nil {
		t.Fatalf("CollectedFolders failed: %v", err)
	}
	if !hasMore || len(folders) != 2 {
		t.Fatalf("folders=%+v hasMore=%v", folders, hasMore)
	}
	if folders[0].Type != 21 || folders[0].ID != 1001 || folders[0].Mid != 500 || folders[0].UpperName != "UP甲" || folders[0].Cover != "https://i0.hdslb.com/c1.jpg" {
		t.Fatalf("unexpected folder[0]: %+v", folders[0])
	}
	if folders[1].Type != 11 || folders[1].ID != 2002 || folders[1].MediaCount != 30 || folders[1].UpperName != "UP乙" {
		t.Fatalf("unexpected folder[1]: %+v", folders[1])
	}
}

func TestWatchLater(t *testing.T) {
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/x/v2/history/toview" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"count":2,"list":[
			{"aid":170001,"bvid":"BV17x411w7KC","videos":4,"title":"多 P 演唱会","pic":"//i0.hdslb.com/wl1.jpg","duration":900,"owner":{"mid":77,"name":"音乐人"},"stat":{"view":12000}},
			{"aid":2,"bvid":"","title":"无 bvid"}
		]}}`))
	})

	videos, err := c.WatchLater(context.Background())
	if err != nil {
		t.Fatalf("WatchLater failed: %v", err)
	}
	if len(videos) != 1 {
		t.Fatalf("len(videos) = %d, want 1", len(videos))
	}
	v := videos[0]
	if v.BVID != "BV17x411w7KC" || v.Title != "多 P 演唱会" || v.Owner != "音乐人" || v.OwnerID != 77 || v.Duration != 900 || v.PartCount != 4 || v.Cover != "https://i0.hdslb.com/wl1.jpg" {
		t.Fatalf("unexpected watchlater video: %+v", v)
	}
}
