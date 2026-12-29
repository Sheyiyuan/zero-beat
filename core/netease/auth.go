package netease

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"sort"
	"strconv"
	"strings"

	neaservice "github.com/go-musicfox/netease-music/service"
	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/source"
)

const refreshAPI = musicHost + "/weapi/login/token/refresh"

// LoggedIn 实现 source.Source。
func (c *Client) LoggedIn() bool {
	return c.Session()["MUSIC_U"] != ""
}

// User 实现 source.Source。
//
// 是否登录只看 MUSIC_U 还在不在。昵称是另一次账号接口的缓存，
// 同步回填或接口暂时失败都会让缓存变空，不能因此显示成登录失效。
func (c *Client) User() source.User {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.syncCookiesLocked()
	u := c.user
	u.LoggedIn = c.cookies["MUSIC_U"] != ""
	return u
}

func (c *Client) setUser(u source.User) {
	c.mu.Lock()
	c.user = u
	c.mu.Unlock()
}

// Session 实现 source.Source；从协议层 cookie jar 读，保证扫码后拿到 MUSIC_U。
func (c *Client) Session() map[string]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.syncCookiesLocked()
	out := make(map[string]string, len(c.cookies))
	for k, v := range c.cookies {
		out[k] = v
	}
	return out
}

// syncCookiesLocked 用 jar 里当前还能发出去的 cookie 覆盖内存副本。
// 调用方必须持有 c.mu。
func (c *Client) syncCookiesLocked() {
	if c.jar == nil {
		return
	}
	fresh := map[string]string{}
	for _, ck := range c.jar.Cookies(musicURL) {
		if ck.Name != "" && ck.Value != "" {
			fresh[ck.Name] = ck.Value
		}
	}
	c.cookies = fresh
}

// SetSession 实现 source.Source。
func (c *Client) SetSession(cookies map[string]string) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	c.floorCursor = commentFloorCursor{}
	session := map[string]string{}
	if len(cookies) > 0 {
		session = withSessionIdentity(cookies)
	}
	jar, _ := cookiejar.New(nil)
	if len(session) > 0 {
		neautil.AddCookiesToJar(jar, session, musicHost)
	}
	if neautil.CheckSDeviceId(jar) == "" {
		jar.SetCookies(musicURL, []*http.Cookie{{
			Name: "sDeviceId", Value: neautil.GenerateSDeviceId(), Domain: musicURL.Hostname(), Path: "/",
		}})
	}
	neautil.SetGlobalCookieJar(jar)

	c.mu.Lock()
	c.syncCookiesLocked()
	previous := c.cookies["MUSIC_U"]
	c.jar = jar
	c.cookies = make(map[string]string, len(session))
	for k, v := range session {
		c.cookies[k] = v
	}
	// 同一份 MUSIC_U 被同步再次写入时，保留已经拉到的昵称。
	// token 换了或退出登录才丢掉资料，避免用旧账号的 uid 去拉歌单。
	if c.cookies["MUSIC_U"] == "" || c.cookies["MUSIC_U"] != previous {
		c.user = source.User{}
	}
	c.mu.Unlock()
}

// withSessionIdentity 给登录态补上请求身份 cookie，并纠正库默认的 iOS 身份。
// 只在确实有登录态时调用：退出登录后不应留下 os/appver 之类的残留。
func withSessionIdentity(cookies map[string]string) map[string]string {
	out := make(map[string]string, len(cookies)+3)
	for k, v := range cookies {
		if k != "" && v != "" {
			out[k] = v
		}
	}
	out["os"] = sessionOS
	out["appver"] = sessionAppVer
	if out["__remember_me"] == "" {
		out["__remember_me"] = "true"
	}
	return out
}

// Logout 实现 source.Source。
func (c *Client) Logout() {
	c.SetSession(nil)
}

// RefreshSession 实现 source.SessionRefresher。
//
// MUSIC_U 有服务端有效期，官方客户端在启动和长时间在线时会调用
// /weapi/login/token/refresh 换发新 token。库里的 LoginRefreshService 会先
// 写入固定的 NMTID 反风控 cookie，这里直接走 CallWeapi，只带当前会话的
// __csrf，避免污染登录态。
func (c *Client) RefreshSession(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return nil
	}
	code, _, err := c.callCodeBodyErr(ctx, "", func() (float64, []byte, error) {
		c.ensureCsrf()
		jar := neautil.GetGlobalCookieJar()
		code, body, err := neautil.CallWeapi(refreshAPI, map[string]interface{}{
			"csrf_token": neautil.GetCsrfToken(jar),
		}, jar)
		return float64(code), body, err
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("netease: 续期登录态: %w", err)
	}
	return refreshError(int(code))
}

// refreshError 把续期接口的业务码归一成错误：200 表示换发成功，
// 301/302/401 表示平台不再认这份登录态，其余业务码按普通 API 错误处理。
func refreshError(code int) error {
	if code == 200 {
		return nil
	}
	return apiError(code, "续期登录态失败", "login/token/refresh")
}

func (c *Client) cookieHeader() string {
	session := c.Session()
	if len(session) == 0 {
		return ""
	}
	keys := make([]string, 0, len(session))
	for k := range session {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+session[k])
	}
	return strings.Join(parts, "; ")
}

// ensureCsrf 确保 jar 里有 __csrf。部分登录路径只保存 MUSIC_U，
// 写歌单时没有这个 cookie 会被网易云以 401 拒绝。
func (c *Client) ensureCsrf() {
	if c.Session()["__csrf"] != "" {
		return
	}
	c.mu.Lock()
	jar := c.jar
	c.mu.Unlock()
	if jar == nil {
		return
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return
	}
	token := hex.EncodeToString(buf)
	jar.SetCookies(musicURL, []*http.Cookie{{
		Name:   "__csrf",
		Value:  token,
		Domain: musicURL.Hostname(),
		Path:   "/",
	}})
	c.mu.Lock()
	c.cookies["__csrf"] = token
	c.mu.Unlock()
}

