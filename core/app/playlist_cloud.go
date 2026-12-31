package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

func (s *Service) retryOnSessionExpired(ctx context.Context, src source.Source, fn func() error) error {
	err := fn()
	if errors.Is(err, source.ErrSessionExpired) {
		if refresher, ok := source.AsSessionRefresher(src); ok {
			if rerr := refresher.RefreshSession(ctx); rerr == nil {
				s.persistSession(src)
				err = fn()
			}
		}
	}
	s.persistSession(src)
	return err
}

// CreateCloudPlaylist 在指定音源平台创建云端歌单/收藏夹，并立刻导入本地远端镜像。
func (s *Service) CreateCloudPlaylist(ctx context.Context, srcID source.ID, title string, private bool) (store.Playlist, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return store.Playlist{}, err
	}
	if s.store == nil {
		return store.Playlist{}, fmt.Errorf("没有可用的存储")
	}
	if s.sources == nil {
		return store.Playlist{}, fmt.Errorf("没有可用的音源")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return store.Playlist{}, fmt.Errorf("歌单名不能为空")
	}
	srcID = source.ID(strings.TrimSpace(string(srcID)))
	src := s.sources.Get(srcID)
	if src == nil {
		return store.Playlist{}, fmt.Errorf("未知音源 %q", srcID)
	}
	mgr, ok := source.AsCloudPlaylistManager(src)
	if !ok {
		return store.Playlist{}, fmt.Errorf("%s 不支持管理云端歌单", src.Name())
	}

	var created source.Playlist
	err := s.retryOnSessionExpired(ctx, src, func() error {
		var callErr error
		created, callErr = mgr.CreatePlaylist(ctx, title, private)
		return callErr
	})
	if err != nil {
		return store.Playlist{}, err
	}

	plSource := created.Source
	if plSource == "" {
		plSource = src.ID()
	}
	plTitle := strings.TrimSpace(created.Title)
	if plTitle == "" {
		plTitle = title
	}
	plID := strings.TrimSpace(created.ID)
	if plID == "" && created.RemoteID != "" {
		plID = BrowsePlaylistID(source.BrowseRef{Source: plSource, Kind: source.BrowsePlaylist, ID: created.RemoteID})
	}
	pl, err := s.store.EnsurePlaylist(store.Playlist{
		ID:       plID,
		Source:   string(plSource),
		Title:    plTitle,
		Kind:     store.PlaylistKindRemote,
		RemoteID: strings.TrimSpace(created.RemoteID),
	})
	if err != nil {
		return store.Playlist{}, err
	}
	bumpLibraryRevision()
	return pl, nil
}

// RenameCloudPlaylist 同步重命名平台上的云端歌单/收藏夹，成功后更新本地远端镜像标题。
func (s *Service) RenameCloudPlaylist(ctx context.Context, playlistID, title string) (store.Playlist, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return store.Playlist{}, err
	}
	if s.store == nil {
		return store.Playlist{}, fmt.Errorf("没有可用的存储")
	}
	if s.sources == nil {
		return store.Playlist{}, fmt.Errorf("没有可用的音源")
	}
	playlistID = strings.TrimSpace(playlistID)
	title = strings.TrimSpace(title)
	if playlistID == "" {
		return store.Playlist{}, fmt.Errorf("缺少歌单 ID")
	}
	if title == "" {
		return store.Playlist{}, fmt.Errorf("歌单名不能为空")
	}
	p, err := s.store.Playlist(playlistID)
	if err != nil {
		return store.Playlist{}, err
	}
	if p.Kind != store.PlaylistKindRemote || strings.TrimSpace(p.RemoteID) == "" {
		return store.Playlist{}, fmt.Errorf("只有远端歌单支持云端重命名")
	}
	if s.sources.IsNonWritableRemoteID(source.ID(p.Source), p.RemoteID) {
		return store.Playlist{}, fmt.Errorf("该远端歌单为只读列表，不支持云端重命名")
	}
	src := s.sources.GetString(p.Source)
	if src == nil {
		return store.Playlist{}, fmt.Errorf("未知音源 %q", p.Source)
	}
	mgr, ok := source.AsCloudPlaylistManager(src)
	if !ok {
		return store.Playlist{}, fmt.Errorf("%s 不支持管理云端歌单", src.Name())
	}

	if err := s.retryOnSessionExpired(ctx, src, func() error {
		return mgr.RenamePlaylist(ctx, p.RemoteID, title)
	}); err != nil {
		return store.Playlist{}, err
	}

	if err := s.store.RenameRemotePlaylistTitle(p.ID, title); err != nil {
		return store.Playlist{}, err
	}
	bumpLibraryRevision()
	return s.store.Playlist(p.ID)
}

