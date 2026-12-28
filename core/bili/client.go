package bili

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
)

const (
	apiHost            = "https://api.bilibili.com"
	passportHost       = "https://passport.bilibili.com"
	defaultUA          = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"
	buvidRetryInterval = 10 * time.Minute
)

// APIError 是 B 站接口返回的业务错误。
type APIError struct {
	Code    int
	Message string
	Path    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("bilibili: %s 返回 code=%d %s", e.Path, e.Code, e.Message)
}

func asAPIError(err error, target **APIError) bool {
	for err != nil {
		if ae, ok := err.(*APIError); ok {
			*target = ae
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

// Client 是 B 站 API 客户端。
type Client struct {
	http    *http.Client
	baseURL string

	mu      sync.RWMutex
	cookies map[string]string
	user    User

	wbiMu   sync.Mutex
	wbiKey  string
	wbiTime time.Time

	buvidMu        sync.Mutex
	buvidAttempted time.Time

	scheduler *requestScheduler
}

// New 创建客户端。
func New() *Client {
	return &Client{
		http:      &http.Client{Timeout: 20 * time.Second},
		baseURL:   apiHost,
		cookies:   map[string]string{},
		scheduler: newRequestScheduler(DefaultSchedulerOptions()),
	}
}

// SetSchedulerOptions 配置请求调度器参数（含测试用时钟、等待函数、间隔与重试次数）。
func (c *Client) SetSchedulerOptions(opts SchedulerOptions) {
	c.mu.Lock()
	sched := c.scheduler
	if sched == nil {
		sched = newRequestScheduler(opts)
		c.scheduler = sched
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	sched.setOptions(opts)
}

func (c *Client) sched() *requestScheduler {
	c.mu.RLock()
	sched := c.scheduler
	c.mu.RUnlock()
	return sched
}

func (c *Client) pool() *netguard.Pool {
	if s := c.sched(); s != nil {
		return s.pool
	}
	return nil
}

// SetBaseURL 覆盖默认 API 域名（主要用于测试指向本地 mock 服务）。
func (c *Client) SetBaseURL(rawURL string) {
	c.mu.Lock()
	c.baseURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	c.mu.Unlock()
}

func (c *Client) apiBase() string {
	c.mu.RLock()
	base := c.baseURL
	c.mu.RUnlock()
	if base != "" {
		return base
	}
	return apiHost
}

// SetCookies 覆盖全部 cookie。
func (c *Client) SetCookies(cookies map[string]string) {
	c.mu.Lock()
	c.cookies = make(map[string]string, len(cookies))
	for k, v := range cookies {
		c.cookies[k] = v
	}
	c.wbiMu.Lock()
	c.wbiKey = ""
	c.wbiMu.Unlock()
	c.mu.Unlock()

	c.buvidMu.Lock()
	c.buvidAttempted = time.Time{}
	c.buvidMu.Unlock()
}

// Cookies 返回当前 cookie 的副本。
func (c *Client) Cookies() map[string]string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]string, len(c.cookies))
	for k, v := range c.cookies {
		out[k] = v
	}
	return out
}

// LoggedIn 判断是否持有登录态。
func (c *Client) LoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cookies["SESSDATA"] != ""
}

func (c *Client) hasCookie(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cookies[name] != ""
}

