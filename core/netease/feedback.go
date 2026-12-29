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
	_ source.TrackLiker        = (*Client)(nil)
	_ source.LikedTracksReader = (*Client)(nil)
	_ source.FMTrasher         = (*Client)(nil)
)

const defaultFMTrashPlayedSeconds = 25

func validateFeedbackTrackRef(ref source.Ref, action string) (string, error) {
	if ref.Source != source.NetEase {
		return "", fmt.Errorf("netease: 不支持对 %s 曲目%s", ref.Source, action)
	}
	id := strings.TrimSpace(ref.ExternalID)
	if strings.HasPrefix(id, programPrefix) {
		return "", fmt.Errorf("netease: 播客节目不支持%s", action)
	}
	if err := validateContentID(id); err != nil {
		return "", err
	}
	return id, nil
}

// LikeTrack 实现 source.TrackLiker：将网易云歌曲标记为红心喜欢或取消喜欢。
func (c *Client) LikeTrack(ctx context.Context, ref source.Ref, like bool) error {
	id, err := validateFeedbackTrackRef(ref, "红心操作")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录网易云音乐后再操作红心")
	}
	c.ensureCsrf()

	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		c, b, _ := neautil.CreateRequest(
			"POST",
			musicHost+"/weapi/radio/like",
			map[string]string{
				"trackId": id,
				"like":    strconv.FormatBool(like),
				"alg":     "itembased",
				"time":    "3",
			},
			options,
		)
		return c, b
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError(int(code), "红心操作失败", "radio/like")
	}
	return parseFeedbackResponse(body, "radio/like", "红心操作失败")
}

// TrashFMTrack 实现 source.FMTrasher：在私人 FM 中将歌曲移入垃圾桶（不喜欢）。
func (c *Client) TrashFMTrack(ctx context.Context, ref source.Ref, playedSeconds int) error {
	id, err := validateFeedbackTrackRef(ref, "标记不喜欢")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.LoggedIn() {
		return fmt.Errorf("netease: 请先登录网易云音乐后再标记不喜欢")
	}
	if playedSeconds <= 0 {
		playedSeconds = defaultFMTrashPlayedSeconds
	}
	c.ensureCsrf()

	endpoint := fmt.Sprintf("%s/weapi/radio/trash/add?alg=RT&songId=%s&time=%d", musicHost, id, playedSeconds)
	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		c, b, _ := neautil.CreateRequest(
			"POST",
			endpoint,
			map[string]string{"songId": id},
			options,
		)
		return c, b
	})
	if err != nil {
		return err
	}
	if code != 200 {
		return apiError(int(code), "标记不喜欢失败", "radio/trash/add")
	}
	return parseFeedbackResponse(body, "radio/trash/add", "标记不喜欢失败")
}

// LikedTrackIDs 实现 source.LikedTracksReader：读取当前网易云账号已红心喜欢的曲目 ID 集合。
func (c *Client) LikedTrackIDs(ctx context.Context) (map[string]bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.LoggedIn() {
		return nil, fmt.Errorf("netease: 请先登录网易云音乐")
	}
	u := c.User()
	if !u.LoggedIn || strings.TrimSpace(u.ID) == "" {
		account, err := c.fetchAccount(ctx)
		if err != nil {
			return nil, err
		}
		if !account.LoggedIn || strings.TrimSpace(account.ID) == "" {
			return nil, fmt.Errorf("netease: 请先登录网易云音乐")
		}
		u = account
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		c, b, _ := neautil.CreateRequest(
			"POST",
			musicHost+"/weapi/song/like/get",
			map[string]string{"uid": strings.TrimSpace(u.ID)},
			options,
		)
		return c, b
	})
	if err != nil {
		return nil, err
	}
	if code != 200 {
		return nil, apiError(int(code), "读取红心列表失败", "song/like/get")
	}
	return parseLikedTrackIDs(body)
}

func parseFeedbackResponse(body []byte, path, fallbackMsg string) error {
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

func parseLikedTrackIDs(body []byte) (map[string]bool, error) {
	var data struct {
		Code    int               `json:"code"`
		Message string            `json:"message"`
		Msg     string            `json:"msg"`
		IDs     []json.RawMessage `json:"ids"`
	}
	if err := json.Unmarshal(body, &data); err != nil {
		return nil, fmt.Errorf("netease: 解析红心列表响应: %w", err)
	}
	if data.Code != 0 && data.Code != 200 {
		msg := firstNonEmpty(data.Message, data.Msg, "读取红心列表失败")
		return nil, apiError(data.Code, msg, "song/like/get")
	}
	out := make(map[string]bool, len(data.IDs))
	for _, raw := range data.IDs {
		if id := parseFlexID(raw); id > 0 {
			out[strconv.FormatInt(id, 10)] = true
		}
	}
	return out, nil
}
