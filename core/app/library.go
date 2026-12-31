package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/netguard"
	"github.com/sheyiyuan/zero-beat/core/resource"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// RemoteSyncOptions 控制远端歌单的分页同步行为。
type RemoteSyncOptions struct {
	FullResync   bool
	InitialPages int
	StartPage    int
	OnProgress   func(RemoteSyncProgress)
}

// RemoteSyncProgress 描述远端歌单分页同步的进度与结果。
type RemoteSyncProgress struct {
	PlaylistID   string
	Page         int
	FetchedCount int
	TotalCount   int
	HasMore      bool
	EarlyStopped bool
}

const (
	maxRemoteSyncPages       = 500
	maxBrowseSyncPages       = 50
	maxConsecutiveEmptyPages = 3
)

// defaultPlaylistMarker 标记默认本地歌单已经创建过；删掉后不再自动重建。
const defaultPlaylistMarker = "ui.default_playlist_created"

// EnsureDefaultPlaylist 只在首次启动时补一个默认本地歌单。
// 之后用户删掉它也不会「删了又回来」；已有任何本地歌单时也不会再补。
func EnsureDefaultPlaylist(st *store.Store) error {
	if st == nil {
		return nil
	}
	if st.Setting(defaultPlaylistMarker, "") == "1" {
		return nil
	}
	if _, err := st.Playlist("local-default"); err == nil {
		return st.SetSetting(defaultPlaylistMarker, "1")
	}
	items, err := st.ListPlaylists()
	if err != nil {
		return err
	}
	for _, p := range items {
		if p.Kind == "local" {
			return st.SetSetting(defaultPlaylistMarker, "1")
		}
	}
	if _, err := st.EnsurePlaylist(store.Playlist{ID: "local-default", Title: "本地歌单", Kind: "local"}); err != nil {
		return err
	}
	bumpLibraryRevision()
	return st.SetSetting(defaultPlaylistMarker, "1")
}

// BrowseRemotePrefix 是发现/浏览页面导入歌单的远端 ID 前缀。
const BrowseRemotePrefix = "browse:"

// DailyPlaylistID 返回某音源「每日推荐」入口的稳定 ID。
func DailyPlaylistID(id source.ID) string { return string(id) + "-daily" }

// IsDailyPlaylist 判断歌单是否是某音源的每日推荐入口。
func IsDailyPlaylist(p store.Playlist) bool {
	return p.Kind == "remote" &&
		p.RemoteID == "daily" &&
		p.Source != "" &&
		p.ID == DailyPlaylistID(source.ID(p.Source))
}

// IsBrowsePlaylist 判断歌单是否是来自发现/浏览页面的动态远端歌单。
func IsBrowsePlaylist(p store.Playlist) bool {
	return p.Kind == "remote" && strings.HasPrefix(p.RemoteID, BrowseRemotePrefix)
}

// IsReadOnlyRemoteID 判断远端歌单 ID 是否属于只读动态列表（每日推荐或浏览动态歌单）。
func IsReadOnlyRemoteID(remoteID string) bool {
	id := strings.TrimSpace(remoteID)
	return id == "daily" || strings.HasPrefix(id, BrowseRemotePrefix)
}

// IsNonWritableRemoteID 保留没有音源参数的旧客户端入口。
func IsNonWritableRemoteID(remoteID string) bool {
	return IsReadOnlyRemoteID(remoteID) || source.LegacyNonWritableRemoteID(remoteID)
}

// ParseBrowseRemoteID 把 "browse:<kind>" 或 "browse:<kind>:<id>" 解析为合法的 BrowseRef。
func ParseBrowseRemoteID(sourceID, remoteID string) (source.BrowseRef, bool) {
	return parseBrowseRemoteID(nil, sourceID, remoteID)
}

func parseBrowseRemoteID(reg *source.Registry, sourceID, remoteID string) (source.BrowseRef, bool) {
	if !strings.HasPrefix(remoteID, BrowseRemotePrefix) {
		return source.BrowseRef{}, false
	}
	body := strings.TrimPrefix(remoteID, BrowseRemotePrefix)
	if body == "" {
		return source.BrowseRef{}, false
	}
	kind, id, hasID := strings.Cut(body, ":")
	if hasID && strings.TrimSpace(id) == "" {
		return source.BrowseRef{}, false
	}
	ref := source.BrowseRef{
		Source: source.ID(strings.TrimSpace(sourceID)),
		Kind:   source.BrowseKind(strings.TrimSpace(kind)),
		ID:     strings.TrimSpace(id),
	}
	if reg.ValidateBrowseRef(ref) != nil {
		return source.BrowseRef{}, false
	}
	return ref, true
}

