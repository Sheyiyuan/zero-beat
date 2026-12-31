package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	corecontrol "github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

// ---- Daemon 模式的播放与队列 RPC 命令封装 ----

func daemonTrackRefParam(song store.Song) map[string]any {
	return daemonRefParam(app.RefFromSong(song))
}

func daemonRefParam(ref source.Ref) map[string]any {
	params := map[string]any{
		"source":      string(ref.Source),
		"external_id": ref.ExternalID,
		"page":        max(1, ref.Page),
		"cid":         strconv.FormatInt(ref.CID, 10),
	}
	if ref.Extra != nil {
		params["extra"] = ref.CloneExtra()
	}
	return params
}

func (m *Model) daemonSongParam(song store.Song) map[string]any {
	song = store.NormalizeSong(song)
	if song.Source != "" && song.Source != string(source.Local) && song.ExternalID() != "" {
		return map[string]any{"track_ref": daemonTrackRefParam(song)}
	}
	if song.ID != "" {
		return map[string]any{"song_id": song.ID}
	}
	if song.Source != "" && song.ExternalID() != "" {
		return map[string]any{"track_ref": daemonTrackRefParam(song)}
	}
	return map[string]any{"song_id": song.ID}
}

func (m *Model) daemonPlaySong(song store.Song, startAt time.Duration) tea.Cmd {
	params := m.daemonSongParam(song)
	if startAt > 0 {
		params["start_at_ms"] = startAt.Milliseconds()
	}
	return m.daemonRPCCmd("player.play", params, "")
}

func (m *Model) daemonPlayQueueIndex(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.queue) {
		return nil
	}
	m.queueCursor = idx
	if m.daemonQueueRev != "" {
		return m.daemonRPCCmd("player.play", map[string]any{
			"queue_index":    idx,
			"queue_revision": m.daemonQueueRev,
		}, "")
	}
	return m.daemonPlaySong(m.queue[idx], 0)
}

func (m *Model) daemonPlayBatch(action, playlistID string, songs []store.Song, startIdx int, notice string) tea.Cmd {
	return m.daemonPlayBatchOpts(action, playlistID, songs, startIdx, notice, nil)
}

func (m *Model) daemonPlayBatchOpts(action, playlistID string, songs []store.Song, startIdx int, notice string, randomStart *bool) tea.Cmd {
	if playlistID != "" && startIdx == 0 && action == "play" {
		params := map[string]any{
			"action":      "play",
			"playlist_id": playlistID,
		}
		if randomStart != nil {
			params["random_start"] = *randomStart
		}
		return m.daemonRPCCmd("library.batch", params, notice)
	}
	if len(songs) == 0 {
		return nil
	}
	ordered := make([]store.Song, 0, len(songs))
	if startIdx > 0 && startIdx < len(songs) {
		ordered = append(ordered, songs[startIdx:]...)
		ordered = append(ordered, songs[:startIdx]...)
	} else {
		ordered = append(ordered, songs...)
	}
	payload := make([]rpcLibrarySong, 0, len(ordered))
	for _, s := range ordered {
		s = store.NormalizeSong(s)
		if s.ID == "" && (s.Source == "" || s.ExternalID() == "") {
			continue
		}
		payload = append(payload, rpcLibrarySongFromStore(s))
	}
	if len(payload) == 0 {
		return nil
	}
	params := map[string]any{
		"action": action,
		"songs":  payload,
	}
	if randomStart != nil {
		params["random_start"] = *randomStart
	}
	return m.daemonRPCCmd("library.batch", params, notice)
}

func (m *Model) daemonSeek(position time.Duration, absolute bool, notice string) tea.Cmd {
	target := position
	if !absolute {
		target = m.daemonLivePosition() + position
	}
	if target < 0 {
		target = 0
	}
	if m.duration > 0 && target > m.duration {
		target = m.duration
	}
	m.position = target
	m.daemonPosBase = target
	m.daemonPosAt = time.Now()
	m.syncLyricIndex()
	return m.daemonRPCCmd("player.seek", map[string]any{
		"position_ms": target.Milliseconds(),
	}, notice)
}

func (m *Model) daemonSetSetting(key string, value any, notice string) tea.Cmd {
	return m.daemonRPCCmd("settings.set", map[string]any{
		"key":   key,
		"value": value,
	}, notice)
}

