package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/bili"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const videoPartsCacheTTL = 7 * 24 * time.Hour

// ManagedPartItem 是管理视图中多 P 视频下的单个分 P 项。
type ManagedPartItem struct {
	Song      store.Song `json:"song"`
	PartTitle string     `json:"part_title"`
	Page      int        `json:"page"`
	Hidden    bool       `json:"hidden"`
	Unlocked  bool       `json:"unlocked"`
}

// ManagedEntry 是歌单管理视图中的单个条目（普通单曲或多 P 视频目录项）。
type ManagedEntry struct {
	Song         store.Song        `json:"song"`
	Hidden       bool              `json:"hidden"`
	Inherited    bool              `json:"inherited"`
	IsMultiPart  bool              `json:"is_multi_part"`
	GroupTitle   string            `json:"group_title,omitempty"`
	PartCount    int               `json:"part_count,omitempty"`
	VisibleCount int               `json:"visible_count,omitempty"`
	PartsLoaded  bool              `json:"parts_loaded,omitempty"`
	Parts        []ManagedPartItem `json:"parts,omitempty"`
}

// PlaylistManageView 是单个歌单的完整管理视图（含隐藏曲目与多 P 分集展开信息）。
type PlaylistManageView struct {
	Playlist     store.Playlist `json:"playlist"`
	Entries      []ManagedEntry `json:"entries"`
	TotalVisible int            `json:"total_visible"`
	TotalHidden  int            `json:"total_hidden"`
}

// FormatPartSongTitle 生成多 P 分集曲目的规范展示标题：
// 当 totalParts > 1 且 partTitle 非空且不等于 videoTitle 时返回 "videoTitle / partTitle"；
// 否则在多 P 且 page > 1 时回退为 "videoTitle / P<page>"，单 P 或 P1 无分 P 名时返回 videoTitle。
func FormatPartSongTitle(videoTitle, partTitle string, page, totalParts int) string {
	videoTitle = strings.TrimSpace(videoTitle)
	partTitle = strings.TrimSpace(partTitle)
	if page <= 0 {
		page = 1
	}
	if totalParts <= 1 {
		if videoTitle != "" {
			return videoTitle
		}
		return partTitle
	}
	if videoTitle == "" {
		if partTitle != "" {
			return partTitle
		}
		return fmt.Sprintf("P%d", page)
	}
	if partTitle != "" && partTitle != videoTitle {
		return videoTitle + " / " + partTitle
	}
	if page > 1 {
		return fmt.Sprintf("%s / P%d", videoTitle, page)
	}
	return videoTitle
}

// PlaylistManage 装配指定歌单的管理视图（不触发网络请求，仅使用本地库与 video_parts 缓存）。
func (s *Service) PlaylistManage(playlistID string) (PlaylistManageView, error) {
	if s.store == nil {
		return PlaylistManageView{}, fmt.Errorf("没有可用的存储")
	}
	pl, err := s.store.Playlist(playlistID)
	if err != nil {
		return PlaylistManageView{}, err
	}
	all, err := s.store.PlaylistAllSongs(pl.ID)
	if err != nil {
		return PlaylistManageView{}, err
	}

	// 按音源批量预取 video_parts 缓存。
	idsBySource := make(map[string][]string)
	for _, item := range all {
		extID := item.Song.ExternalID()
		if item.Song.Source == "" || extID == "" {
			continue
		}
		idsBySource[item.Song.Source] = append(idsBySource[item.Song.Source], extID)
	}
	cachedParts := make(map[videoKey][]store.VideoPart)
	for src, ids := range idsBySource {
		batch, err := s.store.VideoPartsBatch(src, ids)
		if err != nil {
			return PlaylistManageView{}, err
		}
		for extID, parts := range batch {
			if len(parts) > 0 {
				cachedParts[videoKey{source: src, externalID: extID}] = parts
			}
		}
	}

	// 统计同视频在歌单中的全部已存在条目，保留首次出现顺序。
	type videoGroup struct {
		items     []store.ManagedPlaylistSong
		inherited bool
	}
	groups := make(map[videoKey]*videoGroup)
	order := make([]videoKey, 0, len(all))
	for _, item := range all {
		key := videoKey{source: item.Song.Source, externalID: item.Song.ExternalID()}
		g := groups[key]
		if g == nil {
			g = &videoGroup{inherited: item.Inherited}
			groups[key] = g
			order = append(order, key)
		}
		g.items = append(g.items, item)
	}

	view := PlaylistManageView{
		Playlist: pl,
		Entries:  make([]ManagedEntry, 0, len(order)),
	}
	for _, key := range order {
		g := groups[key]
		parts := cachedParts[key]
		entry := buildManagedEntry(g.items, g.inherited, parts)
		view.Entries = append(view.Entries, entry)
		if entry.IsMultiPart {
			view.TotalVisible += entry.VisibleCount
			view.TotalHidden += max(0, len(entry.Parts)-entry.VisibleCount)
		} else if entry.Hidden {
			view.TotalHidden++
		} else {
			view.TotalVisible++
		}
	}
	return view, nil
}

