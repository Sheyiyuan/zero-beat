package tui

import (
	"context"
	"crypto/rand"
	"errors"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sheyiyuan/zero-beat/core/app"
	"github.com/sheyiyuan/zero-beat/core/store"
	"github.com/sheyiyuan/zero-beat/tui/internal/control"
)

const rpcLibraryTaskLimit = 100

// UseContext sets the runtime lifetime before the TUI starts.
func (m *Model) UseContext(ctx context.Context) { m.ctx = ctx }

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
	return rpcLibraryBatchResult{[]string{}, []string{}, []rpcLibraryBatchFailure{}}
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

type rpcLibraryTaskMsg struct {
	id      string
	err     error
	batch   rpcLibraryBatchResult
	folder  rpcFolderResult
	changes []rpcLibraryChange
}

func (m *Model) handleLibraryTaskQuery(req control.Invocation, p rpcLibraryParams) tea.Cmd {
	if req.Method == "tasks.list" {
		tasks := make([]*rpcLibraryTask, 0, len(m.rpcTasks))
		for _, task := range m.rpcTasks {
			tasks = append(tasks, task)
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].created.Before(tasks[j].created) })
		items := make([]rpcLibraryTaskState, 0, len(tasks))
		for _, task := range tasks {
			items = append(items, task.view)
		}
		req.Respond(map[string]any{"tasks": items}, nil)
		return nil
	}
	id := p.TaskID
	if id == "" {
		id = p.ID
	}
	if id == "" {
		req.Respond(nil, control.InvalidParams("缺少 task_id"))
		return nil
	}
	task := m.rpcTasks[id]
	if task == nil {
		req.Respond(nil, libraryRPCError(store.ErrNotFound))
		return nil
	}
	switch req.Method {
	case "tasks.batch_result":
		if !strings.HasPrefix(task.view.Kind, "batch.") {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return nil
		}
		req.Respond(map[string]any{"task": task.view, "result": task.batch}, nil)
	case "tasks.folder_result":
		if !strings.HasPrefix(task.view.Kind, "folder.") || task.view.State != "completed" {
			req.Respond(nil, libraryRPCError(store.ErrNotFound))
			return nil
		}
		req.Respond(task.folder, nil)
	case "tasks.cancel":
		running := task.view.State == "running"
		if running {
			task.cancel()
		}
		req.Respond(map[string]any{"task_id": id, "cancellation_requested": running}, nil)
	}
	return nil
}

func (m *Model) startLibraryTask(req control.Invocation, p rpcLibraryParams, svc *app.Service) tea.Cmd {
	family := "batch."
	if req.Method == "library.folder.start" {
		family = "folder."
	}
	var oldest *rpcLibraryTask
	for _, task := range m.rpcTasks {
		if task.view.State == "running" {
			if strings.HasPrefix(task.view.Kind, family) {
				req.Respond(nil, control.Conflict("同类后台任务正在进行"))
				return nil
			}
			continue
		}
		if oldest == nil || task.created.Before(oldest.created) {
			oldest = task
		}
	}
	if len(m.rpcTasks) >= rpcLibraryTaskLimit && oldest != nil {
		delete(m.rpcTasks, oldest.view.ID)
	}
	taskParent := m.ctx
	if taskParent == nil {
		taskParent = context.Background()
	}
	ctx, cancel := context.WithCancel(taskParent)
	id := rand.Text()
	task := &rpcLibraryTask{
		view:    rpcLibraryTaskState{ID: id, Kind: family + p.Action, State: "running"},
		created: time.Now(), cancel: cancel, batch: newLibraryBatchResult(),
	}
	if m.rpcTasks == nil {
		m.rpcTasks = make(map[string]*rpcLibraryTask)
	}
	m.rpcTasks[id] = task
	m.PlaybackEvents().Append("task_changed", task.view)
	req.Respond(task.view, nil)
	return func() tea.Msg {
		defer cancel()
		if family == "folder." {
			return runLibraryFolderTask(ctx, id, p, svc)
		}
		return runLibraryBatchTask(ctx, id, p, svc)
	}
}

func (m *Model) finishLibraryTask(msg rpcLibraryTaskMsg) tea.Cmd {
	task := m.rpcTasks[msg.id]
	if task == nil || task.view.State != "running" {
		return nil
	}
	task.view.State = "completed"
	switch {
	case errors.Is(msg.err, context.Canceled):
		task.view.State = "cancelled"
	case msg.err != nil:
		task.view.State = "failed"
		if strings.HasPrefix(task.view.Kind, "folder.") {
			task.view.Message = "文件夹操作失败"
		} else {
			task.view.Message = "歌单批量操作失败"
		}
	}
	task.batch, task.folder = msg.batch, msg.folder
	refresh := m.applyRPCLibraryChanges(msg.changes)
	m.PlaybackEvents().Append("task_changed", task.view)
	return refresh
}

