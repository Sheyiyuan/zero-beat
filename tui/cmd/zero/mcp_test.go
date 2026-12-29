package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/daemon"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func TestMCPAllRegisteredToolsAndAnnotations(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	server := newMCPServer(func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	if initRes := clientSession.InitializeResult(); initRes == nil || !strings.Contains(initRes.Instructions, "zero daemon") {
		t.Fatalf("unexpected MCP instructions: %+v", initRes)
	}

	list, err := clientSession.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantTools := map[string]bool{
		// Core 与账号
		"zero_core_info":     true,
		"zero_core_shutdown": false,
		"zero_auth_reload":   false,
		// 播放状态、队列与事件
		"zero_player_state": true,
		"zero_player_queue": true,
		"zero_events_read":  true,
		// 播放历史与听歌统计
		"zero_history_recent": true,
		"zero_history_events": true,
		"zero_history_stats":  true,
		// 内容、电台与浏览
		"zero_content_comments": true,
		"zero_content_related":  true,
		"zero_browse_roots":     true,
		"zero_browse_page":      true,
		"zero_browse_parse":     true,
		"zero_browse_profiles":  true,
		// 播放控制与队列操作
		"zero_player_play":         false,
		"zero_player_fm":           false,
		"zero_player_like":         false,
		"zero_player_fm_trash":     false,
		"zero_player_enqueue":      false,
		"zero_player_insert_next":  false,
		"zero_player_pause":        false,
		"zero_player_resume":       false,
		"zero_player_toggle":       false,
		"zero_player_stop":         false,
		"zero_player_next":         false,
		"zero_player_prev":         false,
		"zero_player_seek":         false,
		"zero_player_volume":       false,
		"zero_player_speed":        false,
		"zero_player_mode":         false,
		"zero_player_queue_remove": false,
		"zero_player_queue_move":   false,
		"zero_player_queue_clear":  false,
		// 设置
		"zero_settings_get": true,
		"zero_settings_set": false,
		// 搜索、链接解析与曲库
		"zero_search_local":                true,
		"zero_search_query":                true,
		"zero_search_semantic":             true,
		"zero_source_open_link":            true,
		"zero_library_playlists":           true,
		"zero_library_songs":               true,
		"zero_library_alias_get":           true,
		"zero_library_alias_set":           false,
		"zero_library_lyrics_get":          true,
		"zero_library_tags_get":            true,
		"zero_library_tags_set":            false,
		"zero_library_tags_untagged":       true,
		"zero_library_tags_list":           true,
		"zero_library_batch":               false,
		"zero_library_batch_start":         false,
		"zero_library_remote":              true,
		"zero_library_import_remote":       false,
		"zero_library_refs":                true,
		"zero_library_refs_set":            false,
		"zero_library_create":              false,
		"zero_library_rename":              false,
		"zero_library_delete":              false,
		"zero_library_refresh":             false,
		"zero_library_unlock":              false,
		"zero_library_import_browse":       false,
		"zero_library_playlist_manage":     true,
		"zero_library_playlist_hide":       false,
		"zero_library_video_parts":         true,
		"zero_library_playlist_parts_mode": false,
	}

	gotTools := make(map[string]*mcp.Tool, len(list.Tools))
	for _, tool := range list.Tools {
		gotTools[tool.Name] = tool
	}
	if len(gotTools) != len(wantTools) {
		t.Fatalf("registered %d tools, want %d", len(gotTools), len(wantTools))
	}
	for name, wantReadOnly := range wantTools {
		tool := gotTools[name]
		if tool == nil || tool.Annotations == nil {
			t.Fatalf("missing tool or annotations for %q: %+v", name, tool)
		}
		if tool.Annotations.ReadOnlyHint != wantReadOnly {
			t.Fatalf("tool %q ReadOnlyHint = %v, want %v", name, tool.Annotations.ReadOnlyHint, wantReadOnly)
		}
	}
}

func TestMCPContentAndRadioTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type invocation struct {
		method string
		params json.RawMessage
	}
	calls := make(chan invocation, 5)
	server := newMCPServer(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		calls <- invocation{method, params}
		if method == "content.comments" && string(params) == "{}" {
			return nil, errors.New("音源不可用")
		}
		return json.RawMessage(`{"fixture":true}`), nil
	})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	radioTrack := map[string]any{"source": "netease", "external_id": "program:2066770638"}
	for _, tc := range []struct {
		tool, method string
		args         map[string]any
		wantError    bool
	}{
		{"zero_content_comments", "content.comments", nil, true},
		{"zero_content_comments", "content.comments", map[string]any{"track_ref": radioTrack, "comment_id": "9007199254740993", "page": 2, "compact": true, "include_replies": false}, false},
		{"zero_content_comments", "content.comments", map[string]any{"include_replies": true}, false},
		{"zero_content_related", "content.related", map[string]any{"track_ref": radioTrack, "size": 6}, false},
		{"zero_browse_roots", "browse.roots", map[string]any{"source": "netease"}, false},
		{"zero_browse_page", "browse.page", map[string]any{"browse_ref": map[string]any{"source": "netease", "kind": "radios"}, "page": 2}, false},
		{"zero_browse_page", "browse.page", map[string]any{"browse_ref": map[string]any{"source": "bilibili", "kind": "ranking", "id": "3"}, "page": 1}, false},
		{"zero_player_play", "player.play", map[string]any{"track_ref": radioTrack}, false},
		{"zero_player_fm", "player.fm", map[string]any{"source": "netease"}, false},
		{"zero_player_like", "player.like", map[string]any{"song_id": "netease:1001:1", "like": true}, false},
		{"zero_player_fm_trash", "player.fm_trash", map[string]any{"skip": true}, false},
		{"zero_library_import_browse", "library.import_browse", map[string]any{"browse_ref": map[string]any{"source": "bilibili", "kind": "ranking", "id": "3"}, "title": "音乐榜"}, false},
	} {
		request := &mcp.CallToolParams{Name: tc.tool}
		if tc.args != nil {
			request.Arguments = tc.args
		}
		reply, err := clientSession.CallTool(ctx, request)
		if err != nil || reply.IsError != tc.wantError {
			t.Fatalf("call %s: %+v, %v", tc.tool, reply, err)
		}
		select {
		case actual := <-calls:
			if actual.method != tc.method {
				t.Fatalf("%s routed to %s", tc.tool, actual.method)
			}
			var args map[string]any
			if err := json.Unmarshal(actual.params, &args); err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(tc.args)
			got, _ := json.Marshal(args)
			if tc.args == nil {
				want = []byte("{}")
			}
			if string(got) != string(want) {
				t.Fatalf("%s sent %s, want %s", tc.tool, got, want)
			}
		case <-ctx.Done():
			t.Fatalf("call %s did not reach Zero", tc.tool)
		}
		if !tc.wantError {
			payload, _ := json.Marshal(reply.StructuredContent)
			if string(payload) != `{"fixture":true}` || len(reply.Content) != 1 {
				t.Fatalf("%s returned unexpected contents: %+v", tc.tool, reply)
			}
		}
	}
}