// ensureBuvid 惰性拉取匿名 buvid3 / buvid4，降低热门、榜单与 WBI 接口触发风控的概率。
// 若已存在 buvid3 或短期内已尝试过则直接跳过；拉取失败时静默降级，不阻塞调用方，且绝不覆盖已有 cookie。
func (c *Client) ensureBuvid(ctx context.Context) {
	if c.hasCookie("buvid3") {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return
	}
	c.buvidMu.Lock()
	defer c.buvidMu.Unlock()
	if c.hasCookie("buvid3") {
		return
	}
	if !c.buvidAttempted.IsZero() && time.Since(c.buvidAttempted) < buvidRetryInterval {
		return
	}
	c.buvidAttempted = time.Now()

	req, err := c.newRequest(ctx, c.apiBase()+"/x/frontend/finger/spi", "https://www.bilibili.com")
	if err != nil {
		return
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return
	}
	var env struct {
		Code int `json:"code"`
		Data struct {
			B3 string `json:"b_3"`
			B4 string `json:"b_4"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil || env.Code != 0 {
		return
	}
	b3 := strings.TrimSpace(env.Data.B3)
	b4 := strings.TrimSpace(env.Data.B4)
	if b3 == "" && b4 == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cookies == nil {
		c.cookies = map[string]string{}
	}
	if b3 != "" && c.cookies["buvid3"] == "" {
		c.cookies["buvid3"] = b3
	}
	if b4 != "" && c.cookies["buvid4"] == "" {
		c.cookies["buvid4"] = b4
	}
}

// User 返回缓存的用户信息。
func (c *Client) User() User {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.user
}

func (c *Client) setUser(u User) {
	c.mu.Lock()
	c.user = u
	c.mu.Unlock()
}

func (c *Client) cookieHeader() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if len(c.cookies) == 0 {
		return ""
	}
	keys := make([]string, 0, len(c.cookies))
	for k := range c.cookies {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+c.cookies[k])
	}
	return strings.Join(parts, "; ")
}

func (c *Client) captureCookies(resp *http.Response) {
	cookies := resp.Cookies()
	if len(cookies) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := false
	for _, ck := range cookies {
		if ck.Name == "" || ck.Value == "" {
			continue
		}
		if c.cookies[ck.Name] != ck.Value {
			c.cookies[ck.Name] = ck.Value
			changed = true
		}
	}
	if changed {
		c.wbiMu.Lock()
		c.wbiKey = ""
		c.wbiMu.Unlock()
	}
}

func (c *Client) newRequest(ctx context.Context, rawURL string, referer string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("bilibili: 构造请求: %w", err)
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", referer)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	if cookie := c.cookieHeader(); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req, nil
}

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// rawEnvelope 取回接口原始信封，业务错误码由调用方判断。
func (c *Client) rawEnvelope(ctx context.Context, rawURL, referer string) (envelope, error) {
	return c.rawEnvelopeWithKey(ctx, "", rawURL, referer)
}

func (c *Client) rawEnvelopeWithKey(ctx context.Context, key, rawURL, referer string) (envelope, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return netguard.Do(c.pool(), ctx, key, func(runCtx context.Context) (envelope, bool, error) {
		env, err := c.rawEnvelopeOnce(runCtx, rawURL, referer)
		riskHit := (err != nil && isRiskControl(err)) || (err == nil && isRiskControlCode(env.Code))
		return env, riskHit, err
	})
}

func (c *Client) rawEnvelopeOnce(ctx context.Context, rawURL, referer string) (envelope, error) {
	req, err := c.newRequest(ctx, rawURL, referer)
	if err != nil {
		return envelope{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return envelope{}, fmt.Errorf("bilibili: 请求失败: %w", err)
	}
	defer resp.Body.Close()
	c.captureCookies(resp)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return envelope{}, fmt.Errorf("bilibili: 读取响应: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return envelope{}, &APIError{Code: resp.StatusCode, Message: http.StatusText(resp.StatusCode), Path: rawURL}
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return envelope{}, fmt.Errorf("bilibili: 解析响应: %w", err)
	}
	return env, nil
}

func (c *Client) getJSON(ctx context.Context, rawURL, referer string, out any) error {
	return c.getJSONWithKey(ctx, "", rawURL, referer, out)
}

func (c *Client) getJSONWithKey(ctx context.Context, key, rawURL, referer string, out any) error {
	env, err := c.rawEnvelopeWithKey(ctx, key, rawURL, referer)
	if err != nil {
		return err
	}
	if env.Code != 0 {
		return &APIError{Code: env.Code, Message: env.Message, Path: rawURL}
	}
	if out == nil || len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("bilibili: 解析 data: %w", err)
	}
	return nil
}

// postForm 发送 application/x-www-form-urlencoded 请求，并解析 B 站信封。
func (c *Client) postForm(ctx context.Context, rawURL, referer string, form url.Values, out any) error {
	if ctx == nil {
		ctx = context.Background()
	}
	encoded := form.Encode()
	_, err := netguard.Do(c.pool(), ctx, "", func(runCtx context.Context) (struct{}, bool, error) {
		err := c.postFormOnce(runCtx, rawURL, referer, encoded, out)
		return struct{}{}, err != nil && isRiskControl(err), err
	})
	return err
}

func (c *Client) postFormOnce(ctx context.Context, rawURL, referer, encoded string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(encoded))
	if err != nil {
		return fmt.Errorf("bilibili: 构造请求: %w", err)
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", referer)
	req.Header.Set("Origin", "https://www.bilibili.com")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie := c.cookieHeader(); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("bilibili: 请求失败: %w", err)
	}
	defer resp.Body.Close()
	c.captureCookies(resp)

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("bilibili: 读取响应: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return &APIError{Code: resp.StatusCode, Message: http.StatusText(resp.StatusCode), Path: rawURL}
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("bilibili: 解析响应: %w", err)
	}
	if env.Code != 0 {
		return &APIError{Code: env.Code, Message: env.Message, Path: rawURL}
	}
	if out == nil || len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("bilibili: 解析 data: %w", err)
	}
	return nil
}

func withQuery(base string, params url.Values) string {
	if len(params) == 0 {
		return base
	}
	return base + "?" + params.Encode()
}

func videoReferer(bvid string) string {
	if bvid == "" {
		return "https://www.bilibili.com"
	}
	return "https://www.bilibili.com/video/" + bvid
}