func runLibraryFolderTask(ctx context.Context, taskID string, p rpcLibraryParams, svc *app.Service) rpcLibraryTaskMsg {
	msg := rpcLibraryTaskMsg{id: taskID}
	if msg.err = ctx.Err(); msg.err != nil {
		return msg
	}
	st, id := svc.Store(), p.playlistID()
	var old rpcLibrarySnapshot
	var scan app.LibraryScan
	if p.Action != "add" {
		old, msg.err = readRPCLibrarySnapshot(st, id, true)
		if msg.err != nil {
			return msg
		}
	}
	switch p.Action {
	case "add":
		var playlist store.Playlist
		playlist, scan, msg.err = svc.AddLocalFolderContext(ctx, p.Path)
		id = playlist.ID
	case "rescan":
		scan, msg.err = svc.RescanLibraryContext(ctx, id)
	case "replace":
		scan, msg.err = svc.SetLibraryRootContext(ctx, id, p.Path)
	}
	if id != "" {
		current, err := readRPCLibrarySnapshot(st, id, true)
		if err == nil {
			msg.changes = appendRPCLibraryChange(msg.changes, old, current)
			scan.Playlist = current.playlist
		} else if msg.err == nil {
			msg.err = err
		}
	}
	msg.folder = rpcFolderResult{Playlist: libraryPlaylist(scan.Playlist), Subdirs: scan.Subdirs, Scanned: scan.Scanned,
		Added: scan.Added, Reused: scan.Reused, Missing: scan.Missing, WarningCount: len(scan.Warnings)}
	return msg
}

func runLibraryBatchTask(ctx context.Context, taskID string, p rpcLibraryParams, svc *app.Service) rpcLibraryTaskMsg {
	msg := rpcLibraryTaskMsg{id: taskID, batch: newLibraryBatchResult()}
	songs, err := resolveLibrarySelection(ctx, svc, p.rpcLibrarySelection)
	if err != nil {
		msg.err = err
		return msg
	}
	st := svc.Store()
	var before []rpcLibrarySnapshot
	var target store.Playlist
	if !strings.HasPrefix(p.Target, "cloud:") {
		snap, err := readRPCLibrarySnapshot(st, p.Target, true)
		if err != nil {
			msg.err = err
			return msg
		}
		target = snap.playlist
		before = append(before, snap)
	}
	cloudSource, remoteID, cloud := batchCloudTarget(p.Target, target)
	cloud = cloud && p.Action == "add"
	if strings.HasPrefix(p.Target, "cloud:") {
		if !cloud {
			msg.err = errors.New("云端歌单仅支持添加同源歌曲")
			return msg
		}
		playlists, err := st.ListPlaylists()
		if err != nil {
			msg.err = err
			return msg
		}
		for _, playlist := range playlists {
			if playlist.Kind == "remote" && !playlist.Frozen && playlist.Source == string(cloudSource) && playlist.RemoteID == remoteID {
				snap, err := readRPCLibrarySnapshot(st, playlist.ID, true)
				if err != nil {
					msg.err = err
					return msg
				}
				before = append(before, snap)
			}
		}
	}
	for index, song := range songs {
		if msg.err = ctx.Err(); msg.err != nil {
			for _, pending := range songs[index:] {
				msg.batch.Failed = append(msg.batch.Failed, rpcLibraryBatchFailure{SongID: pending.ID, Error: "未处理"})
			}
			break
		}
		var err error
		switch {
		case cloud:
			err = batchRemoteWrite(ctx, svc, cloudSource, remoteID, song)
			if err == nil {
				for _, saved := range before {
					if !saved.playlist.Frozen {
						_ = svc.AddSongToPlaylist(saved.playlist.ID, song)
					}
				}
			}
		case p.Action == "add":
			err = svc.AddSongToPlaylist(target.ID, song)
		default:
			err = svc.RemoveSongFromPlaylist(target.ID, song.ID)
		}
		if err != nil {
			msg.batch.Failed = append(msg.batch.Failed, rpcLibraryBatchFailure{SongID: song.ID, Error: "曲目操作失败"})
			if errors.Is(err, context.Canceled) {
				msg.err = err
			}
		} else {
			msg.batch.Succeeded = append(msg.batch.Succeeded, song.ID)
		}
	}
	if cloud && len(msg.batch.Succeeded) > 0 {
		if target.ID == "" {
			target.ID = p.Target
		}
		target.Count = len(msg.batch.Succeeded)
		msg.changes = append(msg.changes, rpcLibraryChange{"cloud_tracks_added", target})
	}
	for _, snapshot := range before {
		current, err := readRPCLibrarySnapshot(st, snapshot.playlist.ID, true)
		if err == nil {
			msg.changes = appendRPCLibraryChange(msg.changes, snapshot, current)
		}
	}
	return msg
}
