package netease

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	neautil "github.com/go-musicfox/netease-music/util"

	"github.com/sheyiyuan/zero-beat/core/lyrics"
	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/source"
)

const (
	lyricAPI                  = musicHost + "/weapi/song/lyric/v1"
	yrcTranslationToleranceMS = 300
)

// Lyrics 实现 source.Source。
//
// 协议库的 LyricService 走的是旧 linuxapi（/api/linux/forward），容易触发风控
// 返回 HTML，且底层 CreateRequest 在 JSON 提取 code 失败时会把状态伪装成 200。
// 这里直接走 weapi/song/lyric/v1（同时获取逐字 yrc/ytlrc 与标准 lrc/tlyric），并校验 HTTP 状态码。
func (c *Client) Lyrics(ctx context.Context, ref source.Ref) ([]lyrics.Line, string, error) {
	if strings.HasPrefix(ref.ExternalID, programPrefix) {
		return nil, "", ctx.Err()
	}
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
	return netguard.Do(c.guardPool(), ctx, "", func(runCtx context.Context) ([]byte, bool, error) {
		c.opMu.Lock()
		jar := neautil.GetGlobalCookieJar()
		csrf := neautil.GetCsrfToken(jar)
		c.opMu.Unlock()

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
			"csrf_token": csrf,
		})
		if err != nil {
			return nil, false, fmt.Errorf("netease: 编码歌词请求: %w", err)
		}
		form := url.Values{}
		for k, v := range params {
			form.Set(k, v)
		}
		req, err := http.NewRequestWithContext(runCtx, http.MethodPost, lyricAPI, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, false, fmt.Errorf("netease: 构造歌词请求: %w", err)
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
			return nil, false, fmt.Errorf("netease: 请求歌词失败: %w", err)
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, false, fmt.Errorf("netease: 读取歌词响应: %w", err)
		}
		if resp.StatusCode != http.StatusOK {
			return nil, isRiskControlCode(resp.StatusCode), fmt.Errorf("netease: 歌词接口返回 HTTP %d", resp.StatusCode)
		}
		return body, isRiskControlCode(responseBodyCode(body)), nil
	})
}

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