func buildManagedEntry(items []store.ManagedPlaylistSong, inherited bool, cached []store.VideoPart) ManagedEntry {
	rep := items[0]
	for _, it := range items {
		if it.Song.Page == 1 {
			rep = it
			break
		}
	}
	maxPartCount := max(rep.Song.PartCount, len(cached))
	for _, it := range items {
		if it.Song.PartCount > maxPartCount {
			maxPartCount = it.Song.PartCount
		}
		if it.Song.Page > maxPartCount {
			maxPartCount = it.Song.Page
		}
	}

	isMulti := len(cached) > 1 || maxPartCount > 1 || len(items) > 1 || rep.Song.Page > 1
	if !isMulti {
		return ManagedEntry{
			Song:        rep.Song,
			Hidden:      rep.Hidden,
			Inherited:   inherited,
			IsMultiPart: false,
		}
	}

	groupTitle := resolveGroupTitle(rep.Song, cached)
	presentByPage := make(map[int]store.ManagedPlaylistSong, len(items))
	for _, it := range items {
		page := it.Song.Page
		if page <= 0 {
			page = 1
		}
		presentByPage[page] = it
	}

	var partItems []ManagedPartItem
	partsLoaded := len(cached) > 0
	if partsLoaded {
		seenPages := make(map[int]bool, len(cached))
		totalParts := max(len(cached), maxPartCount)
		for _, vp := range cached {
			page := vp.Page
			if page <= 0 {
				page = 1
			}
			seenPages[page] = true
			if present, ok := presentByPage[page]; ok {
				song := present.Song
				if song.PartCount < totalParts {
					song.PartCount = totalParts
				}
				partItems = append(partItems, ManagedPartItem{
					Song:      song,
					PartTitle: normalizeDisplayPartTitle(vp.PartTitle, page),
					Page:      page,
					Hidden:    present.Hidden,
					Unlocked:  true,
				})
				continue
			}
			song := songFromVideoPart(vp, groupTitle, totalParts, rep.Song)
			partItems = append(partItems, ManagedPartItem{
				Song:      song,
				PartTitle: normalizeDisplayPartTitle(vp.PartTitle, page),
				Page:      page,
				Hidden:    true,
				Unlocked:  false,
			})
		}
		// 保留歌单中可能超出缓存页码的条目。
		for page, present := range presentByPage {
			if seenPages[page] {
				continue
			}
			partItems = append(partItems, ManagedPartItem{
				Song:      present.Song,
				PartTitle: fmt.Sprintf("P%d", page),
				Page:      page,
				Hidden:    present.Hidden,
				Unlocked:  true,
			})
		}
		sort.Slice(partItems, func(i, j int) bool { return partItems[i].Page < partItems[j].Page })
		maxPartCount = max(maxPartCount, len(partItems))
	} else {
		partItems = make([]ManagedPartItem, 0, len(items))
		for _, it := range items {
			page := it.Song.Page
			if page <= 0 {
				page = 1
			}
			partItems = append(partItems, ManagedPartItem{
				Song:      it.Song,
				PartTitle: fmt.Sprintf("P%d", page),
				Page:      page,
				Hidden:    it.Hidden,
				Unlocked:  true,
			})
		}
		sort.Slice(partItems, func(i, j int) bool { return partItems[i].Page < partItems[j].Page })
	}

	visibleCount := 0
	for _, pi := range partItems {
		if !pi.Hidden {
			visibleCount++
		}
	}
	repSong := rep.Song
	if repSong.PartCount < maxPartCount {
		repSong.PartCount = maxPartCount
	}
	return ManagedEntry{
		Song:         repSong,
		Hidden:       visibleCount == 0,
		Inherited:    inherited,
		IsMultiPart:  true,
		GroupTitle:   groupTitle,
		PartCount:    maxPartCount,
		VisibleCount: visibleCount,
		PartsLoaded:  partsLoaded,
		Parts:        partItems,
	}
}