func TestMCPExpandedToolsParameterForwarding(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	type invocation struct {
		method string
		params json.RawMessage
	}
	calls := make(chan invocation, 64)
	server := newMCPServer(func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		calls <- invocation{method, params}
		if method == "player.state" {
			return json.RawMessage(`{"position_ms":20000,"duration_ms":60000}`), nil
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	directCases := []struct {
		tool   string
		method string
		args   map[string]any
		want   map[string]any
	}{
		{"zero_core_info", "core.info", nil, map[string]any{}},
		{"zero_core_shutdown", "core.shutdown", nil, map[string]any{}},
		{"zero_auth_reload", "auth.reload", nil, map[string]any{}},
		{"zero_player_toggle", "player.toggle", nil, map[string]any{}},
		{"zero_player_stop", "player.stop", nil, map[string]any{}},
		{"zero_player_prev", "player.prev", nil, map[string]any{}},
		{"zero_player_seek", "player.seek", map[string]any{"position_ms": 30000}, map[string]any{"position_ms": 30000}},
		{"zero_player_volume", "player.volume", map[string]any{"volume": 0.75}, map[string]any{"volume": 0.75}},
		{"zero_player_speed", "player.speed", map[string]any{"speed": 1.25}, map[string]any{"speed": 1.25}},
		{"zero_player_mode", "player.mode", map[string]any{"mode": "shuffle"}, map[string]any{"mode": "shuffle"}},
		{"zero_player_queue_remove", "player.queue_remove", map[string]any{"index": 0, "queue_revision": "r1"}, map[string]any{"index": 0, "queue_revision": "r1"}},
		{"zero_player_queue_move", "player.queue_move", map[string]any{"index": 0, "delta": 2, "queue_revision": "r2"}, map[string]any{"index": 0, "delta": 2, "queue_revision": "r2"}},
		{"zero_player_queue_clear", "player.queue_clear", nil, map[string]any{}},
		{"zero_settings_get", "settings.get", nil, map[string]any{}},
		{"zero_settings_set", "settings.set", map[string]any{"key": "quality", "value": "lossless"}, map[string]any{"key": "quality", "value": "lossless"}},
		{"zero_settings_set", "settings.set", map[string]any{"key": "speed", "value": 1.5}, map[string]any{"key": "speed", "value": 1.5}},
		{"zero_search_local", "search.local", map[string]any{"query": "夜曲", "playlist_id": "pl1", "offset": 5, "limit": 20}, map[string]any{"query": "夜曲", "playlist_id": "pl1", "offset": 5, "limit": 20}},
		{"zero_search_query", "search.query", map[string]any{"query": "周杰伦", "source": "netease", "page": 2}, map[string]any{"query": "周杰伦", "source": "netease", "page": 2}},
		{"zero_search_query", "search.query", map[string]any{"query": "深夜电台", "source": "netease", "kind": "radio", "page": 1}, map[string]any{"query": "深夜电台", "source": "netease", "kind": "radio", "page": 1}},
		{"zero_source_open_link", "source.open_link", map[string]any{"text": "BV1xx411c7mD"}, map[string]any{"text": "BV1xx411c7mD"}},
		{"zero_library_playlists", "library.playlists", nil, map[string]any{}},
		{"zero_library_songs", "library.songs", map[string]any{"playlist_id": "pl1", "offset": 10, "limit": 30}, map[string]any{"playlist_id": "pl1", "offset": 10, "limit": 30}},
		{"zero_library_create", "library.create", map[string]any{"title": "工作歌单", "kind": "mixin", "refs": []string{"a", "b"}}, map[string]any{"title": "工作歌单", "kind": "mixin", "refs": []string{"a", "b"}}},
		{"zero_library_create", "library.create", map[string]any{"title": "云端隐私单", "kind": "cloud", "source": "netease", "private": true}, map[string]any{"title": "云端隐私单", "kind": "cloud", "source": "netease", "private": true}},
		{"zero_library_rename", "library.rename", map[string]any{"playlist_id": "pl1", "title": "新名字"}, map[string]any{"playlist_id": "pl1", "title": "新名字"}},
		{"zero_library_rename", "library.rename", map[string]any{"playlist_id": "netease-pl-1", "title": "云端新名", "sync_cloud": true}, map[string]any{"playlist_id": "netease-pl-1", "title": "云端新名", "sync_cloud": true}},
		{"zero_library_delete", "library.delete", map[string]any{"playlist_id": "pl1"}, map[string]any{"playlist_id": "pl1"}},
		{"zero_library_delete", "library.delete", map[string]any{"playlist_id": "netease-pl-1", "sync_cloud": true}, map[string]any{"playlist_id": "netease-pl-1", "sync_cloud": true}},
		{"zero_library_delete", "library.delete", map[string]any{"playlist_id": "netease-pl-2", "unsubscribe": true}, map[string]any{"playlist_id": "netease-pl-2", "unsubscribe": true}},
		{"zero_library_refresh", "library.refresh", map[string]any{"playlist_id": "pl1"}, map[string]any{"playlist_id": "pl1"}},
		{"zero_library_lyrics_get", "library.lyrics.get", map[string]any{"song_id": "netease:1001", "fetch": false}, map[string]any{"song_id": "netease:1001", "fetch": false}},
		{"zero_library_tags_get", "library.tags.get", map[string]any{"song_id": "netease:1001"}, map[string]any{"song_id": "netease:1001"}},
		{"zero_library_tags_set", "library.tags.set", map[string]any{"song_id": "netease:1001", "tags": []string{"深夜", "民谣"}, "summary": "温柔民谣", "instrumental": false, "energy": "low"}, map[string]any{"song_id": "netease:1001", "tags": []string{"深夜", "民谣"}, "summary": "温柔民谣", "instrumental": false, "energy": "low"}},
		{"zero_library_tags_set", "library.tags.set", map[string]any{"items": []map[string]any{{"song_id": "netease:1001", "tags": []string{"深夜"}, "energy": "low"}}}, map[string]any{"items": []map[string]any{{"song_id": "netease:1001", "tags": []string{"深夜"}, "energy": "low"}}}},
		{"zero_library_tags_untagged", "library.tags.untagged", map[string]any{"playlist_id": "pl1", "limit": 20, "offset": 5}, map[string]any{"playlist_id": "pl1", "limit": 20, "offset": 5}},
		{"zero_library_tags_list", "library.tags.list", map[string]any{"playlist_id": "pl1", "limit": 30}, map[string]any{"playlist_id": "pl1", "limit": 30}},
		{"zero_library_alias_get", "library.alias.get", map[string]any{"song_id": "bilibili:BV1xx411c7mD:1"}, map[string]any{"song_id": "bilibili:BV1xx411c7mD:1"}},
		{"zero_library_alias_set", "library.alias.set", map[string]any{"song_id": "bilibili:BV1xx411c7mD:1", "custom_title": "晴天"}, map[string]any{"song_id": "bilibili:BV1xx411c7mD:1", "custom_title": "晴天"}},
		{"zero_library_alias_set", "library.alias.set", map[string]any{"song_id": "bilibili:BV1xx411c7mD:1", "custom_title": ""}, map[string]any{"song_id": "bilibili:BV1xx411c7mD:1", "custom_title": ""}},
		{"zero_library_batch", "library.batch", map[string]any{"action": "play", "playlist_id": "pl1"}, map[string]any{"action": "play", "playlist_id": "pl1"}},
		{"zero_library_batch_start", "library.batch.start", map[string]any{"action": "add", "target": "pl2", "song_ids": []string{"netease:1001:1"}}, map[string]any{"action": "add", "target": "pl2", "song_ids": []string{"netease:1001:1"}}},
		{"zero_library_batch_start", "library.batch.start", map[string]any{"action": "remove", "target": "cloud:netease:123", "song_ids": []string{"netease:1001:1"}}, map[string]any{"action": "remove", "target": "cloud:netease:123", "song_ids": []string{"netease:1001:1"}}},
		{"zero_library_batch_start", "library.batch.start", map[string]any{"action": "remove", "target": "netease-pl-123", "sync_cloud": true, "song_ids": []string{"netease:1001:1"}}, map[string]any{"action": "remove", "target": "netease-pl-123", "sync_cloud": true, "song_ids": []string{"netease:1001:1"}}},
		{"zero_library_remote", "library.remote", map[string]any{"source": "bilibili", "write": true}, map[string]any{"source": "bilibili", "write": true}},
		{"zero_library_import_remote", "library.import_remote", map[string]any{"remote": map[string]any{"id": "bili-watchlater", "source": "bilibili", "remote_id": "watchlater", "title": "稍后再看"}}, map[string]any{"remote": map[string]any{"id": "bili-watchlater", "source": "bilibili", "remote_id": "watchlater", "title": "稍后再看"}}},
		{"zero_library_refs", "library.refs", map[string]any{"playlist_id": "mix1"}, map[string]any{"playlist_id": "mix1"}},
		{"zero_library_refs_set", "library.refs.set", map[string]any{"playlist_id": "mix1", "refs": []string{"pl1", "pl2"}}, map[string]any{"playlist_id": "mix1", "refs": []string{"pl1", "pl2"}}},
		{"zero_library_unlock", "library.unlock", map[string]any{"playlist_id": "bili-fav-1"}, map[string]any{"playlist_id": "bili-fav-1"}},
		{"zero_search_semantic", "search.semantic", map[string]any{"query": "雨后的长街", "tags": []string{"深夜"}, "match_any_tag": true, "instrumental": false, "energy": "low", "playlist_id": "pl1", "source": "netease", "has_lyrics": true, "limit": 10, "offset": 2}, map[string]any{"query": "雨后的长街", "tags": []string{"深夜"}, "match_any_tag": true, "instrumental": false, "energy": "low", "playlist_id": "pl1", "source": "netease", "has_lyrics": true, "limit": 10, "offset": 2}},
		{"zero_history_recent", "history.recent", map[string]any{"limit": 20, "offset": 5, "dedupe": false}, map[string]any{"limit": 20, "offset": 5, "dedupe": false}},
		{"zero_history_events", "history.events", map[string]any{"limit": 50, "offset": 10, "song_id": "netease:1001:1", "play_id": "play-1", "event_type": "replay", "since_ms": 1700000000000, "until_ms": 1700009000000}, map[string]any{"limit": 50, "offset": 10, "song_id": "netease:1001:1", "play_id": "play-1", "event_type": "replay", "since_ms": 1700000000000, "until_ms": 1700009000000}},
		{"zero_history_stats", "history.stats", map[string]any{"since_ms": 1700000000000, "until_ms": 1700009000000, "top_limit": 15}, map[string]any{"since_ms": 1700000000000, "until_ms": 1700009000000, "top_limit": 15}},
	}

	for _, tc := range directCases {
		req := &mcp.CallToolParams{Name: tc.tool}
		if tc.args != nil {
			req.Arguments = tc.args
		}
		reply, err := clientSession.CallTool(ctx, req)
		if err != nil || reply.IsError {
			t.Fatalf("call %s failed: reply=%+v err=%v", tc.tool, reply, err)
		}
		actual := <-calls
		if actual.method != tc.method {
			t.Fatalf("%s routed to %s, want %s", tc.tool, actual.method, tc.method)
		}
		wantBytes, _ := json.Marshal(tc.want)
		var gotObj map[string]any
		if err := json.Unmarshal(actual.params, &gotObj); err != nil {
			t.Fatalf("%s invalid params json %s: %v", tc.tool, actual.params, err)
		}
		gotBytes, _ := json.Marshal(gotObj)
		if string(gotBytes) != string(wantBytes) {
			t.Fatalf("%s sent %s, want %s", tc.tool, gotBytes, wantBytes)
		}
	}

	// 测试 zero_player_seek 的 delta_ms 相对跳转计算。
	reply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_player_seek",
		Arguments: map[string]any{"delta_ms": -5000},
	})
	if err != nil || reply.IsError {
		t.Fatalf("zero_player_seek delta_ms failed: %+v %v", reply, err)
	}
	first := <-calls
	second := <-calls
	if first.method != "player.state" || second.method != "player.seek" {
		t.Fatalf("delta seek routed to %s then %s", first.method, second.method)
	}
	if string(second.params) != `{"position_ms":15000}` {
		t.Fatalf("delta seek params = %s, want {\"position_ms\":15000}", second.params)
	}

	// 同时提供 position_ms 与 delta_ms 应报错。
	reply, err = clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_player_seek",
		Arguments: map[string]any{"position_ms": 1000, "delta_ms": 500},
	})
	if err != nil || !reply.IsError {
		t.Fatalf("expected error when both position_ms and delta_ms set: %+v %v", reply, err)
	}

	// 测试 zero_player_volume 同时设置 volume 与 muted。
	reply, err = clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_player_volume",
		Arguments: map[string]any{"volume": 0.4, "muted": true},
	})
	if err != nil || reply.IsError {
		t.Fatalf("zero_player_volume volume+muted failed: %+v %v", reply, err)
	}
	volCall := <-calls
	muteCall := <-calls
	if volCall.method != "player.volume" || string(volCall.params) != `{"volume":0.4}` {
		t.Fatalf("unexpected volume call: %s %s", volCall.method, volCall.params)
	}
	if muteCall.method != "settings.set" || string(muteCall.params) != `{"key":"muted","value":true}` {
		t.Fatalf("unexpected mute call: %s %s", muteCall.method, muteCall.params)
	}
}