// Account 实现 source.Source。
func (c *Client) Account(ctx context.Context) (source.User, error) {
	return c.fetchAccount(ctx)
}

func (c *Client) fetchAccount(ctx context.Context) (source.User, error) {
	if err := ctx.Err(); err != nil {
		return source.User{}, err
	}
	svc := &neaservice.UserAccountService{}
	code, body, err := c.callCodeBody(ctx, "", svc.AccountInfo)
	if err != nil {
		return source.User{}, err
	}
	if code != 200 {
		// 网络或风控失败时保留上次的昵称。cookie 还在，界面应继续显示已登录。
		return source.User{}, apiError(int(code), "账号信息不可用", "nuser/account/get")
	}
	u, err := parseAccount(body)
	if err != nil {
		return source.User{}, err
	}
	if !u.LoggedIn {
		// MUSIC_U 还在，但账号接口已经不认它了：这就是登录过期，而不是未登录。
		// 资料留给调用方的退出流程清掉；这里清掉的话，续期成功前界面会闪成失效。
		return source.User{}, fmt.Errorf("%w: %w", source.ErrSessionExpired,
			&APIError{Code: int(code), Message: "账号信息为空", Path: "nuser/account/get"})
	}
	c.setUser(u)
	return u, nil
}

// StartQRLogin 实现 source.Source。协议层会生成新版登录需要的 chainId。
func (c *Client) StartQRLogin(ctx context.Context) (source.QRCode, error) {
	if err := ctx.Err(); err != nil {
		return source.QRCode{}, err
	}
	var uniKey, chainID string
	code, _, err := c.callCodeBodyErr(ctx, "", func() (float64, []byte, error) {
		// unikey 请求不能带登录 cookie：旧 MUSIC_U/风控 cookie 可能让网易云返回 462。
		// 与 musicfox 一致：用一个只有 sDeviceId 的临时 jar 申请 key，申请完恢复原 jar
		// 继续轮询，这样登录成功后的 MUSIC_U 仍写回当前会话。
		originalJar := neautil.GetGlobalCookieJar()
		freshJar, _ := cookiejar.New(nil)
		if freshJar != nil {
			neautil.AddCookiesToJar(freshJar, map[string]string{"sDeviceId": neautil.GenerateSDeviceId()}, musicHost)
			neautil.SetGlobalCookieJar(freshJar)
			defer neautil.SetGlobalCookieJar(originalJar)
		}

		svc := &neaservice.LoginQRService{}
		code, body, _, err := svc.GetKey()
		uniKey = svc.UniKey
		// chainId 仍用原会话的设备指纹；unikey 请求本身不带旧 cookie。
		chainID = neautil.GenerateChainID(originalJar)
		return code, body, err
	})
	if err != nil {
		if ctx.Err() != nil {
			return source.QRCode{}, ctx.Err()
		}
		return source.QRCode{}, fmt.Errorf("netease: 申请二维码: %w", err)
	}
	if code != 200 || uniKey == "" {
		return source.QRCode{}, &APIError{Code: int(code), Message: "二维码生成失败", Path: "login/qrcode/unikey"}
	}
	qrURL := "https://music.163.com/login?codekey=" + uniKey + "&chainId=" + chainID
	return source.QRCode{Key: uniKey, URL: qrURL}, nil
}

// PollQRLogin 实现 source.Source。
func (c *Client) PollQRLogin(ctx context.Context, key string) (source.LoginStatus, error) {
	if key == "" {
		return source.LoginStatus{Code: 800, Message: "二维码已失效", Expired: true}, nil
	}
	if err := ctx.Err(); err != nil {
		return source.LoginStatus{}, err
	}
	svc := &neaservice.LoginQRService{UniKey: key}
	code, body, err := c.callCodeBodyErr(ctx, "", svc.CheckQR)
	if err != nil {
		if ctx.Err() != nil {
			return source.LoginStatus{}, ctx.Err()
		}
		return source.LoginStatus{}, fmt.Errorf("netease: 轮询二维码: %w", err)
	}
	return loginStatus(int(code), body), nil
}

func loginStatus(code int, body []byte) source.LoginStatus {
	status := source.LoginStatus{Code: code}
	switch code {
	case 800:
		status.Message = "二维码已失效"
		status.Expired = true
	case 801:
		status.Message = "等待扫码"
	case 802:
		status.Message = "已扫码，等待确认"
	case 803:
		status.Message = "登录成功"
		status.LoggedIn = true
	case 8821:
		status.Message = "触发风控，请稍后再试"
	default:
		status.Message = "状态码 " + strconv.Itoa(code)
	}
	if status.Message == "" {
		var data struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(body, &data) == nil && data.Message != "" {
			status.Message = data.Message
		}
	}
	return status
}

func parseAccount(body []byte) (source.User, error) {
	var data struct {
		Code    int `json:"code"`
		Account *struct {
			ID int64 `json:"id"`
		} `json:"account"`
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return source.User{}, fmt.Errorf("netease: 解析账号响应: %w", err)
	}
	if data.Profile == nil {
		return source.User{}, nil
	}
	id := data.Profile.UserID
	if id == 0 && data.Account != nil {
		id = data.Account.ID
	}
	return source.User{
		ID:       strconv.FormatInt(id, 10),
		Name:     data.Profile.Nickname,
		Avatar:   data.Profile.AvatarURL,
		LoggedIn: id != 0,
	}, nil
}