func (m *Model) daemonCycleSleep() tea.Cmd {
	slots := []int{0, 15, 30, 60, 120}
	m.sleepSlot = (m.sleepSlot + 1) % len(slots)
	mins := slots[m.sleepSlot]
	notice := "睡眠定时已关闭"
	if mins > 0 {
		notice = fmt.Sprintf("睡眠定时：%d 分钟后暂停", mins)
	}
	return m.daemonSetSetting("sleep_minutes", mins, notice)
}

type contentBrowseRef struct {
	Source source.ID         `json:"source"`
	Kind   source.BrowseKind `json:"kind"`
	ID     string            `json:"id,omitempty"`
}

func publicBrowseRef(ref source.BrowseRef) *contentBrowseRef {
	if ref.Source == "" || ref.Kind == "" {
		return nil
	}
	return &contentBrowseRef{Source: ref.Source, Kind: ref.Kind, ID: ref.ID}
}

type contentBrowseEntry struct {
	Title     string            `json:"title"`
	Subtitle  string            `json:"subtitle,omitempty"`
	Cover     string            `json:"cover,omitempty"`
	BrowseRef *contentBrowseRef `json:"browse_ref,omitempty"`
	Track     *rpcLibraryTrack  `json:"track,omitempty"`
}

type rpcLibraryTrack struct {
	ID            string         `json:"id"`
	Source        string         `json:"source"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album"`
	DurationMS    int64          `json:"duration_ms"`
	Cover         string         `json:"cover,omitempty"`
	PartCount     int            `json:"part_count,omitempty"`
	TrackRef      rpcLibrarySong `json:"track_ref"`
}

type rpcLibraryPlaylist struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Kind         string `json:"kind"`
	Source       string `json:"source,omitempty"`
	RemoteID     string `json:"remote_id,omitempty"`
	RootPath     string `json:"root_path,omitempty"`
	Count        int    `json:"count"`
	Frozen       bool   `json:"frozen"`
	SyncExcluded bool   `json:"sync_excluded"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	ScanStatus   string `json:"scan_status,omitempty"`
}

type daemonSearchCandidate struct {
	Track rpcLibraryTrack `json:"track"`
	VIP   bool            `json:"vip"`
}

type daemonSearchQueryResult struct {
	Kind       string                  `json:"kind,omitempty"`
	Entries    []contentBrowseEntry    `json:"entries,omitempty"`
	HasMore    bool                    `json:"has_more,omitempty"`
	Candidates []daemonSearchCandidate `json:"candidates,omitempty"`
	Page       int                     `json:"page,omitempty"`
	Pages      int                     `json:"pages,omitempty"`
	Warning    string                  `json:"warning,omitempty"`
}

// ImportBrowse 通过 daemon RPC library.import_browse 将可导入的浏览页面加入曲库。
func (c *DaemonClient) ImportBrowse(ctx context.Context, ref source.BrowseRef, title string) (rpcLibraryPlaylist, error) {
	params := map[string]any{
		"browse_ref": publicBrowseRef(ref),
	}
	if t := strings.TrimSpace(title); t != "" {
		params["title"] = t
	}
	var out rpcLibraryPlaylist
	err := c.Call(ctx, "library.import_browse", params, &out)
	return out, err
}

// StartFM 通过 daemon RPC player.fm 开启指定音源（或默认音源）的私人漫游 FM。
func (c *DaemonClient) StartFM(ctx context.Context, src source.ID) error {
	params := map[string]any{}
	if src != "" {
		params["source"] = string(src)
	}
	return c.Call(ctx, "player.fm", params, nil)
}

// SearchQuery 通过 daemon RPC search.query 执行常规或按类型（track/radio/program）的在线搜索。
func (c *DaemonClient) SearchQuery(ctx context.Context, query string, src source.ID, kind source.SearchKind, page int) (daemonSearchQueryResult, error) {
	params := map[string]any{
		"query": strings.TrimSpace(query),
		"page":  max(1, page),
	}
	if src != "" {
		params["source"] = string(src)
	}
	if parsed := source.ParseSearchKind(string(kind)); kind != "" {
		params["kind"] = string(parsed)
	}
	var out daemonSearchQueryResult
	err := c.Call(ctx, "search.query", params, &out)
	return out, err
}

func (m *Model) daemonSetAliasCmd(songID, customTitle string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), daemonRPCTimeout)
		defer cancel()
		err := client.Call(ctx, "library.alias.set", map[string]any{
			"song_id":      songID,
			"custom_title": customTitle,
		}, nil)
		return aliasSavedMsg{
			songID:      songID,
			customTitle: customTitle,
			err:         err,
		}
	}
}

func (m *Model) daemonReloadAuthCmd() tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		_ = client.Call(ctx, corecontrol.MethodAuthReload, nil, nil)
		return nil
	}
}

func (m *Model) daemonStartFM(src source.ID) tea.Cmd {
	params := map[string]any{}
	if src != "" {
		params["source"] = string(src)
	}
	return m.daemonRPCCmd("player.fm", params, "已开启私人漫游 FM")
}

func (m *Model) daemonImportBrowse(ref source.BrowseRef, title string) tea.Cmd {
	client := m.daemon
	if client == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		imported, err := client.ImportBrowse(ctx, ref, title)
		return browseImportMsg{
			title: imported.Title,
			playlist: store.Playlist{
				ID:       imported.ID,
				Title:    imported.Title,
				Kind:     imported.Kind,
				Source:   imported.Source,
				RemoteID: imported.RemoteID,
				Count:    imported.Count,
			},
			err: err,
		}
	}
}

func clampFloat(v, low, high float64) float64 {
	return math.Max(low, math.Min(high, v))
}

// ---- Daemon 模式歌单管理树与多 P 分集 RPC 封装 ----

type rpcLibrarySong struct {
	ID         string          `json:"id,omitempty"`
	Source     source.ID       `json:"source"`
	ExternalID string          `json:"external_id,omitempty"`
	RemoteID   string          `json:"remote_id,omitempty"`
	Page       int             `json:"page"`
	PartCount  int             `json:"part_count,omitempty"`
	CID        rpcLibraryCID   `json:"cid,omitempty"`
	Extra      map[string]any  `json:"extra,omitempty"`
	Title      string          `json:"title,omitempty"`
	Artist     string          `json:"artist,omitempty"`
	Album      string          `json:"album,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	Cover      string          `json:"cover,omitempty"`
	TrackRef   *rpcLibrarySong `json:"track_ref,omitempty"`
}

