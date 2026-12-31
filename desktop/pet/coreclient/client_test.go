package coreclient

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestParseLRCAndActiveLyric(t *testing.T) {
	raw := `
[ti:Zero Beat]
[ar:Zero]
[offset:0]
[00:10.50]第二句先出现测试排序
[00:02.00][00:25.125]副歌重复句
[00:05.20]第一句主歌
[00:15.00]
`
	lines := ParseLRC(raw)
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want 4: %+v", len(lines), lines)
	}
	if lines[0].TimeMS != 2000 || lines[0].Text != "副歌重复句" {
		t.Fatalf("unexpected line[0]: %+v", lines[0])
	}
	if lines[1].TimeMS != 5200 || lines[1].Text != "第一句主歌" {
		t.Fatalf("unexpected line[1]: %+v", lines[1])
	}
	if lines[3].TimeMS != 25125 || lines[3].Text != "副歌重复句" {
		t.Fatalf("unexpected line[3]: %+v", lines[3])
	}

	cur, next := ActiveLyric(lines, 500)
	if cur != "" || next != "副歌重复句" {
		t.Fatalf("before first line: cur=%q next=%q", cur, next)
	}
	cur, next = ActiveLyric(lines, 6000)
	if cur != "第一句主歌" || next != "第二句先出现测试排序" {
		t.Fatalf("at 6000ms: cur=%q next=%q", cur, next)
	}
	cur, next = ActiveLyric(lines, 99999)
	if cur != "副歌重复句" || next != "" {
		t.Fatalf("past last line: cur=%q next=%q", cur, next)
	}
}