func TestMCPAutoStartsHeadlessDaemonAndCallsRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	var startCount atomic.Int32
	daemonDone := make(chan error, 1)
	daemonCtx, daemonCancel := context.WithCancel(ctx)
	defer daemonCancel()

	ensureOpts := control.EnsureOptions{
		StartTimeout: 5 * time.Second,
		PollInterval: 20 * time.Millisecond,
		StartFunc: func(_ context.Context, _ string, _ []string) error {
			startCount.Add(1)
			d, err := daemon.New(daemonCtx, daemon.Options{
				DataDir:      dir,
				Version:      "1.0.0-mcp-test",
				DisableAudio: true,
				DisableTray:  true,
				DisableMPRIS: true,
			})
			if err != nil {
				return err
			}
			go func() {
				daemonDone <- d.Run(daemonCtx)
			}()
			return nil
		},
	}

	server := newMCPServer(newDaemonMCPRPC(dir, ensureOpts))
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	// 未运行时调用 zero_core_shutdown 不应自动拉起 daemon。
	shutdownReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "zero_core_shutdown"})
	if err != nil || !shutdownReply.IsError {
		t.Fatalf("shutdown when stopped should return tool error: reply=%+v err=%v", shutdownReply, err)
	}
	if got := startCount.Load(); got != 0 {
		t.Fatalf("startCount = %d after shutdown on stopped daemon, want 0", got)
	}

	// 调用 zero_core_info 应自动拉起无头 daemon 并返回正确元信息。
	infoReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "zero_core_info"})
	if err != nil || infoReply.IsError {
		t.Fatalf("zero_core_info failed: reply=%+v err=%v", infoReply, err)
	}
	if got := startCount.Load(); got != 1 {
		t.Fatalf("startCount = %d, want 1", got)
	}
	infoBytes, _ := json.Marshal(infoReply.StructuredContent)
	var info control.CoreInfo
	if err := json.Unmarshal(infoBytes, &info); err != nil {
		t.Fatalf("unmarshal core.info: %v (%s)", err, infoBytes)
	}
	if info.Version != "1.0.0-mcp-test" || info.DataDir != dir {
		t.Fatalf("unexpected core.info: %+v", info)
	}

	// 验证曲库写/读闭环与设置读写。
	createReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_create",
		Arguments: map[string]any{"title": "MCP 测试歌单"},
	})
	if err != nil || createReply.IsError {
		t.Fatalf("zero_library_create failed: %+v %v", createReply, err)
	}
	createBytes, _ := json.Marshal(createReply.StructuredContent)
	var created struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(createBytes, &created); err != nil || created.ID == "" || created.Title != "MCP 测试歌单" {
		t.Fatalf("unexpected created playlist: %s (%v)", createBytes, err)
	}

	renameReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_rename",
		Arguments: map[string]any{"playlist_id": created.ID, "title": "MCP 重命名歌单"},
	})
	if err != nil || renameReply.IsError {
		t.Fatalf("zero_library_rename failed: %+v %v", renameReply, err)
	}

	volReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_player_volume",
		Arguments: map[string]any{"volume": 0.65, "muted": true},
	})
	if err != nil || volReply.IsError {
		t.Fatalf("zero_player_volume failed: %+v %v", volReply, err)
	}
	settingsReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "zero_settings_get"})
	if err != nil || settingsReply.IsError {
		t.Fatalf("zero_settings_get failed: %+v %v", settingsReply, err)
	}
	settingsBytes, _ := json.Marshal(settingsReply.StructuredContent)
	var settings struct {
		Volume float64 `json:"volume"`
		Muted  bool    `json:"muted"`
	}
	if err := json.Unmarshal(settingsBytes, &settings); err != nil || settings.Volume != 0.65 || !settings.Muted {
		t.Fatalf("unexpected settings after volume+muted: %s (%v)", settingsBytes, err)
	}

	deleteReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_delete",
		Arguments: map[string]any{"playlist_id": created.ID},
	})
	if err != nil || deleteReply.IsError {
		t.Fatalf("zero_library_delete failed: %+v %v", deleteReply, err)
	}

	// 通过 zero_core_shutdown 优雅关闭无头 daemon。
	stopReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{Name: "zero_core_shutdown"})
	if err != nil || stopReply.IsError {
		t.Fatalf("zero_core_shutdown failed: %+v %v", stopReply, err)
	}
	select {
	case runErr := <-daemonDone:
		if runErr != nil {
			t.Fatalf("daemon exited with error: %v", runErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("daemon did not exit after zero_core_shutdown")
	}
	if got := startCount.Load(); got != 1 {
		t.Fatalf("daemon was started %d times, want 1", got)
	}
}

func TestMCPSemanticAndLyricsEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	dir := t.TempDir()
	daemonCtx, daemonCancel := context.WithCancel(ctx)
	defer daemonCancel()

	d, err := daemon.New(daemonCtx, daemon.Options{
		DataDir:      dir,
		Version:      "1.0.0-mcp-semantic-test",
		DisableAudio: true,
		DisableTray:  true,
		DisableMPRIS: true,
	})
	if err != nil {
		t.Fatalf("daemon.New: %v", err)
	}
	song := store.NormalizeSong(store.Song{
		Source:   "netease",
		RemoteID: "8899",
		Title:    "深夜晴空",
		Artist:   "测试乐队",
		Album:    "晚风专辑",
		Duration: 200,
	})
	if _, err := d.Session().Store().UpsertSong(song); err != nil {
		t.Fatalf("UpsertSong: %v", err)
	}
	if err := d.Session().Store().SaveLyricCache(store.LyricCacheEntry{
		SongID:    song.ID,
		PlainText: "晚风拂过城市的屋顶\n繁星落进静谧的梦境",
		SyncedLRC: "[00:01.000]晚风拂过城市的屋顶\n[00:06.000]繁星落进静谧的梦境",
		Source:    "netease",
		Scope:     string(store.BindingAuto),
		FetchedAt: time.Now(),
	}); err != nil {
		t.Fatalf("SaveLyricCache: %v", err)
	}

	daemonDone := make(chan error, 1)
	go func() {
		daemonDone <- d.Run(daemonCtx)
	}()
	t.Cleanup(func() {
		daemonCancel()
		_ = d.Close()
		select {
		case <-daemonDone:
		case <-time.After(3 * time.Second):
		}
	})

	server := newMCPServer(newDaemonMCPRPC(dir, control.EnsureOptions{}))
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := mcp.NewClient(&mcp.Implementation{Name: "zero-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	// 1. zero_library_tags_untagged 应列出未打标的曲目。
	untaggedReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_tags_untagged",
		Arguments: map[string]any{"limit": 10},
	})
	if err != nil || untaggedReply.IsError {
		t.Fatalf("zero_library_tags_untagged failed: %+v %v", untaggedReply, err)
	}
	untaggedBytes, _ := json.Marshal(untaggedReply.StructuredContent)
	var untagged struct {
		Total int `json:"total"`
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal(untaggedBytes, &untagged); err != nil || untagged.Total != 1 || len(untagged.Items) != 1 || untagged.Items[0].ID != song.ID {
		t.Fatalf("unexpected untagged result: %s (%v)", untaggedBytes, err)
	}

	// 2. zero_library_tags_set 写入标签，再用 zero_library_tags_get 读回验证。
	setReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "zero_library_tags_set",
		Arguments: map[string]any{
			"song_id":      song.ID,
			"tags":         []string{"晚风", "治愈"},
			"summary":      "适合夜晚放松的治愈系歌曲",
			"instrumental": false,
			"energy":       "low",
		},
	})
	if err != nil || setReply.IsError {
		t.Fatalf("zero_library_tags_set failed: %+v %v", setReply, err)
	}

	tagsReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_tags_get",
		Arguments: map[string]any{"song_id": song.ID},
	})
	if err != nil || tagsReply.IsError {
		t.Fatalf("zero_library_tags_get failed: %+v %v", tagsReply, err)
	}
	tagsBytes, _ := json.Marshal(tagsReply.StructuredContent)
	if !strings.Contains(string(tagsBytes), `"found":true`) || !strings.Contains(string(tagsBytes), "晚风") {
		t.Fatalf("unexpected tags_get result: %s", tagsBytes)
	}

	// 2.5 zero_library_tags_list 聚合标签词频与属性统计。
	facetsReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_tags_list",
		Arguments: map[string]any{"limit": 10},
	})
	if err != nil || facetsReply.IsError {
		t.Fatalf("zero_library_tags_list failed: %+v %v", facetsReply, err)
	}
	facetsBytes, _ := json.Marshal(facetsReply.StructuredContent)
	if !strings.Contains(string(facetsBytes), `"tagged_count":1`) || !strings.Contains(string(facetsBytes), `"vocal_count":1`) || !strings.Contains(string(facetsBytes), "晚风") {
		t.Fatalf("unexpected tags_list result: %s", facetsBytes)
	}

	// 3. zero_library_lyrics_get 读取已缓存歌词。
	lyrReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_lyrics_get",
		Arguments: map[string]any{"song_id": song.ID, "fetch": false},
	})
	if err != nil || lyrReply.IsError {
		t.Fatalf("zero_library_lyrics_get failed: %+v %v", lyrReply, err)
	}
	lyrBytes, _ := json.Marshal(lyrReply.StructuredContent)
	if !strings.Contains(string(lyrBytes), `"cached":true`) || !strings.Contains(string(lyrBytes), "繁星落进静谧的梦境") {
		t.Fatalf("unexpected lyrics_get result: %s", lyrBytes)
	}

	// 4. zero_search_semantic 按中文歌词检索并验证返回 song_id、track_ref 与 lyric_snippet。
	semReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "zero_search_semantic",
		Arguments: map[string]any{
			"query":      "静谧的梦境",
			"has_lyrics": true,
		},
	})
	if err != nil || semReply.IsError {
		t.Fatalf("zero_search_semantic failed: %+v %v", semReply, err)
	}
	semBytes, _ := json.Marshal(semReply.StructuredContent)
	var sem struct {
		Total int `json:"total"`
		Items []struct {
			SongID        string   `json:"song_id"`
			MatchedFields []string `json:"matched_fields"`
			LyricSnippet  string   `json:"lyric_snippet"`
			TrackRef      struct {
				Source     string `json:"source"`
				ExternalID string `json:"external_id"`
			} `json:"track_ref"`
		} `json:"items"`
	}
	if err := json.Unmarshal(semBytes, &sem); err != nil || sem.Total != 1 || len(sem.Items) != 1 {
		t.Fatalf("unexpected semantic search result: %s (%v)", semBytes, err)
	}
	if sem.Items[0].SongID != song.ID || sem.Items[0].TrackRef.ExternalID != "8899" || !strings.Contains(sem.Items[0].LyricSnippet, "静谧的梦境") {
		t.Fatalf("unexpected semantic search hit: %+v", sem.Items[0])
	}

	// 5. zero_library_alias_set / zero_library_alias_get 设置并清除歌名别名。
	aliasSetReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_alias_set",
		Arguments: map[string]any{"song_id": song.ID, "custom_title": "晴空"},
	})
	if err != nil || aliasSetReply.IsError {
		t.Fatalf("zero_library_alias_set failed: %+v %v", aliasSetReply, err)
	}
	aliasGetReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_alias_get",
		Arguments: map[string]any{"song_id": song.ID},
	})
	if err != nil || aliasGetReply.IsError {
		t.Fatalf("zero_library_alias_get failed: %+v %v", aliasGetReply, err)
	}
	aliasBytes, _ := json.Marshal(aliasGetReply.StructuredContent)
	if !strings.Contains(string(aliasBytes), `"custom_title":"晴空"`) || !strings.Contains(string(aliasBytes), `"original_title":"深夜晴空"`) {
		t.Fatalf("unexpected alias_get result: %s", aliasBytes)
	}

	clearAliasReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_alias_set",
		Arguments: map[string]any{"song_id": song.ID, "custom_title": ""},
	})
	if err != nil || clearAliasReply.IsError {
		t.Fatalf("zero_library_alias_set clear failed: %+v %v", clearAliasReply, err)
	}
	clearBytes, _ := json.Marshal(clearAliasReply.StructuredContent)
	if !strings.Contains(string(clearBytes), `"display_title":"深夜晴空"`) {
		t.Fatalf("unexpected clear alias result: %s", clearBytes)
	}

	// 6. zero_source_open_link 识别 B 站合集链接为 browse。
	linkReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_source_open_link",
		Arguments: map[string]any{"text": "https://space.bilibili.com/123/channel/collectiondetail?sid=456"},
	})
	if err != nil || linkReply.IsError {
		t.Fatalf("zero_source_open_link failed: %+v %v", linkReply, err)
	}
	linkBytes, _ := json.Marshal(linkReply.StructuredContent)
	if !strings.Contains(string(linkBytes), `"kind":"browse"`) || !strings.Contains(string(linkBytes), `"kind":"season"`) {
		t.Fatalf("unexpected open_link browse result: %s", linkBytes)
	}

	// 7. zero_auth_reload 正常执行并返回账号摘要。
	authReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "zero_auth_reload",
	})
	if err != nil || authReply.IsError {
		t.Fatalf("zero_auth_reload failed: %+v %v", authReply, err)
	}
	authBytes, _ := json.Marshal(authReply.StructuredContent)
	if !strings.Contains(string(authBytes), `"reloaded"`) || !strings.Contains(string(authBytes), `"accounts"`) {
		t.Fatalf("unexpected auth_reload result: %s", authBytes)
	}

	// 8. zero_library_playlist_manage / zero_library_playlist_hide 端到端闭环。
	pl, err := d.Session().Store().CreatePlaylist("管理测试")
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := d.Session().Store().AddSongToPlaylist(pl.ID, song); err != nil {
		t.Fatalf("AddSongToPlaylist: %v", err)
	}
	hideReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "zero_library_playlist_hide",
		Arguments: map[string]any{
			"playlist_id": pl.ID,
			"song_id":     song.ID,
			"hidden":      true,
		},
	})
	if err != nil || hideReply.IsError {
		t.Fatalf("zero_library_playlist_hide failed: %+v %v", hideReply, err)
	}
	manageReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_library_playlist_manage",
		Arguments: map[string]any{"playlist_id": pl.ID},
	})
	if err != nil || manageReply.IsError {
		t.Fatalf("zero_library_playlist_manage failed: %+v %v", manageReply, err)
	}
	manageBytes, _ := json.Marshal(manageReply.StructuredContent)
	if !strings.Contains(string(manageBytes), `"total_hidden":1`) || !strings.Contains(string(manageBytes), `"hidden":true`) {
		t.Fatalf("unexpected playlist_manage result: %s", manageBytes)
	}
	unhideReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "zero_library_playlist_hide",
		Arguments: map[string]any{
			"playlist_id": pl.ID,
			"song_id":     song.ID,
			"hidden":      false,
		},
	})
	if err != nil || unhideReply.IsError {
		t.Fatalf("zero_library_playlist_hide unhide failed: %+v %v", unhideReply, err)
	}

	// 9. zero_history_recent / zero_history_events / zero_history_stats 端到端查询。
	nowMS := time.Now().UnixMilli()
	if err := d.Session().Store().UpsertPlayRun(store.PlayRun{
		PlayID:     "mcp-play-1",
		SessionID:  "mcp-sess",
		DeviceID:   "mcp-dev",
		SongID:     song.ID,
		Origin:     "playlist",
		StartedAt:  nowMS - 200000,
		EndedAt:    nowMS,
		PlayedMS:   200000,
		DurationMS: 200000,
		EndReason:  "completed",
		SongTitle:  song.Title,
		SongArtist: song.Artist,
		SongSource: song.Source,
	}); err != nil {
		t.Fatalf("UpsertPlayRun: %v", err)
	}
	if _, err := d.Session().Store().AppendActivityEvents([]store.ActivityEvent{{
		ID: "mcp-ev-1", TS: nowMS - 200000, SessionID: "mcp-sess", PlayID: "mcp-play-1",
		DeviceID: "mcp-dev", Client: "daemon", EventType: "play_start", SongID: song.ID,
		SongTitle: song.Title, SongArtist: song.Artist, SongSource: song.Source,
		Payload: `{"origin":"playlist"}`,
	}}); err != nil {
		t.Fatalf("AppendActivityEvents: %v", err)
	}

	recentReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_history_recent",
		Arguments: map[string]any{"limit": 10},
	})
	if err != nil || recentReply.IsError {
		t.Fatalf("zero_history_recent failed: %+v %v", recentReply, err)
	}
	recentBytes, _ := json.Marshal(recentReply.StructuredContent)
	if !strings.Contains(string(recentBytes), `"play_id":"mcp-play-1"`) || !strings.Contains(string(recentBytes), `"dedupe":true`) {
		t.Fatalf("unexpected history_recent result: %s", recentBytes)
	}

	eventsReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_history_events",
		Arguments: map[string]any{"play_id": "mcp-play-1"},
	})
	if err != nil || eventsReply.IsError {
		t.Fatalf("zero_history_events failed: %+v %v", eventsReply, err)
	}
	eventsBytes, _ := json.Marshal(eventsReply.StructuredContent)
	if !strings.Contains(string(eventsBytes), `"id":"mcp-ev-1"`) || !strings.Contains(string(eventsBytes), `"origin":"playlist"`) {
		t.Fatalf("unexpected history_events result: %s", eventsBytes)
	}

	statsReply, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "zero_history_stats",
		Arguments: map[string]any{"top_limit": 5},
	})
	if err != nil || statsReply.IsError {
		t.Fatalf("zero_history_stats failed: %+v %v", statsReply, err)
	}
	statsBytes, _ := json.Marshal(statsReply.StructuredContent)
	if !strings.Contains(string(statsBytes), `"total_plays":1`) || !strings.Contains(string(statsBytes), `"completed_count":1`) {
		t.Fatalf("unexpected history_stats result: %s", statsBytes)
	}
}