// BrowsePlaylistID 返回浏览页面导入本地库后的稳定歌单 ID。
func BrowsePlaylistID(ref source.BrowseRef) string {
	id := strings.TrimSpace(ref.ID)
	if ref.Source != source.Bilibili && ref.Source != source.NetEase && ref.Kind != source.BrowseDaily {
		return source.PluginPlaylistID(ref.Source, BrowseRemoteID(ref))
	}
	switch ref.Kind {
	case source.BrowseDaily:
		return DailyPlaylistID(ref.Source)
	case source.BrowsePlaylist:
		return fmt.Sprintf("%s-pl-%s", ref.Source, id)
	default:
		if id == "" {
			return fmt.Sprintf("%s-browse-%s", ref.Source, ref.Kind)
		}
		return fmt.Sprintf("%s-browse-%s-%s", ref.Source, ref.Kind, id)
	}
}

// BrowseRemoteID 返回浏览页面导入本地库后的远端标识。
func BrowseRemoteID(ref source.BrowseRef) string {
	id := strings.TrimSpace(ref.ID)
	switch ref.Kind {
	case source.BrowseDaily:
		return "daily"
	case source.BrowsePlaylist:
		return id
	default:
		if id == "" {
			return BrowseRemotePrefix + string(ref.Kind)
		}
		return fmt.Sprintf("%s%s:%s", BrowseRemotePrefix, ref.Kind, id)
	}
}

// Playlists 确保默认歌单存在，再返回全部歌单。
func (s *Service) Playlists(ctx context.Context) (items []store.Playlist, warn, err error) {
	if s.store == nil {
		return nil, nil, fmt.Errorf("没有可用的存储")
	}
	if e := EnsureDefaultPlaylist(s.store); e != nil {
		warn = e
	}
	items, err = s.store.ListPlaylists()
	return items, warn, err
}

// LocalPlaylists 只读本地库，不触碰远端接口。
func (s *Service) LocalPlaylists() (items []store.Playlist, warn, err error) {
	if s.store == nil {
		return nil, nil, fmt.Errorf("没有可用的存储")
	}
	if e := EnsureDefaultPlaylist(s.store); e != nil {
		warn = e
	}
	items, err = s.store.ListPlaylists()
	return items, warn, err
}

// RemoteFolders 拉取一个音源的远端收藏夹/歌单，过滤掉已经加入本地的。
func (s *Service) RemoteFolders(ctx context.Context, id source.ID) ([]source.Playlist, error) {
	src := s.sources.Get(id)
	if src == nil {
		return nil, fmt.Errorf("音源 %q 不可用", id)
	}
	if !src.LoggedIn() {
		return nil, fmt.Errorf("请先登录 %s", src.Name())
	}
	lists, err := src.RemotePlaylists(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s 歌单读取失败：%w", src.Name(), err)
	}
	added := map[string]bool{}
	if s.store != nil {
		if existing, lerr := s.store.ListPlaylists(); lerr == nil {
			for _, p := range existing {
				added[p.ID] = true
			}
		}
	}
	out := make([]source.Playlist, 0, len(lists))
	for _, p := range lists {
		if !added[p.ID] {
			out = append(out, p)
		}
	}
	return out, nil
}

