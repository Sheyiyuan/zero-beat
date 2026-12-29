package netease

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestParsePlaylistsSetsReadOnlyFromSubscribed(t *testing.T) {
	body := []byte(`{"code":200,"playlist":[
		{"id":101,"name":"我喜欢的音乐","trackCount":50,"subscribed":false,"specialType":5},
		{"id":202,"name":"自建歌单","trackCount":12,"subscribed":false,"specialType":0},
		{"id":303,"name":"收藏的别人歌单","trackCount":88,"subscribed":true,"specialType":0}
	]}`)
	lists, err := parsePlaylists(body)
	if err != nil {
		t.Fatalf("parsePlaylists failed: %v", err)
	}
	if len(lists) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(lists), lists)
	}
	if lists[0].ReadOnly || lists[0].RemoteID != "101" || lists[0].ID != "netease-pl-101" {
		t.Fatalf("liked playlist should be writable: %+v", lists[0])
	}
	if lists[1].ReadOnly || lists[1].RemoteID != "202" {
		t.Fatalf("owned playlist should be writable: %+v", lists[1])
	}
	if !lists[2].ReadOnly || lists[2].RemoteID != "303" || lists[2].Title != "收藏的别人歌单" {
		t.Fatalf("subscribed playlist should be ReadOnly: %+v", lists[2])
	}
}

func TestAddAndRemoveFromPlaylistSuccessAndCsrf(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "tok-pl-track"})
	if c.Session()["__csrf"] != "" {
		t.Fatalf("expected empty __csrf before write")
	}

	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/weapi/playlist/manipulate/tracks" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
			t.Fatalf("invalid weapi form: %v err=%v", r.Form, err)
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "__csrf=") || !strings.Contains(cookie, "os=pc") {
			t.Fatalf("missing required cookies: %q", cookie)
		}
		return `{"code":200,"count":1}`
	})

	ctx := context.Background()
	ref := source.Ref{Source: source.NetEase, ExternalID: "1891469546", Page: 1}
	if err := c.RemoveFromPlaylist(ctx, "987654", ref); err != nil {
		t.Fatalf("RemoveFromPlaylist failed: %v", err)
	}
	if c.Session()["__csrf"] == "" {
		t.Fatalf("expected __csrf populated after RemoveFromPlaylist")
	}
	if err := c.AddToPlaylist(ctx, "987654", ref); err != nil {
		t.Fatalf("AddToPlaylist failed: %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestRemoveFromPlaylistValidationAndAuthErrors(t *testing.T) {
	c := New()
	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		return `{"code":200}`
	})

	ctx := context.Background()
	// 1. 非网易云音源拒绝
	if err := c.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.Bilibili, ExternalID: "BV1xx"}); err == nil {
		t.Fatal("expected error for bilibili source")
	}
	// 2. 播客节目拒绝
	if err := c.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.NetEase, ExternalID: "program:77"}); err == nil || !strings.Contains(err.Error(), "播客") {
		t.Fatalf("expected podcast rejection, got %v", err)
	}
	// 3. 空或非数字曲目 ID 拒绝
	for _, badTrack := range []string{"", "   ", "abc", "0", "-5"} {
		if err := c.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.NetEase, ExternalID: badTrack}); err == nil {
			t.Fatalf("expected error for track ID %q", badTrack)
		}
	}
	// 4. 非法歌单 ID 拒绝
	for _, badPL := range []string{"", "abc", "0", "-1", "daily"} {
		if err := c.RemoveFromPlaylist(ctx, badPL, source.Ref{Source: source.NetEase, ExternalID: "12345"}); err == nil {
			t.Fatalf("expected error for playlist ID %q", badPL)
		}
	}
	// 5. 未登录拒绝
	if err := c.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.NetEase, ExternalID: "12345"}); err == nil {
		t.Fatal("expected error when logged out")
	}
	if calls != 0 {
		t.Fatalf("expected 0 HTTP calls on validation/not-logged-in failures, got %d", calls)
	}

	// 6. 301 / 302 / 401 -> ErrSessionExpired
	c.SetSession(map[string]string{"MUSIC_U": "tok-exp"})
	for _, code := range []string{"301", "302", "401"} {
		mockBrowseHTTP(t, func(r *http.Request) string {
			return `{"code":` + code + `,"msg":"需要登录"}`
		})
		err := c.RemoveFromPlaylist(ctx, "1001", source.Ref{Source: source.NetEase, ExternalID: "12345"})
		if !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("code=%s: err = %v, want ErrSessionExpired", code, err)
		}
	}
}

