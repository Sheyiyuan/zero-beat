package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const (
	daemonLibraryPageLimit = 200
	daemonTaskPollInterval = 30 * time.Millisecond
)

func (t rpcLibraryTrack) toSong() store.Song {
	title := strings.TrimSpace(t.OriginalTitle)
	if title == "" {
		title = t.Title
	}
	extID := strings.TrimSpace(t.TrackRef.ExternalID)
	if extID == "" {
		extID = strings.TrimSpace(t.TrackRef.RemoteID)
	}
	partCount := t.PartCount
	if partCount <= 0 {
		partCount = t.TrackRef.PartCount
	}
	return store.NormalizeSong(store.Song{
		ID:          t.ID,
		Source:      t.Source,
		RemoteID:    extID,
		BVID:        source.LegacyBVID(source.ID(t.Source), extID),
		Page:        t.TrackRef.Page,
		CID:         int64(t.TrackRef.CID),
		Extra:       t.TrackRef.Extra,
		PartCount:   partCount,
		Title:       title,
		CustomTitle: strings.TrimSpace(t.CustomTitle),
		Artist:      t.Artist,
		Album:       t.Album,
		Duration:    int(t.DurationMS / 1000),
		Cover:       t.Cover,
	})
}

func (t rpcLibraryTrack) toTrack() source.Track {
	s := t.toSong()
	return source.Track{
		Source:     source.ID(s.Source),
		ExternalID: s.ExternalID(),
		Page:       max(1, s.Page),
		PartCount:  s.PartCount,
		CID:        s.CID,
		Extra:      s.Extra,
		Title:      s.Title,
		Artist:     s.Artist,
		Album:      s.Album,
		Duration:   s.Duration,
		Cover:      s.Cover,
	}
}

func (p rpcLibraryPlaylist) toPlaylist() store.Playlist {
	return store.Playlist{
		ID:           p.ID,
		Title:        p.Title,
		Kind:         p.Kind,
		Source:       p.Source,
		RemoteID:     p.RemoteID,
		RootPath:     p.RootPath,
		Count:        p.Count,
		Frozen:       p.Frozen,
		SyncExcluded: p.SyncExcluded,
		ScanStatus:   p.ScanStatus,
	}
}

func (p rpcLibraryPlaylist) toSourcePlaylist() source.Playlist {
	return source.Playlist{
		ID:       p.ID,
		Source:   source.ID(p.Source),
		RemoteID: p.RemoteID,
		Title:    p.Title,
		Count:    p.Count,
		ReadOnly: p.ReadOnly,
	}
}

func rpcLibrarySongFromStore(song store.Song) rpcLibrarySong {
	song = store.NormalizeSong(song)
	return rpcLibrarySong{
		ID:         song.ID,
		Source:     source.ID(song.Source),
		ExternalID: song.ExternalID(),
		RemoteID:   song.ExternalID(),
		Page:       max(1, song.Page),
		PartCount:  song.PartCount,
		CID:        rpcLibraryCID(song.CID),
		Extra:      song.Extra,
		Title:      song.Title,
		Artist:     song.Artist,
		Album:      song.Album,
		DurationMS: int64(song.Duration) * 1000,
		Cover:      song.Cover,
	}
}

type daemonSongDetailResult struct {
	Song         *daemonSongInfo `json:"song"`
	Track        rpcLibraryTrack `json:"track"`
	CustomTitle  string          `json:"custom_title"`
	LocalPath    string          `json:"local_path"`
	Downloaded   bool            `json:"downloaded"`
	DownloadPath string          `json:"download_path"`
}

type daemonAliasResult struct {
	SongID        string `json:"song_id"`
	CustomTitle   string `json:"custom_title"`
	OriginalTitle string `json:"original_title"`
	DisplayTitle  string `json:"display_title"`
}

type daemonOpenLinkResult struct {
	Matched   bool              `json:"matched"`
	Kind      string            `json:"kind"`
	Song      *rpcLibraryTrack  `json:"song,omitempty"`
	BrowseRef *contentBrowseRef `json:"browse_ref,omitempty"`
}