// PreparePlaylist 按需刷新远端歌单或重扫文件夹，不把曲目读进内存。
// 返回的 error 是不阻断后续读取的警告；存储不可用时同样通过 error 表示，且不会写出歌单。
func (s *Service) PreparePlaylist(ctx context.Context, p store.Playlist, force bool) (store.Playlist, error) {
	if s.store == nil {
		return p, fmt.Errorf("没有可用的存储")
	}
	var warn error
	if p.Kind == "mixin" {
		return p, s.refreshMixinRefs(ctx, p)
	}
	if p.Kind == store.PlaylistKindFolder {
		// 文件夹歌单的内容随磁盘变化；打开时若距上次扫描超过 60 秒才重扫，
		// 避免每次切歌单都做一次全量扫描。
		stale := force || time.Since(time.Unix(p.ScannedAt, 0)) > 60*time.Second
		if stale && !resource.IsURI(p.RootPath) {
			scan, serr := s.RescanLibrary(p.ID)
			if serr != nil {
				warn = serr
			} else {
				p = scan.Playlist
				if scan.Subdirs > 0 {
					warn = fmt.Errorf("发现 %d 个子文件夹，本地库只扫描当前层", scan.Subdirs)
				}
			}
		}
		return p, warn
	}

	isDaily := IsDailyPlaylist(p)
	isBrowse := IsBrowsePlaylist(p)
	needRemote := p.Kind == "remote" && !p.Frozen && (force || p.Count == 0 || isDaily)
	if p.Kind == "remote" && p.Frozen && force {
		warn = fmt.Errorf("%s 已冻结，重新登录后恢复同步", p.Title)
	}
	if needRemote {
		srcID := strings.TrimSpace(p.Source)
		if srcID == "" {
			warn = fmt.Errorf("歌单 %s 缺少音源信息", p.Title)
		} else if src := s.sources.GetString(srcID); src == nil {
			warn = fmt.Errorf("歌单 %s 的音源 %q 不可用", p.Title, srcID)
		} else if !isDaily && !isBrowse {
			if _, serr := s.SyncRemotePlaylist(ctx, p, RemoteSyncOptions{FullResync: force}); serr != nil {
				warn = serr
			}
		} else {
			var tracks []source.Track
			var rerr error
			supported := true
			if isDaily {
				tracks, rerr = fetchDailyTracks(ctx, src)
			} else {
				ref, ok := parseBrowseRemoteID(s.sources, p.Source, p.RemoteID)
				if !ok {
					warn = fmt.Errorf("歌单 %s 的浏览引用无效", p.Title)
					supported = false
				} else if browser, ok := source.AsBrowser(src); !ok {
					warn = fmt.Errorf("%s 不支持内容浏览", src.Name())
					supported = false
				} else {
					tracks, rerr = fetchBrowseTracks(ctx, browser, ref)
				}
			}
			switch {
			case !supported:
			case rerr != nil:
				warn = fmt.Errorf("%s 歌单读取失败：%w", src.Name(), rerr)
			default:
				songs := songsFromTracks(tracks)
				if rerr := s.store.ReplacePlaylistSongs(p.ID, songs); rerr != nil {
					warn = rerr
				} else {
					bumpLibraryRevision()
					s.SchedulePartsBackfill(songs)
				}
			}
		}
	}
	return p, warn
}

