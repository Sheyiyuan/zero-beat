package netease

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func TestLikeTrackSuccessUnlikeAndCsrf(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "tok-like"})
	if c.Session()["__csrf"] != "" {
		t.Fatalf("expected empty __csrf before LikeTrack")
	}

	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/weapi/radio/like" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("params") == "" || r.Form.Get("encSecKey") == "" {
			t.Fatalf("invalid weapi form: %v err=%v", r.Form, err)
		}
		if !strings.Contains(r.Header.Get("Cookie"), "__csrf=") {
			t.Fatalf("missing __csrf cookie in request: %q", r.Header.Get("Cookie"))
		}
		return `{"code":200,"playlistId":999}`
	})

	ref := source.Ref{Source: source.NetEase, ExternalID: "123456", Page: 1}
	if err := c.LikeTrack(context.Background(), ref, true); err != nil {
		t.Fatalf("LikeTrack(true): %v", err)
	}
	if c.Session()["__csrf"] == "" {
		t.Fatalf("expected __csrf populated after LikeTrack")
	}
	if err := c.LikeTrack(context.Background(), ref, false); err != nil {
		t.Fatalf("LikeTrack(false): %v", err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestLikeTrackValidationAndAuthErrors(t *testing.T) {
	c := New()
	var calls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		calls++
		return `{"code":200}`
	})

	ctx := context.Background()
	// 1. 非网易云音源拒绝
	if err := c.LikeTrack(ctx, source.Ref{Source: source.Bilibili, ExternalID: "BV1xx"}, true); err == nil {
		t.Fatal("expected error for bilibili source")
	}
	// 2. 播客节目拒绝
	if err := c.LikeTrack(ctx, source.Ref{Source: source.NetEase, ExternalID: "program:77"}, true); err == nil || !strings.Contains(err.Error(), "播客") {
		t.Fatalf("expected podcast rejection, got %v", err)
	}
	// 3. 非数字 ID 拒绝
	if err := c.LikeTrack(ctx, source.Ref{Source: source.NetEase, ExternalID: "abc"}, true); err == nil {
		t.Fatal("expected error for non-numeric ID")
	}
	// 4. 未登录拒绝（不应发起 HTTP 请求）
	if err := c.LikeTrack(ctx, source.Ref{Source: source.NetEase, ExternalID: "12345"}, true); err == nil {
		t.Fatal("expected error when logged out")
	}
	if calls != 0 {
		t.Fatalf("expected 0 HTTP calls on validation/not-logged-in failures, got %d", calls)
	}

	// 5. 301 / 401 映射为 ErrSessionExpired
	c.SetSession(map[string]string{"MUSIC_U": "tok-exp"})
	for _, code := range []string{"301", "401"} {
		mockBrowseHTTP(t, func(r *http.Request) string {
			return `{"code":` + code + `,"msg":"需要登录"}`
		})
		err := c.LikeTrack(ctx, source.Ref{Source: source.NetEase, ExternalID: "12345"}, true)
		if !errors.Is(err, source.ErrSessionExpired) {
			t.Fatalf("code=%s: err = %v, want ErrSessionExpired", code, err)
		}
	}
}

