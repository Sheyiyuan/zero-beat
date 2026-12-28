package netease

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	neaservice "github.com/go-musicfox/netease-music/service"
	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/source"
)

// DailyRecommendations 实现 source.DailyRecommender。
func (c *Client) DailyRecommendations(ctx context.Context) ([]source.Track, error) {
	if !c.LoggedIn() {
		return nil, fmt.Errorf("netease: 登录后才能获取每日推荐")
	}
	return c.fetchDailyRecommendations(ctx)
}

func (c *Client) fetchDailyRecommendations(ctx context.Context) ([]source.Track, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	svc := &neaservice.RecommendSongsService{}
	code, body, err := c.callCodeBody(ctx, "", svc.RecommendSongs)
	if err != nil {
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
	u := c.User()
	if !u.LoggedIn || u.ID == "" {
		account, err := c.fetchAccount(ctx)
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
	code, body, err := c.callCodeBody(ctx, "", svc.UserPlaylist)
	if err != nil {
		return nil, err
	}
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
	id, err := strconv.ParseInt(remoteID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("netease: 歌单 ID 无效: %s", remoteID)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		return requestPlaylistDetail(strconv.FormatInt(id, 10))
	})
	if err != nil {
		return nil, err
	}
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
		code, body, err := c.callCodeBody(ctx, "", svc.SongDetail)
		if err != nil {
			return out, err
		}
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
	trackIDs, err := json.Marshal([]string{ref.ExternalID})
	if err != nil {
		return fmt.Errorf("netease: 编码歌曲 ID: %w", err)
	}
	// 新接口是 playlist/manipulate/tracks；旧的 playlist/track/add 在部分账号上会返回 401。
	options := &neautil.Options{
		Crypto:  "weapi",
		Cookies: []*http.Cookie{{Name: "os", Value: "pc"}},
	}
	code, body, err := c.callCodeBody(ctx, "", func() (float64, []byte) {
		c, b, _ := neautil.CreateRequest("POST",
			"https://music.163.com/api/playlist/manipulate/tracks",
			map[string]string{
				"op":       "add",
				"pid":      strconv.FormatInt(id, 10),
				"trackIds": string(trackIDs),
				"imme":     "true",
			}, options)
		return c, b
	})
	if err != nil {
		return err
	}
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
