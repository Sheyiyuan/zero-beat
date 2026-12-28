package netease

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	neaservice "github.com/go-musicfox/netease-music/service"
	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/source"
)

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
	code, body, err := c.callCodeBody(ctx, "", svc.Search)
	if err != nil {
		return source.SearchPage{}, err
	}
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
	audioID := ref.ExternalID
	var program *source.Track
	if strings.HasPrefix(audioID, programPrefix) {
		p, err := c.fetchProgram(ctx, audioID)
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
		code, body, err = c.callCodeBody(ctx, "", func() (float64, []byte) {
			c, b, _ := neautil.CreateRequest("POST", musicHost+"/weapi/song/enhance/player/url", map[string]string{
				"ids": "[" + strconv.FormatInt(id, 10) + "]",
				"br":  "320000",
			}, &neautil.Options{
				Crypto: "weapi",
			})
			return c, b
		})
	} else {
		svc := &neaservice.SongUrlV1Service{ID: strconv.FormatInt(id, 10), Level: levelFor(quality), SkipUNM: true, EncodeType: encodeTypeFor(quality)}
		code, body, err = c.callCodeBodyErr(ctx, "", svc.SongUrl)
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
	if err := ctx.Err(); err != nil {
		return source.Track{}, err
	}
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		p, err := c.fetchProgram(ctx, ref.ExternalID)
		return p.track(), err
	}
	id, err := strconv.ParseInt(ref.ExternalID, 10, 64)
	if err != nil {
		return source.Track{}, fmt.Errorf("netease: 歌曲 ID 无效: %s", ref.ExternalID)
	}
	svc := &neaservice.SongDetailService{Ids: strconv.FormatInt(id, 10)}
	code, body, err := c.callCodeBody(ctx, "", svc.SongDetail)
	if err != nil {
		return source.Track{}, err
	}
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
