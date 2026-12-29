package daemon

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/downloader"
	"github.com/sheyiyuan/zero-beat/core/session"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

type rpcDownloadRecord struct {
	SongID     string          `json:"song_id"`
	Path       string          `json:"path"`
	Size       int64           `json:"size"`
	Codec      string          `json:"codec,omitempty"`
	DurationMS int64           `json:"duration_ms,omitempty"`
	CreatedAt  string          `json:"created_at,omitempty"`
	Missing    bool            `json:"missing"`
	Song       *rpcControlSong `json:"song,omitempty"`
}

type rpcDownloadTask struct {
	ID       int             `json:"id"`
	SongID   string          `json:"song_id"`
	Title    string          `json:"title"`
	Song     *rpcControlSong `json:"song,omitempty"`
	State    string          `json:"state"`
	Done     int64           `json:"done"`
	Total    int64           `json:"total"`
	Progress float64         `json:"progress"`
	Path     string          `json:"path,omitempty"`
	Error    string          `json:"error,omitempty"`
	Quality  string          `json:"quality"`
	Force    bool            `json:"force,omitempty"`
}

func (d *Daemon) handleDownloadRPC(req control.Invocation) {
	ctx := req.Context
	if ctx == nil {
		ctx = d.ctx
	}
	if err := ctx.Err(); err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	features := d.session.Features()
	if features == nil {
		req.Respond(nil, control.Failed(session.ErrClosed))
		return
	}

	switch req.Method {
	case "download.list":
		d.handleDownloadList(ctx, req, features)
	case "download.tasks":
		d.handleDownloadTasks(ctx, req, features)
	case "download.start":
		d.handleDownloadStart(ctx, req, features)
	case "download.action":
		d.handleDownloadAction(ctx, req, features)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleDownloadList(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	entries, err := features.Downloads(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	items := make([]rpcDownloadRecord, 0, len(entries))
	downloadedIDs := make([]string, 0, len(entries))
	for _, entry := range entries {
		missing := true
		if info, serr := os.Stat(entry.Download.Path); serr == nil && !info.IsDir() && info.Size() > 0 {
			missing = false
			downloadedIDs = append(downloadedIDs, entry.Download.SongID)
		}
		var songPtr *rpcControlSong
		if entry.Song.ID != "" {
			songPtr = rpcSongInfo(store.NormalizeSong(entry.Song))
		}
		items = append(items, rpcDownloadRecord{
			SongID:     entry.Download.SongID,
			Path:       entry.Download.Path,
			Size:       entry.Download.Size,
			Codec:      entry.Download.Codec,
			DurationMS: entry.Download.DurationMS,
			CreatedAt:  formatRPCTime(entry.Download.CreatedAt),
			Missing:    missing,
			Song:       songPtr,
		})
	}
	req.Respond(map[string]any{
		"items":               items,
		"total":               len(items),
		"downloaded_song_ids": downloadedIDs,
	}, nil)
}

func (d *Daemon) handleDownloadTasks(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	tasks, err := features.DownloadTasks(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	out := make([]rpcDownloadTask, 0, len(tasks))
	for _, t := range tasks {
		progress := 0.0
		if t.Total > 0 {
			progress = float64(t.Done) / float64(t.Total)
			if progress > 1 {
				progress = 1
			}
			if progress < 0 {
				progress = 0
			}
		} else if t.State == downloader.Complete {
			progress = 1
		}
		errMsg := ""
		if t.Err != nil {
			errMsg = t.Err.Error()
		}
		song := store.NormalizeSong(t.Song)
		out = append(out, rpcDownloadTask{
			ID:       t.ID,
			SongID:   song.ID,
			Title:    t.Title,
			Song:     rpcSongInfo(song),
			State:    downloadTaskStateName(t.State),
			Done:     t.Done,
			Total:    t.Total,
			Progress: progress,
			Path:     t.Path,
			Error:    errMsg,
			Quality:  qualityName(source.ParseQuality(t.Job.Quality)),
			Force:    t.Job.Force,
		})
	}
	req.Respond(map[string]any{
		"tasks": out,
		"total": len(out),
	}, nil)
}

func (d *Daemon) handleDownloadStart(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		rpcLibrarySelection
		Quality string `json:"quality"`
		Force   bool   `json:"force"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	explicit := len(params.Songs) + len(params.SongIDs) + len(params.TrackRefs)
	if (strings.TrimSpace(params.PlaylistID) != "") == (explicit != 0) {
		req.Respond(nil, control.InvalidParams("请指定 playlist_id 或一组曲目（songs/song_ids/track_refs）"))
		return
	}
	var qualityPtr *source.Quality
	if rawQ := strings.ToLower(strings.TrimSpace(params.Quality)); rawQ != "" {
		var q source.Quality
		switch rawQ {
		case "auto":
			q = source.QualityAuto
		case "high":
			q = source.QualityHigh
		case "lossless":
			q = source.QualityLossless
		default:
			req.Respond(nil, control.InvalidParams("quality 必须为 auto、high 或 lossless"))
			return
		}
		qualityPtr = &q
	}
	var sel session.Selection
	if pid := strings.TrimSpace(params.PlaylistID); pid != "" {
		sel = session.Selection{PlaylistID: pid}
	} else {
		svc := d.session.Service()
		if svc == nil || svc.Store() == nil {
			req.Respond(nil, control.Failed(errors.New("没有可用的曲库存储")))
			return
		}
		songs, err := resolveLibrarySelection(ctx, svc, params.rpcLibrarySelection)
		if err != nil {
			req.Respond(nil, libraryRPCError(err))
			return
		}
		sel = session.Selection{Songs: songs}
	}
	res, err := features.DownloadSelectionWithQuality(ctx, sel, qualityPtr, params.Force)
	if err != nil {
		req.Respond(nil, libraryRPCError(err))
		return
	}
	failed := make([]rpcLibraryBatchFailure, 0, len(res.Failed))
	for _, f := range res.Failed {
		failed = append(failed, rpcLibraryBatchFailure{SongID: f.SongID, Error: f.Error})
	}
	req.Respond(rpcLibraryBatchResult{
		Succeeded: res.Succeeded,
		Skipped:   res.Skipped,
		Failed:    failed,
	}, nil)
}

func (d *Daemon) handleDownloadAction(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Action string `json:"action"`
		TaskID int    `json:"task_id"`
		SongID string `json:"song_id"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	action := strings.TrimSpace(params.Action)
	songID := strings.TrimSpace(params.SongID)
	switch action {
	case "cancel", "retry":
		if params.TaskID <= 0 && songID == "" {
			req.Respond(nil, control.InvalidParams("缺少 task_id 或 song_id"))
			return
		}
	case "remove_task":
		if params.TaskID <= 0 && songID == "" {
			req.Respond(nil, control.InvalidParams("缺少 task_id 或 song_id"))
			return
		}
	case "remove_record", "delete_file":
		if songID == "" {
			req.Respond(nil, control.InvalidParams("缺少 song_id"))
			return
		}
	case "cancel_all", "retry_all", "clear_finished":
	default:
		req.Respond(nil, control.InvalidParams("未知下载操作"))
		return
	}
	if err := features.DownloadAction(ctx, action, params.TaskID, songID); err != nil {
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, store.ErrNotFound) {
			req.Respond(nil, &control.RPCError{Code: -32004, Message: "下载任务或记录不存在"})
			return
		}
		if errors.Is(err, session.ErrUnsupported) {
			req.Respond(nil, control.InvalidParams("不支持的下载操作"))
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"action": action,
		"ok":     true,
	}, nil)
}

func downloadTaskStateName(state downloader.State) string {
	switch state {
	case downloader.Queued:
		return "queued"
	case downloader.Running:
		return "running"
	case downloader.Failed:
		return "failed"
	case downloader.Complete:
		return "complete"
	default:
		return "unknown"
	}
}
