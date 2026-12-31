package tui

import (
	"context"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
	syncpkg "github.com/sheyiyuan/zero-beat/core/sync"
)

// ---- Download RPC 数据结构与客户端方法 ----

type daemonDownloadRecord struct {
	SongID     string          `json:"song_id"`
	Path       string          `json:"path"`
	Size       int64           `json:"size"`
	Codec      string          `json:"codec,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	CreatedAt  string          `json:"created_at,omitempty"`
	Missing    bool            `json:"missing"`
	Song       *daemonSongInfo `json:"song,omitempty"`
}

func (r daemonDownloadRecord) toDownloadItem() downloadItem {
	var createdAt time.Time
	if raw := strings.TrimSpace(r.CreatedAt); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			createdAt = t
		} else if t, err := time.Parse(time.RFC3339, raw); err == nil {
			createdAt = t
		}
	}
	var song store.Song
	if r.Song != nil {
		origTitle := strings.TrimSpace(r.Song.OriginalTitle)
		if origTitle == "" {
			origTitle = r.Song.Title
		}
		song = store.NormalizeSong(store.Song{
			ID:          r.Song.ID,
			Title:       origTitle,
			CustomTitle: strings.TrimSpace(r.Song.CustomTitle),
			Artist:      r.Song.Artist,
			Album:       r.Song.Album,
			Duration:    r.Song.Duration,
			Cover:       r.Song.Cover,
			Source:      r.Song.Source,
			RemoteID:    r.Song.RemoteID,
			Page:        r.Song.Page,
			CID:         r.Song.CID,
			Extra:       r.Song.Extra,
			PartCount:   r.Song.PartCount,
		})
	}
	return downloadItem{
		entry: store.DownloadEntry{
			Download: store.Download{
				SongID:     r.SongID,
				Path:       r.Path,
				Size:       r.Size,
				Codec:      r.Codec,
				DurationMS: r.DurationMS,
				CreatedAt:  createdAt,
			},
			Song: song,
		},
		missing: r.Missing,
	}
}

type daemonDownloadListResult struct {
	Items             []daemonDownloadRecord `json:"items"`
	Total             int                    `json:"total"`
	DownloadedSongIDs []string               `json:"downloaded_song_ids"`
}

type daemonDownloadTask struct {
	ID       int             `json:"id"`
	SongID   string          `json:"song_id"`
	Title    string          `json:"title"`
	Song     *daemonSongInfo `json:"song,omitempty"`
	State    string          `json:"state"`
	Done     int64           `json:"done"`
	Total    int64           `json:"total"`
	Progress float64         `json:"progress"`
	Path     string          `json:"path,omitempty"`
	Error    string          `json:"error,omitempty"`
	Quality  string          `json:"quality"`
	Force    bool            `json:"force,omitempty"`
}

type daemonDownloadStartResult struct {
	Succeeded []string             `json:"succeeded"`
	Skipped   []string             `json:"skipped"`
	Failed    []daemonBatchFailure `json:"failed"`
}

func daemonQualityName(q source.Quality) string {
	switch q {
	case source.QualityHigh:
		return "high"
	case source.QualityLossless:
		return "lossless"
	default:
		return "auto"
	}
}

func parseDaemonDownloadState(raw string) (downloader.State, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "queued":
		return downloader.Queued, true
	case "running":
		return downloader.Running, true
	case "failed":
		return downloader.Failed, true
	case "complete":
		return downloader.Complete, true
	default:
		return downloader.Queued, false
	}
}

// DownloadList 通过 daemon RPC download.list 拉取已下载记录、文件缺失标记与有效已下载 ID 集合。
func (c *DaemonClient) DownloadList(ctx context.Context) (daemonDownloadListResult, error) {
	var res daemonDownloadListResult
	if err := c.Call(ctx, "download.list", nil, &res); err != nil {
		return daemonDownloadListResult{}, err
	}
	return res, nil
}

// DownloadTasks 通过 daemon RPC download.tasks 拉取当前下载队列与失败任务快照。
func (c *DaemonClient) DownloadTasks(ctx context.Context) ([]daemonDownloadTask, error) {
	var res struct {
		Tasks []daemonDownloadTask `json:"tasks"`
		Total int                  `json:"total"`
	}
	if err := c.Call(ctx, "download.tasks", nil, &res); err != nil {
		return nil, err
	}
	return res.Tasks, nil
}

// DownloadStart 通过 daemon RPC download.start 将歌单或曲目列表加入后台下载队列。
func (c *DaemonClient) DownloadStart(ctx context.Context, playlistID string, songs []store.Song, songIDs []string, quality source.Quality, force bool) (daemonDownloadStartResult, error) {
	params := map[string]any{
		"quality": daemonQualityName(quality),
		"force":   force,
	}
	if pid := strings.TrimSpace(playlistID); pid != "" {
		params["playlist_id"] = pid
	} else if len(songs) > 0 {
		items := make([]rpcLibrarySong, 0, len(songs))
		for _, s := range songs {
			items = append(items, rpcLibrarySongFromStore(s))
		}
		params["songs"] = items
	} else if len(songIDs) > 0 {
		params["song_ids"] = songIDs
	}
	var res daemonDownloadStartResult
	if err := c.Call(ctx, "download.start", params, &res); err != nil {
		return daemonDownloadStartResult{}, err
	}
	return res, nil
}

// DownloadAction 通过 daemon RPC download.action 执行下载取消/重试/清除/删记录/删文件操作。
func (c *DaemonClient) DownloadAction(ctx context.Context, action string, taskID int, songID string) error {
	params := map[string]any{
		"action": strings.TrimSpace(action),
	}
	if taskID > 0 {
		params["task_id"] = taskID
	}
	if sid := strings.TrimSpace(songID); sid != "" {
		params["song_id"] = sid
	}
	return c.Call(ctx, "download.action", params, nil)
}

// ---- Sync RPC 数据结构与客户端方法 ----

type daemonSyncWork struct {
	TaskID  string `json:"task_id"`
	Action  string `json:"action"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type daemonSyncStatus struct {
	RequestedBackend     string          `json:"requested_backend"`
	ActualBackend        string          `json:"actual_backend,omitempty"`
	Configured           bool            `json:"configured"`
	Remote               string          `json:"remote,omitempty"`
	Branch               string          `json:"branch,omitempty"`
	Auth                 string          `json:"auth,omitempty"`
	AuthHint             string          `json:"auth_hint,omitempty"`
	Auto                 bool            `json:"auto"`
	SyncAccounts         bool            `json:"sync_accounts"`
	KeyCached            bool            `json:"key_cached"`
	KeyMatchesRepo       bool            `json:"key_matches_repo"`
	KeyVersion           int             `json:"key_version"`
	LastSyncAt           string          `json:"last_sync_at,omitempty"`
	LastResult           string          `json:"last_result,omitempty"`
	LastError            string          `json:"last_error,omitempty"`
	KeyIssue             string          `json:"key_issue,omitempty"`
	ConflictTx           string          `json:"conflict_tx,omitempty"`
	Conflicts            int             `json:"conflicts"`
	Warnings             []string        `json:"warnings"`
	Summary              string          `json:"summary"`
	LocalOnlyPlaylists   int             `json:"local_only_playlists"`
	LocalOnlyAnnotations int             `json:"local_only_annotations"`
	ArchiveDir           string          `json:"archive_dir,omitempty"`
	Busy                 bool            `json:"busy"`
	LatestWork           *daemonSyncWork `json:"latest_work,omitempty"`
}

func (s daemonSyncStatus) toCoreStatus() syncpkg.Status {
	var lastSync time.Time
	if raw := strings.TrimSpace(s.LastSyncAt); raw != "" {
		if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
			lastSync = t
		} else if t, err := time.Parse(time.RFC3339, raw); err == nil {
			lastSync = t
		}
	}
	return syncpkg.Status{
		RequestedBackend: syncpkg.Backend(s.RequestedBackend),
		ActualBackend:    syncpkg.Backend(s.ActualBackend),
		Configured:       s.Configured,
		Remote:           s.Remote,
		Branch:           s.Branch,
		Auth:             s.Auth,
		AuthHint:         s.AuthHint,
		Auto:             s.Auto,
		SyncAccounts:     s.SyncAccounts,
		KeyCached:        s.KeyCached,
		KeyMatchesRepo:   s.KeyMatchesRepo,
		KeyVersion:       s.KeyVersion,
		LastSyncAt:       lastSync,
		LastResult:       s.LastResult,
		LastError:        s.LastError,
		KeyIssue:         s.KeyIssue,
		ConflictTx:       s.ConflictTx,
		Conflicts:        s.Conflicts,
		Warnings:         append([]string(nil), s.Warnings...),
	}
}

