package bili

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var emTag = regexp.MustCompile(`<[^>]+>`)

func jsonUnmarshal(data []byte, out any) error { return json.Unmarshal(data, out) }

// stripEm 去掉搜索结果里的高亮标签与 HTML 实体。
func stripEm(s string) string {
	s = emTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&amp;", "&")
	s = strings.ReplaceAll(s, "&quot;", `"`)
	s = strings.ReplaceAll(s, "&#39;", "'")
	s = strings.ReplaceAll(s, "&lt;", "<")
	s = strings.ReplaceAll(s, "&gt;", ">")
	return strings.TrimSpace(s)
}

// parseClock 把「mm:ss」或「hh:mm:ss」解析成秒。
func parseClock(s string) int {
	parts := strings.Split(strings.TrimSpace(s), ":")
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// normalizeURL 补全协议相对地址。
func normalizeURL(raw string) string {
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

func isRiskControlCode(code int) bool {
	return code == 412 || code == 429 || code == -412 || code == -799 || code == -352 || code == -403
}

func isRiskControl(err error) bool {
	var ae *APIError
	if !asAPIError(err, &ae) {
		return false
	}
	return isRiskControlCode(ae.Code)
}

const (
	bvAlphabet = "FcwAPNKTMug3GV5Lj7EJnHpWsx4tb8haYeviqBz6rkCy12mUSDQX9RdoZf"
	bvXorCode  = uint64(23442827791579)
	bvMaxAid   = uint64(1) << 51
	bvBase     = uint64(58)
)

// av2bv 使用 B 站通用 XOR 置换算法将 av 号转换为标准 12 位 BV 号。
func av2bv(aid int64) (string, error) {
	if aid <= 0 || uint64(aid) >= bvMaxAid {
		return "", errInvalid("av 号无效")
	}
	b := []byte("BV1000000000")
	idx := 11
	tmp := (bvMaxAid | uint64(aid)) ^ bvXorCode
	for tmp != 0 && idx >= 0 {
		b[idx] = bvAlphabet[tmp%bvBase]
		tmp /= bvBase
		idx--
	}
	b[3], b[9] = b[9], b[3]
	b[4], b[7] = b[7], b[4]
	return string(b), nil
}

func parseAVToken(token string) (string, bool) {
	token = strings.TrimSpace(token)
	if len(token) < 3 {
		return "", false
	}
	if token[0] != 'a' && token[0] != 'A' {
		return "", false
	}
	if token[1] != 'v' && token[1] != 'V' {
		return "", false
	}
	numStr := token[2:]
	for i := 0; i < len(numStr); i++ {
		if numStr[i] < '0' || numStr[i] > '9' {
			return "", false
		}
	}
	aid, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil || aid <= 0 {
		return "", false
	}
	bv, err := av2bv(aid)
	if err != nil {
		return "", false
	}
	return bv, true
}

// ParseBVID 从 BV 号、av 号或视频链接里提取 BV 号。
func ParseBVID(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", errInvalid("空输入")
	}
	if u, err := url.Parse(input); err == nil && u.Host != "" {
		for _, segment := range strings.Split(strings.Trim(u.Path, "/"), "/") {
			if strings.HasPrefix(segment, "BV") && len(segment) == 12 {
				return segment, nil
			}
			if bv, ok := parseAVToken(segment); ok {
				return bv, nil
			}
		}
		if q := u.Query().Get("bvid"); q != "" {
			return q, nil
		}
		return "", errInvalid("链接里找不到 BV 号")
	}
	if strings.HasPrefix(input, "BV") && len(input) == 12 {
		return input, nil
	}
	if bv, ok := parseAVToken(input); ok {
		return bv, nil
	}
	if !strings.Contains(input, "://") && strings.Contains(input, ":") {
		return "", errInvalid("看起来不是 BV 号")
	}
	if strings.Contains(input, "BV") {
		idx := strings.Index(input, "BV")
		candidate := input[idx:]
		if len(candidate) >= 12 {
			return candidate[:12], nil
		}
	}
	return "", errInvalid("看起来不是 BV 号")
}

type invalidInput string

func (e invalidInput) Error() string { return "bilibili: " + string(e) }

func errInvalid(msg string) error { return invalidInput(msg) }
