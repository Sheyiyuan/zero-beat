// Package netease 是网易云音乐客户端，实现 source.Source。
//
// v0.3 起改用 go-musicfox/netease-music（MIT）作为协议层：它覆盖 weapi/eapi、
// 二维码登录所需的 chainId、cloudsearch 与 song_url_v1 的 8 档音质。
// 我们只保留自己的 Source 适配、错误分类和元数据映射，避免 TUI 依赖第三方类型。
package netease

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	neaservice "github.com/go-musicfox/netease-music/service"
	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/source"
)

const (
	musicHost = "https://music.163.com"
	defaultUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

	// 网易云按 cookie 里的 os/appver 判定客户端身份。扫码登录走的是网页流程，
	// 统一按 PC 客户端发请求，避免登录态被当成「身份不一致」提前失效。
	sessionOS     = "pc"
	sessionAppVer = "8.10.35"

	refreshAPI = musicHost + "/weapi/login/token/refresh"
	lyricAPI   = musicHost + "/weapi/song/lyric/v1"
)

var (
	configureOnce sync.Once
	musicURL, _   = url.Parse(musicHost)
)

// APIError 是网易云返回的业务错误。
type APIError struct {
	Code    int
	Message string
	Path    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("netease: %s 返回 code=%d %s", e.Path, e.Code, e.Message)
}

// isAuthCode 判断业务码是否表示「需要登录 / 登录已失效」。
// 403 通常是风控或版权限制，不在这里触发自动登出。
func isAuthCode(code int) bool {
	switch code {
	case 301, 302, 401:
		return true
	}
	return false
}

// apiError 把平台业务错误归一成 APIError；登录态相关的错误再包一层
// source.ErrSessionExpired，让上层能自动清理账号并冻结远端歌单。
func apiError(code int, message, path string) error {
	err := &APIError{Code: code, Message: message, Path: path}
	if isAuthCode(code) {
		return fmt.Errorf("%w: %w", source.ErrSessionExpired, err)
	}
	return err
}

// Client 是网易云客户端。协议细节由 go-musicfox/netease-music 处理。
var _ source.DailyRecommender = (*Client)(nil)
var _ source.PlaylistWriter = (*Client)(nil)
var _ source.SessionRefresher = (*Client)(nil)
var _ source.CommentReader = (*Client)(nil)
var _ source.CommentReplyReader = (*Client)(nil)
var _ source.RelatedRecommender = (*Client)(nil)

type Client struct {
	// opMu 串行化协议层调用：go-musicfox/netease-music 使用全局 cookie jar，
	// 并发请求与 SetSession/Logout 同时发生会读写同一份全局状态。
	opMu        sync.Mutex
	floorCursor commentFloorCursor // 由 opMu 保护，只保存最近一次翻页位置

	mu      sync.RWMutex
	jar     http.CookieJar
	cookies map[string]string
	user    source.User
}

// New 创建客户端并初始化协议层。
func New() *Client {
	configure()
	c := &Client{cookies: map[string]string{}}
	c.SetSession(nil)
	return c
}

func configure() {
	configureOnce.Do(func() {
		// 不启用 UNM（版权绕过）与音效解锁，只做正常登录用户能播的内容。
		neautil.UNMSwitch = false
		neautil.ForceBestQuality = false
		neautil.EnableLocalVip = false
		neautil.UnlockSoundEffects = false
		neautil.Sources = nil
		neautil.UNMProxyURL = ""
		neautil.HTTPClientTimeout = 20 * time.Second
		// 协议层在非 200 时会直接 log.Printf；进 TUI 会污染整屏。
		// 仅当宿主尚未安装自定义日志输出（仍指向默认 stderr）时丢弃，避免覆盖移动端日志落盘。
		silenceDefaultLog()
	})
}

func silenceDefaultLog() {
	if log.Writer() == os.Stderr {
		log.SetOutput(io.Discard)
	}
}

// ID 实现 source.Source。
func (c *Client) ID() source.ID { return source.NetEase }

// Name 实现 source.Source。
func (c *Client) Name() string { return "网易云" }

// Mark 实现 source.Source。
func (c *Client) Mark() string { return "云" }

// Aliases 实现 source.Aliased。
func (c *Client) Aliases() []string { return []string{"netease", "ncm", "网易云", "wangyiyun"} }

// LyricName 实现 source.LyricNamer。
func (c *Client) LyricName() string { return "网易云歌词" }

// LoginAppName 实现 source.LoginNamer。
func (c *Client) LoginAppName() string { return "网易云音乐 App" }