func TestParseEnergyValue(t *testing.T) {
	cases := []struct {
		raw  string
		want float64
		ok   bool
	}{
		{"low", 0.16, true},
		{"medium", 0.55, true},
		{"high", 0.90, true},
		{"0.82", 0.82, true},
		{"75", 0.75, true},
		{"", 0, false},
		{"unknown", 0, false},
	}
	for _, tc := range cases {
		got, ok := ParseEnergyValue(tc.raw)
		if ok != tc.ok || (ok && (got < tc.want-0.01 || got > tc.want+0.01)) {
			t.Fatalf("ParseEnergyValue(%q) = (%.2f, %v), want (%.2f, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestUnixSocketRPCClient(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "control.sock")
	client := New(sock)

	// Before server starts -> ErrOffline
	if _, err := client.CoreInfo(context.Background()); !errors.Is(err, ErrOffline) {
		t.Fatalf("expected ErrOffline, got %v", err)
	}

	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	var lastMethod string
	var lastParams map[string]any

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				var req struct {
					JSONRPC string          `json:"jsonrpc"`
					ID      json.RawMessage `json:"id"`
					Method  string          `json:"method"`
					Params  map[string]any  `json:"params"`
				}
				if err := json.NewDecoder(c).Decode(&req); err != nil {
					return
				}
				lastMethod = req.Method
				lastParams = req.Params

				var result any
				switch req.Method {
				case "core.info":
					result = CoreInfo{Version: "1.2.3", PID: 4242, SocketPath: sock}
				case "player.state":
					result = PlayerState{
						State:      "playing",
						PositionMS: 12340,
						DurationMS: 210000,
						Volume:     0.65,
						Mode:       "shuffle",
						Current:    &SongInfo{ID: "song-1", Title: "Starlight", Artist: "Zero", CoverPath: "/tmp/covers/song-1.jpg"},
					}
				case "lyrics.get":
					result = LyricsResult{
						SongID:   "song-1",
						Synced:   true,
						OffsetMS: 300,
						Lines: []RPCLyricLine{
							{StartMS: 10000, Text: "在零拍的节拍里轻轻晃着脑袋"},
						},
					}
				case "library.tags.get":
					result = TagsResult{
						SongID: "song-1",
						Found:  true,
						Energy: "high",
						Tags:   []string{"rock", "upbeat"},
					}
				case "settings.get":
					result = SettingsState{
						Volume:     0.65,
						Muted:      false,
						CompDB:     2.0,
						SongCompDB: -1.0,
					}
				case "player.like_status":
					result = LikeStatus{
						SongID:    "song-1",
						Liked:     false,
						Supported: true,
					}
				default:
					result = map[string]any{"ok": true}
				}
				_ = json.NewEncoder(c).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      req.ID,
					"result":  result,
				})
			}(conn)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	info, err := client.CoreInfo(ctx)
	if err != nil || info.PID != 4242 || info.Version != "1.2.3" {
		t.Fatalf("CoreInfo = %+v, err=%v", info, err)
	}

	ps, err := client.PlayerState(ctx)
	if err != nil || ps.State != "playing" || ps.Current == nil || ps.Current.ID != "song-1" || ps.Current.CoverPath != "/tmp/covers/song-1.jpg" {
		t.Fatalf("PlayerState = %+v, err=%v", ps, err)
	}

	lyr, err := client.Lyrics(ctx, "song-1")
	if err != nil || !lyr.Synced || lyr.OffsetMS != 300 || len(lyr.ParsedLines()) != 1 {
		t.Fatalf("Lyrics = %+v, err=%v", lyr, err)
	}
	if lastParams["song_id"] != "song-1" {
		t.Fatalf("unexpected lyrics params: %+v", lastParams)
	}

	tags, err := client.Tags(ctx, "song-1")
	if err != nil || !tags.Found || tags.Energy != "high" {
		t.Fatalf("Tags = %+v, err=%v", tags, err)
	}

	if err := client.SetVolume(ctx, 0.45); err != nil {
		t.Fatalf("SetVolume: %v", err)
	}
	if lastMethod != "player.volume" || lastParams["volume"] != 0.45 {
		t.Fatalf("unexpected volume call: %s %+v", lastMethod, lastParams)
	}

	if err := client.SetMode(ctx, "loop_one"); err != nil {
		t.Fatalf("SetMode: %v", err)
	}
	if lastMethod != "player.mode" || lastParams["mode"] != "loop_one" {
		t.Fatalf("unexpected mode call: %s %+v", lastMethod, lastParams)
	}

	if err := client.Seek(ctx, 42000); err != nil {
		t.Fatalf("Seek: %v", err)
	}
	if lastMethod != "player.seek" || lastParams["position_ms"] != float64(42000) {
		t.Fatalf("unexpected seek call: %s %+v", lastMethod, lastParams)
	}

	if err := client.Toggle(ctx); err != nil || lastMethod != "player.toggle" {
		t.Fatalf("Toggle: err=%v method=%s", err, lastMethod)
	}

	st, err := client.Settings(ctx)
	if err != nil || st.CompDB != 2.0 || st.SongCompDB != -1.0 {
		t.Fatalf("Settings = %+v, err=%v", st, err)
	}

	if err := client.SetSetting(ctx, "comp_db", 3.0); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if lastMethod != "settings.set" || lastParams["key"] != "comp_db" || lastParams["value"] != 3.0 {
		t.Fatalf("unexpected settings.set call: %s %+v", lastMethod, lastParams)
	}

	if err := client.SetSettingBool(ctx, "notify_music_card", false); err != nil {
		t.Fatalf("SetSettingBool: %v", err)
	}
	if lastMethod != "settings.set" || lastParams["key"] != "notify_music_card" || lastParams["value"] != false {
		t.Fatalf("unexpected SetSettingBool call: %s %+v", lastMethod, lastParams)
	}

	ls, err := client.LikeStatus(ctx)
	if err != nil || !ls.Supported || ls.Liked {
		t.Fatalf("LikeStatus = %+v, err=%v", ls, err)
	}
	if err := client.SetLike(ctx, true); err != nil || lastMethod != "player.like" || lastParams["like"] != true {
		t.Fatalf("SetLike: err=%v method=%s params=%+v", err, lastMethod, lastParams)
	}
	if err := client.FMTrash(ctx); err != nil || lastMethod != "player.fm_trash" {
		t.Fatalf("FMTrash: err=%v method=%s", err, lastMethod)
	}
}