func resolveGroupTitle(rep store.Song, cached []store.VideoPart) string {
	for _, vp := range cached {
		if t := strings.TrimSpace(vp.Title); t != "" {
			return t
		}
	}
	if alb := strings.TrimSpace(rep.Album); alb != "" {
		return alb
	}
	return strings.TrimSpace(rep.Title)
}

func normalizeDisplayPartTitle(partTitle string, page int) string {
	partTitle = strings.TrimSpace(partTitle)
	if partTitle != "" {
		return partTitle
	}
	return fmt.Sprintf("P%d", max(1, page))
}

func songFromVideoPart(vp store.VideoPart, groupTitle string, totalParts int, fallback store.Song) store.Song {
	artist := strings.TrimSpace(vp.Artist)
	if artist == "" {
		artist = fallback.Artist
	}
	coverURL := strings.TrimSpace(vp.Cover)
	if coverURL == "" {
		coverURL = fallback.Cover
	}
	bvid := ""
	if vp.Source == string(source.Bilibili) {
		bvid = vp.ExternalID
	}
	return store.NormalizeSong(store.Song{
		Source:    vp.Source,
		RemoteID:  vp.ExternalID,
		BVID:      bvid,
		Page:      vp.Page,
		PartCount: totalParts,
		CID:       vp.CID,
		Title:     FormatPartSongTitle(groupTitle, vp.PartTitle, vp.Page, totalParts),
		Artist:    artist,
		Album:     groupTitle,
		Duration:  vp.Duration,
		Cover:     coverURL,
	})
}

// SetPlaylistSongHidden 在指定歌单内设置单曲的本地隐藏状态（严格不回源）。
// hidden=true 仅写 playlist_excludes；hidden=false 若目标是尚未加入歌单的多 P 子项，
// 会用规范标题 "标题 / 分P名" 补齐并紧跟父视频插入，同时清除隐藏标记。
func (s *Service) SetPlaylistSongHidden(_ context.Context, playlistID string, song store.Song, hidden bool) error {
	if s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	playlistID = strings.TrimSpace(playlistID)
	if playlistID == "" {
		return fmt.Errorf("缺少歌单 ID")
	}
	song = store.NormalizeSong(song)
	if song.ID == "" {
		return fmt.Errorf("缺少曲目 ID")
	}
	pl, err := s.store.Playlist(playlistID)
	if err != nil {
		return err
	}
	if hidden {
		if err := s.store.HidePlaylistSong(pl.ID, song.ID); err != nil {
			return err
		}
		bumpLibraryRevision()
		s.recordLibraryEvent(EventSongHide, song, pl.ID, nil)
		return nil
	}

	all, err := s.store.PlaylistAllSongs(pl.ID)
	if err != nil {
		return err
	}
	present := false
	for _, it := range all {
		if it.Song.ID == song.ID {
			present = true
			break
		}
	}
	if present || store.IsReadOnlyKind(pl.Kind) {
		if err := s.store.UnhidePlaylistSong(pl.ID, song.ID); err != nil {
			return err
		}
		bumpLibraryRevision()
		s.recordLibraryEvent(EventSongUnhide, song, pl.ID, nil)
		return nil
	}

	enriched := s.enrichPartSongFromCache(song)
	if err := s.store.InsertSongNearParent(pl.ID, enriched); err != nil {
		return err
	}
	bumpLibraryRevision()
	s.recordLibraryEvent(EventSongUnhide, enriched, pl.ID, map[string]any{"unlocked": true})
	return nil
}

func (s *Service) enrichPartSongFromCache(song store.Song) store.Song {
	song = store.NormalizeSong(song)
	if s.store == nil || song.Source == "" || song.ExternalID() == "" {
		return song
	}
	parts, _, err := s.store.VideoParts(song.Source, song.ExternalID())
	if err != nil || len(parts) == 0 {
		return song
	}
	groupTitle := resolveGroupTitle(song, parts)
	totalParts := len(parts)
	for _, vp := range parts {
		if vp.Page == song.Page {
			return songFromVideoPart(vp, groupTitle, totalParts, song)
		}
	}
	if song.PartCount < totalParts {
		song.PartCount = totalParts
	}
	return song
}