func TestCreatePlaylistPublicPrivateAndShapes(t *testing.T) {
	c := New()
	ctx := context.Background()

	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/weapi/playlist/create" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
			t.Fatalf("invalid weapi form: %v err=%v", r.Form, err)
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "__csrf=") || !strings.Contains(cookie, "os=pc") {
			t.Fatalf("missing required cookies: %q", cookie)
		}
		if calls == 1 {
			return `{"code":200,"id":555001,"playlist":{"id":555001,"name":"公开歌单"}}`
		}
		return `{"code":200,"playlist":{"id":555002}}`
	})

	// 空名称与未登录不发起请求
	if _, err := c.CreatePlaylist(ctx, "   ", false); err == nil {
		t.Fatal("expected error for blank title")
	}
	if _, err := c.CreatePlaylist(ctx, "公开歌单", false); err == nil {
		t.Fatal("expected error when logged out")
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0", calls)
	}

	c.SetSession(map[string]string{"MUSIC_U": "tok-create"})
	pl1, err := c.CreatePlaylist(ctx, " 公开歌单 ", false)
	if err != nil {
		t.Fatalf("CreatePlaylist(public): %v", err)
	}
	if pl1.Source != source.NetEase || pl1.ID != "netease-pl-555001" || pl1.RemoteID != "555001" || pl1.Title != "公开歌单" || pl1.ReadOnly {
		t.Fatalf("unexpected pl1: %+v", pl1)
	}

	pl2, err := c.CreatePlaylist(ctx, "私密收藏", true)
	if err != nil {
		t.Fatalf("CreatePlaylist(private): %v", err)
	}
	if pl2.Source != source.NetEase || pl2.ID != "netease-pl-555002" || pl2.RemoteID != "555002" || pl2.Title != "私密收藏" {
		t.Fatalf("unexpected pl2: %+v", pl2)
	}

	// 缺少歌单 ID 时报错
	mockBrowseHTTP(t, func(r *http.Request) string { return `{"code":200}` })
	if _, err := c.CreatePlaylist(ctx, "无ID", false); err == nil {
		t.Fatal("expected error when response omits playlist id")
	}

	// 301 / 401 -> ErrSessionExpired
	for _, code := range []string{"301", "401"} {
		mockBrowseHTTP(t, func(r *http.Request) string { return `{"code":` + code + `,"message":"未登录"}` })
		if _, err := c.CreatePlaylist(ctx, "测试", false); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("code=%s: err = %v, want ErrSessionExpired", code, err)
		}
	}
}

