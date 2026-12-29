package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/source"
)

var (
	_ source.PlaylistRemover      = (*Client)(nil)
	_ source.CloudPlaylistManager = (*Client)(nil)
)

const (
	playlistManipulateAPI  = musicHost + "/api/playlist/manipulate/tracks"
	playlistCreateAPI      = musicHost + "/weapi/playlist/create"
	playlistRenameEAPI     = "https://interface3.music.163.com/eapi/playlist/update/name"
	playlistRenameEAPIPath = "/api/playlist/update/name"
	playlistDeleteAPI      = musicHost + "/weapi/playlist/remove"
	playlistUnsubscribeAPI = musicHost + "/weapi/playlist/unsubscribe"
)

func parsePlaylistID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || id <= 0 {
		return "", fmt.Errorf("netease: 歌单 ID 无效: %s", raw)
	}
	return strconv.FormatInt(id, 10), nil
}

// AddToPlaylist 实现 source.PlaylistWriter：把一首歌加入当前账号的网易云歌单。
func (c *Client) AddToPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	return c.manipulatePlaylistTrack(ctx, "add", remoteID, ref)
}

// RemoveFromPlaylist 实现 source.PlaylistRemover：从当前账号的网易云歌单移除一首歌。
func (c *Client) RemoveFromPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	return c.manipulatePlaylistTrack(ctx, "del", remoteID, ref)
}

func (c *Client) manipulatePlaylistTrack(ctx context.Context, op, remoteID string, ref source.Ref) error {
	action := "加入歌单"
	if op == "del" {
		action = "移出歌单"
	}
	trackID := strings.TrimSpace(ref.ExternalID)
	if strings.HasPrefix(trackID, programPrefix) {
		if op == "del" {
			return fmt.Errorf("netease: 播客节目不支持从云端歌曲歌单移除")
		}
		return fmt.Errorf("netease: 播客节目请加入本地歌单，云端歌曲歌单不支持节目")
	}
	if ref.Source != source.NetEase {
		if op == "del" {
			return fmt.Errorf("netease: 不能从网易云歌单移除 %s 的歌曲", ref.Source)
		}
		return fmt.Errorf("netease: 不能把 %s 的歌曲加入网易云歌单", ref.Source)
	}
	if trackID == "" {
		return fmt.Errorf("netease: 歌曲 ID 为空")
	}
	if err := validateContentID(trackID); err != nil {
		return err
	}
	pid, err := parsePlaylistID(remoteID)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录后再操作云端歌单")
	}
	c.ensureCsrf()

	// 直接调用 playlist/manipulate/tracks（不经上游 PlaylistTracksService，
	// 规避 v1.6.0 重复拼接 TrackIds 的缺陷）。
	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		code, body, _ := neautil.CreateRequest(
			"POST",
			playlistManipulateAPI,
			map[string]string{
				"op":       op,
				"pid":      pid,
				"trackIds": "[" + trackID + "]",
				"imme":     "true",
			},
			options,
		)
		return code, body
	})
	if err != nil {
		return err
	}
	return checkPlaylistWriteResult(int(code), body, "playlist/manipulate/tracks", action+"失败")
}

// CreatePlaylist 实现 source.CloudPlaylistManager：创建当前账号的云端歌单。
func (c *Client) CreatePlaylist(ctx context.Context, title string, private bool) (source.Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return source.Playlist{}, fmt.Errorf("netease: 歌单名称不能为空")
	}
	if err := ctx.Err(); err != nil {
		return source.Playlist{}, err
	}
	if !c.LoggedIn() {
		return source.Playlist{}, fmt.Errorf("netease: 请先登录后再创建云端歌单")
	}
	c.ensureCsrf()

	privacy := "0"
	if private {
		privacy = "10"
	}
	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		code, body, _ := neautil.CreateRequest(
			"POST",
			playlistCreateAPI,
			map[string]string{
				"name":    title,
				"privacy": privacy,
			},
			options,
		)
		return code, body
	})
	if err != nil {
		return source.Playlist{}, err
	}
	if err := checkPlaylistWriteResult(int(code), body, "playlist/create", "创建歌单失败"); err != nil {
		return source.Playlist{}, err
	}
	return parseCreatedPlaylist(body, title)
}