// SetVideoPartsMode 批量调整多 P 视频在指定歌单内的分集可见策略（严格不回源）：
// mode 支持 "all"（全部解锁可见）、"first_only"（仅保留 P1 可见，隐藏其余分 P）、"none"（全部隐藏）。
func (s *Service) SetVideoPartsMode(ctx context.Context, playlistID, src, externalID, mode string) error {
	if s.store == nil {
		return fmt.Errorf("没有可用的存储")
	}
	playlistID = strings.TrimSpace(playlistID)
	src = strings.TrimSpace(src)
	externalID = strings.TrimSpace(externalID)
	mode = strings.TrimSpace(mode)
	if playlistID == "" || src == "" || externalID == "" {
		return fmt.Errorf("缺少歌单或视频标识")
	}
	switch mode {
	case "all", "first_only", "none":
	default:
		return fmt.Errorf("无效的分 P 模式 %q（仅支持 all / first_only / none）", mode)
	}
	pl, err := s.store.Playlist(playlistID)
	if err != nil {
		return err
	}

	parts, _, err := s.store.VideoParts(src, externalID)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		parts, err = s.EnsureVideoParts(ctx, source.ID(src), externalID, false, true)
		if err != nil {
			return err
		}
	}
	if len(parts) == 0 {
		return fmt.Errorf("未找到视频分 P 信息")
	}

	all, err := s.store.PlaylistAllSongs(pl.ID)
	if err != nil {
		return err
	}
	presentByID := make(map[string]store.ManagedPlaylistSong)
	var fallback store.Song
	for _, it := range all {
		if it.Song.Source == src && it.Song.ExternalID() == externalID {
			presentByID[it.Song.ID] = it
			if fallback.ID == "" || it.Song.Page == 1 {
				fallback = it.Song
			}
		}
	}

	groupTitle := resolveGroupTitle(fallback, parts)
	totalParts := len(parts)
	readOnly := store.IsReadOnlyKind(pl.Kind)

	for _, vp := range parts {
		partSong := songFromVideoPart(vp, groupTitle, totalParts, fallback)
		switch mode {
		case "all":
			if existing, ok := presentByID[partSong.ID]; ok {
				if err := s.store.UnhidePlaylistSong(pl.ID, existing.Song.ID); err != nil {
					return err
				}
			} else if !readOnly {
				if err := s.store.InsertSongNearParent(pl.ID, partSong); err != nil {
					return err
				}
			}
		case "first_only":
			if vp.Page <= 1 {
				if existing, ok := presentByID[partSong.ID]; ok {
					if err := s.store.UnhidePlaylistSong(pl.ID, existing.Song.ID); err != nil {
						return err
					}
				} else if !readOnly {
					if err := s.store.InsertSongNearParent(pl.ID, partSong); err != nil {
						return err
					}
				}
			} else {
				if err := s.store.HidePlaylistSong(pl.ID, partSong.ID); err != nil {
					return err
				}
			}
		case "none":
			if err := s.store.HidePlaylistSong(pl.ID, partSong.ID); err != nil {
				return err
			}
		}
	}
	// 如果歌单中存在超出当前 parts 列表的遗留分 P，也同步按模式隐藏。
	if mode == "first_only" || mode == "none" {
		for _, existing := range presentByID {
			if mode == "none" || existing.Song.Page > 1 {
				if err := s.store.HidePlaylistSong(pl.ID, existing.Song.ID); err != nil {
					return err
				}
			}
		}
	}
	bumpLibraryRevision()
	evType := EventSongHide
	if mode == "all" {
		evType = EventSongUnhide
	}
	repSong := fallback
	if repSong.ID == "" {
		repSong = store.NormalizeSong(store.Song{Source: src, RemoteID: externalID, Page: 1, Title: groupTitle})
	}
	s.recordLibraryEvent(evType, repSong, pl.ID, map[string]any{
		"parts_mode":  mode,
		"source":      src,
		"external_id": externalID,
		"parts_count": totalParts,
	})
	return nil
}

