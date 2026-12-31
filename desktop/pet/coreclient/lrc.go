package coreclient

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// LyricLine is a single timestamped lyric entry.
type LyricLine struct {
	TimeMS int64
	Text   string
}

var (
	lrcTimeRe   = regexp.MustCompile(`\[(\d{1,3}):(\d{2})(?:[.:](\d{1,3}))?\]`)
	lrcOffsetRe = regexp.MustCompile(`(?i)\[offset:\s*([+-]?\d+)\s*\]`)
)

// ParseLRC parses synced LRC text into chronologically sorted LyricLines.
// Supports multiple timestamps per line, fractional centiseconds/milliseconds, and [offset:ms].
func ParseLRC(raw string) []LyricLine {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var offsetMS int64
	if m := lrcOffsetRe.FindStringSubmatch(raw); len(m) == 2 {
		if v, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			offsetMS = v
		}
	}

	rawLines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var out []LyricLine
	for _, line := range rawLines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		matches := lrcTimeRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(lrcTimeRe.ReplaceAllString(line, ""))
		if text == "" {
			continue
		}
		for _, idx := range matches {
			minStr := line[idx[2]:idx[3]]
			secStr := line[idx[4]:idx[5]]
			mins, err1 := strconv.ParseInt(minStr, 10, 64)
			secs, err2 := strconv.ParseInt(secStr, 10, 64)
			if err1 != nil || err2 != nil {
				continue
			}
			var fracMS int64
			if idx[6] >= 0 && idx[7] > idx[6] {
				fracStr := line[idx[6]:idx[7]]
				fv, err := strconv.ParseInt(fracStr, 10, 64)
				if err == nil {
					switch len(fracStr) {
					case 1:
						fracMS = fv * 100
					case 2:
						fracMS = fv * 10
					default:
						fracMS = fv
					}
				}
			}
			t := mins*60*1000 + secs*1000 + fracMS - offsetMS
			if t < 0 {
				t = 0
			}
			out = append(out, LyricLine{TimeMS: t, Text: text})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].TimeMS < out[j].TimeMS
	})
	return out
}

// ActiveLyric returns the current and next lyric lines for position posMS.
func ActiveLyric(lines []LyricLine, posMS int64) (current string, next string) {
	if len(lines) == 0 {
		return "", ""
	}
	// Binary search for the last line with TimeMS <= posMS.
	idx := sort.Search(len(lines), func(i int) bool {
		return lines[i].TimeMS > posMS
	}) - 1
	if idx < 0 {
		// Before the first lyric timestamp: preview upcoming first line as next.
		return "", lines[0].Text
	}
	current = lines[idx].Text
	if idx+1 < len(lines) {
		next = lines[idx+1].Text
	}
	return current, next
}
