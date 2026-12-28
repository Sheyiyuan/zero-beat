package netease

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
)

// DefaultPoolOptions 返回网易云客户端默认请求防护池配置。
func DefaultPoolOptions() netguard.Options {
	return netguard.Options{
		MaxInFlight:        2,
		ForegroundInterval: 30 * time.Millisecond,
		BackgroundInterval: 200 * time.Millisecond,
		BackgroundJitter:   100 * time.Millisecond,
		CooldownBase:       2 * time.Second,
		CooldownMax:        30 * time.Second,
		ForegroundRetries:  1,
		BackgroundRetries:  2,
		CircuitThreshold:   4,
		CircuitCooldown:    5 * time.Minute,
	}
}

// SetPoolOptions 配置网易云客户端的请求池参数（含测试禁用/假时钟与退避参数）。
func (c *Client) SetPoolOptions(opts netguard.Options) {
	c.mu.Lock()
	pool := c.pool
	if pool == nil {
		pool = netguard.NewPool(opts)
		c.pool = pool
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	pool.SetOptions(opts)
}

func (c *Client) guardPool() *netguard.Pool {
	c.mu.RLock()
	pool := c.pool
	c.mu.RUnlock()
	if pool != nil {
		return pool
	}
	c.mu.Lock()
	if c.pool == nil {
		c.pool = netguard.NewPool(DefaultPoolOptions())
	}
	pool = c.pool
	c.mu.Unlock()
	return pool
}

// isRiskControlCode 识别网易云 HTTP 限流（412/429）与业务风控码（-460/406）。
func isRiskControlCode(code int) bool {
	return code == http.StatusPreconditionFailed || code == http.StatusTooManyRequests || code == -460 || code == 406
}

func responseBodyCode(body []byte) int {
	if len(body) == 0 {
		return 0
	}
	var status struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(body, &status) != nil {
		return 0
	}
	return status.Code
}

func isRiskControlResult(code float64, body []byte) bool {
	if isRiskControlCode(int(code)) {
		return true
	}
	return isRiskControlCode(responseBodyCode(body))
}

type codeBodyResult struct {
	code float64
	body []byte
}

// callCodeBody 在 netguard 池控与风控退避保护下执行无 error 返回的协议层请求；
// opMu 仅在真正进入协议层读写全局 cookie jar 时持有，等待退避与排队期间不阻塞 SetSession/前台抢占。
func (c *Client) callCodeBody(ctx context.Context, key string, fn func() (float64, []byte)) (float64, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := netguard.Do(c.guardPool(), ctx, key, func(runCtx context.Context) (codeBodyResult, bool, error) {
		if err := runCtx.Err(); err != nil {
			return codeBodyResult{}, false, err
		}
		c.opMu.Lock()
		code, body := fn()
		c.opMu.Unlock()
		if err := runCtx.Err(); err != nil {
			return codeBodyResult{}, false, err
		}
		return codeBodyResult{code: code, body: body}, isRiskControlResult(code, body), nil
	})
	if err != nil {
		return 0, nil, err
	}
	return res.code, res.body, nil
}

// callCodeBodyErr 在 netguard 池控与风控退避保护下执行带 error 返回的协议层请求。
func (c *Client) callCodeBodyErr(ctx context.Context, key string, fn func() (float64, []byte, error)) (float64, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := netguard.Do(c.guardPool(), ctx, key, func(runCtx context.Context) (codeBodyResult, bool, error) {
		if err := runCtx.Err(); err != nil {
			return codeBodyResult{}, false, err
		}
		c.opMu.Lock()
		code, body, callErr := fn()
		c.opMu.Unlock()
		if err := runCtx.Err(); err != nil {
			return codeBodyResult{}, false, err
		}
		return codeBodyResult{code: code, body: body}, isRiskControlResult(code, body), callErr
	})
	return res.code, res.body, err
}