// EnsureVideoParts 读取视频的全部分 P（命中 7 天 TTL 缓存时直接返回）；
// 未命中或 forceRefresh=true 时通过音源 Browser.Browse(BrowseVideoParts) 拉取并落盘，
// 并发同键请求经 singleflight 去重，后台调用自动带 bili.WithBackground(ctx)。
func (s *Service) EnsureVideoParts(ctx context.Context, srcID source.ID, externalID string, forceRefresh bool, foreground bool) ([]store.VideoPart, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	externalID = strings.TrimSpace(externalID)
	if srcID == "" || externalID == "" {
		return nil, fmt.Errorf("缺少音源或视频标识")
	}
	if !forceRefresh && s.store != nil {
		cached, fetchedAt, err := s.store.VideoParts(string(srcID), externalID)
		if err == nil && len(cached) > 0 && !fetchedAt.IsZero() && time.Since(fetchedAt) < videoPartsCacheTTL {
			return cached, nil
		}
	}
	if s.sources == nil {
		return nil, fmt.Errorf("没有可用的音源")
	}
	src := s.sources.Get(srcID)
	if src == nil {
		return nil, fmt.Errorf("未知音源 %q", srcID)
	}
	browser, ok := src.(source.Browser)
	if !ok {
		return nil, fmt.Errorf("%s 不支持分 P 浏览", src.Name())
	}

	sfKey := string(srcID) + ":" + externalID
	if forceRefresh {
		sfKey += ":refresh"
	}
	raw, err := s.partsSF.Do(ctx, sfKey, func(callCtx context.Context) (any, error) {
		if !foreground && srcID == source.Bilibili {
			callCtx = bili.WithBackground(callCtx)
		}
		ref := source.BrowseRef{
			Source: srcID,
			Kind:   source.BrowseVideoParts,
			ID:     externalID,
		}
		page, err := browser.Browse(callCtx, ref, 1)
		if err != nil {
			return nil, err
		}
		parts := videoPartsFromBrowsePage(srcID, externalID, page)
		if len(parts) == 0 {
			return nil, fmt.Errorf("未获取到视频分 P 列表")
		}
		if s.store != nil {
			if err := s.store.SaveVideoParts(string(srcID), externalID, parts); err != nil {
				return nil, err
			}
			bumpLibraryRevision()
		}
		return parts, nil
	})
	if err != nil {
		return nil, err
	}
	parts, _ := raw.([]store.VideoPart)
	return parts, nil
}

func videoPartsFromBrowsePage(srcID source.ID, externalID string, page source.BrowsePage) []store.VideoPart {
	videoTitle := strings.TrimSpace(page.Title)
	now := time.Now().Unix()
	tracks := make([]source.Track, 0, len(page.Entries))
	for _, entry := range page.Entries {
		if entry.Track != nil {
			tracks = append(tracks, *entry.Track)
		}
	}
	total := len(tracks)
	out := make([]store.VideoPart, 0, total)
	for i, t := range tracks {
		pg := t.Page
		if pg <= 0 {
			pg = i + 1
		}
		mainTitle := videoTitle
		if mainTitle == "" {
			mainTitle = strings.TrimSpace(t.Album)
		}
		if mainTitle == "" {
			mainTitle = strings.TrimSpace(t.Title)
		}
		partTitle := extractRawPartTitle(mainTitle, t.Title, pg)
		coverURL := strings.TrimSpace(t.Cover)
		if coverURL == "" {
			coverURL = strings.TrimSpace(page.Cover)
		}
		ext := strings.TrimSpace(t.ExternalID)
		if ext == "" {
			ext = externalID
		}
		totalParts := t.PartCount
		if totalParts < total {
			totalParts = total
		}
		out = append(out, store.VideoPart{
			Source:     string(srcID),
			ExternalID: ext,
			Page:       pg,
			CID:        t.CID,
			Title:      mainTitle,
			PartTitle:  partTitle,
			Duration:   t.Duration,
			Artist:     strings.TrimSpace(t.Artist),
			Cover:      coverURL,
			TotalParts: totalParts,
			FetchedAt:  now,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Page < out[j].Page })
	return out
}

func extractRawPartTitle(videoTitle, trackTitle string, page int) string {
	videoTitle = strings.TrimSpace(videoTitle)
	trackTitle = strings.TrimSpace(trackTitle)
	if trackTitle == "" || trackTitle == videoTitle {
		return ""
	}
	// bilibili.formatPartTitle 在占位分 P 名时会拼成 "<videoTitle> · P<page>"，
	// 还原为规范的分 P 名 "P<page>" 避免二次拼接出重复标题。
	if videoTitle != "" && trackTitle == fmt.Sprintf("%s · P%d", videoTitle, page) {
		return fmt.Sprintf("P%d", page)
	}
	if videoTitle != "" && strings.HasPrefix(trackTitle, videoTitle+" / ") {
		return strings.TrimSpace(strings.TrimPrefix(trackTitle, videoTitle+" / "))
	}
	return trackTitle
}
