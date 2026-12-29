package bili

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestRemoveFavoriteSuccessFallbackIdempotentAndValidation(t *testing.T) {
	var paths []string
	primaryCode := 0
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		for k, want := range map[string]string{
			"rid":           "170001",
			"type":          "2",
			"add_media_ids": "",
			"del_media_ids": "9001",
			"csrf":          "jct-token",
			"platform":      "web",
		} {
			if got := r.Form.Get(k); got != want {
				t.Fatalf("%s = %q, want %q", k, got, want)
			}
		}
		if r.URL.Path == "/medialist/gateway/coll/resource/deal" && primaryCode != 0 {
			if primaryCode == 11202 {
				_, _ = w.Write([]byte(`{"code":11202,"message":"视频不在收藏夹中"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":500,"message":"temporary"}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0}`))
	})

	ctx := context.Background()
	// 参数与登录/CSRF 校验
	if err := c.RemoveFavorite(ctx, 0, 170001); err == nil {
		t.Fatal("expected error for invalid mediaID")
	}
	if err := c.RemoveFavorite(ctx, 9001, 0); err == nil {
		t.Fatal("expected error for invalid aid")
	}
	if err := c.RemoveFavorite(ctx, 9001, 170001); err == nil {
		t.Fatal("expected error when logged out")
	}
	c.SetCookies(map[string]string{"SESSDATA": "sess"})
	if err := c.RemoveFavorite(ctx, 9001, 170001); err == nil || !strings.Contains(err.Error(), "bili_jct") {
		t.Fatalf("expected missing bili_jct error, got %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("expected 0 HTTP calls on validation failures, got %v", paths)
	}

	c.SetCookies(map[string]string{"SESSDATA": "sess", "bili_jct": "jct-token"})

	// 1. 主接口成功
	if err := c.RemoveFavorite(ctx, 9001, 170001); err != nil {
		t.Fatalf("RemoveFavorite primary failed: %v", err)
	}
	if len(paths) != 1 || paths[0] != "/medialist/gateway/coll/resource/deal" {
		t.Fatalf("unexpected paths: %v", paths)
	}

	// 2. 11202 视为幂等成功且不触发回退请求
	paths = nil
	primaryCode = 11202
	if err := c.RemoveFavorite(ctx, 9001, 170001); err != nil {
		t.Fatalf("RemoveFavorite 11202 should succeed idempotently, got %v", err)
	}
	if len(paths) != 1 || paths[0] != "/medialist/gateway/coll/resource/deal" {
		t.Fatalf("11202 should not fallback, got paths=%v", paths)
	}

	// 3. 主接口其他错误回退到 /x/v3/fav/resource/deal
	paths = nil
	primaryCode = 500
	if err := c.RemoveFavorite(ctx, 9001, 170001); err != nil {
		t.Fatalf("RemoveFavorite fallback failed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/medialist/gateway/coll/resource/deal" || paths[1] != "/x/v3/fav/resource/deal" {
		t.Fatalf("unexpected fallback paths: %v", paths)
	}
}

func TestCreateFavFolderPublicPrivateAndErrors(t *testing.T) {
	var seenPrivacy []string
	var seenTitles []string
	call := 0
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		call++
		if r.Method != http.MethodPost || r.URL.Path != "/x/v3/fav/folder/add" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		if r.Form.Get("csrf") != "jct-1" || r.Form.Get("intro") != "" {
			t.Fatalf("unexpected form: %v", r.Form)
		}
		seenTitles = append(seenTitles, r.Form.Get("title"))
		seenPrivacy = append(seenPrivacy, r.Form.Get("privacy"))
		switch call {
		case 1:
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":3001,"title":"公开收藏夹","media_count":0}}`))
		case 2:
			_, _ = w.Write([]byte(`{"code":0,"data":{"id":3002}}`))
		case 3:
			_, _ = w.Write([]byte(`{"code":-101,"message":"账号未登录"}`))
		default:
			_, _ = w.Write([]byte(`{"code":-111,"message":"csrf 校验失败"}`))
		}
	})

	ctx := context.Background()
	if _, err := c.CreateFavFolder(ctx, "   ", false); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := c.CreateFavFolder(ctx, "测试", false); err == nil {
		t.Fatal("expected error when logged out")
	}

	c.SetCookies(map[string]string{"SESSDATA": "sess", "bili_jct": "jct-1"})
	f1, err := c.CreateFavFolder(ctx, " 公开收藏夹 ", false)
	if err != nil {
		t.Fatalf("CreateFavFolder(public): %v", err)
	}
	if f1.MediaID != 3001 || f1.Title != "公开收藏夹" || f1.Count != 0 {
		t.Fatalf("unexpected f1: %+v", f1)
	}

	f2, err := c.CreateFavFolder(ctx, "私密歌单", true)
	if err != nil {
		t.Fatalf("CreateFavFolder(private): %v", err)
	}
	if f2.MediaID != 3002 || f2.Title != "私密歌单" {
		t.Fatalf("unexpected f2: %+v", f2)
	}
	if len(seenPrivacy) != 2 || seenPrivacy[0] != "0" || seenPrivacy[1] != "1" {
		t.Fatalf("privacy = %v, want [0 1]", seenPrivacy)
	}
	if seenTitles[0] != "公开收藏夹" || seenTitles[1] != "私密歌单" {
		t.Fatalf("titles = %v", seenTitles)
	}

	if _, err := c.CreateFavFolder(ctx, "过期", false); err == nil || !strings.Contains(err.Error(), "登录态已失效") {
		t.Fatalf("expected -101 error, got %v", err)
	}
	if _, err := c.CreateFavFolder(ctx, "csrf错", false); err == nil || !strings.Contains(err.Error(), "CSRF") {
		t.Fatalf("expected -111 error, got %v", err)
	}
}

func TestRenameDeleteAndUnsubscribeFavFolder(t *testing.T) {
	renameErr := false
	var gotPaths []string
	c := newMockBiliClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("ParseForm: %v", err)
		}
		if r.Form.Get("csrf") != "jct-2" {
			t.Fatalf("csrf = %q, want jct-2", r.Form.Get("csrf"))
		}
		gotPaths = append(gotPaths, r.URL.Path)
		switch r.URL.Path {
		case "/x/v3/fav/folder/edit":
			if r.Form.Get("media_id") != "4001" || r.Form.Get("title") != "改名后" || r.Form.Get("intro") != "" {
				t.Fatalf("unexpected edit form: %v", r.Form)
			}
			if renameErr {
				_, _ = w.Write([]byte(`{"code":11014,"message":"默认收藏夹不可编辑"}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/x/v3/fav/folder/del":
			if r.Form.Get("media_ids") != "4002" {
				t.Fatalf("unexpected del form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		case "/x/v3/fav/folder/unfav":
			if r.Form.Get("media_id") != "4003" {
				t.Fatalf("unexpected unfav form: %v", r.Form)
			}
			_, _ = w.Write([]byte(`{"code":0}`))
		default:
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
	})

	ctx := context.Background()
	c.SetCookies(map[string]string{"SESSDATA": "sess", "bili_jct": "jct-2"})

	// 参数校验
	if err := c.RenameFavFolder(ctx, 0, "abc"); err == nil {
		t.Fatal("expected error for invalid mediaID")
	}
	if err := c.RenameFavFolder(ctx, 4001, "  "); err == nil {
		t.Fatal("expected error for blank title")
	}
	if err := c.DeleteFavFolder(ctx, 0); err == nil {
		t.Fatal("expected error for invalid mediaID")
	}
	if err := c.UnsubscribeFavFolder(ctx, -1); err == nil {
		t.Fatal("expected error for invalid mediaID")
	}

	if err := c.RenameFavFolder(ctx, 4001, " 改名后 "); err != nil {
		t.Fatalf("RenameFavFolder failed: %v", err)
	}
	renameErr = true
	if err := c.RenameFavFolder(ctx, 4001, "改名后"); err == nil || !strings.Contains(err.Error(), "默认收藏夹不可编辑") {
		t.Fatalf("expected default folder API message, got %v", err)
	}
	if err := c.DeleteFavFolder(ctx, 4002); err != nil {
		t.Fatalf("DeleteFavFolder failed: %v", err)
	}
	if err := c.UnsubscribeFavFolder(ctx, 4003); err != nil {
		t.Fatalf("UnsubscribeFavFolder failed: %v", err)
	}
	if len(gotPaths) != 4 {
		t.Fatalf("gotPaths = %v", gotPaths)
	}
}