type rpcLibraryCID int64

func (cid rpcLibraryCID) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatInt(int64(cid), 10))
}

func (cid *rpcLibraryCID) UnmarshalJSON(data []byte) error {
	var number json.Number
	if err := json.Unmarshal(data, &number); err != nil {
		return err
	}
	if number == "" {
		return nil
	}
	value, err := number.Int64()
	if err == nil {
		*cid = rpcLibraryCID(value)
	}
	return err
}

type daemonManagedTrack struct {
	ID            string         `json:"id"`
	Source        string         `json:"source"`
	Title         string         `json:"title"`
	CustomTitle   string         `json:"custom_title,omitempty"`
	OriginalTitle string         `json:"original_title,omitempty"`
	Artist        string         `json:"artist"`
	Album         string         `json:"album"`
	DurationMS    int64          `json:"duration_ms"`
	PartCount     int            `json:"part_count,omitempty"`
	TrackRef      rpcLibrarySong `json:"track_ref"`
}

func (t daemonManagedTrack) toSong() store.Song {
	title := strings.TrimSpace(t.OriginalTitle)
	if title == "" {
		title = t.Title
	}
	extID := strings.TrimSpace(t.TrackRef.ExternalID)
	if extID == "" {
		extID = strings.TrimSpace(t.TrackRef.RemoteID)
	}
	return store.NormalizeSong(store.Song{
		ID:          t.ID,
		Source:      t.Source,
		RemoteID:    extID,
		BVID:        source.LegacyBVID(source.ID(t.Source), extID),
		Page:        t.TrackRef.Page,
		CID:         int64(t.TrackRef.CID),
		Extra:       t.TrackRef.Extra,
		PartCount:   t.PartCount,
		Title:       title,
		CustomTitle: strings.TrimSpace(t.CustomTitle),
		Artist:      t.Artist,
		Album:       t.Album,
		Duration:    int(t.DurationMS / 1000),
	})
}

type daemonManagedPartItem struct {
	Song      daemonManagedTrack `json:"song"`
	PartTitle string             `json:"part_title"`
	Page      int                `json:"page"`
	Hidden    bool               `json:"hidden"`
	Unlocked  bool               `json:"unlocked"`
}

