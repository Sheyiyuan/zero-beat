package bilibili

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/source"
)

func (s *Source) requireFavWriteAuth(action string) error {
	if !s.LoggedIn() {
		return fmt.Errorf("bilibili: 请先登录后再%s", action)
	}
	if strings.TrimSpace(s.client.Cookies()["bili_jct"]) == "" {
		return fmt.Errorf("bilibili: 登录态缺少 bili_jct，请重新登录")
	}
	return nil
}

func parseFavMediaID(remoteID, readOnlyErr string) (int64, error) {
	raw := strings.TrimSpace(remoteID)
	if raw == "watch-later" {
		return 0, fmt.Errorf("bilibili: %s", readOnlyErr)
	}
	parsed := parseRemotePlaylistID(raw)
	switch parsed.kind {
	case remotePlaylistFavorite:
		return parsed.mediaID, nil
	case remotePlaylistSeason, remotePlaylistSeries, remotePlaylistWatchLater:
		return 0, fmt.Errorf("bilibili: %s", readOnlyErr)
	default:
		return 0, fmt.Errorf("bilibili: 收藏夹 ID 无效: %s", remoteID)
	}
}

// AddToPlaylist 实现 source.PlaylistWriter；仅支持写入纯数字收藏夹 ID。
func (s *Source) AddToPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	if ref.Source != source.Bilibili {
		return fmt.Errorf("bilibili: 不能把 %s 的歌曲加入 B 站收藏夹", ref.Source)
	}
	mediaID, err := parseFavMediaID(remoteID, "合集、系列和稍后再看为只读歌单，仅支持写入收藏夹")
	if err != nil {
		return err
	}
	return s.client.AddFavorite(ctx, mediaID, ref.ExternalID)
}

// RemoveFromPlaylist 实现 source.PlaylistRemover；将 BV 号解析为 aid 后从收藏夹移出。
func (s *Source) RemoveFromPlaylist(ctx context.Context, remoteID string, ref source.Ref) error {
	if ref.Source != source.Bilibili {
		return fmt.Errorf("bilibili: 不能从 B 站收藏夹移除 %s 的歌曲", ref.Source)
	}
	bvid := strings.TrimSpace(ref.ExternalID)
	if bvid == "" {
		return fmt.Errorf("bilibili: 视频 ID 为空")
	}
	mediaID, err := parseFavMediaID(remoteID, "合集、系列和稍后再看为只读歌单，仅支持从收藏夹移除视频")
	if err != nil {
		return err
	}
	if err := s.requireFavWriteAuth("操作收藏夹"); err != nil {
		return err
	}
	info, err := s.client.VideoInfo(ctx, bvid)
	if err != nil {
		return err
	}
	if info.Aid <= 0 {
		return fmt.Errorf("bilibili: 视频 %s 没有 aid，无法移出收藏夹", bvid)
	}
	return s.client.RemoveFavorite(ctx, mediaID, info.Aid)
}

// CreatePlaylist 实现 source.CloudPlaylistManager：创建 B 站收藏夹。
func (s *Source) CreatePlaylist(ctx context.Context, title string, private bool) (source.Playlist, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return source.Playlist{}, fmt.Errorf("bilibili: 收藏夹名称不能为空")
	}
	if err := s.requireFavWriteAuth("创建收藏夹"); err != nil {
		return source.Playlist{}, err
	}
	folder, err := s.client.CreateFavFolder(ctx, title, private)
	if err != nil {
		return source.Playlist{}, err
	}
	remoteID := strconv.FormatInt(folder.MediaID, 10)
	return source.Playlist{
		ID:       "bili-fav-" + remoteID,
		Source:   source.Bilibili,
		RemoteID: remoteID,
		Title:    folder.Title,
		Count:    folder.Count,
	}, nil
}

// RenamePlaylist 实现 source.CloudPlaylistManager：重命名 B 站收藏夹。
func (s *Source) RenamePlaylist(ctx context.Context, remoteID, title string) error {
	mediaID, err := parseFavMediaID(remoteID, "合集、系列和稍后再看为只读歌单，不支持重命名")
	if err != nil {
		return err
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("bilibili: 收藏夹名称不能为空")
	}
	if err := s.requireFavWriteAuth("重命名收藏夹"); err != nil {
		return err
	}
	return s.client.RenameFavFolder(ctx, mediaID, title)
}

// DeletePlaylist 实现 source.CloudPlaylistManager：删除当前账号创建的 B 站收藏夹。
func (s *Source) DeletePlaylist(ctx context.Context, remoteID string) error {
	mediaID, err := parseFavMediaID(remoteID, "合集、系列和稍后再看为只读歌单，不支持删除")
	if err != nil {
		return err
	}
	if err := s.requireFavWriteAuth("删除收藏夹"); err != nil {
		return err
	}
	return s.client.DeleteFavFolder(ctx, mediaID)
}

// UnsubscribePlaylist 实现 source.CloudPlaylistManager：取消订阅他人 B 站收藏夹。
func (s *Source) UnsubscribePlaylist(ctx context.Context, remoteID string) error {
	mediaID, err := parseFavMediaID(remoteID, "合集、系列和稍后再看暂不支持取消订阅，仅支持取消订阅他人收藏夹")
	if err != nil {
		return err
	}
	if err := s.requireFavWriteAuth("取消订阅收藏夹"); err != nil {
		return err
	}
	return s.client.UnsubscribeFavFolder(ctx, mediaID)
}
