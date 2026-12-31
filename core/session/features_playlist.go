package session

import (
	"context"
	"fmt"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type PlaylistEdit struct {
	ID, Title, Kind, Path string
	Source                string
	LocalOnly             bool
	Private               bool
	SyncCloud             bool
	Unsubscribe           bool
	Refs                  []string
}

func (f *Features) CreatePlaylist(ctx context.Context, in PlaylistEdit) (store.Playlist, error) {
	return feature(f, ctx, func(ctx context.Context) (store.Playlist, error) {
		if strings.TrimSpace(in.Title) == "" {
			return store.Playlist{}, fmt.Errorf("歌单名不能为空")
		}
		var p store.Playlist
		var err error
		switch in.Kind {
		case "cloud":
			p, err = f.s.svc.CreateCloudPlaylist(ctx, source.ID(in.Source), in.Title, in.Private)
		case "mixin":
			p, err = f.s.svc.CreateMixin(in.Title, in.Refs)
		case "local", "":
			if in.LocalOnly {
				p, err = f.s.svc.CreateLocalOnlyPlaylist(in.Title)
			} else {
				p, err = f.s.svc.CreatePlaylist(in.Title)
			}
		default:
			return p, ErrUnsupported
		}
		if err == nil {
			f.changed("library.changed")
		}
		return p, err
	})
}

func (f *Features) EditPlaylist(ctx context.Context, action string, in PlaylistEdit) (store.Playlist, error) {
	return feature(f, ctx, func(ctx context.Context) (store.Playlist, error) {
		var p store.Playlist
		var err error
		switch action {
		case "rename":
			if strings.TrimSpace(in.Title) == "" {
				return p, fmt.Errorf("歌单名不能为空")
			}
			if in.SyncCloud {
				var cur store.Playlist
				cur, err = f.s.store.Playlist(in.ID)
				if err == nil {
					if cur.Kind == store.PlaylistKindRemote {
						p, err = f.s.svc.RenameCloudPlaylist(ctx, in.ID, in.Title)
					} else {
						err = f.s.svc.RenamePlaylist(in.ID, in.Title)
					}
				}
			} else {
				err = f.s.svc.RenamePlaylist(in.ID, in.Title)
			}
		case "delete":
			if in.SyncCloud || in.Unsubscribe {
				var cur store.Playlist
				cur, err = f.s.store.Playlist(in.ID)
				if err == nil {
					if cur.Kind == store.PlaylistKindRemote {
						err = f.s.svc.DeleteCloudPlaylist(ctx, in.ID, in.Unsubscribe)
					} else if in.Unsubscribe {
						err = fmt.Errorf("只有远端歌单支持取消收藏")
					} else {
						err = f.s.svc.DeletePlaylistCompletely(in.ID)
					}
				}
			} else {
				err = f.s.svc.DeletePlaylistCompletely(in.ID)
			}
		case "unlock":
			p, err = f.s.svc.UnlockPlaylist(in.ID)
		case "refs":
			err = f.s.svc.SetMixinRefs(in.ID, in.Refs)
		case "refresh":
			p, err = f.s.store.Playlist(in.ID)
			if err == nil {
				_, _, err = f.s.svc.PlaylistSongs(ctx, p, true)
			}
		default:
			return p, ErrUnsupported
		}
		if err == nil {
			f.changed("library.changed")
		}
		return p, err
	})
}

func (f *Features) MixinRefs(ctx context.Context, id string) ([]store.Playlist, error) {
	return feature(f, ctx, func(context.Context) ([]store.Playlist, error) { return f.s.svc.MixinRefs(id) })
}

func (f *Features) RemotePlaylists(ctx context.Context, id string, write bool) ([]source.Playlist, error) {
	return feature(f, ctx, func(ctx context.Context) ([]source.Playlist, error) {
		if write {
			return f.s.svc.CloudPlaylists(ctx, source.ID(id))
		}
		return f.s.svc.RemoteFolders(ctx, source.ID(id))
	})
}

func (f *Features) ImportPlaylist(ctx context.Context, p source.Playlist) (store.Playlist, error) {
	return feature(f, ctx, func(ctx context.Context) (store.Playlist, error) {
		p2, err := f.s.svc.ImportRemotePlaylist(p)
		if err == nil {
			_, _, err = f.s.svc.PlaylistSongs(ctx, p2, true)
			f.changed("library.changed")
		}
		return p2, err
	})
}

// ImportBrowse 把可导入的发现/浏览页面作为远端或动态歌单加入曲库并同步曲目。
func (f *Features) ImportBrowse(ctx context.Context, ref source.BrowseRef, title string) (store.Playlist, error) {
	return feature(f, ctx, func(ctx context.Context) (store.Playlist, error) {
		p, err := f.s.svc.ImportBrowsePlaylist(ctx, ref, title)
		if err != nil {
			return store.Playlist{}, err
		}
		_, syncErr := f.s.svc.PreparePlaylist(ctx, p, true)
		if refreshed, rerr := f.s.store.Playlist(p.ID); rerr == nil {
			p = refreshed
		}
		f.changed("library.changed")
		return p, syncErr
	})
}

func (f *Features) Folder(ctx context.Context, action, id, path string) (app.LibraryScan, error) {
	return feature(f, ctx, func(ctx context.Context) (app.LibraryScan, error) {
		var out app.LibraryScan
		var err error
		switch action {
		case "add":
			_, out, err = f.s.svc.AddLocalFolderContext(ctx, path)
		case "rescan":
			out, err = f.s.svc.RescanLibraryContext(ctx, id)
		case "replace":
			out, err = f.s.svc.SetLibraryRootContext(ctx, id, path)
		default:
			return out, ErrUnsupported
		}
		f.changed("library.changed")
		return out, err
	})
}

func (f *Features) LocalSearch(ctx context.Context, query, playlistID string) ([]store.Song, error) {
	return feature(f, ctx, func(ctx context.Context) ([]store.Song, error) {
		var songs []store.Song
		var err error
		if playlistID == "" {
			songs, err = f.s.svc.SearchSongs(query, 10000)
		} else {
			p, e := f.s.store.Playlist(playlistID)
			if e != nil {
				return nil, e
			}
			songs, _, err = f.s.svc.PlaylistSongs(ctx, p, false)
		}
		if err != nil {
			return nil, err
		}
		q := strings.ToLower(strings.TrimSpace(query))
		out := []store.Song{}
		for _, song := range songs {
			if q == "" || strings.Contains(strings.ToLower(song.Title+" "+song.CustomTitle+" "+song.Artist+" "+song.Album), q) {
				out = append(out, song)
			}
		}
		return out, nil
	})
}

// Selection is resolved once before a batch. PlaylistID means the entire expanded
// playlist, irrespective of the UI's loaded page count.
type Selection struct {
	PlaylistID string
	Songs      []store.Song
	SyncCloud  bool
}

// RemoveSongFromPlaylist 从歌单移除单首曲目；默认仅改本地，仅在 syncCloud=true 且目标为远端歌单时回写云端。
func (f *Features) RemoveSongFromPlaylist(ctx context.Context, playlistID string, song store.Song, syncCloud bool) error {
	_, err := feature(f, ctx, func(ctx context.Context) (struct{}, error) {
		var err error
		if syncCloud {
			var pl store.Playlist
			pl, err = f.s.store.Playlist(playlistID)
			if err == nil {
				if pl.Kind == store.PlaylistKindRemote {
					err = f.s.svc.RemoveSongFromCloudMirror(ctx, pl.ID, song)
				} else {
					err = f.s.svc.RemoveSongFromPlaylist(playlistID, store.NormalizeSong(song).ID)
				}
			}
		} else {
			err = f.s.svc.RemoveSongFromPlaylist(playlistID, store.NormalizeSong(song).ID)
		}
		if err == nil {
			f.changed("library.changed")
		}
		return struct{}{}, err
	})
	return err
}

type BatchItem struct{ SongID, Error string }

type BatchResult struct {
	Succeeded, Skipped []string
	Failed             []BatchItem
}

func (f *Features) selection(ctx context.Context, in Selection) ([]store.Song, error) {
	if in.PlaylistID != "" {
		p, err := f.s.store.Playlist(in.PlaylistID)
		if err != nil {
			return nil, err
		}
		songs, _, err := f.s.svc.PlaylistSongs(ctx, p, false)
		return append([]store.Song(nil), songs...), err
	}
	out := make([]store.Song, 0, len(in.Songs))
	seen := map[string]bool{}
	for _, raw := range in.Songs {
		song := store.NormalizeSong(raw)
		if song.ID == "" {
			return nil, fmt.Errorf("曲目无效")
		}
		if !seen[song.ID] {
			out = append(out, song)
			seen[song.ID] = true
		}
	}
	return out, nil
}

// mirrorCloudSong 把刚写入云端的歌补进已导入的本地镜像。
// 平台歌单详情有缓存，只等下次刷新会让新歌迟迟不出现。
func (f *Features) mirrorCloudSong(song store.Song, remoteID string) {
	if f.s.store == nil || remoteID == "" || f.s.svc.Sources().IsNonWritableRemoteID(source.ID(song.Source), remoteID) {
		return
	}
	lists, err := f.s.store.ListPlaylists()
	if err != nil {
		return
	}
	song = store.NormalizeSong(song)
	for _, p := range lists {
		if p.Kind != "remote" || p.Frozen || p.RemoteID != remoteID || p.Source != song.Source {
			continue
		}
		_ = f.s.svc.AddSongToPlaylist(p.ID, song)
	}
}

func (f *Features) Batch(ctx context.Context, action, target string, in Selection) (BatchResult, error) {
	return feature(f, ctx, func(ctx context.Context) (BatchResult, error) {
		out := BatchResult{Succeeded: []string{}, Skipped: []string{}, Failed: []BatchItem{}}
		songs, err := f.selection(ctx, in)
		if err != nil {
			return out, err
		}
		if action == "play" {
			if len(songs) == 0 {
				return out, ErrNotFound
			}
			index := 0
			if target != "" {
				found := false
				for i, song := range songs {
					if song.ID == target {
						index, found = i, true
						break
					}
				}
				// A playlist ID is accepted for whole-selection play.
				if !found && target != in.PlaylistID {
					return out, ErrNotFound
				}
			}
			// 目标就是歌单本身时按「播放全部」处理：随机模式下第一首也洗牌。
			// 点某一首（target 是歌曲 ID）仍从那首开始。
			origin := ""
			if in.PlaylistID != "" {
				origin = "playlist"
			}
			_, err = f.s.Play(ctx, PlayInput{
				Queue:       songs,
				QueueIndex:  index,
				RandomStart: in.PlaylistID != "" && target == in.PlaylistID,
				Origin:      origin,
				PlaylistID:  in.PlaylistID,
			})
			if err == nil {
				for _, song := range songs {
					out.Succeeded = append(out.Succeeded, song.ID)
				}
			}
			return out, err
		}
		// Insert-next runs backwards to retain the user's selection order.
		if action == "next" {
			for i, j := 0, len(songs)-1; i < j; i, j = i+1, j-1 {
				songs[i], songs[j] = songs[j], songs[i]
			}
		}
		// 批量添加只解析一次目标。显式云端目标和已导入的镜像使用同一组写入规则。
		var dest store.Playlist
		var destErr error
		if action == "add" {
			if raw, cloud := strings.CutPrefix(target, "cloud:"); cloud {
				src, remoteID, ok := strings.Cut(raw, ":")
				if !ok || src == "" || remoteID == "" {
					destErr = fmt.Errorf("云端歌单标识无效")
				}
				dest = store.Playlist{Kind: store.PlaylistKindRemote, Source: src, RemoteID: remoteID}
			} else {
				dest, destErr = f.s.store.Playlist(target)
			}
		}
		for _, song := range songs {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			var e error
			switch action {
			case "add":
				reg := f.s.svc.Sources()
				switch {
				case destErr != nil:
					e = destErr
				case dest.Kind != store.PlaylistKindRemote:
					e = f.s.svc.AddSongToPlaylist(target, song)
				case dest.Source != song.Source:
					e = fmt.Errorf("只能添加同来源曲目")
				case reg.IsNonWritableRemoteID(source.ID(dest.Source), dest.RemoteID):
					e = fmt.Errorf("该歌单为动态只读列表，不能写入曲目")
				case !reg.CanWriteTrack(app.RefFromSong(song)):
					e = fmt.Errorf("该曲目不能加入云端歌曲歌单")
				default:
					e = f.s.svc.AddToCloudPlaylist(ctx, song, dest.RemoteID)
					if e == nil {
						f.mirrorCloudSong(song, dest.RemoteID)
					}
				}
			case "remove":
				if strings.HasPrefix(target, "cloud:") {
					parts := strings.SplitN(strings.TrimPrefix(target, "cloud:"), ":", 2)
					if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
						e = fmt.Errorf("云端歌单标识无效")
					} else {
						e = f.s.svc.RemoveFromCloudPlaylist(ctx, source.ID(parts[0]), parts[1], song)
					}
					break
				}
				if in.SyncCloud {
					p, pe := f.s.store.Playlist(target)
					if pe != nil {
						e = pe
					} else if p.Kind == store.PlaylistKindRemote {
						e = f.s.svc.RemoveSongFromCloudMirror(ctx, p.ID, song)
					} else {
						e = f.s.svc.RemoveSongFromPlaylist(target, song.ID)
					}
					break
				}
				e = f.s.svc.RemoveSongFromPlaylist(target, song.ID)
			case "enqueue":
				_, e = f.s.Enqueue(ctx, song)
			case "next":
				_, e = f.s.InsertNext(ctx, song)
			default:
				return out, ErrUnsupported
			}
			if e != nil {
				out.Failed = append(out.Failed, BatchItem{song.ID, e.Error()})
			} else {
				out.Succeeded = append(out.Succeeded, song.ID)
			}
		}
		f.changed("library.changed")
		return out, nil
	})
}