type daemonManagedEntry struct {
	Song         daemonManagedTrack      `json:"song"`
	Hidden       bool                    `json:"hidden"`
	Inherited    bool                    `json:"inherited"`
	IsMultiPart  bool                    `json:"is_multi_part"`
	GroupTitle   string                  `json:"group_title,omitempty"`
	PartCount    int                     `json:"part_count,omitempty"`
	VisibleCount int                     `json:"visible_count,omitempty"`
	PartsLoaded  bool                    `json:"parts_loaded,omitempty"`
	Parts        []daemonManagedPartItem `json:"parts,omitempty"`
}

type daemonPlaylistManageResult struct {
	Playlist     rpcLibraryPlaylist   `json:"playlist"`
	Entries      []daemonManagedEntry `json:"entries"`
	TotalVisible int                  `json:"total_visible"`
	TotalHidden  int                  `json:"total_hidden"`
}

// PlaylistManage 通过 daemon RPC library.playlist.manage 拉取歌单管理视图。
func (c *DaemonClient) PlaylistManage(ctx context.Context, playlistID string) (app.PlaylistManageView, error) {
	var res daemonPlaylistManageResult
	if err := c.Call(ctx, "library.playlist.manage", map[string]any{
		"playlist_id": playlistID,
	}, &res); err != nil {
		return app.PlaylistManageView{}, err
	}
	entries := make([]app.ManagedEntry, 0, len(res.Entries))
	for _, e := range res.Entries {
		me := app.ManagedEntry{
			Song:         e.Song.toSong(),
			Hidden:       e.Hidden,
			Inherited:    e.Inherited,
			IsMultiPart:  e.IsMultiPart,
			GroupTitle:   e.GroupTitle,
			PartCount:    e.PartCount,
			VisibleCount: e.VisibleCount,
			PartsLoaded:  e.PartsLoaded,
		}
		if len(e.Parts) > 0 {
			me.Parts = make([]app.ManagedPartItem, 0, len(e.Parts))
			for _, p := range e.Parts {
				me.Parts = append(me.Parts, app.ManagedPartItem{
					Song:      p.Song.toSong(),
					PartTitle: p.PartTitle,
					Page:      p.Page,
					Hidden:    p.Hidden,
					Unlocked:  p.Unlocked,
				})
			}
		}
		entries = append(entries, me)
	}
	return app.PlaylistManageView{
		Playlist: store.Playlist{
			ID:           res.Playlist.ID,
			Title:        res.Playlist.Title,
			Kind:         res.Playlist.Kind,
			Source:       res.Playlist.Source,
			RemoteID:     res.Playlist.RemoteID,
			Count:        res.Playlist.Count,
			Frozen:       res.Playlist.Frozen,
			SyncExcluded: res.Playlist.SyncExcluded,
			ScanStatus:   res.Playlist.ScanStatus,
		},
		Entries:      entries,
		TotalVisible: res.TotalVisible,
		TotalHidden:  res.TotalHidden,
	}, nil
}

// SetPlaylistSongHidden 通过 daemon RPC library.playlist.hide 隐藏或解锁歌单曲目（不回源）。
func (c *DaemonClient) SetPlaylistSongHidden(ctx context.Context, playlistID string, song store.Song, hidden bool) error {
	song = store.NormalizeSong(song)
	params := map[string]any{
		"playlist_id": playlistID,
		"hidden":      hidden,
	}
	if song.ID != "" {
		params["song_id"] = song.ID
	} else if song.Source != "" && song.ExternalID() != "" {
		params["track_ref"] = daemonTrackRefParam(song)
	}
	return c.Call(ctx, "library.playlist.hide", params, nil)
}

// EnsureVideoParts 通过 daemon RPC library.video_parts 触发或读取视频全部分 P。
func (c *DaemonClient) EnsureVideoParts(ctx context.Context, src, externalID string, forceRefresh bool) error {
	return c.Call(ctx, "library.video_parts", map[string]any{
		"source":        src,
		"external_id":   externalID,
		"force_refresh": forceRefresh,
	}, nil)
}

// SetVideoPartsMode 通过 daemon RPC library.playlist.parts_mode 批量设置视频分 P 可见模式。
func (c *DaemonClient) SetVideoPartsMode(ctx context.Context, playlistID, src, externalID, mode string) error {
	return c.Call(ctx, "library.playlist.parts_mode", map[string]any{
		"playlist_id": playlistID,
		"source":      src,
		"external_id": externalID,
		"mode":        mode,
	}, nil)
}
