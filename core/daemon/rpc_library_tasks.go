package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/source"
	"github.com/sheyiyuan/zero-beat/core/store"
)

const rpcLibraryTaskLimit = 100

type rpcLibraryTaskState struct {
	ID      string `json:"task_id"`
	Kind    string `json:"kind"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type rpcLibraryTask struct {
	view    rpcLibraryTaskState
	created time.Time
	cancel  context.CancelFunc
	batch   rpcLibraryBatchResult
	folder  rpcFolderResult
}

type rpcLibraryBatchFailure struct {
	SongID string `json:"song_id"`
	Error  string `json:"error"`
}

type rpcLibraryBatchResult struct {
	Succeeded []string                 `json:"succeeded"`
	Skipped   []string                 `json:"skipped"`
	Failed    []rpcLibraryBatchFailure `json:"failed"`
}

func newLibraryBatchResult() rpcLibraryBatchResult {
	return rpcLibraryBatchResult{
		Succeeded: []string{},
		Skipped:   []string{},
		Failed:    []rpcLibraryBatchFailure{},
	}
}

type rpcFolderResult struct {
	Playlist     rpcLibraryPlaylist `json:"playlist"`
	Subdirs      int                `json:"subdirs"`
	Scanned      int                `json:"scanned"`
	Added        int                `json:"added"`
	Reused       int                `json:"reused"`
	Missing      int                `json:"missing"`
	WarningCount int                `json:"warning_count"`
}

func (d *Daemon) handleLibraryTaskQuery(req control.Invocation, p rpcLibraryParams) {
	d.mu.Lock()
	defer d.mu.Unlock()

	if req.Method == "tasks.list" {
		tasks := make([]*rpcLibraryTask, 0, len(d.tasks))
		for _, task := range d.tasks {
			tasks = append(tasks, task)
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].created.Before(tasks[j].created) })
		items := make([]rpcLibraryTaskState, 0, len(tasks))
		for _, task := range tasks {
			items = append(items, task.view)
		}
		req.Respond(map[string]any{"tasks": items}, nil)
		return
	}

	id := p.TaskID
	if id == "" {
		id = p.ID
	}
	if id == "" {
		req.Respond(nil, control.InvalidParams("缺少 task_id"))
		return
	}
	task := d.tasks[id]
	if task == nil {
		req.Respond(nil, libraryRPCError(store.ErrNotFound))
		return
	}
	switch req.Method {
	case "tasks.batch_result":
		if !strings.HasPrefix(task.view.Kind, "batch.") {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return
		}
		req.Respond(map[string]any{"task": task.view, "result": task.batch}, nil)
	case "tasks.folder_result":
		if !strings.HasPrefix(task.view.Kind, "folder.") || task.view.State != "completed" {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return
		}
		req.Respond(task.folder, nil)
	case "tasks.cancel":
		running := task.view.State == "running"
		if running && task.cancel != nil {
			task.cancel()
		}
		req.Respond(map[string]any{"task_id": id, "cancellation_requested": running}, nil)
	}
}

func (d *Daemon) startLibraryTask(req control.Invocation, p rpcLibraryParams, svc *app.Service) {
	family := "batch."
	if req.Method == "library.folder.start" {
		family = "folder."
	}

	d.mu.Lock()
	var oldest *rpcLibraryTask
	for _, task := range d.tasks {
		if task.view.State == "running" {
			if strings.HasPrefix(task.view.Kind, family) {
				d.mu.Unlock()
				req.Respond(nil, control.Conflict("同类后台任务正在进行"))
				return
			}
			continue
		}
		if oldest == nil || task.created.Before(oldest.created) {
			oldest = task
		}
	}
	if len(d.tasks) >= rpcLibraryTaskLimit && oldest != nil {
		delete(d.tasks, oldest.view.ID)
	}

	ctx, cancel := context.WithCancel(d.ctx)
	id := rand.Text()
	task := &rpcLibraryTask{
		view:    rpcLibraryTaskState{ID: id, Kind: family + p.Action, State: "running"},
		created: time.Now(),
		cancel:  cancel,
		batch:   newLibraryBatchResult(),
	}
	d.tasks[id] = task
	view := task.view
	d.mu.Unlock()

	if d.events != nil {
		d.events.Append(control.EventTaskChanged, view)
	}
	req.Respond(view, nil)

	go func() {
		defer cancel()
		var batchRes rpcLibraryBatchResult
		var folderRes rpcFolderResult
		var changes []rpcLibraryChange
		var taskErr error

		if family == "folder." {
			folderRes, changes, taskErr = runLibraryFolderTask(ctx, p, svc)
		} else {
			batchRes, changes, taskErr = runLibraryBatchTask(ctx, p, svc)
		}

		d.mu.Lock()
		t := d.tasks[id]
		if t != nil && t.view.State == "running" {
			t.view.State = "completed"
			switch {
			case errors.Is(taskErr, context.Canceled):
				t.view.State = "cancelled"
			case taskErr != nil:
				t.view.State = "failed"
				if strings.HasPrefix(t.view.Kind, "folder.") {
					t.view.Message = "文件夹操作失败"
				} else {
					t.view.Message = "歌单批量操作失败"
				}
			}
			t.batch = batchRes
			t.folder = folderRes
			view = t.view
		}
		d.mu.Unlock()

		d.emitLibraryChanges(changes)
		if d.events != nil {
			d.events.Append("task.changed", view)
		}
	}()
}

func runLibraryFolderTask(ctx context.Context, p rpcLibraryParams, svc *app.Service) (rpcFolderResult, []rpcLibraryChange, error) {
	if err := ctx.Err(); err != nil {
		return rpcFolderResult{}, nil, err
	}
	st, id := svc.Store(), p.playlistID()
	var old rpcLibrarySnapshot
	var scan app.LibraryScan
	var err error
	if p.Action != "add" {
		old, err = readRPCLibrarySnapshot(st, id, true)
		if err != nil {
			return rpcFolderResult{}, nil, err
		}
	}
	switch p.Action {
	case "add":
		var playlist store.Playlist
		playlist, scan, err = svc.AddLocalFolderContext(ctx, p.Path)
		id = playlist.ID
	case "rescan":
		scan, err = svc.RescanLibraryContext(ctx, id)
	case "replace":
		scan, err = svc.SetLibraryRootContext(ctx, id, p.Path)
	}
	var changes []rpcLibraryChange
	if id != "" {
		current, snapErr := readRPCLibrarySnapshot(st, id, true)
		if snapErr == nil {
			changes = appendRPCLibraryChange(changes, old, current)
			scan.Playlist = current.playlist
		} else if err == nil {
			err = snapErr
		}
	}
	folder := rpcFolderResult{
		Playlist:     libraryPlaylist(scan.Playlist),
		Subdirs:      scan.Subdirs,
		Scanned:      scan.Scanned,
		Added:        scan.Added,
		Reused:       scan.Reused,
		Missing:      scan.Missing,
		WarningCount: len(scan.Warnings),
	}
	return folder, changes, err
}

func runLibraryBatchTask(ctx context.Context, p rpcLibraryParams, svc *app.Service) (rpcLibraryBatchResult, []rpcLibraryChange, error) {
	batch := newLibraryBatchResult()
	songs, err := resolveLibrarySelection(ctx, svc, p.rpcLibrarySelection)
	if err != nil {
		return batch, nil, err
	}
	st := svc.Store()
	var before []rpcLibrarySnapshot
	var target store.Playlist
	if !strings.HasPrefix(p.Target, "cloud:") {
		snap, snapErr := readRPCLibrarySnapshot(st, p.Target, true)
		if snapErr != nil {
			return batch, nil, snapErr
		}
		target = snap.playlist
		before = append(before, snap)
	}
	cloudSource, remoteID, isCloudTarget := batchCloudTarget(p.Target, target)
	isCloudAdd := isCloudTarget && p.Action == "add"
	isCloudRemove := isCloudTarget && p.Action == "remove" && (strings.HasPrefix(p.Target, "cloud:") || p.SyncCloud)
	if strings.HasPrefix(p.Target, "cloud:") {
		if !isCloudAdd && !isCloudRemove {
			return batch, nil, errors.New("云端歌单标识无效或不支持该批量操作")
		}
		playlists, listErr := st.ListPlaylists()
		if listErr != nil {
			return batch, nil, listErr
		}
		for _, playlist := range playlists {
			if playlist.Kind == "remote" && !playlist.Frozen && playlist.Source == string(cloudSource) && playlist.RemoteID == remoteID {
				snap, snapErr := readRPCLibrarySnapshot(st, playlist.ID, true)
				if snapErr != nil {
					return batch, nil, snapErr
				}
				before = append(before, snap)
			}
		}
	}
	var taskErr error
	for index, song := range songs {
		if taskErr = ctx.Err(); taskErr != nil {
			for _, pending := range songs[index:] {
				batch.Failed = append(batch.Failed, rpcLibraryBatchFailure{SongID: pending.ID, Error: "未处理"})
			}
			break
		}
		var opErr error
		switch {
		case isCloudAdd:
			opErr = batchRemoteWrite(ctx, svc, cloudSource, remoteID, song)
			if opErr == nil {
				for _, saved := range before {
					if !saved.playlist.Frozen {
						_ = svc.AddSongToPlaylist(saved.playlist.ID, song)
					}
				}
			}
		case isCloudRemove:
			opErr = svc.RemoveFromCloudPlaylist(ctx, cloudSource, remoteID, song)
		case p.Action == "add":
			opErr = svc.AddSongToPlaylist(target.ID, song)
		default:
			opErr = svc.RemoveSongFromPlaylist(target.ID, song.ID)
		}
		if opErr != nil {
			batch.Failed = append(batch.Failed, rpcLibraryBatchFailure{SongID: song.ID, Error: "曲目操作失败"})
			if errors.Is(opErr, context.Canceled) {
				taskErr = opErr
			}
		} else {
			batch.Succeeded = append(batch.Succeeded, song.ID)
		}
	}
	var changes []rpcLibraryChange
	if (isCloudAdd || isCloudRemove) && len(batch.Succeeded) > 0 {
		if target.ID == "" {
			target.ID = p.Target
		}
		target.Count = len(batch.Succeeded)
		actionName := "cloud_tracks_added"
		if isCloudRemove {
			actionName = "cloud_tracks_removed"
		}
		changes = append(changes, rpcLibraryChange{actionName, target})
	}
	for _, snapshot := range before {
		current, snapErr := readRPCLibrarySnapshot(st, snapshot.playlist.ID, true)
		if snapErr == nil {
			changes = appendRPCLibraryChange(changes, snapshot, current)
		}
	}
	return batch, changes, taskErr
}

func batchCloudTarget(target string, p store.Playlist) (source.ID, string, bool) {
	if raw, cloud := strings.CutPrefix(target, "cloud:"); cloud {
		src, remoteID, ok := strings.Cut(raw, ":")
		return source.ID(src), remoteID, ok && src != "" && remoteID != ""
	}
	return source.ID(p.Source), p.RemoteID, p.Kind == "remote" && p.RemoteID != ""
}

func batchRemoteWrite(ctx context.Context, svc *app.Service, src source.ID, remoteID string, song store.Song) error {
	if source.ID(song.Source) != src || svc.Sources().IsNonWritableRemoteID(src, remoteID) || !svc.Sources().CanWriteTrack(app.RefFromSong(song)) {
		return fmt.Errorf("只能向可写云端歌单添加同源歌曲")
	}
	return svc.AddToCloudPlaylist(ctx, song, remoteID)
}