func TestHoldTrayLeaseCancelAndMethodNotFound(t *testing.T) {
	t.Run("acquire_and_release_on_cancel", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "control.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		acquiredCh := make(chan string, 1)
		releasedCh := make(chan struct{}, 1)

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					Owner string `json:"owner"`
				} `json:"params"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			if req.Method != "core.tray.acquire" {
				return
			}
			acquiredCh <- req.Params.Owner
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"acquired":      true,
					"active_leases": 1,
				},
			})
			var buf [16]byte
			for {
				if _, err := conn.Read(buf[:]); err != nil {
					releasedCh <- struct{}{}
					return
				}
			}
		}()

		client := New(sock)
		leaseCtx, cancel := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			errCh <- client.HoldTrayLease(leaseCtx, "zero-pet")
		}()

		select {
		case owner := <-acquiredCh:
			if owner != "zero-pet" {
				t.Fatalf("owner = %q, want zero-pet", owner)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for core.tray.acquire")
		}

		// Lease must stay open while ctx is active.
		select {
		case err := <-errCh:
			t.Fatalf("HoldTrayLease returned prematurely: %v", err)
		case <-time.After(80 * time.Millisecond):
		}

		cancel()

		select {
		case err := <-errCh:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("HoldTrayLease returned %v, want context.Canceled", err)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for HoldTrayLease exit")
		}

		select {
		case <-releasedCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for server to observe socket close")
		}
	})

	t.Run("older_daemon_method_not_found", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "control.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error": map[string]any{
					"code":    -32601,
					"message": "未知方法",
				},
			})
		}()

		client := New(sock)
		err = client.HoldTrayLease(context.Background(), "zero-pet")
		if !errors.Is(err, ErrMethodNotFound) {
			t.Fatalf("HoldTrayLease err = %v, want ErrMethodNotFound", err)
		}
	})
}

func TestCallMapsEOFToErrOffline(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "eof.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		// Read request, then close without writing a response -> client Decode observes io.EOF
		var req map[string]any
		_ = json.NewDecoder(conn).Decode(&req)
		_ = conn.Close()
	}()

	client := New(sock)
	if _, err := client.CoreInfo(context.Background()); !errors.Is(err, ErrOffline) {
		t.Fatalf("expected ErrOffline on EOF, got %v", err)
	}
}

func TestSubscribeEventsStreamAndCancel(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "events.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(conn).Decode(&req); err != nil || req.Method != "events.subscribe" {
			return
		}
		enc := json.NewEncoder(conn)
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": EventBatch{
				Cursor: "cur-1",
				Events: []Event{},
			},
		})
		_ = enc.Encode(map[string]any{
			"jsonrpc": "2.0",
			"method":  "events.batch",
			"params": EventBatch{
				Cursor: "cur-2",
				Events: []Event{{ID: "e1", Type: "playback_track"}},
			},
		})
		// Keep open until client cancels
		var buf [16]byte
		_, _ = conn.Read(buf[:])
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var got []EventBatch
	err = New(sock).SubscribeEvents(ctx, "", func(b EventBatch) {
		got = append(got, b)
		if b.Cursor == "cur-2" {
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("SubscribeEvents err = %v, want context.Canceled", err)
	}
	if len(got) != 2 || got[0].Cursor != "cur-1" || got[1].Cursor != "cur-2" || len(got[1].Events) != 1 || got[1].Events[0].Type != "playback_track" {
		t.Fatalf("unexpected event batches: %+v", got)
	}
}

func TestSettingsNotificationDefaultsAndExplicitValues(t *testing.T) {
	t.Run("omitted_fields_legacy_daemon_defaults", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "legacy.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			// Simulate older daemon returning only legacy playback fields.
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"volume":       0.75,
					"muted":        true,
					"comp_db":      1.5,
					"song_comp_db": -0.5,
				},
			})
		}()

		st, err := New(sock).Settings(context.Background())
		if err != nil {
			t.Fatalf("Settings: %v", err)
		}
		if st.Volume != 0.75 || !st.Muted || st.CompDB != 1.5 || st.SongCompDB != -0.5 {
			t.Fatalf("unexpected legacy fields: %+v", st)
		}
		if st.DesktopNotifications || st.NotifySound || !st.NotifyPetBubble || !st.NotifyMusicCard {
			t.Fatalf("expected fallback defaults (sys=false, sound=false, bubble=true, card=true), got %+v", st)
		}
	})

	t.Run("explicit_notification_fields", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "new.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"volume":                0.5,
					"desktop_notifications": true,
					"notify_sound":          true,
					"notify_pet_bubble":     false,
					"notify_music_card":     false,
				},
			})
		}()

		st, err := New(sock).Settings(context.Background())
		if err != nil {
			t.Fatalf("Settings: %v", err)
		}
		if !st.DesktopNotifications || !st.NotifySound || st.NotifyPetBubble || st.NotifyMusicCard {
			t.Fatalf("expected explicit values (sys=true, sound=true, bubble=false, card=false), got %+v", st)
		}
	})

	t.Run("playback_cover_event_data_decode", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "cover.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID json.RawMessage `json:"id"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			enc := json.NewEncoder(conn)
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  EventBatch{Cursor: "c1", Events: []Event{}},
			})
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0",
				"method":  "events.batch",
				"params": map[string]any{
					"cursor": "c2",
					"events": []map[string]any{
						{
							"type": "playback.cover",
							"data": map[string]any{
								"song_id":    "song-99",
								"cover_path": "/cache/song-99.png",
							},
						},
					},
				},
			})
			var buf [16]byte
			_, _ = conn.Read(buf[:])
		}()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var cover CoverEventData
		err = New(sock).SubscribeEvents(ctx, "", func(b EventBatch) {
			for _, ev := range b.Events {
				if ev.Type == "playback.cover" {
					_ = json.Unmarshal(ev.Data, &cover)
					cancel()
				}
			}
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("SubscribeEvents err = %v", err)
		}
		if cover.SongID != "song-99" || cover.CoverPath != "/cache/song-99.png" {
			t.Fatalf("unexpected CoverEventData: %+v", cover)
		}
	})
}