// SyncRemotePlaylist 同步远端歌单曲目，支持分页懒加载、流式落库与增量早停。
func (s *Service) SyncRemotePlaylist(ctx context.Context, p store.Playlist, opts RemoteSyncOptions) (RemoteSyncProgress, error) {
	progress := RemoteSyncProgress{PlaylistID: p.ID}
	if s.store == nil {
		return progress, fmt.Errorf("没有可用的存储")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return progress, err
	}
	srcID := strings.TrimSpace(p.Source)
	if srcID == "" {
		return progress, fmt.Errorf("歌单 %s 缺少音源信息", p.Title)
	}
	if s.sources == nil {
		return progress, fmt.Errorf("歌单 %s 的音源 %q 不可用", p.Title, srcID)
	}
	src := s.sources.GetString(srcID)
	if src == nil {
		return progress, fmt.Errorf("歌单 %s 的音源 %q 不可用", p.Title, srcID)
	}

	wrote := false
	defer func() {
		if wrote {
			bumpLibraryRevision()
			s.schedulePlaylistPartsBackfill(p)
		}
	}()

	emit := func(pr RemoteSyncProgress) {
		if opts.OnProgress != nil {
			opts.OnProgress(pr)
		}
	}

	reader, ok := source.AsPagedPlaylistReader(src)
	if !ok {
		tracks, err := src.PlaylistTracks(ctx, p.RemoteID)
		if err != nil {
			return progress, fmt.Errorf("%s 歌单读取失败：%w", src.Name(), err)
		}
		songs := songsFromTracks(tracks)
		if err := s.store.ReplacePlaylistSongs(p.ID, songs); err != nil {
			return progress, err
		}
		wrote = true
		progress.Page = 1
		progress.FetchedCount = len(songs)
		progress.TotalCount = len(songs)
		progress.HasMore = false
		emit(progress)
		return progress, nil
	}

	existingIDs, err := s.store.PlaylistSongIDs(p.ID)
	if err != nil {
		return progress, err
	}
	prevCount := len(existingIDs)
	existingSet := make(map[string]bool, prevCount)
	for _, id := range existingIDs {
		existingSet[id] = true
	}
	var headID string
	if prevCount > 0 {
		headID = existingIDs[0]
	}

	startPage := max(1, opts.StartPage)
	maxPages := maxRemoteSyncPages
	if opts.FullResync {
		startPage = 1
	} else if opts.InitialPages > 0 {
		maxPages = min(opts.InitialPages, maxRemoteSyncPages)
	}

	streaming := !opts.FullResync && (prevCount == 0 || startPage > 1)
	allowEarlyStop := !opts.FullResync &&
		startPage == 1 &&
		reader.PlaylistTrackOrder(p.RemoteID) == source.PlaylistOrderNewest &&
		prevCount > 0

	var (
		fetched    []store.Song
		seenNew    = make(map[string]bool)
		newCnt     int
		emptyPages int
	)

	for i := 0; i < maxPages; i++ {
		if err := ctx.Err(); err != nil {
			return progress, err
		}
		page := startPage + i
		res, err := reader.PlaylistTracksPage(ctx, p.RemoteID, page)
		if err != nil {
			return progress, fmt.Errorf("%s 歌单读取失败：%w", src.Name(), err)
		}

		pageSongs := songsFromTracks(res.Tracks)
		if len(pageSongs) == 0 {
			emptyPages++
		} else {
			emptyPages = 0
		}
		hasMore := res.HasMore && emptyPages < maxConsecutiveEmptyPages
		progress.Page = page
		if res.Total > 0 {
			progress.TotalCount = res.Total
		}

		if streaming {
			var storedTotal int
			if page == 1 && startPage <= 1 {
				if err := s.store.ReplacePlaylistSongs(p.ID, pageSongs); err != nil {
					return progress, err
				}
				storedTotal = len(pageSongs)
			} else {
				storedTotal, err = s.store.AppendRemotePlaylistSongs(p.ID, pageSongs)
				if err != nil {
					return progress, err
				}
			}
			wrote = true
			progress.FetchedCount = storedTotal
			if progress.TotalCount == 0 || (!hasMore && storedTotal > progress.TotalCount) {
				progress.TotalCount = storedTotal
			}
			progress.HasMore = hasMore
			emit(progress)
			if !hasMore {
				return progress, nil
			}
			continue
		}

		fetched = append(fetched, pageSongs...)
		progress.FetchedCount = len(fetched)

		if allowEarlyStop && res.Total > 0 && res.Total < prevCount {
			allowEarlyStop = false
		}

		if allowEarlyStop {
			allInExisting := len(pageSongs) > 0
			hitHead := false
			for _, song := range pageSongs {
				if !existingSet[song.ID] {
					allInExisting = false
					if !seenNew[song.ID] {
						seenNew[song.ID] = true
						newCnt++
					}
				}
				if song.ID == headID {
					hitHead = true
				}
			}
			if res.Total > 0 {
				if prevCount+newCnt > res.Total {
					allowEarlyStop = false
				} else if hasMore && (allInExisting || hitHead) && prevCount+newCnt == res.Total {
					mergedTotal, err := s.store.MergeRemotePlaylistPrefix(p.ID, fetched)
					if err != nil {
						return progress, err
					}
					wrote = true
					progress.TotalCount = mergedTotal
					progress.HasMore = false
					progress.EarlyStopped = true
					emit(progress)
					return progress, nil
				}
			} else if hasMore && len(pageSongs) > 0 && (allInExisting || hitHead) {
				mergedTotal, err := s.store.MergeRemotePlaylistPrefix(p.ID, fetched)
				if err != nil {
					return progress, err
				}
				wrote = true
				progress.TotalCount = mergedTotal
				progress.HasMore = false
				progress.EarlyStopped = true
				emit(progress)
				return progress, nil
			}
		}

		if !hasMore {
			deduped := dedupSongs(fetched)
			if err := s.store.ReplacePlaylistSongs(p.ID, deduped); err != nil {
				return progress, err
			}
			wrote = true
			progress.FetchedCount = len(deduped)
			progress.TotalCount = len(deduped)
			progress.HasMore = false
			emit(progress)
			return progress, nil
		}

		if i+1 == maxPages {
			if opts.FullResync {
				deduped := dedupSongs(fetched)
				if err := s.store.ReplacePlaylistSongs(p.ID, deduped); err != nil {
					return progress, err
				}
				wrote = true
				progress.FetchedCount = len(deduped)
				if progress.TotalCount == 0 {
					progress.TotalCount = len(deduped)
				}
				progress.HasMore = true
				emit(progress)
				return progress, nil
			}
			mergedTotal, err := s.store.MergeRemotePlaylistPrefix(p.ID, fetched)
			if err != nil {
				return progress, err
			}
			wrote = true
			if progress.TotalCount == 0 {
				progress.TotalCount = mergedTotal
			}
			progress.HasMore = true
			emit(progress)
			return progress, nil
		}

		progress.HasMore = true
		emit(progress)
	}
	return progress, nil
}