// PlaylistManage 返回指定歌单的管理视图（含隐藏曲目与多 P 分集展开信息）。
func (f *Features) PlaylistManage(ctx context.Context, playlistID string) (app.PlaylistManageView, error) {
	return feature(f, ctx, func(context.Context) (app.PlaylistManageView, error) {
		return f.s.svc.PlaylistManage(playlistID)
	})
}

// SetPlaylistSongHidden 在歌单内本地隐藏或恢复显示指定曲目（严格不回源）。
func (f *Features) SetPlaylistSongHidden(ctx context.Context, playlistID string, song store.Song, hidden bool) error {
	_, err := feature(f, ctx, func(ctx context.Context) (struct{}, error) {
		if err := f.s.svc.SetPlaylistSongHidden(ctx, playlistID, song, hidden); err != nil {
			return struct{}{}, err
		}
		f.changed("library.changed")
		return struct{}{}, nil
	})
	return err
}

// VideoParts 读取（或按需前台拉取）视频的全部分 P 信息。
func (f *Features) VideoParts(ctx context.Context, src source.ID, externalID string, forceRefresh bool) ([]store.VideoPart, error) {
	return feature(f, ctx, func(ctx context.Context) ([]store.VideoPart, error) {
		return f.s.svc.EnsureVideoParts(ctx, src, externalID, forceRefresh, true)
	})
}

// SetVideoPartsMode 批量调整多 P 视频在歌单中的分集模式（all / first_only / none）。
func (f *Features) SetVideoPartsMode(ctx context.Context, playlistID, src, externalID, mode string) error {
	_, err := feature(f, ctx, func(ctx context.Context) (struct{}, error) {
		if err := f.s.svc.SetVideoPartsMode(ctx, playlistID, src, externalID, mode); err != nil {
			return struct{}{}, err
		}
		f.changed("library.changed")
		return struct{}{}, nil
	})
	return err
}