func TestTrashFMTrackSuccessDefaultTimeAndErrors(t *testing.T) {
	c := New()
	c.SetSession(map[string]string{"MUSIC_U": "tok-trash"})

	var gotTimes []string
	var gotSongIDs []string
	mockBrowseHTTP(t, func(r *http.Request) string {
		if r.Method != http.MethodPost {
			t.Fatalf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/weapi/radio/trash/add" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("alg") != "RT" {
			t.Fatalf("alg = %q, want RT", q.Get("alg"))
		}
		gotSongIDs = append(gotSongIDs, q.Get("songId"))
		gotTimes = append(gotTimes, q.Get("time"))
		if !strings.Contains(r.Header.Get("Cookie"), "__csrf=") {
			t.Fatalf("missing __csrf cookie in request")
		}
		return `{"code":200}`
	})

	ctx := context.Background()
	ref := source.Ref{Source: source.NetEase, ExternalID: "556677", Page: 1}
	// playedSeconds <= 0 应回退为 25
	if err := c.TrashFMTrack(ctx, ref, 0); err != nil {
		t.Fatalf("TrashFMTrack(0): %v", err)
	}
	if err := c.TrashFMTrack(ctx, ref, 42); err != nil {
		t.Fatalf("TrashFMTrack(42): %v", err)
	}
	if len(gotTimes) != 2 || gotTimes[0] != "25" || gotTimes[1] != "42" {
		t.Fatalf("gotTimes = %v, want [25 42]", gotTimes)
	}
	if gotSongIDs[0] != "556677" || gotSongIDs[1] != "556677" {
		t.Fatalf("gotSongIDs = %v", gotSongIDs)
	}

	// 播客拒绝、非网易云拒绝
	if err := c.TrashFMTrack(ctx, source.Ref{Source: source.NetEase, ExternalID: "program:88"}, 10); err == nil {
		t.Fatal("expected podcast rejection")
	}
	if err := c.TrashFMTrack(ctx, source.Ref{Source: source.Bilibili, ExternalID: "BV1"}, 10); err == nil {
		t.Fatal("expected bilibili rejection")
	}

	// 401 -> ErrSessionExpired
	mockBrowseHTTP(t, func(r *http.Request) string {
		return `{"code":401,"message":"unauthorized"}`
	})
	if err := c.TrashFMTrack(ctx, ref, 15); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired on 401, got %v", err)
	}

	// 未登录拒绝
	c.Logout()
	if err := c.TrashFMTrack(ctx, ref, 15); err == nil {
		t.Fatal("expected error when logged out")
	}
}

func TestLikedTrackIDsFetchAccountAndCacheUID(t *testing.T) {
	c := New()
	ctx := context.Background()

	// 未登录
	if _, err := c.LikedTrackIDs(ctx); err == nil {
		t.Fatal("expected error when logged out")
	}

	c.SetSession(map[string]string{"MUSIC_U": "tok-ids"})
	var accountCalls, likeGetCalls int
	mockBrowseHTTP(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/weapi/nuser/account/get":
			accountCalls++
			return `{"code":200,"account":{"id":98765},"profile":{"userId":98765,"nickname":"Tester"}}`
		case "/weapi/song/like/get":
			likeGetCalls++
			return `{"code":200,"ids":[1001,2002,"3003",0]}`
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
			return ""
		}
	})

	ids, err := c.LikedTrackIDs(ctx)
	if err != nil {
		t.Fatalf("LikedTrackIDs first call: %v", err)
	}
	if accountCalls != 1 || likeGetCalls != 1 {
		t.Fatalf("calls = (account:%d, like:%d), want (1, 1)", accountCalls, likeGetCalls)
	}
	if len(ids) != 3 || !ids["1001"] || !ids["2002"] || !ids["3003"] {
		t.Fatalf("unexpected ids: %+v", ids)
	}

	// 二次调用应复用已缓存 UID，不再调用 account/get
	ids2, err := c.LikedTrackIDs(ctx)
	if err != nil {
		t.Fatalf("LikedTrackIDs second call: %v", err)
	}
	if accountCalls != 1 || likeGetCalls != 2 || !ids2["2002"] {
		t.Fatalf("calls = (account:%d, like:%d) ids=%+v", accountCalls, likeGetCalls, ids2)
	}

	// 301 -> ErrSessionExpired
	mockBrowseHTTP(t, func(r *http.Request) string {
		return `{"code":301}`
	})
	if _, err := c.LikedTrackIDs(ctx); !errors.Is(err, source.ErrSessionExpired) {
		t.Fatalf("expected ErrSessionExpired on 301, got %v", err)
	}
}
