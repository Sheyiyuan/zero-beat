package lyrics

import (
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	// 网易云 YRC 行头：[lineStartMs,lineDurationMs]
	yrcLineHeader = regexp.MustCompile(`^\[(\d+),(\d+)\](.*)$`)

	// 网易云 YRC 逐字时间标记：(wordStartMs,wordDurationMs,flag)
	yrcWordTag = regexp.MustCompile(`\((\d+),(\d+),(-?\d+)\)`)
)

// ParseYRC 解析网易云逐字歌词（YRC）文本，按起始时间升序稳定返回。
//
// 支持标准逐字行 `[startMs,durationMs](wordStartMs,wordDurationMs,flag)text...`
// 以及网易云顶部 JSON 制作信息行 `{"t":0,"c":[{"tx":"作词: "},{"tx":"..."}]}`。
// 空行、纯空白行与畸形行会被静默忽略。
func ParseYRC(raw string) []Line {
	raw = strings.TrimPrefix(raw, "\uFEFF")
	raw = normalizeText(raw)
	if strings.TrimSpace(raw) == "" {
		return nil
	}

	var out []Line
	for _, rawLine := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "{") {
			if credit, ok := parseYRCCreditLine(trimmed); ok {
				out = append(out, credit)
			}
			continue
		}

		// 保留行尾可能存在的词间空格，仅去掉行首缩进。
		line := strings.TrimLeft(rawLine, " \t")
		header := yrcLineHeader.FindStringSubmatch(line)
		if header == nil {
			continue
		}
		lineStart, err1 := strconv.ParseInt(header[1], 10, 64)
		lineDur, err2 := strconv.ParseInt(header[2], 10, 64)
		if err1 != nil || err2 != nil {
			continue
		}
		body := header[3]
		matches := yrcWordTag.FindAllStringSubmatchIndex(body, -1)
		if len(matches) == 0 {
			continue
		}

		words := make([]Word, 0, len(matches))
		var fullText strings.Builder
		for i, m := range matches {
			wStart, err1 := strconv.ParseInt(body[m[2]:m[3]], 10, 64)
			wDur, err2 := strconv.ParseInt(body[m[4]:m[5]], 10, 64)
			if err1 != nil || err2 != nil {
				continue
			}
			textEnd := len(body)
			if i+1 < len(matches) {
				textEnd = matches[i+1][0]
			}
			wordText := body[m[1]:textEnd]
			if wordText == "" {
				continue
			}
			words = append(words, Word{
				StartMS:    wStart,
				DurationMS: wDur,
				Text:       wordText,
			})
			fullText.WriteString(wordText)
		}
		text := strings.TrimSpace(fullText.String())
		if text == "" || len(words) == 0 {
			continue
		}
		out = append(out, Line{
			StartMS: int(lineStart),
			EndMS:   lineStart + lineDur,
			Text:    text,
			Words:   words,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartMS < out[j].StartMS })
	return out
}

func parseYRCCreditLine(line string) (Line, bool) {
	var credit struct {
		T int64 `json:"t"`
		C []struct {
			TX string `json:"tx"`
		} `json:"c"`
	}
	if err := json.Unmarshal([]byte(line), &credit); err != nil {
		return Line{}, false
	}
	var b strings.Builder
	for _, item := range credit.C {
		b.WriteString(item.TX)
	}
	text := strings.TrimSpace(b.String())
	if text == "" {
		return Line{}, false
	}
	return Line{
		StartMS: int(credit.T),
		Text:    text,
	}, true
}