// ParseTarget 实现 source.TargetParser：网易云歌曲链接或纯数字 ID。
func (c *Client) ParseTarget(input string, _ int) (source.Ref, bool, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return source.Ref{}, false, nil
	}
	if strings.HasPrefix(input, programPrefix) {
		if err := validateContentID(strings.TrimPrefix(input, programPrefix)); err != nil {
			return source.Ref{}, true, err
		}
		return source.Ref{Source: source.NetEase, ExternalID: input, Page: 1}, true, nil
	}
	if u, err := url.Parse(input); err == nil && u.Host != "" {
		host := strings.ToLower(u.Hostname())
		if host != "music.163.com" && host != "y.music.163.com" {
			return source.Ref{}, false, nil
		}
		if strings.HasPrefix(u.Fragment, "/") {
			var err error
			u, err = url.Parse(u.Fragment)
			if err != nil {
				return source.Ref{}, true, fmt.Errorf("netease: 链接无效: %w", err)
			}
		}
		kind := strings.Trim(u.Path, "/")
		isProgram := kind == "program" || kind == "dj" || kind == "voice"
		if kind != "song" && !isProgram {
			return source.Ref{}, false, nil
		}
		id := strings.TrimSpace(u.Query().Get("id"))
		if err := validateContentID(id); err != nil {
			return source.Ref{}, true, err
		}
		if isProgram {
			id = programPrefix + id
		}
		return source.Ref{Source: source.NetEase, ExternalID: id, Page: 1}, true, nil
	}
	if _, err := strconv.ParseInt(input, 10, 64); err != nil {
		return source.Ref{}, false, nil
	}
	return source.Ref{Source: source.NetEase, ExternalID: input, Page: 1}, true, nil
}

// Caps 实现 source.Source。
func (c *Client) Caps() source.Capability {
	return source.CapSearch | source.CapRemotePlaylists | source.CapOfficialLyrics |
		source.CapQualitySelect | source.CapLossless | source.CapDailyRecommendations |
		source.CapPlaylistWrite | source.CapAccount | source.CapComments | source.CapRelated | source.CapBrowse
}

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
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return nil
	}
	c.ensureCsrf()
	jar := neautil.GetGlobalCookieJar()
	code, _, err := neautil.CallWeapi(refreshAPI, map[string]interface{}{
		"csrf_token": neautil.GetCsrfToken(jar),
	}, jar)
	if err != nil {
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

// Account 实现 source.Source。
func (c *Client) Account(ctx context.Context) (source.User, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	return c.accountLocked(ctx)
}

func (c *Client) accountLocked(ctx context.Context) (source.User, error) {
	if err := ctx.Err(); err != nil {
		return source.User{}, err
	}
	svc := &neaservice.UserAccountService{}
	code, body := svc.AccountInfo()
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
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return source.QRCode{}, err
	}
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
	code, _, _, err := svc.GetKey()
	if err != nil {
		return source.QRCode{}, fmt.Errorf("netease: 申请二维码: %w", err)
	}
	if code != 200 || svc.UniKey == "" {
		return source.QRCode{}, &APIError{Code: int(code), Message: "二维码生成失败", Path: "login/qrcode/unikey"}
	}
	// chainId 仍用原会话的设备指纹；unikey 请求本身不带旧 cookie。
	chainID := neautil.GenerateChainID(originalJar)
	qrURL := "https://music.163.com/login?codekey=" + svc.UniKey + "&chainId=" + chainID
	return source.QRCode{Key: svc.UniKey, URL: qrURL}, nil
}

