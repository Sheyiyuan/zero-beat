package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/media"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/source/bilibili"
)

type recordedCall struct {
	method string
	params map[string]any
}

type speedMockTransport struct {
	calls []recordedCall
}

func (m *speedMockTransport) Call(_ context.Context, method string, params any, _ time.Duration) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	var decoded map[string]any
	_ = json.Unmarshal(raw, &decoded)
	m.calls = append(m.calls, recordedCall{method: method, params: decoded})
	if method == MethodEngineLoad {
		id, _ := decoded["playback_id"].(string)
		ack, _ := json.Marshal(map[string]any{"accepted": true, "playback_id": id})
		return ack, nil
	}
	return json.RawMessage(`{}`), nil
}

func TestRemoteEngineSpeedCacheLoadAndRPC(t *testing.T) {
	eng := NewRemoteEngine()
	defer eng.Shutdown()
	tr := &speedMockTransport{}
	eng.attach(tr)

	ctx := context.Background()
	// 尚无播放代次时只更新缓存，不发 RPC。
	if err := eng.SetSpeed(ctx, "", 1.5); err != nil {
		t.Fatalf("SetSpeed before load: %v", err)
	}
	if len(tr.calls) != 0 {
		t.Fatalf("尚无代次时不应发 RPC: %+v", tr.calls)
	}

	// Load 必须把缓存倍速 1.5 带进 engine.load。
	if err := eng.Load(ctx, "pb-1", media.Stream{URL: "http://example.test/a.mp3", DurationMS: 60000}, 0, session.PlayIntent{PlayWhenReady: true}); err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(tr.calls) != 1 || tr.calls[0].method != MethodEngineLoad {
		t.Fatalf("期望一次 engine.load，实际 %+v", tr.calls)
	}
	if got, _ := tr.calls[0].params["speed"].(float64); got != 1.5 {
		t.Fatalf("engine.load speed = %v，期望 1.5", tr.calls[0].params["speed"])
	}

	// 过期 playbackID 必须拒绝。
	if err := eng.SetSpeed(ctx, "pb-old", 1.25); !errors.Is(err, session.ErrStalePlayback) {
		t.Fatalf("过期 SetSpeed 应返回 ErrStalePlayback，实际 %v", err)
	}

	// 活跃代次应发送 engine.speed（并夹断到 [0.5, 2.0]）。
	if err := eng.SetSpeed(ctx, "pb-1", 3.0); err != nil {
		t.Fatalf("活跃 SetSpeed: %v", err)
	}
	if len(tr.calls) != 2 || tr.calls[1].method != MethodEngineSpeed {
		t.Fatalf("期望发送 engine.speed，实际 %+v", tr.calls)
	}
	if got, _ := tr.calls[1].params["speed"].(float64); got != 2.0 {
		t.Fatalf("engine.speed 应夹断为 2.0，实际 %v", tr.calls[1].params["speed"])
	}
	if id, _ := tr.calls[1].params["playback_id"].(string); id != "pb-1" {
		t.Fatalf("engine.speed playback_id = %q，期望 pb-1", id)
	}
}

func TestPlayerSpeedDispatchAndPlayerJSON(t *testing.T) {
	eng := NewRemoteEngine()
	defer eng.Shutdown()
	s, err := session.Open(t.Context(), session.OpenOptions{
		DataDir: t.TempDir(),
		Engine:  eng,
		Sources: source.NewRegistry(bilibili.New(bili.New())),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	c := &clientConn{srv: &Server{sess: s, engine: eng}}

	// player.state 中默认 speed=1.0。
	stateAny, err := c.dispatch(t.Context(), MethodPlayerState, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(stateAny)
	var view struct {
		Speed float64 `json:"speed"`
	}
	if err := json.Unmarshal(raw, &view); err != nil || view.Speed != 1.0 {
		t.Fatalf("初始 playerJSON speed = %v (raw=%s err=%v)", view.Speed, raw, err)
	}

	// player.speed 设置 1.25。
	resAny, err := c.dispatch(t.Context(), MethodPlayerSpeed, json.RawMessage(`{"speed":1.25}`))
	if err != nil {
		t.Fatalf("player.speed 失败: %v", err)
	}
	resMap, _ := resAny.(map[string]any)
	if got, _ := resMap["speed"].(float64); got != 1.25 {
		t.Fatalf("player.speed 返回 %+v，期望 1.25", resAny)
	}

	// player.state 反映新 speed。
	stateAny, err = c.dispatch(t.Context(), MethodPlayerState, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(stateAny)
	if err := json.Unmarshal(raw, &view); err != nil || view.Speed != 1.25 {
		t.Fatalf("更新后 playerJSON speed = %v (raw=%s)", view.Speed, raw)
	}

	// 缺少 speed 参数应报错。
	if _, err := c.dispatch(t.Context(), MethodPlayerSpeed, json.RawMessage(`{}`)); !errors.Is(err, errParams) {
		t.Fatalf("缺少 speed 应返回 errParams，实际 %v", err)
	}
}