// DeleteCloudPlaylist 删除平台自建云端歌单（unsubscribe=false）或取消收藏/订阅他人云端歌单（unsubscribe=true），
// 仅在云端接口成功后才删除本地镜像。
func (s *Service) DeleteCloudPlaylist(ctx context.Context, playlistID string, unsubscribe bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	if s.sources == nil {
		return fmt.Errorf("没有可用的音源")
	}
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return fmt.Errorf("缺少歌单 ID")
	}
	p, err := s.store.Playlist(playlistID)
	if err != nil {
		return err
	}
	if p.Kind != store.PlaylistKindRemote || strings.TrimSpace(p.RemoteID) == "" {
		return fmt.Errorf("只有远端歌单支持云端删除或取消收藏")
	}
	if s.sources.IsNonWritableRemoteID(source.ID(p.Source), p.RemoteID) {
		return fmt.Errorf("该远端歌单为只读列表，不支持云端删除或取消收藏")
	}
	// 先校验本地引用约束，避免远端删除成功但本地镜像无法清理。
	referenced, err := s.store.IsReferenced(p.ID)
	if err != nil {
		return err
	}
	if referenced {
		return fmt.Errorf("歌单被其他混合歌单引用，先移除引用")
	}
	src := s.sources.GetString(p.Source)
	if src == nil {
		return fmt.Errorf("未知音源 %q", p.Source)
	}
	mgr, ok := source.AsCloudPlaylistManager(src)
	if !ok {
		return fmt.Errorf("%s 不支持管理云端歌单", src.Name())
	}

	if err := s.retryOnSessionExpired(ctx, src, func() error {
		if unsubscribe {
			return mgr.UnsubscribePlaylist(ctx, p.RemoteID)
		}
		return mgr.DeletePlaylist(ctx, p.RemoteID)
	}); err != nil {
		return err
	}
	return s.DeletePlaylistCompletely(p.ID)
}

// RemoveFromCloudPlaylist 从平台云端歌单/收藏夹移出一首同源歌曲；
// 若本地存在对应远端镜像歌单，成功后同步清理本地镜像条目与隐藏标记。
func (s *Service) RemoveFromCloudPlaylist(ctx context.Context, srcID source.ID, remoteID string, song store.Song) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.sources == nil {
		return fmt.Errorf("没有可用的音源")
	}
	remoteID = strings.TrimSpace(remoteID)
	if remoteID == "" {
		return fmt.Errorf("缺少云端歌单 ID")
	}
	song = resolveCloudSong(s.store, song)
	if song.Source == "" || song.ExternalID() == "" {
		return fmt.Errorf("曲目信息不完整，无法从云端歌单移除")
	}
	srcID = source.ID(strings.TrimSpace(string(srcID)))
	if srcID == "" {
		srcID = source.ID(song.Source)
	}
	if source.ID(song.Source) != srcID {
		return fmt.Errorf("只能移除同来源曲目")
	}
	if s.sources.IsNonWritableRemoteID(srcID, remoteID) {
		return fmt.Errorf("只读歌单不支持移除歌曲")
	}
	src := s.sources.Get(srcID)
	if src == nil {
		return fmt.Errorf("未知音源 %q", srcID)
	}
	remover, ok := source.AsPlaylistRemover(src)
	if !ok {
		return fmt.Errorf("%s 不支持从云端歌单移除歌曲", src.Name())
	}

	ref := RefFromSong(song)
	if !s.sources.CanWriteTrack(ref) {
		return fmt.Errorf("该曲目不支持从云端歌曲歌单移除")
	}
	if err := s.retryOnSessionExpired(ctx, src, func() error {
		return remover.RemoveFromPlaylist(ctx, remoteID, ref)
	}); err != nil {
		return err
	}

	if s.store != nil {
		mirrors, err := s.store.RemotePlaylistIDs(string(srcID), remoteID)
		if err != nil {
			return err
		}
		if len(mirrors) > 0 {
			for _, mirrorID := range mirrors {
				if err := s.store.RemoveRemoteMirrorSong(mirrorID, song.ID); err != nil {
					return err
				}
			}
			bumpLibraryRevision()
		}
	}
	return nil
}

// RemoveSongFromCloudMirror 按本地远端镜像歌单 ID 从平台云端歌单移出曲目并同步更新本地镜像。
func (s *Service) RemoveSongFromCloudMirror(ctx context.Context, playlistID string, song store.Song) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return fmt.Errorf("缺少歌单 ID")
	}
	p, err := s.store.Playlist(playlistID)
	if err != nil {
		return err
	}
	if p.Kind != store.PlaylistKindRemote || strings.TrimSpace(p.RemoteID) == "" {
		return fmt.Errorf("只有远端歌单支持同步移除云端曲目")
	}
	return s.RemoveFromCloudPlaylist(ctx, source.ID(p.Source), p.RemoteID, song)
}

func resolveCloudSong(st *store.Store, song store.Song) store.Song {
	song = store.NormalizeSong(song)
	if song.Source != "" && song.ExternalID() != "" {
		return song
	}
	id := strings.TrimSpace(song.ID)
	if id == "" {
		return song
	}
	if st != nil {
		if stored, err := st.Song(id); err == nil {
			return store.NormalizeSong(stored)
		}
	}
	first := strings.IndexByte(id, ':')
	last := strings.LastIndexByte(id, ':')
	if first > 0 && last > first+1 && last < len(id)-1 {
		if page, err := strconv.Atoi(id[last+1:]); err == nil && page > 0 {
			src := id[:first]
			ext := id[first+1 : last]
			return store.NormalizeSong(store.Song{
				ID:       id,
				Source:   src,
				RemoteID: ext,
				BVID:     source.LegacyBVID(source.ID(src), ext),
				Page:     page,
			})
		}
	}
	return song
}