func TestRenamePlaylistEAPIAndErrors(t *testing.T) {
	c := New()
	ctx := context.Background()

	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Host != "interface3.music.163.com" || r.URL.Path != "/eapi/playlist/update/name" {
			t.Fatalf("unexpected url %s", r.URL.String())
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" {
			t.Fatalf("invalid eapi form: %v err=%v", r.Form, err)
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "MUSIC_U=tok-rename") || !strings.Contains(cookie, "__csrf=") || !strings.Contains(cookie, "os=pc") {
			t.Fatalf("missing eapi cookies: %q", cookie)
		}
		return `{"code":200}`
	})

	// 校验与未登录
	if err := c.RenamePlaylist(ctx, "bad", "新名字"); err == nil {
		t.Fatal("expected error for invalid playlist id")
	}
	if err := c.RenamePlaylist(ctx, "12345", "  "); err == nil {
		t.Fatal("expected error for empty title")
	}
	if err := c.RenamePlaylist(ctx, "12345", "新名字"); err == nil {
		t.Fatal("expected error when logged out")
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0", calls)
	}

	c.SetSession(map[string]string{"MUSIC_U": "tok-rename"})
	if err := c.RenamePlaylist(ctx, "12345", "  新歌单名  "); err != nil {
		t.Fatalf("RenamePlaylist failed: %v", err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}

	// 业务错误应透传消息
	mockBrowseHTTP(t, func(r *http.Request) string {
		return `{"code":400,"message":"该歌单不支持修改名称"}`
	})
	if err := c.RenamePlaylist(ctx, "12345", "重命名"); err == nil || !strings.Contains(err.Error(), "该歌单不支持修改名称") {
		t.Fatalf("expected API message preserved, got %v", err)
	}

	// 301 / 302 / 401 -> ErrSessionExpired
	for _, code := range []string{"301", "302", "401"} {
		mockBrowseHTTP(t, func(r *http.Request) string { return `{"code":` + code + `,"msg":"登录过期"}` })
		if err := c.RenamePlaylist(ctx, "12345", "重命名"); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("code=%s: err = %v, want ErrSessionExpired", code, err)
		}
	}
}

func TestDeleteAndUnsubscribePlaylist(t *testing.T) {
	c := New()
	ctx := context.Background()

	var paths []string
	mockBrowseHTTP(t, func(r *http.Request) string {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
			t.Fatalf("invalid weapi form: %v err=%v", r.Form, err)
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "__csrf=") || !strings.Contains(cookie, "os=pc") {
			t.Fatalf("missing required cookies: %q", cookie)
		}
		paths = append(paths, r.URL.Path)
		return `{"code":200}`
	})

	// 参数非法 & 未登录拒绝
	if err := c.DeletePlaylist(ctx, "abc"); err == nil {
		t.Fatal("expected invalid id error for DeletePlaylist")
	}
	if err := c.DeletePlaylist(ctx, "12345"); err == nil {
		t.Fatal("expected logged out error for DeletePlaylist")
	}
	if err := c.UnsubscribePlaylist(ctx, "0"); err == nil {
		t.Fatal("expected invalid id error for UnsubscribePlaylist")
	}
	if err := c.UnsubscribePlaylist(ctx, "12345"); err == nil {
		t.Fatal("expected logged out error for UnsubscribePlaylist")
	}
	if len(paths) != 0 {
		t.Fatalf("expected 0 HTTP calls, got %v", paths)
	}

	c.SetSession(map[string]string{"MUSIC_U": "tok-del"})
	if err := c.DeletePlaylist(ctx, "888001"); err != nil {
		t.Fatalf("DeletePlaylist failed: %v", err)
	}
	if err := c.UnsubscribePlaylist(ctx, "888002"); err != nil {
		t.Fatalf("UnsubscribePlaylist failed: %v", err)
	}
	if len(paths) != 2 || paths[0] != "/weapi/playlist/remove" || paths[1] != "/weapi/playlist/unsubscribe" {
		t.Fatalf("paths = %v, want [/weapi/playlist/remove /weapi/playlist/unsubscribe]", paths)
	}

	// 301 / 401 -> ErrSessionExpired
	for _, code := range []string{"301", "401"} {
		mockBrowseHTTP(t, func(r *http.Request) string { return `{"code":` + code + `}` })
		if err := c.DeletePlaylist(ctx, "888001"); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("DeletePlaylist code=%s: got %v, want ErrSessionExpired", code, err)
		}
		if err := c.UnsubscribePlaylist(ctx, "888002"); !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("UnsubscribePlaylist code=%s: got %v, want ErrSessionExpired", code, err)
		}
	}
}