type daemonLibraryTaskState struct {
	ID      string `json:"task_id"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type daemonBatchFailure struct {
	SongID string `json:"song_id"`
	Error  string `json:"error"`
}

type daemonBatchResult struct {
	Succeeded []string             `json:"succeeded"`
	Skipped   []string             `json:"skipped"`
	Failed    []daemonBatchFailure `json:"failed"`
}

type daemonFolderResult struct {
	Playlist     rpcLibraryPlaylist `json:"playlist"`
	Subdirs      int                `json:"subdirs"`
	Scanned      int                `json:"scanned"`
	Added        int                `json:"added"`
	Reused       int                `json:"reused"`
	Missing      int                `json:"missing"`
	WarningCount int                `json:"warning_count"`
}

// Playlists 通过 daemon RPC library.playlists 获取歌单列表。
func (c *DaemonClient) Playlists(ctx context.Context, refresh bool) ([]store.Playlist, string, error) {
	var res struct {
		Playlists []rpcLibraryPlaylist `json:"playlists"`
		Warning   string               `json:"warning"`
	}
	if err := c.Call(ctx, "library.playlists", map[string]any{"refresh": refresh}, &res); err != nil {
		return nil, "", err
	}
	out := make([]store.Playlist, 0, len(res.Playlists))
	for _, p := range res.Playlists {
		out = append(out, p.toPlaylist())
	}
	return out, res.Warning, nil
}

// PlaylistSongs 通过 daemon RPC library.songs 分页拉取完整歌单曲目。
func (c *DaemonClient) PlaylistSongs(ctx context.Context, playlistID string, force bool) ([]store.Song, error) {
	var all []store.Song
	offset := 0
	for {
		var page struct {
			Songs  []rpcLibraryTrack `json:"songs"`
			Total  int               `json:"total"`
			Offset int               `json:"offset"`
			Limit  int               `json:"limit"`
		}
		params := map[string]any{
			"playlist_id": playlistID,
			"offset":      offset,
			"limit":       daemonLibraryPageLimit,
		}
		if force && offset == 0 {
			params["force"] = true
		}
		if err := c.Call(ctx, "library.songs", params, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Songs {
			all = append(all, item.toSong())
		}
		if len(page.Songs) == 0 || offset+len(page.Songs) >= page.Total {
			break
		}
		offset += len(page.Songs)
	}
	return all, nil
}

// LocalSongs 通过 daemon RPC library.songs (source=local) 分页拉取本机曲目。
func (c *DaemonClient) LocalSongs(ctx context.Context) ([]store.Song, error) {
	var all []store.Song
	offset := 0
	for {
		var page struct {
			Songs  []rpcLibraryTrack `json:"songs"`
			Total  int               `json:"total"`
			Offset int               `json:"offset"`
			Limit  int               `json:"limit"`
		}
		if err := c.Call(ctx, "library.songs", map[string]any{
			"source": "local",
			"offset": offset,
			"limit":  daemonLibraryPageLimit,
		}, &page); err != nil {
			return nil, err
		}
		for _, item := range page.Songs {
			all = append(all, item.toSong())
		}
		if len(page.Songs) == 0 || offset+len(page.Songs) >= page.Total {
			break
		}
		offset += len(page.Songs)
	}
	return all, nil
}

// RemotePlaylists 通过 daemon RPC library.remote 获取远端歌单或可写云端歌单。
func (c *DaemonClient) RemotePlaylists(ctx context.Context, src string, write bool) ([]source.Playlist, error) {
	var res struct {
		Playlists []rpcLibraryPlaylist `json:"playlists"`
	}
	params := map[string]any{"source": src}
	if write {
		params["write"] = true
	}
	if err := c.Call(ctx, "library.remote", params, &res); err != nil {
		return nil, err
	}
	out := make([]source.Playlist, 0, len(res.Playlists))
	for _, p := range res.Playlists {
		out = append(out, p.toSourcePlaylist())
	}
	return out, nil
}

// SongDetail 通过 daemon RPC library.song.get 查询曲目详情、本地文件路径与别名。
func (c *DaemonClient) SongDetail(ctx context.Context, songID string) (daemonSongDetailResult, error) {
	var res daemonSongDetailResult
	err := c.Call(ctx, "library.song.get", map[string]any{"song_id": songID}, &res)
	return res, err
}

// AliasGet 通过 daemon RPC library.alias.get 查询曲目原标题与自定义别名。
func (c *DaemonClient) AliasGet(ctx context.Context, songID string) (daemonAliasResult, error) {
	var res daemonAliasResult
	err := c.Call(ctx, "library.alias.get", map[string]any{"song_id": songID}, &res)
	return res, err
}

// CreatePlaylist 通过 daemon RPC library.create 创建本地/仅本机/混合歌单，可选附带初始曲目。
func (c *DaemonClient) CreatePlaylist(ctx context.Context, title, kind string, localOnly bool, refs []string, songs []store.Song) (store.Playlist, error) {
	params := map[string]any{
		"title":      strings.TrimSpace(title),
		"local_only": localOnly,
	}
	if kind != "" {
		params["kind"] = kind
	}
	if len(refs) > 0 {
		params["refs"] = refs
	}
	if len(songs) > 0 {
		payload := make([]rpcLibrarySong, 0, len(songs))
		for _, s := range songs {
			payload = append(payload, rpcLibrarySongFromStore(s))
		}
		params["songs"] = payload
	}
	var out rpcLibraryPlaylist
	if err := c.Call(ctx, "library.create", params, &out); err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// RenamePlaylist 通过 daemon RPC library.rename 重命名歌单。
func (c *DaemonClient) RenamePlaylist(ctx context.Context, playlistID, title string) (store.Playlist, error) {
	var out rpcLibraryPlaylist
	if err := c.Call(ctx, "library.rename", map[string]any{
		"playlist_id": playlistID,
		"title":       strings.TrimSpace(title),
	}, &out); err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// DeletePlaylist 通过 daemon RPC library.delete 删除歌单。
func (c *DaemonClient) DeletePlaylist(ctx context.Context, playlistID string) error {
	return c.Call(ctx, "library.delete", map[string]any{"playlist_id": playlistID}, nil)
}

// UnlockPlaylist 通过 daemon RPC library.unlock 将远端同步歌单解锁为本地歌单。
func (c *DaemonClient) UnlockPlaylist(ctx context.Context, playlistID string) (store.Playlist, error) {
	var out rpcLibraryPlaylist
	if err := c.Call(ctx, "library.unlock", map[string]any{"playlist_id": playlistID}, &out); err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// ImportRemotePlaylist 通过 daemon RPC library.import_remote 导入远端歌单。
func (c *DaemonClient) ImportRemotePlaylist(ctx context.Context, p source.Playlist) (store.Playlist, error) {
	var out rpcLibraryPlaylist
	err := c.Call(ctx, "library.import_remote", map[string]any{
		"remote": rpcLibraryPlaylist{
			ID:       p.ID,
			Title:    p.Title,
			Kind:     "remote",
			Source:   string(p.Source),
			RemoteID: p.RemoteID,
			Count:    p.Count,
		},
	}, &out)
	if err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// RemoveSongFromPlaylist 通过 daemon RPC library.remove_song 从歌单移除一首歌。
func (c *DaemonClient) RemoveSongFromPlaylist(ctx context.Context, playlistID, songID string) error {
	return c.Call(ctx, "library.remove_song", map[string]any{
		"playlist_id": playlistID,
		"song_id":     songID,
	}, nil)
}

// AddSongsToPlaylist 通过 daemon RPC library.batch.start 向本地、混合或云端歌单批量加歌并等待结果。
func (c *DaemonClient) AddSongsToPlaylist(ctx context.Context, target string, songs []store.Song) (int, error) {
	if len(songs) == 0 {
		return 0, nil
	}
	payload := make([]rpcLibrarySong, 0, len(songs))
	for _, s := range songs {
		payload = append(payload, rpcLibrarySongFromStore(s))
	}
	var started daemonLibraryTaskState
	if err := c.Call(ctx, "library.batch.start", map[string]any{
		"action": "add",
		"target": target,
		"songs":  payload,
	}, &started); err != nil {
		return 0, err
	}
	for {
		var res struct {
			Task   daemonLibraryTaskState `json:"task"`
			Result daemonBatchResult      `json:"result"`
		}
		if err := c.Call(ctx, "tasks.batch_result", map[string]any{"task_id": started.ID}, &res); err != nil {
			return 0, err
		}
		if res.Task.State != "running" {
			succeeded := len(res.Result.Succeeded)
			if len(res.Result.Failed) > 0 {
				return succeeded, errors.New(res.Result.Failed[0].Error)
			}
			if res.Task.State == "failed" || res.Task.State == "cancelled" {
				msg := strings.TrimSpace(res.Task.Message)
				if msg == "" {
					msg = "歌单批量操作失败"
				}
				return succeeded, errors.New(msg)
			}
			return succeeded, nil
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(daemonTaskPollInterval):
		}
	}
}

// MixinRefs 通过 daemon RPC library.refs 获取混合歌单的引用列表。
func (c *DaemonClient) MixinRefs(ctx context.Context, playlistID string) ([]store.Playlist, error) {
	var res struct {
		Playlists []rpcLibraryPlaylist `json:"playlists"`
	}
	if err := c.Call(ctx, "library.refs", map[string]any{"playlist_id": playlistID}, &res); err != nil {
		return nil, err
	}
	out := make([]store.Playlist, 0, len(res.Playlists))
	for _, p := range res.Playlists {
		out = append(out, p.toPlaylist())
	}
	return out, nil
}

// SetMixinRefs 通过 daemon RPC library.refs.set 更新混合歌单引用。
func (c *DaemonClient) SetMixinRefs(ctx context.Context, playlistID string, refs []string) (store.Playlist, error) {
	var out rpcLibraryPlaylist
	if err := c.Call(ctx, "library.refs.set", map[string]any{
		"playlist_id": playlistID,
		"refs":        refs,
	}, &out); err != nil {
		return store.Playlist{}, err
	}
	return out.toPlaylist(), nil
}

// RunFolderTask 通过 daemon RPC library.folder.start 执行添加/重扫/更换本地文件夹任务并等待完成。
func (c *DaemonClient) RunFolderTask(ctx context.Context, action, playlistID, path string) (store.Playlist, app.LibraryScan, error) {
	params := map[string]any{"action": action}
	if playlistID != "" {
		params["playlist_id"] = playlistID
	}
	if path != "" {
		params["path"] = path
	}
	var started daemonLibraryTaskState
	if err := c.Call(ctx, "library.folder.start", params, &started); err != nil {
		return store.Playlist{}, app.LibraryScan{}, err
	}
	for {
		var list struct {
			Tasks []daemonLibraryTaskState `json:"tasks"`
		}
		if err := c.Call(ctx, "tasks.list", nil, &list); err != nil {
			return store.Playlist{}, app.LibraryScan{}, err
		}
		var current *daemonLibraryTaskState
		for i := range list.Tasks {
			if list.Tasks[i].ID == started.ID {
				current = &list.Tasks[i]
				break
			}
		}
		if current == nil {
			return store.Playlist{}, app.LibraryScan{}, errors.New("文件夹任务状态已丢失")
		}
		if current.State != "running" {
			if current.State != "completed" {
				msg := strings.TrimSpace(current.Message)
				if msg == "" {
					msg = "文件夹扫描失败"
				}
				return store.Playlist{}, app.LibraryScan{}, errors.New(msg)
			}
			var folderRes daemonFolderResult
			if err := c.Call(ctx, "tasks.folder_result", map[string]any{"task_id": started.ID}, &folderRes); err != nil {
				return store.Playlist{}, app.LibraryScan{}, err
			}
			pl := folderRes.Playlist.toPlaylist()
			scan := app.LibraryScan{
				Playlist: pl,
				Subdirs:  folderRes.Subdirs,
				Scanned:  folderRes.Scanned,
				Added:    folderRes.Added,
				Reused:   folderRes.Reused,
				Missing:  folderRes.Missing,
			}
			if folderRes.WarningCount > 0 {
				scan.Warnings = []string{fmt.Sprintf("有 %d 个文件扫描警告", folderRes.WarningCount)}
			}
			return pl, scan, nil
		}
		select {
		case <-ctx.Done():
			return store.Playlist{}, app.LibraryScan{}, ctx.Err()
		case <-time.After(daemonTaskPollInterval):
		}
	}
}

// OpenLink 通过 daemon RPC source.open_link 解析单曲或浏览页面链接。
func (c *DaemonClient) OpenLink(ctx context.Context, text string) (daemonOpenLinkResult, error) {
	var res daemonOpenLinkResult
	err := c.Call(ctx, "source.open_link", map[string]any{"text": strings.TrimSpace(text)}, &res)
	return res, err
}

// OpenTrackLink 让音源根据曲目引用和播放位置生成外部链接。
func (c *DaemonClient) OpenTrackLink(ctx context.Context, ref source.Ref, posSec int) (source.ExternalLink, error) {
	var link source.ExternalLink
	err := c.Call(ctx, "source.open_link", map[string]any{
		"track_ref": daemonRefParam(ref), "position_sec": max(0, posSec),
	}, &link)
	return link, err
}

// SettingsGet 通过 daemon RPC settings.get 获取全局设置。
func (c *DaemonClient) SettingsGet(ctx context.Context) (daemonSettings, error) {
	var res daemonSettings
	err := c.Call(ctx, "settings.get", nil, &res)
	return res, err
}

// SettingsSet 通过 daemon RPC settings.set 修改指定设置项。
func (c *DaemonClient) SettingsSet(ctx context.Context, key string, value any) (daemonSettings, error) {
	var res daemonSettings
	err := c.Call(ctx, "settings.set", map[string]any{"key": key, "value": value}, &res)
	return res, err
}
