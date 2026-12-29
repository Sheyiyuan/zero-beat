package daemon

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/control"
)

func TestDaemonSpeedRPCAndSettingsDiff(t *testing.T) {
	_, dir, _ := startTestDaemon(t, Options{})

	// 初始 player.state 与 settings.get 都暴露默认 speed=1.0。
	var st struct {
		Speed  float64 `json:"speed"`
		Cursor string  `json:"cursor"`
	}
	if err := json.Unmarshal(callJSONRPC(t, dir, "player.state", nil), &st); err != nil {
		t.Fatal(err)
	}
	initialCursor := st.Cursor
	if st.Speed != 1.0 {
		t.Fatalf("初始 player.state speed = %v，期望 1.0", st.Speed)
	}
	var settings map[string]any
	if err := json.Unmarshal(callJSONRPC(t, dir, "settings.get", nil), &settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := settings["speed"].(float64); got != 1.0 {
		t.Fatalf("初始 settings.get speed = %v，期望 1.0", settings["speed"])
	}

	// player.speed 设置 1.25 -> 返回 {"speed": 1.25} 并广播 playback.settings diff。
	var speedRes struct {
		Speed float64 `json:"speed"`
	}
	if err := json.Unmarshal(callJSONRPC(t, dir, control.MethodPlayerSpeed, map[string]any{"speed": 1.25}), &speedRes); err != nil {
		t.Fatal(err)
	}
	if speedRes.Speed != 1.25 {
		t.Fatalf("player.speed 返回 %v，期望 1.25", speedRes.Speed)
	}
	if err := json.Unmarshal(callJSONRPC(t, dir, "player.state", nil), &st); err != nil {
		t.Fatal(err)
	}
	if st.Speed != 1.25 {
		t.Fatalf("player.state speed = %v，期望 1.25", st.Speed)
	}

	var batch struct {
		Events []struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		} `json:"events"`
	}
	if err := json.Unmarshal(callJSONRPC(t, dir, "events.read", map[string]any{"after": initialCursor}), &batch); err != nil {
		t.Fatal(err)
	}
	foundSpeedDiff := false
	for _, ev := range batch.Events {
		if ev.Type != "playback.settings" {
			continue
		}
		if changes, ok := ev.Data["changes"].(map[string]any); ok {
			if sp, ok := changes["speed"].(float64); ok && sp == 1.25 {
				foundSpeedDiff = true
			}
		}
	}
	if !foundSpeedDiff {
		t.Fatalf("未在 playback.settings 事件中观测到 speed=1.25: %+v", batch.Events)
	}

	// settings.set 支持 {"key":"speed","value":1.5} 与简写 {"speed":0.75}。
	if err := json.Unmarshal(callJSONRPC(t, dir, "settings.set", map[string]any{"key": "speed", "value": 1.5}), &settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := settings["speed"].(float64); got != 1.5 {
		t.Fatalf("settings.set(key=speed) 返回 %v，期望 1.5", settings["speed"])
	}
	if err := json.Unmarshal(callJSONRPC(t, dir, "settings.set", map[string]any{"speed": 0.75}), &settings); err != nil {
		t.Fatal(err)
	}
	if got, _ := settings["speed"].(float64); got != 0.75 {
		t.Fatalf("settings.set(speed=0.75) 返回 %v，期望 0.75", settings["speed"])
	}

	// 越界参数返回错误。
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	checkErr := func(method string, params string) {
		t.Helper()
		var gotErr *control.RPCError
		err := control.CallRPC(ctx, dir, method, json.RawMessage(params), func(reply json.RawMessage) error {
			var resp struct {
				Error *control.RPCError `json:"error"`
			}
			if uErr := json.Unmarshal(reply, &resp); uErr != nil {
				return uErr
			}
			gotErr = resp.Error
			return nil
		})
		if err == nil && gotErr == nil {
			t.Fatalf("%s(%s) 应返回参数错误", method, params)
		}
	}
	checkErr(control.MethodPlayerSpeed, `{"speed":3.0}`)
	checkErr("settings.set", `{"key":"speed","value":0.2}`)
}
