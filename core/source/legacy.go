package source

import (
	"net/url"
	"strings"
)

// 仅供旧的无注册表入口和没有实现新接口的内置音源替身使用。
func legacyTrackKind(ref Ref) TrackKind {
	if ref.Source == NetEase && strings.HasPrefix(strings.TrimSpace(ref.ExternalID), "program:") {
		return TrackKindEpisode
	}
	return TrackKindDefault
}

func legacyNonWritablePrefixes(id ID) []string {
	if id == Bilibili {
		return []string{"season:", "series:", "watchlater"}
	}
	return nil
}

// LegacyNonWritableRemoteID 保留旧客户端未指定音源时的精确判断。
func LegacyNonWritableRemoteID(remoteID string) bool {
	id := strings.TrimSpace(remoteID)
	return strings.HasPrefix(id, "season:") || strings.HasPrefix(id, "series:") || id == "watchlater"
}

// LegacyBVID 只为兼容旧库的 songs.bvid 字段。
func LegacyBVID(id ID, externalID string) string {
	if id == Bilibili {
		return externalID
	}
	return ""
}

// 老歌单可能缺少音源标识，仅对已知图床补公开的 Referer。
func legacyCoverHeaders(rawURL string) map[string]string {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if host == "hdslb.com" || strings.HasSuffix(host, ".hdslb.com") ||
		host == "bilibili.com" || strings.HasSuffix(host, ".bilibili.com") {
		return map[string]string{"Referer": "https://www.bilibili.com/"}
	}
	return nil
}