func songsFromTracks(tracks []source.Track) []store.Song {
	songs := make([]store.Song, 0, len(tracks))
	for _, t := range tracks {
		songs = append(songs, SongFromTrack(t))
	}
	return dedupSongs(songs)
}

func dedupSongs(songs []store.Song) []store.Song {
	if len(songs) <= 1 {
		return songs
	}
	seen := make(map[string]bool, len(songs))
	out := make([]store.Song, 0, len(songs))
	for _, song := range songs {
		song = store.NormalizeSong(song)
		if seen[song.ID] {
			continue
		}
		seen[song.ID] = true
		out = append(out, song)
	}
	return out
}

// PlaylistSongs 读取一个歌单的曲目；远端歌单按需刷新并写回本地缓存。
func (s *Service) PlaylistSongs(ctx context.Context, p store.Playlist, force bool) (items []store.Song, warn, err error) {
	if s.store == nil {
		return nil, nil, fmt.Errorf("没有可用的存储")
	}
	p, warn = s.PreparePlaylist(ctx, p, force)
	items, err = s.store.PlaylistSongs(p.ID)
	return items, warn, err
}

func fetchDailyTracks(ctx context.Context, src source.Source) ([]source.Track, error) {
	if rec, ok := source.AsDailyRecommender(src); ok {
		return rec.DailyRecommendations(ctx)
	}
	if browser, ok := source.AsBrowser(src); ok {
		return fetchBrowseTracks(ctx, browser, source.BrowseRef{Source: src.ID(), Kind: source.BrowseDaily})
	}
	return nil, fmt.Errorf("%s 不支持每日推荐", src.Name())
}

// fetchBrowseTracks 读取浏览页面的曲目；对合集/系列/收藏夹/分 P/稍后再看支持完整分页拉取，
// 其余榜单/热门保持前 1–2 页轻量拉取，避免拉爆无限分页榜。
func fetchBrowseTracks(ctx context.Context, browser source.Browser, ref source.BrowseRef) ([]source.Track, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if isFullFetchBrowseKind(ref.Kind) {
		fetchCtx := netguard.WithBackground(ctx)
		var tracks []source.Track
		for page := 1; page <= maxBrowseSyncPages; page++ {
			if err := fetchCtx.Err(); err != nil {
				return tracks, err
			}
			res, err := browser.Browse(fetchCtx, ref, page)
			if err != nil {
				return tracks, err
			}
			pageTracks := extractBrowseTracks(res.Entries)
			tracks = append(tracks, pageTracks...)
			if !res.HasMore || len(pageTracks) == 0 {
				break
			}
		}
		return tracks, nil
	}

	page1, err := browser.Browse(ctx, ref, 1)
	if err != nil {
		return nil, err
	}
	tracks := extractBrowseTracks(page1.Entries)
	if page1.HasMore && len(tracks) < 40 {
		if page2, err2 := browser.Browse(ctx, ref, 2); err2 == nil {
			tracks = append(tracks, extractBrowseTracks(page2.Entries)...)
		}
	}
	return tracks, nil
}

