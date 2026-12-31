// Package netease 是网易云音乐客户端，实现 source.Source。
//
// v0.3 起改用 go-musicfox/netease-music（MIT）作为协议层：它覆盖 weapi/eapi、
// 二维码登录所需的 chainId、cloudsearch 与 song_url_v1 的 8 档音质。
// 我们只保留自己的 Source 适配、错误分类和元数据映射，避免 TUI 依赖第三方类型。
package netease

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

const (
	musicHost = "https://music.163.com"
	defaultUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

	// 网易云按 cookie 里的 os/appver 判定客户端身份。扫码登录走的是网页流程，
	// 统一按 PC 客户端发请求，避免登录态被当成「身份不一致」提前失效。
	sessionOS     = "pc"
	sessionAppVer = "8.10.35"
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
	source.NetEaseBrowseRules
	// opMu 串行化协议层调用：go-musicfox/netease-music 使用全局 cookie jar，
	// 并发请求与 SetSession/Logout 同时发生会读写同一份全局状态。
	opMu        sync.Mutex
	floorCursor commentFloorCursor // 由 opMu 保护，只保存最近一次翻页位置

	mu      sync.RWMutex
	jar     http.CookieJar
	cookies map[string]string
	user    source.User
	pool    *netguard.Pool
}

// New 创建客户端并初始化协议层。
func New() *Client {
	configure()
	c := &Client{
		cookies: map[string]string{},
		pool:    netguard.NewPool(DefaultPoolOptions()),
	}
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