type daemonSyncActionInput struct {
	Action     string `json:"action"`
	Remote     string `json:"remote,omitempty"`
	Branch     string `json:"branch,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	Token      string `json:"token,omitempty"`
	TxID       string `json:"txid,omitempty"`
	Entity     string `json:"entity,omitempty"`
	Choice     string `json:"choice,omitempty"`
	Auto       bool   `json:"auto"`
	Accounts   bool   `json:"accounts"`
}

type daemonSyncConflictEntity struct {
	syncpkg.ConflictEntity
	SupportsBoth bool   `json:"supports_both"`
	Description  string `json:"description"`
	Summary      string `json:"summary"`
}

type daemonSyncConflictsResult struct {
	HasConflicts bool                       `json:"has_conflicts"`
	TxID         string                     `json:"txid"`
	CreatedAt    int64                      `json:"created_at"`
	MergeHead    string                     `json:"merge_head"`
	Entities     []daemonSyncConflictEntity `json:"entities"`
	Choices      map[string]string          `json:"choices"`
}

func (r daemonSyncConflictsResult) toConflictIndex() (syncpkg.ConflictIndex, map[string]syncpkg.Choice) {
	entities := make([]syncpkg.ConflictEntity, 0, len(r.Entities))
	for _, e := range r.Entities {
		entities = append(entities, e.ConflictEntity)
	}
	choices := make(map[string]syncpkg.Choice, len(r.Choices))
	for k, v := range r.Choices {
		if strings.TrimSpace(v) != "" {
			choices[k] = syncpkg.Choice(v)
		}
	}
	return syncpkg.ConflictIndex{
		Version:   1,
		TxID:      r.TxID,
		CreatedAt: r.CreatedAt,
		MergeHead: r.MergeHead,
		Entities:  entities,
	}, choices
}

type daemonSyncArchive struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

type daemonSyncArchivesResult struct {
	Archives   []daemonSyncArchive `json:"archives"`
	ArchiveDir string              `json:"archive_dir"`
}

// SyncStatus 通过 daemon RPC sync.status 拉取同步状态与仅本机计数。
func (c *DaemonClient) SyncStatus(ctx context.Context) (daemonSyncStatus, error) {
	var res daemonSyncStatus
	if err := c.Call(ctx, "sync.status", nil, &res); err != nil {
		return daemonSyncStatus{}, err
	}
	return res, nil
}

// SyncAction 通过 daemon RPC sync.action 触发同步配置或执行同步动作。
func (c *DaemonClient) SyncAction(ctx context.Context, in daemonSyncActionInput) (daemonSyncWork, error) {
	var res daemonSyncWork
	if err := c.Call(ctx, "sync.action", in, &res); err != nil {
		return daemonSyncWork{}, err
	}
	return res, nil
}

// SyncConflicts 通过 daemon RPC sync.conflicts 拉取当前待处理冲突索引与已选方案。
func (c *DaemonClient) SyncConflicts(ctx context.Context) (daemonSyncConflictsResult, error) {
	var res daemonSyncConflictsResult
	if err := c.Call(ctx, "sync.conflicts", nil, &res); err != nil {
		return daemonSyncConflictsResult{}, err
	}
	return res, nil
}

// SyncConflictVersion 通过 daemon RPC sync.conflict_version 读取指定冲突实体的某侧原文。
func (c *DaemonClient) SyncConflictVersion(ctx context.Context, txid string, index int, side string) (string, error) {
	var res struct {
		Content string `json:"content"`
	}
	err := c.Call(ctx, "sync.conflict_version", map[string]any{
		"txid":  strings.TrimSpace(txid),
		"index": index,
		"side":  strings.TrimSpace(side),
	}, &res)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}

// SyncArchives 通过 daemon RPC sync.archives 列出同步删除归档文件与归档目录。
func (c *DaemonClient) SyncArchives(ctx context.Context) (daemonSyncArchivesResult, error) {
	var res daemonSyncArchivesResult
	if err := c.Call(ctx, "sync.archives", nil, &res); err != nil {
		return daemonSyncArchivesResult{}, err
	}
	return res, nil
}

// SyncArchiveText 通过 daemon RPC sync.archive_text 读取指定归档文件内容。
func (c *DaemonClient) SyncArchiveText(ctx context.Context, name string) (string, error) {
	var res struct {
		Content string `json:"content"`
	}
	err := c.Call(ctx, "sync.archive_text", map[string]any{
		"name": strings.TrimSpace(name),
	}, &res)
	if err != nil {
		return "", err
	}
	return res.Content, nil
}