func TestLyricsGetWithOffsetAndLegacyFallback(t *testing.T) {
	t.Run("lyrics_get_returns_structured_lines_and_offset", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "lyrics.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if err := json.NewDecoder(conn).Decode(&req); err != nil {
				return
			}
			if req.Method != "lyrics.get" {
				t.Errorf("expected method lyrics.get, got %q", req.Method)
			}
			_ = json.NewEncoder(conn).Encode(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"song_id":   "s1",
					"synced":    true,
					"offset_ms": 1500,
					"lines": []map[string]any{
						{"start_ms": 1000, "text": "第一句歌词"},
						{"start_ms": 5000, "text": "第二句歌词"},
					},
				},
			})
		}()

		res, err := New(sock).Lyrics(context.Background(), "s1")
		if err != nil {
			t.Fatalf("Lyrics: %v", err)
		}
		if res.OffsetMS != 1500 {
			t.Fatalf("OffsetMS = %d, want 1500", res.OffsetMS)
		}
		lines := res.ParsedLines()
		if len(lines) != 2 || lines[0].TimeMS != 1000 || lines[0].Text != "第一句歌词" {
			t.Fatalf("unexpected parsed lines: %+v", lines)
		}
		// With +1500ms offset, line 0 starts at effective 2500ms: at pos=2000ms not active yet, at 2600ms active.
		if cur, _ := ActiveLyric(lines, 2000-int64(res.OffsetMS)); cur != "" {
			t.Fatalf("at 2000ms with +1500ms offset, cur = %q, want empty", cur)
		}
		if cur, _ := ActiveLyric(lines, 2600-int64(res.OffsetMS)); cur != "第一句歌词" {
			t.Fatalf("at 2600ms with +1500ms offset, cur = %q, want 第一句歌词", cur)
		}
	})

	t.Run("legacy_fallback_to_library_lyrics_get", func(t *testing.T) {
		sock := filepath.Join(t.TempDir(), "legacy-lyrics.sock")
		ln, err := net.Listen("unix", sock)
		if err != nil {
			t.Fatalf("listen unix: %v", err)
		}
		defer ln.Close()

		go func() {
			for i := 0; i < 2; i++ {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if err := json.NewDecoder(conn).Decode(&req); err == nil {
					if req.Method == "lyrics.get" {
						_ = json.NewEncoder(conn).Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"error":   map[string]any{"code": -32601, "message": "method not found"},
						})
					} else {
						_ = json.NewEncoder(conn).Encode(map[string]any{
							"jsonrpc": "2.0",
							"id":      req.ID,
							"result": map[string]any{
								"song_id":    "s1",
								"synced_lrc": "[00:02.00]旧版兼容歌词",
							},
						})
					}
				}
				_ = conn.Close()
			}
		}()

		res, err := New(sock).Lyrics(context.Background(), "s1")
		if err != nil {
			t.Fatalf("Lyrics legacy fallback: %v", err)
		}
		lines := res.ParsedLines()
		if len(lines) != 1 || lines[0].Text != "旧版兼容歌词" {
			t.Fatalf("unexpected fallback lines: %+v", lines)
		}
	})
}
