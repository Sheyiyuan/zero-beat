package tui

import (
	"context"
	"strings"

	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// SetSpeed 通过 daemon RPC player.speed 设置播放倍速（0.5–2.0），返回实际生效倍速。
func (c *DaemonClient) SetSpeed(ctx context.Context, speed float64) (float64, error) {
	var res struct {
		Speed float64 `json:"speed"`
	}
	if err := c.Call(ctx, corecontrol.MethodPlayerSpeed, map[string]any{
		"speed": speed,
	}, &res); err != nil {
		return 0, err
	}
	return normalizePlaybackSpeed(res.Speed), nil
}

// CreateCloudPlaylist 通过 daemon RPC library.create (kind="cloud") 在平台创建云端歌单并导入本地镜像。
func (c *DaemonClient) CreateCloudPlaylist(ctx context.Context, src, title string, private bool) (store.Playlist, error) {
	var out rpcLibraryPlaylist
	if err := c.Call(ctx, "library.create", map[string]any{
		"title":   strings.TrimSpace(title),
		"kind":    "cloud",
		"source":  strings.TrimSpace(src),
		"private": private,
	}, &out); err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// RenamePlaylistWithCloud 通过 daemon RPC library.rename 重命名歌单；syncCloud=true 时同步修改云端平台标题。
func (c *DaemonClient) RenamePlaylistWithCloud(ctx context.Context, id, title string, syncCloud bool) error {
	params := map[string]any{
		"playlist_id": id,
		"title":       strings.TrimSpace(title),
	}
	if syncCloud {
		params["sync_cloud"] = true
	}
	return c.Call(ctx, "library.rename", params, nil)
}

// DeletePlaylistWithCloud 通过 daemon RPC library.delete 删除歌单；
// 仅在显式传入 syncCloud=true 或 unsubscribe=true 时同步执行平台删除或取消收藏。
func (c *DaemonClient) DeletePlaylistWithCloud(ctx context.Context, id string, syncCloud, unsubscribe bool) error {
	params := map[string]any{
		"playlist_id": id,
	}
	if syncCloud {
		params["sync_cloud"] = true
	}
	if unsubscribe {
		params["unsubscribe"] = true
	}
	return c.Call(ctx, "library.delete", params, nil)
}

// RemoveSongFromPlaylistWithCloud 通过 daemon RPC library.remove_song 从歌单移出曲目；
// 仅在显式传入 syncCloud=true 时同步从云端平台歌单移出。
func (c *DaemonClient) RemoveSongFromPlaylistWithCloud(ctx context.Context, playlistID, songID string, syncCloud bool) error {
	params := map[string]any{
		"playlist_id": playlistID,
		"song_id":     songID,
	}
	if syncCloud {
		params["sync_cloud"] = true
	}
	return c.Call(ctx, "library.remove_song", params, nil)
}
