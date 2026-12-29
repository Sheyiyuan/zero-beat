package bilibili

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestRemoveFromPlaylistResolvesAidAndRejectsInvalid(t *testing.T) {
	dealCode := 0
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/x/web-interface/view":
			if r.URL.Query().Get("bvid") != "BV17x411w7KC" {
				t.Fatalf("unexpected bvid: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"aid":170001,"bvid":"BV17x411w7KC","title":"测试视频","pages":[{"cid":1,"page":1}]}}`))
		case "/medialist/gateway/coll/resource/deal":
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			if r.Form.Get("rid") != "170001" || r.Form.Get("del_media_ids") != "1001" || r.Form.Get("add_media_ids") != "" || r.Form.Get("csrf") != "jct-ok" {
				t.Fatalf("unexpected deal form: %v", r.Form)
			}
			if dealCode == 11202 {
				_, _ = w.Write([]byte(`{"code":11202,"message":"not in folder"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	s := New(c)

	ctx := context.Background()
	ref := source.Ref{Source: source.Bilibili, ExternalID: "BV17x411w7KC"}

	// 错误音源、空 ID、只读前缀、非法 ID、未登录、缺少 bili_jct 均应在不发请求时被拦截
	if err := s.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.NetEase, ExternalID: "123"}); err == nil {
		t.Fatal("expected error for non-bilibili source")
	}
	if err := s.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.Bilibili, ExternalID: ""}); err == nil {
		t.Fatal("expected error for empty bvid")
	}
	for _, badID := range []string{"season:10:20", "series:10:30", "watchlater", "watch-later", "invalid", "0"} {
		if err := s.RemoveFromPlaylist(ctx, badID, ref); err == nil {
			t.Fatalf("RemoveFromPlaylist(%q) expected error", badID)
		}
	}
	if err := s.RemoveFromPlaylist(ctx, "1001", ref); err == nil {
		t.Fatal("expected error when logged out")
	}
	c.SetCookies(map[string]string{"SESSDATA": "sess"})
	if err := s.RemoveFromPlaylist(ctx, "1001", ref); err == nil || !strings.Contains(err.Error(), "bili_jct") {
		t.Fatalf("expected missing bili_jct error, got %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("expected 0 HTTP calls on validation failures, got %v", paths)
	}

	c.SetCookies(map[string]string{"SESSDATA": "sess", "bili_jct": "jct-ok"})
	if err := s.RemoveFromPlaylist(ctx, "1001", ref); err != nil {
		t.Fatalf("RemoveFromPlaylist failed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/x/web-interface/view" || paths[1] != "/medialist/gateway/coll/resource/deal" {
		t.Fatalf("unexpected call sequence: %v", paths)
	}

	// 11202 幂等成功
	dealCode = 11202
	if err := s.RemoveFromPlaylist(ctx, "1001", ref); err != nil {
		t.Fatalf("RemoveFromPlaylist 11202 should succeed idempotently, got %v", err)
	}
}

func TestCloudPlaylistManagerLifecycleAndGuards(t *testing.T) {
	var called []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		if r.Form.Get("csrf") != "jct-mgr" {
			t.Fatalf("missing csrf: %v", r.Form)
		}
		called = append(called, r.URL.Path)
		switch r.URL.Path {
		case "/x/v3/fav/folder/add":
			if r.Form.Get("privacy") == "1" {
				_, _ = w.Write([]byte(`{"code":0,"data":{"id":7002,"title":"私密收藏","media_count":0}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":7001,"title":"我的新收藏","media_count":0}}`))
		case "/x/v3/fav/folder/edit":
			if r.Form.Get("media_id") != "7001" || r.Form.Get("title") != "重命名收藏" {
				t.Fatalf("unexpected edit form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/x/v3/fav/folder/del":
			if r.Form.Get("media_ids") != "7001" {
				t.Fatalf("unexpected del form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/x/v3/fav/folder/unfav":
			if r.Form.Get("media_id") != "8001" {
				t.Fatalf("unexpected unfav form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	c := bili.New()
	c.SetBaseURL(srv.URL)
	c.SetSchedulerOptions(bili.SchedulerOptions{Disabled: true})
	s := New(c)

	ctx := context.Background()
	// 只读前缀与空参数/未登录校验
	for _, roID := range []string{"season:10:20", "series:10:30", "watchlater", "watch-later"} {
		if err := s.RenamePlaylist(ctx, roID, "新名"); err == nil || !strings.Contains(err.Error(), "只读") {
			t.Fatalf("RenamePlaylist(%q) = %v, want read-only error", roID, err)
		}
		if err := s.DeletePlaylist(ctx, roID); err == nil || !strings.Contains(err.Error(), "只读") {
			t.Fatalf("DeletePlaylist(%q) = %v, want read-only error", roID, err)
		}
		if err := s.UnsubscribePlaylist(ctx, roID); err == nil || !strings.Contains(err.Error(), "不支持") {
			t.Fatalf("UnsubscribePlaylist(%q) = %v, want unsupported error", roID, err)
		}
	}
	if _, err := s.CreatePlaylist(ctx, "  ", false); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := s.CreatePlaylist(ctx, "测试", false); err == nil {
		t.Fatal("expected error when logged out")
	}
	if len(called) != 0 {
		t.Fatalf("expected 0 HTTP calls before login, got %v", called)
	}

	c.SetCookies(map[string]string{"SESSDATA": "sess", "bili_jct": "jct-mgr"})
	pl1, err := s.CreatePlaylist(ctx, "我的新收藏", false)
	if err != nil {
		t.Fatalf("CreatePlaylist(public): %v", err)
	}
	if pl1.Source != source.Bilibili || pl1.ID != "bili-fav-7001" || pl1.RemoteID != "7001" || pl1.Title != "我的新收藏" || pl1.ReadOnly {
		t.Fatalf("unexpected pl1: %+v", pl1)
	}
	pl2, err := s.CreatePlaylist(ctx, "私密收藏", true)
	if err != nil || pl2.ID != "bili-fav-7002" || pl2.RemoteID != "7002" {
		t.Fatalf("CreatePlaylist(private): %+v err=%v", pl2, err)
	}
	if err := s.RenamePlaylist(ctx, "7001", "重命名收藏"); err != nil {
		t.Fatalf("RenamePlaylist: %v", err)
	}
	if err := s.DeletePlaylist(ctx, "7001"); err != nil {
		t.Fatalf("DeletePlaylist: %v", err)
	}
	if err := s.UnsubscribePlaylist(ctx, "8001"); err != nil {
		t.Fatalf("UnsubscribePlaylist: %v", err)
	}
	wantPaths := []string{
		"/x/v3/fav/folder/add",
		"/x/v3/fav/folder/add",
		"/x/v3/fav/folder/edit",
		"/x/v3/fav/folder/del",
		"/x/v3/fav/folder/unfav",
	}
	if len(called) != len(wantPaths) {
		t.Fatalf("called = %v, want %v", called, wantPaths)
	}
	for i := range wantPaths {
		if called[i] != wantPaths[i] {
			t.Fatalf("called[%d] = %s, want %s", i, called[i], wantPaths[i])
		}
	}
}