func isFullFetchBrowseKind(kind source.BrowseKind) bool {
	switch kind {
	case source.BrowseVideoParts,
		source.BrowseSeason,
		source.BrowseSeries,
		source.BrowseFavorite,
		source.BrowseWatchLater:
		return true
	default:
		return false
	}
}

func extractBrowseTracks(entries []source.BrowseEntry) []source.Track {
	out := make([]source.Track, 0, len(entries))
	for _, entry := range entries {
		if entry.Track != nil {
			out = append(out, *entry.Track)
		}
	}
	return out
}

// refreshMixinRefs 在打开混合歌单时刷新其中的远端引用；失败时保留缓存并返回警告。
func (s *Service) refreshMixinRefs(ctx context.Context, p store.Playlist) error {
	if s.sources == nil {
		return nil
	}
	refs, err := s.store.MixinRefs(p.ID)
	if err != nil {
		return err
	}
	var warn error
	for _, ref := range refs {
		if ref.Kind != "remote" || ref.Frozen {
			continue
		}
		isBrowse := IsBrowsePlaylist(ref)
		src := s.sources.GetString(ref.Source)
		if src == nil || (!isBrowse && !src.LoggedIn()) {
			continue
		}
		if !IsDailyPlaylist(ref) && !isBrowse {
			if _, serr := s.SyncRemotePlaylist(ctx, ref, RemoteSyncOptions{FullResync: false}); serr != nil && warn == nil {
				warn = fmt.Errorf("%s 同步失败：%w", ref.Title, serr)
			}
			continue
		}
		var tracks []source.Track
		if IsDailyPlaylist(ref) {
			tracks, err = fetchDailyTracks(ctx, src)
		} else {
			browseRef, ok := parseBrowseRemoteID(s.sources, ref.Source, ref.RemoteID)
			if !ok {
				continue
			}
			browser, ok := source.AsBrowser(src)
			if !ok {
				continue
			}
			tracks, err = fetchBrowseTracks(ctx, browser, browseRef)
		}
		if err != nil {
			if warn == nil {
				warn = fmt.Errorf("%s 同步失败：%w", ref.Title, err)
			}
			continue
		}
		songs := songsFromTracks(tracks)
		if err := s.store.ReplacePlaylistSongs(ref.ID, songs); err != nil {
			if warn == nil {
				warn = err
			}
		} else {
			bumpLibraryRevision()
		}
	}
	return warn
}

// AddToCloudPlaylist 把一首歌写入同源云端歌单。
func (s *Service) AddToCloudPlaylist(ctx context.Context, song store.Song, remoteID string) error {
	if s.sources.IsNonWritableRemoteID(source.ID(song.Source), remoteID) {
		return fmt.Errorf("只读歌单不支持写入歌曲")
	}
	song = store.NormalizeSong(song)
	src := s.sources.GetString(song.Source)
	if src == nil {
		return fmt.Errorf("未知音源 %s", song.Source)
	}
	writer, ok := source.AsPlaylistWriter(src)
	if !ok || !src.Caps().Has(source.CapPlaylistWrite) {
		return fmt.Errorf("%s 不支持写入云端歌单", src.Name())
	}
	ref := RefFromSong(song)
	if !s.sources.CanWriteTrack(ref) {
		return fmt.Errorf("该曲目不能加入云端歌曲歌单")
	}
	return writer.AddToPlaylist(ctx, remoteID, ref)
}

// CloudPlaylists 返回某音源可用于写入的云端歌单；排除只读列表（如每日推荐、浏览动态歌单、订阅收藏夹、合集、稍后再看）。
func (s *Service) CloudPlaylists(ctx context.Context, id source.ID) ([]source.Playlist, error) {
	src := s.sources.Get(id)
	if src == nil {
		return nil, fmt.Errorf("音源不可用")
	}
	lists, err := src.RemotePlaylists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]source.Playlist, 0, len(lists))
	for _, p := range lists {
		if p.RemoteID == "" || p.ReadOnly || s.sources.IsNonWritableRemoteID(id, p.RemoteID) {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}