func parseCreatedPlaylist(body []byte, fallbackTitle string) (source.Playlist, error) {
	var data struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		Msg      string `json:"msg"`
		ID       int64  `json:"id"`
		Playlist struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return source.Playlist{}, fmt.Errorf("netease: 解析创建歌单响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		msg := firstNonEmpty(data.Message, data.Msg, "创建歌单失败")
		return source.Playlist{}, apiError(data.Code, msg, "playlist/create")
	}
	id := data.ID
	if id <= 0 {
		id = data.Playlist.ID
	}
	if id <= 0 {
		return source.Playlist{}, fmt.Errorf("netease: 创建歌单响应缺少歌单 ID")
	}
	remoteID := strconv.FormatInt(id, 10)
	name := strings.TrimSpace(data.Playlist.Name)
	if name == "" {
		name = fallbackTitle
	}
	return source.Playlist{
		ID:       "netease-pl-" + remoteID,
		Source:   source.NetEase,
		RemoteID: remoteID,
		Title:    name,
	}, nil
}

// RenamePlaylist 实现 source.CloudPlaylistManager：重命名当前账号的云端歌单。
func (c *Client) RenamePlaylist(ctx context.Context, remoteID, title string) error {
	pid, err := parsePlaylistID(remoteID)
	if err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("netease: 歌单名称不能为空")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录后再重命名云端歌单")
	}
	c.ensureCsrf()

	options := &neautil.Options{
		Crypto:  "eapi",
		Url:     playlistRenameEAPIPath,
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		code, body, _ := neautil.CreateRequest(
			"POST",
			playlistRenameEAPI,
			map[string]string{
				"id":   pid,
				"name": title,
			},
			options,
		)
		return code, body
	})
	if err != nil {
		return err
	}
	return checkPlaylistWriteResult(int(code), body, "playlist/update/name", "重命名歌单失败")
}

// DeletePlaylist 实现 source.CloudPlaylistManager：删除当前账号创建的云端歌单。
func (c *Client) DeletePlaylist(ctx context.Context, remoteID string) error {
	pid, err := parsePlaylistID(remoteID)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录后再删除云端歌单")
	}
	c.ensureCsrf()

	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		code, body, _ := neautil.CreateRequest(
			"POST",
			playlistDeleteAPI,
			map[string]string{
				"ids": "[" + pid + "]",
			},
			options,
		)
		return code, body
	})
	if err != nil {
		return err
	}
	return checkPlaylistWriteResult(int(code), body, "playlist/remove", "删除歌单失败")
}

// UnsubscribePlaylist 实现 source.CloudPlaylistManager：取消收藏他人云端歌单。
func (c *Client) UnsubscribePlaylist(ctx context.Context, remoteID string) error {
	pid, err := parsePlaylistID(remoteID)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录后再取消收藏云端歌单")
	}
	c.ensureCsrf()

	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		code, body, _ := neautil.CreateRequest(
			"POST",
			playlistUnsubscribeAPI,
			map[string]string{
				"id": pid,
			},
			options,
		)
		return code, body
	})
	if err != nil {
		return err
	}
	return checkPlaylistWriteResult(int(code), body, "playlist/unsubscribe", "取消收藏歌单失败")
}

func checkPlaylistWriteResult(code int, body []byte, path, fallbackMsg string) error {
	if code != 200 {
		msg := extractAPIErrorMessage(body, fallbackMsg)
		return apiError(code, msg, path)
	}
	return parsePlaylistStatusResponse(body, path, fallbackMsg)
}

func extractAPIErrorMessage(body []byte, fallback string) string {
	var data struct {
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if json.Unmarshal(body, &data) == nil {
		return firstNonEmpty(data.Message, data.Msg, fallback)
	}
	return fallback
}

func parsePlaylistStatusResponse(body []byte, path, fallbackMsg string) error {
	var data struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return fmt.Errorf("netease: 解析 %s 响应: %w", path, err)
	}
	if data.Code != 0 && data.Code != 200 {
		msg := firstNonEmpty(data.Message, data.Msg, fallbackMsg)
		return apiError(data.Code, msg, path)
	}
	return nil
}

func parsePlaylistWriteResponse(body []byte) error {
	return parsePlaylistStatusResponse(body, "playlist/manipulate/tracks", "操作歌单失败")
}
