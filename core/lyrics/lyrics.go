// Package lyrics 解析歌词并按时间轴定位当前行。
//
// 目前两类输入：标准 LRC 文本、B 站字幕（已带起止时间）。
package lyrics

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Word 是逐字歌词中的单个词或字及其时间跨度。
type Word struct {
	StartMS    int64  `json:"start_ms"`
	DurationMS int64  `json:"duration_ms"`
	Text       string `json:"text"`
}

// Line 是一行带起始时间的歌词；Translation 是该行译文（没有则为空）。
// 逐字歌词（如网易云 YRC）会额外填充 EndMS 与 Words；普通 LRC 下二者为零值/空。
type Line struct {
	StartMS     int
	EndMS       int64
	Text        string
	Translation string
	Words       []Word
}

// HasWords 判断是否有逐字时间轴，允许开头有无逐字信息的制作人员行。
func HasWords(lines []Line) bool {
	for _, line := range lines {
		if len(line.Words) > 0 {
			return true
		}
	}
	return false
}

// Parse 优先解析 LRC，缺少有效时间轴时保留纯文本中的非空行。
func Parse(synced, plain string) []Line {
	if lines := ParseLRC(synced); len(lines) > 0 {
		return lines
	}
	var lines []Line
	for raw := range strings.SplitSeq(normalizeText(plain), "\n") {
		if text := strings.TrimSpace(raw); text != "" {
			lines = append(lines, Line{Text: text})
		}
	}
	return lines
}

var lrcTag = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

// ParseLRC 解析 LRC 文本，按时间升序返回。
func ParseLRC(text string) []Line {
	var out []Line
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		matches := lrcTag.FindAllStringSubmatch(line, -1)
		if len(matches) == 0 {
			continue
		}
		content := strings.TrimSpace(lrcTag.ReplaceAllString(line, ""))
		if content == "" {
			continue
		}
		for _, m := range matches {
			min, err1 := strconv.Atoi(m[1])
			sec, err2 := strconv.Atoi(m[2])
			if err1 != nil || err2 != nil {
				continue
			}
			ms := 0
			if m[3] != "" {
				frac := m[3]
				switch len(frac) {
				case 1:
					frac += "00"
				case 2:
					frac += "0"
				}
				v, err := strconv.Atoi(frac)
				if err == nil {
					ms = v
				}
			}
			out = append(out, Line{StartMS: (min*60+sec)*1000 + ms, Text: content})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartMS < out[j].StartMS })
	return out
}

// ActiveIndex 返回 posMS 时刻应高亮的行号；尚未开始时返回 -1。
func ActiveIndex(lines []Line, posMS int) int {
	if len(lines) == 0 {
		return -1
	}
	idx := -1
	for i := range lines {
		if lines[i].StartMS <= posMS {
			idx = i
			continue
		}
		break
	}
	return idx
}

// Clone 返回带时间偏移的副本（用于负偏移等调整）。
func Clone(lines []Line, offsetMS int) []Line {
	if offsetMS == 0 || len(lines) == 0 {
		return lines
	}
	out := make([]Line, len(lines))
	delta := int64(offsetMS)
	for i, l := range lines {
		out[i] = l
		out[i].StartMS += offsetMS
		if l.EndMS > 0 {
			out[i].EndMS += delta
		}
		if len(l.Words) > 0 {
			words := make([]Word, len(l.Words))
			for j, w := range l.Words {
				w.StartMS += delta
				words[j] = w
			}
			out[i].Words = words
		}
	}
	return out
}