// PollQRLogin 实现 source.Source。
func (c *Client) PollQRLogin(ctx context.Context, key string) (source.LoginStatus, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if key == "" {
		return source.LoginStatus{Code: 800, Message: "二维码已失效", Expired: true}, nil
	}
	if err := ctx.Err(); err != nil {
		return source.LoginStatus{}, err
	}
	svc := &neaservice.LoginQRService{UniKey: key}
	code, body, err := svc.CheckQR()
	if err != nil {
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

type neArtist struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type neAlbum struct {
	Name       string `json:"name"`
	PicURL     string `json:"picUrl"`
	BlurPicURL string `json:"blurPicUrl"`
	PicStr     string `json:"pic_str"`
}

type neSong struct {
	ID       int64      `json:"id"`
	Name     string     `json:"name"`
	Artists  []neArtist `json:"artists"`
	Ar       []neArtist `json:"ar"`
	Album    neAlbum    `json:"album"`
	Al       neAlbum    `json:"al"`
	Duration int64      `json:"duration"` // 毫秒
	DT       int64      `json:"dt"`       // cloudsearch 用 dt 表示毫秒时长
	Fee      int        `json:"fee"`
}

func (s neSong) artist() string {
	list := s.Ar
	if len(list) == 0 {
		list = s.Artists
	}
	names := make([]string, 0, len(list))
	for _, a := range list {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	return strings.Join(names, " / ")
}

func (s neSong) album() neAlbum {
	if s.Al.picture() != "" {
		if s.Al.Name == "" {
			s.Al.Name = s.Album.Name
		}
		return s.Al
	}
	if s.Album.picture() != "" {
		if s.Album.Name == "" {
			s.Album.Name = s.Al.Name
		}
		return s.Album
	}
	if s.Al.Name != "" {
		return s.Al
	}
	return s.Album
}

func (a neAlbum) picture() string {
	if u := strings.TrimSpace(a.PicURL); u != "" {
		return u
	}
	if u := strings.TrimSpace(a.BlurPicURL); u != "" {
		return u
	}
	// 每日推荐有时只给 pic_str，不给 picUrl。用网易云公开的封面算法补出地址。
	if id := strings.TrimSpace(a.PicStr); id != "" {
		return neteasePicURL(id)
	}
	return ""
}

func neteasePicURL(id string) string {
	const magic = "3go8&$8*3*3h0k(2)2"
	buf := []byte(id)
	for i := range buf {
		buf[i] ^= magic[i%len(magic)]
	}
	sum := md5.Sum(buf)
	enc := base64.StdEncoding.EncodeToString(sum[:])
	enc = strings.NewReplacer("/", "_", "+", "-").Replace(enc)
	return "https://p1.music.126.net/" + enc + "/" + id + ".jpg"
}

func (s neSong) track() source.Track {
	ms := s.Duration
	if ms == 0 {
		ms = s.DT
	}
	return source.Track{
		Source:     source.NetEase,
		ExternalID: strconv.FormatInt(s.ID, 10),
		Page:       1,
		Title:      strings.TrimSpace(s.Name),
		Artist:     s.artist(),
		Album:      s.album().Name,
		Duration:   int((ms + 500) / 1000),
		Cover:      coverURL(s.album().picture()),
	}
}

// coverURL 把网易云封面收成 HTTPS 小图。原图经常有数兆，列表一次解码几十张时会刷不出来。
func coverURL(raw string) string {
	raw = normalizeURL(raw)
	if raw == "" || strings.Contains(raw, "param=") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || !strings.HasSuffix(u.Host, "music.126.net") {
		return raw
	}
	q := u.Query()
	q.Set("param", "640y640")
	u.RawQuery = q.Encode()
	return u.String()
}

func normalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	// Android blocks cleartext HTTP by default. NetEase's media and image
	// CDNs serve the same paths over TLS, so keep every returned URL HTTPS.
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

// Search 实现 source.Source。
func (c *Client) Search(ctx context.Context, keyword string, page int) (source.SearchPage, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if strings.TrimSpace(keyword) == "" {
		return source.SearchPage{Page: 1}, nil
	}
	if page <= 0 {
		page = 1
	}
	if err := ctx.Err(); err != nil {
		return source.SearchPage{}, err
	}
	const limit = 30
	svc := &neaservice.SearchService{
		S:      keyword,
		Type:   "1",
		Limit:  strconv.Itoa(limit),
		Offset: strconv.Itoa((page - 1) * limit),
	}
	code, body := svc.Search()
	if code != 200 {
		return source.SearchPage{}, &APIError{Code: int(code), Message: "搜索失败", Path: "cloudsearch"}
	}
	return parseSearch(body, page, limit)
}

func parseSearch(body []byte, page, limit int) (source.SearchPage, error) {
	var data struct {
		Code   int `json:"code"`
		Result struct {
			SongCount int      `json:"songCount"`
			Songs     []neSong `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return source.SearchPage{}, fmt.Errorf("netease: 解析搜索响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return source.SearchPage{}, &APIError{Code: data.Code, Message: "搜索失败", Path: "cloudsearch"}
	}
	out := source.SearchPage{Page: page}
	for _, s := range data.Result.Songs {
		if s.ID == 0 {
			continue
		}
		out.Candidates = append(out.Candidates, source.Candidate{
			Track: s.track(),
			VIP:   s.Fee == 1 || s.Fee == 4,
		})
	}
	out.Pages = (data.Result.SongCount + limit - 1) / limit
	if out.Pages <= 0 && len(out.Candidates) > 0 {
		out.Pages = 1
	}
	return out, nil
}

// Resolve 实现 source.Source。
func (c *Client) Resolve(ctx context.Context, ref source.Ref, quality source.Quality) (source.Resolved, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	audioID := ref.ExternalID
	var program *source.Track
	if strings.HasPrefix(audioID, programPrefix) {
		p, err := c.programLocked(ctx, audioID)
		if err != nil {
			return source.Resolved{}, err
		}
		t := p.track()
		program = &t
		audioID = strconv.FormatInt(p.MainSong.ID, 10)
	}
	id, err := strconv.ParseInt(audioID, 10, 64)
	if err != nil || id <= 0 {
		return source.Resolved{}, fmt.Errorf("netease: 歌曲 ID 无效: %s", ref.ExternalID)
	}
	if err := ctx.Err(); err != nil {
		return source.Resolved{}, err
	}
	var code float64
	var body []byte
	path := "song/enhance/player/url/v1"
	if program != nil {
		// 节目 mainSong 使用标准取流接口；V1 会对公开节目返回 -462。
		// 避免使用 netease-music 默认的 linuxapi（上游网关已返回 502），改走 weapi。
		path = "song/enhance/player/url"
		code, body, _ = neautil.CreateRequest("POST", musicHost+"/weapi/song/enhance/player/url", map[string]string{
			"ids": "[" + strconv.FormatInt(id, 10) + "]",
			"br":  "320000",
		}, &neautil.Options{
			Crypto: "weapi",
		})
	} else {
		svc := &neaservice.SongUrlV1Service{ID: strconv.FormatInt(id, 10), Level: levelFor(quality), SkipUNM: true, EncodeType: encodeTypeFor(quality)}
		code, body, err = svc.SongUrl()
	}
	if err := ctx.Err(); err != nil {
		return source.Resolved{}, err
	}
	if err != nil {
		return source.Resolved{}, fmt.Errorf("netease: 取流: %w", err)
	}
	if code != 200 {
		return source.Resolved{}, apiError(int(code), "取流失败", path)
	}
	resolved, err := parseResolved(body, ref.ExternalID, id, path)
	if err != nil {
		return source.Resolved{}, err
	}
	if resolved.Stream.URL == "" {
		return source.Resolved{}, fmt.Errorf("netease: 该曲目无版权或需要会员")
	}
	if err := ctx.Err(); err != nil {
		return source.Resolved{}, err
	}
	if program != nil {
		resolved.Track = *program
	}
	resolved.Stream.Headers = map[string]string{
		"Referer":    musicHost + "/",
		"User-Agent": defaultUA,
	}
	if cookie := c.cookieHeader(); cookie != "" {
		resolved.Stream.Headers["Cookie"] = cookie
	}
	return resolved, nil
}

// Track 读取单曲或节目元数据，供下载等非 TUI 场景使用。
func (c *Client) Track(ctx context.Context, ref source.Ref) (source.Track, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return source.Track{}, err
	}
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		p, err := c.programLocked(ctx, ref.ExternalID)
		return p.track(), err
	}
	id, err := strconv.ParseInt(ref.ExternalID, 10, 64)
	if err != nil {
		return source.Track{}, fmt.Errorf("netease: 歌曲 ID 无效: %s", ref.ExternalID)
	}
	svc := &neaservice.SongDetailService{Ids: strconv.FormatInt(id, 10)}
	code, body := svc.SongDetail()
	if code != 200 {
		return source.Track{}, &APIError{Code: int(code), Message: "歌曲信息不可用", Path: "song/detail"}
	}
	return parseSongDetail(body)
}

func parseSongDetail(body []byte) (source.Track, error) {
	tracks, err := parseSongDetails(body)
	if err != nil {
		return source.Track{}, err
	}
	if len(tracks) == 0 {
		return source.Track{}, fmt.Errorf("netease: 歌曲不存在")
	}
	return tracks[0], nil
}

func parseSongDetails(body []byte) ([]source.Track, error) {
	var data struct {
		Code  int      `json:"code"`
		Songs []neSong `json:"songs"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("netease: 解析歌曲信息: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return nil, &APIError{Code: data.Code, Message: "歌曲信息不可用", Path: "song/detail"}
	}
	out := make([]source.Track, 0, len(data.Songs))
	for _, song := range data.Songs {
		if song.ID == 0 {
			continue
		}
		out = append(out, song.track())
	}
	return out, nil
}

func levelFor(q source.Quality) neaservice.SongQualityLevel {
	if q == source.QualityLossless {
		return neaservice.Lossless
	}
	return neaservice.Exhigh
}

func encodeTypeFor(q source.Quality) string {
	if q == source.QualityLossless {
		return "flac"
	}
	return "mp3"
}

func parseResolved(body []byte, externalID string, audioID int64, path string) (source.Resolved, error) {
	var data struct {
		Code int `json:"code"`
		Data []struct {
			ID            int64  `json:"id"`
			URL           string `json:"url"`
			Br            int    `json:"br"`
			Code          int    `json:"code"`
			Expi          int    `json:"expi"`
			Type          string `json:"type"`
			EncodeType    string `json:"encodeType"`
			Level         string `json:"level"`
			Fee           int    `json:"fee"`
			FreeTrialInfo any    `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return source.Resolved{}, fmt.Errorf("netease: 解析取流响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return source.Resolved{}, &APIError{Code: data.Code, Message: "取流失败", Path: path}
	}
	if len(data.Data) == 0 {
		return source.Resolved{}, &APIError{Code: data.Code, Message: "没有返回音轨", Path: path}
	}
	index := -1
	for i := range data.Data {
		if data.Data[i].ID == audioID {
			index = i
			break
		}
	}
	if index < 0 {
		return source.Resolved{}, fmt.Errorf("netease: %s 未返回请求的音轨 ID %d", path, audioID)
	}
	track := data.Data[index]
	if track.FreeTrialInfo != nil {
		return source.Resolved{}, fmt.Errorf("netease: 该曲目仅提供试听片段")
	}
	if strings.TrimSpace(track.URL) == "" {
		return source.Resolved{}, fmt.Errorf("netease: 该曲目无版权或需要会员")
	}
	expires := time.Now().Add(20 * time.Minute)
	if track.Expi > 0 {
		expires = time.Now().Add(time.Duration(track.Expi) * time.Second)
	}
	codec := track.Type
	if codec == "" {
		codec = track.EncodeType
	}
	return source.Resolved{
		Track: source.Track{
			Source:     source.NetEase,
			ExternalID: externalID,
			Page:       1,
		},
		Stream: source.Stream{
			URL:       normalizeURL(track.URL),
			Codec:     codec,
			ExpiresAt: expires,
			Quality:   qualityLabel(track.Level, track.Br),
		},
	}, nil
}

func qualityLabel(level string, br int) string {
	switch level {
	case "standard":
		return "128k"
	case "higher":
		return "192k"
	case "exhigh":
		return "320k"
	case "lossless":
		return "无损"
	case "hires":
		return "Hi-Res"
	case "jyeffect", "sky":
		return "沉浸音效"
	case "jymaster":
		return "母带"
	}
	if br > 0 {
		return fmt.Sprintf("%dk", br/1000)
	}
	return "未知音质"
}

// Lyrics 实现 source.Source。
//
// 协议库的 LyricService 走的是旧 linuxapi（/api/linux/forward），容易触发风控
// 返回 HTML，且底层 CreateRequest 在 JSON 提取 code 失败时会把状态伪装成 200。
// 这里直接走 weapi/song/lyric/v1（同时获取逐字 yrc/ytlrc 与标准 lrc/tlyric），并校验 HTTP 状态码。
func (c *Client) Lyrics(ctx context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		return nil, "", ctx.Err()
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	body, err := c.fetchLyrics(ctx, ref.ExternalID)
	if err != nil {
		return nil, "", err
	}
	lines, err := parseLyrics(body)
	if err != nil || len(lines) == 0 {
		return nil, "", err
	}
	return lines, "网易云歌词", nil
}

func (c *Client) fetchLyrics(ctx context.Context, id string) ([]byte, error) {
	jar := neautil.GetGlobalCookieJar()
	params, err := neautil.ApiParamsEncode(map[string]interface{}{
		"id":         id,
		"cp":         false,
		"tv":         0,
		"lv":         0,
		"rv":         0,
		"kv":         0,
		"yv":         0,
		"ytv":        0,
		"yrv":        0,
		"os":         sessionOS,
		"csrf_token": neautil.GetCsrfToken(jar),
	})
	if err != nil {
		return nil, fmt.Errorf("netease: 编码歌词请求: %w", err)
	}
	form := url.Values{}
	for k, v := range params {
		form.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, lyricAPI, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("netease: 构造歌词请求: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Referer", musicHost)

	timeout := neautil.HTTPClientTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	client := &http.Client{Timeout: timeout, Jar: jar}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("netease: 请求歌词失败: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("netease: 读取歌词响应: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("netease: 歌词接口返回 HTTP %d", resp.StatusCode)
	}
	return body, nil
}

const yrcTranslationToleranceMS = 300

func parseLyrics(body []byte) ([]lyrics.Line, error) {
	var data struct {
		Code        int  `json:"code"`
		Uncollected bool `json:"uncollected"`
		NoLyric     bool `json:"nolyric"`
		PureMusic   bool `json:"pureMusic"`
		LRC         struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		TLyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
		YRC struct {
			Lyric string `json:"lyric"`
		} `json:"yrc"`
		YTLyric struct {
			Lyric string `json:"lyric"`
		} `json:"ytlrc"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("<")) {
			return nil, fmt.Errorf("netease: 歌词接口返回了非 JSON 页面（可能触发风控或网络异常）")
		}
		return nil, fmt.Errorf("netease: 解析歌词响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return nil, &APIError{Code: data.Code, Message: "歌词不可用", Path: "song/lyric"}
	}
	// 无版权 / 未收录的曲目会带着 uncollected 返回一行「暂无歌词」占位，
	// 必须当作没有歌词，才能继续走 LRCLIB 兜底。
	if data.Uncollected || data.NoLyric {
		return nil, nil
	}
	if yrcLines := lyrics.ParseYRC(data.YRC.Lyric); len(yrcLines) > 0 && hasYRCWords(yrcLines) {
		if !data.PureMusic && len(yrcLines) == 1 && isPlaceholderLyric(yrcLines[0].Text) {
			return nil, nil
		}
		translated := lyrics.ParseLRC(data.YTLyric.Lyric)
		if len(translated) == 0 {
			translated = lyrics.ParseLRC(data.TLyric.Lyric)
		}
		mergeLyricTranslation(yrcLines, translated, yrcTranslationToleranceMS)
		return yrcLines, nil
	}
	lines := lyrics.ParseLRC(data.LRC.Lyric)
	if !data.PureMusic && len(lines) == 1 && isPlaceholderLyric(lines[0].Text) {
		return nil, nil
	}
	mergeLyricTranslation(lines, lyrics.ParseLRC(data.TLyric.Lyric), 0)
	return lines, nil
}

func hasYRCWords(lines []lyrics.Line) bool {
	for _, line := range lines {
		if len(line.Words) > 0 {
			return true
		}
	}
	return false
}

// mergeLyricTranslation 按起始时间把译文挂到原文行上。
// toleranceMS == 0 时仅做精确时间戳匹配（普通 LRC）；toleranceMS > 0 时先精确匹配，
// 再对剩余未匹配行在 ±toleranceMS 窗口内按最近距离配对（用于 YRC 与 tlyric/ytlrc 对齐）。
func mergeLyricTranslation(lines, translated []lyrics.Line, toleranceMS int) {
	if len(lines) == 0 || len(translated) == 0 {
		return
	}
	if toleranceMS <= 0 {
		byStart := make(map[int]string, len(translated))
		for _, line := range translated {
			if text := strings.TrimSpace(line.Text); text != "" {
				byStart[line.StartMS] = text
			}
		}
		for i := range lines {
			if text, ok := byStart[lines[i].StartMS]; ok {
				lines[i].Translation = text
			}
		}
		return
	}

	type transEntry struct {
		startMS int
		text    string
	}
	entries := make([]transEntry, 0, len(translated))
	for _, line := range translated {
		if text := strings.TrimSpace(line.Text); text != "" {
			entries = append(entries, transEntry{startMS: line.StartMS, text: text})
		}
	}
	if len(entries) == 0 {
		return
	}
	used := make([]bool, len(entries))

	// 第一轮：精确时间戳匹配。
	for i := range lines {
		for j, entry := range entries {
			if !used[j] && entry.startMS == lines[i].StartMS {
				lines[i].Translation = entry.text
				used[j] = true
				break
			}
		}
	}

	// 第二轮：在 ±toleranceMS 内按时间差从小到大贪心匹配剩余行，避免邻近行错抢。
	type candidate struct {
		lineIdx  int
		transIdx int
		diff     int
	}
	var candidates []candidate
	for i := range lines {
		if lines[i].Translation != "" {
			continue
		}
		for j, entry := range entries {
			if used[j] {
				continue
			}
			diff := lines[i].StartMS - entry.startMS
			if diff < 0 {
				diff = -diff
			}
			if diff <= toleranceMS {
				candidates = append(candidates, candidate{lineIdx: i, transIdx: j, diff: diff})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].diff != candidates[j].diff {
			return candidates[i].diff < candidates[j].diff
		}
		if candidates[i].lineIdx != candidates[j].lineIdx {
			return candidates[i].lineIdx < candidates[j].lineIdx
		}
		return candidates[i].transIdx < candidates[j].transIdx
	})
	for _, c := range candidates {
		if lines[c.lineIdx].Translation != "" || used[c.transIdx] {
			continue
		}
		lines[c.lineIdx].Translation = entries[c.transIdx].text
		used[c.transIdx] = true
	}
}

// isPlaceholderLyric 判断网易云用一行文案表示「这首歌没有歌词」的情况。
func isPlaceholderLyric(text string) bool {
	switch strings.TrimSpace(text) {
	case "暂无歌词", "暂无歌词。", "暂无歌词~":
		return true
	}
	return false
}

// DailyRecommendations 实现 source.DailyRecommender。
func (c *Client) DailyRecommendations(ctx context.Context) ([]source.Track, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	if !c.LoggedIn() {
		return nil, fmt.Errorf("netease: 登录后才能获取每日推荐")
	}
	return c.dailyRecommendationsLocked(ctx)
}

func (c *Client) dailyRecommendationsLocked(ctx context.Context) ([]source.Track, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	svc := &neaservice.RecommendSongsService{}
	code, body := svc.RecommendSongs()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError(int(code), "每日推荐不可用", "discovery/recommend/songs")
	}
	return parseDailySongs(body)
}

func parseDailySongs(body []byte) ([]source.Track, error) {
	var data struct {
		Code int `json:"code"`
		Data struct {
			DailySongs []neSong `json:"dailySongs"`
			Songs      []neSong `json:"songs"`
		} `json:"data"`
		DailySongs []neSong `json:"dailySongs"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("netease: 解析每日推荐: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return nil, apiError(data.Code, "每日推荐不可用", "discovery/recommend/songs")
	}
	raw := data.Data.DailySongs
	if len(raw) == 0 {
		raw = data.Data.Songs
	}
	if len(raw) == 0 {
		raw = data.DailySongs
	}
	out := make([]source.Track, 0, len(raw))
	for _, s := range raw {
		if s.ID == 0 {
			continue
		}
		out = append(out, s.track())
	}
	return out, nil
}

// RemotePlaylists 实现 source.Source。
func (c *Client) RemotePlaylists(ctx context.Context) ([]source.Playlist, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	u := c.User()
	if !u.LoggedIn || u.ID == "" {
		account, err := c.accountLocked(ctx)
		if err != nil {
			return nil, err
		}
		if !account.LoggedIn {
			return nil, nil
		}
		u = account
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	svc := &neaservice.UserPlaylistService{Uid: u.ID, Limit: "1000", Offset: "0"}
	code, body := svc.UserPlaylist()
	if code != 200 {
		return nil, apiError(int(code), "歌单列表不可用", "user/playlist")
	}
	return parsePlaylists(body)
}

func parsePlaylists(body []byte) ([]source.Playlist, error) {
	var data struct {
		Code     int `json:"code"`
		Playlist []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			TrackCount int    `json:"trackCount"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("netease: 解析歌单响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return nil, apiError(data.Code, "歌单列表不可用", "user/playlist")
	}
	out := make([]source.Playlist, 0, len(data.Playlist))
	for _, p := range data.Playlist {
		if p.ID == 0 {
			continue
		}
		out = append(out, source.Playlist{
			ID:       "netease-pl-" + strconv.FormatInt(p.ID, 10),
			Source:   source.NetEase,
			RemoteID: strconv.FormatInt(p.ID, 10),
			Title:    p.Name,
			Count:    p.TrackCount,
		})
	}
	return out, nil
}

// PlaylistTracks 实现 source.Source。
func (c *Client) PlaylistTracks(ctx context.Context, remoteID string) ([]source.Track, error) {
	c.opMu.Lock()
	defer c.opMu.Unlock()
	id, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("netease: 歌单 ID 无效: %s", remoteID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	code, body := requestPlaylistDetail(strconv.FormatInt(id, 10))
	if code != 200 {
		return nil, apiError(int(code), "歌单不可用", "playlist/detail")
	}
	parsed, err := parsePlaylistDetail(body)
	if err != nil {
		return nil, err
	}
	if len(parsed.Missing) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		extra, ferr := c.songDetails(ctx, parsed.Missing)
		if ferr != nil && len(parsed.Tracks) == 0 {
			return nil, ferr
		}
		parsed.Tracks = append(parsed.Tracks, extra...)
	}
	if len(parsed.Order) == 0 {
		return parsed.Tracks, nil
	}
	byID := make(map[string]source.Track, len(parsed.Tracks))
	for _, track := range parsed.Tracks {
		byID[track.ExternalID] = track
	}
	out := make([]source.Track, 0, len(parsed.Order))
	for _, id := range parsed.Order {
		if track, ok := byID[id]; ok {
			out = append(out, track)
		}
	}
	return out, nil
}

func requestPlaylistDetail(id string) (float64, []byte) {
	// 歌单详情可能受服务端缓存影响，保留 timestamp 以获取刚加入的歌曲。
	code, body, _ := neautil.CreateRequest("POST", musicHost+"/api/v6/playlist/detail", map[string]string{
		"id":        id,
		"n":         "100000",
		"s":         "8",
		"timestamp": strconv.FormatInt(time.Now().UnixMilli(), 10),
	}, &neautil.Options{Crypto: "weapi"})
	return code, body
}

func (c *Client) songDetails(ctx context.Context, ids []string) ([]source.Track, error) {
	const batch = 100
	out := make([]source.Track, 0, len(ids))
	for i := 0; i < len(ids); i += batch {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := i + batch
		if end > len(ids) {
			end = len(ids)
		}
		svc := &neaservice.SongDetailService{Ids: strings.Join(ids[i:end], ",")}
		code, body := svc.SongDetail()
		if code != 200 {
			return out, apiError(int(code), "歌曲信息不可用", "song/detail")
		}
		part, err := parseSongDetails(body)
		if err != nil {
			return out, err
		}
		out = append(out, part...)
	}
	return out, nil
}

// AddToPlaylist 实现 source.PlaylistWriter：把一首歌加入当前账号的网易云歌单。
func (c *Client) AddToPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		return fmt.Errorf("netease: 播客节目请加入本地歌单，云端歌曲歌单不支持节目")
	}
	if ref.Source != source.NetEase {
		return fmt.Errorf("netease: 不能把 %s 的歌曲加入网易云歌单", ref.Source)
	}
	if ref.ExternalID == "" {
		return fmt.Errorf("netease: 歌曲 ID 为空")
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录后再写入云端歌单")
	}
	c.ensureCsrf()
	id, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return fmt.Errorf("netease: 歌单 ID 无效: %s", remoteID)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.opMu.Lock()
	defer c.opMu.Unlock()
	trackIDs, err := json.Marshal([]string{ref.ExternalID})
	if err != nil {
		return fmt.Errorf("netease: 编码歌曲 ID: %w", err)
	}
	// 新接口是 playlist/manipulate/tracks；旧的 playlist/track/add 在部分账号上会返回 401。
	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, _ := neautil.CreateRequest("POST",
		"https://music.163.com/api/playlist/manipulate/tracks",
		map[string]string{
			"op":       "add",
			"pid":      strconv.FormatInt(id, 10),
			"trackIds": string(trackIDs),
			"imme":     "true",
		}, options)
	if code != 200 {
		if int(code) == 401 {
			return fmt.Errorf("netease: 加入歌单被拒（401）：登录态/CSRF 失效，或目标歌单不属于当前账号；请重新登录或换一个自己创建的歌单")
		}
		return &APIError{Code: int(code), Message: "加入歌单失败", Path: "playlist/manipulate/tracks"}
	}
	if err := parsePlaylistWriteResponse(body); err != nil {
		if apiErr, ok := err.(*APIError); ok && apiErr.Code == 401 {
			return fmt.Errorf("netease: 加入歌单被拒（401）：登录态/CSRF 失效，或目标歌单不属于当前账号；请重新登录或换一个自己创建的歌单")
		}
		return err
	}
	return nil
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
	jar.SetCookies(musicURL, []*http.Cookie{{Name: "__csrf", Value: token, Path: "/"}})
	c.mu.Lock()
	c.cookies["__csrf"] = token
	c.mu.Unlock()
}

func parsePlaylistWriteResponse(body []byte) error {
	var data struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return fmt.Errorf("netease: 解析加歌响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return &APIError{Code: data.Code, Message: data.Message, Path: "playlist/manipulate/tracks"}
	}
	return nil
}

type parsedPlaylist struct {
	Tracks  []source.Track
	Order   []string
	Missing []string
}

func parsePlaylistTracks(body []byte) ([]source.Track, error) {
	parsed, err := parsePlaylistDetail(body)
	if err != nil {
		return nil, err
	}
	if len(parsed.Order) == 0 {
		return parsed.Tracks, nil
	}
	byID := make(map[string]source.Track, len(parsed.Tracks))
	for _, track := range parsed.Tracks {
		byID[track.ExternalID] = track
	}
	out := make([]source.Track, 0, len(parsed.Order))
	for _, id := range parsed.Order {
		if track, ok := byID[id]; ok {
			out = append(out, track)
		}
	}
	return out, nil
}

func parsePlaylistDetail(body []byte) (parsedPlaylist, error) {
	var data struct {
		Code   int `json:"code"`
		Result struct {
			Tracks []neSong `json:"tracks"`
		} `json:"result"`
		Playlist struct {
			Tracks   []neSong `json:"tracks"`
			TrackIDs []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return parsedPlaylist{}, fmt.Errorf("netease: 解析歌单详情: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		return parsedPlaylist{}, apiError(data.Code, "歌单不可用", "playlist/detail")
	}
	raw := data.Result.Tracks
	if len(raw) == 0 {
		raw = data.Playlist.Tracks
	}
	tracks := make([]source.Track, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, song := range raw {
		if song.ID == 0 {
			continue
		}
		track := song.track()
		if seen[track.ExternalID] {
			continue
		}
		seen[track.ExternalID] = true
		tracks = append(tracks, track)
	}
	if len(data.Playlist.TrackIDs) == 0 {
		return parsedPlaylist{Tracks: tracks}, nil
	}
	order := make([]string, 0, len(data.Playlist.TrackIDs))
	var missing []string
	for _, item := range data.Playlist.TrackIDs {
		if item.ID == 0 {
			continue
		}
		id := strconv.FormatInt(item.ID, 10)
		order = append(order, id)
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	return parsedPlaylist{Tracks: tracks, Order: order, Missing: missing}, nil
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
