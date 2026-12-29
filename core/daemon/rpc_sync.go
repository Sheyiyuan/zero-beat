package daemon

import (
	"context"
	"errors"
	"os"
	"strings"

	"github.com/sheyiyuan/zero-beat/core/control"
	"github.com/sheyiyuan/zero-beat/core/session"
	coresync "github.com/sheyiyuan/zero-beat/core/sync"
)

type rpcSyncWork struct {
	TaskID  string `json:"task_id"`
	Action  string `json:"action"`
	State   string `json:"state"`
	Message string `json:"message,omitempty"`
}

type rpcSyncStatus struct {
	RequestedBackend     string       `json:"requested_backend"`
	ActualBackend        string       `json:"actual_backend,omitempty"`
	Configured           bool         `json:"configured"`
	Remote               string       `json:"remote,omitempty"`
	Branch               string       `json:"branch,omitempty"`
	Auth                 string       `json:"auth,omitempty"`
	AuthHint             string       `json:"auth_hint,omitempty"`
	Auto                 bool         `json:"auto"`
	SyncAccounts         bool         `json:"sync_accounts"`
	KeyCached            bool         `json:"key_cached"`
	KeyMatchesRepo       bool         `json:"key_matches_repo"`
	KeyVersion           int          `json:"key_version"`
	LastSyncAt           string       `json:"last_sync_at,omitempty"`
	LastResult           string       `json:"last_result,omitempty"`
	LastError            string       `json:"last_error,omitempty"`
	KeyIssue             string       `json:"key_issue,omitempty"`
	ConflictTx           string       `json:"conflict_tx,omitempty"`
	Conflicts            int          `json:"conflicts"`
	Warnings             []string     `json:"warnings"`
	Summary              string       `json:"summary"`
	LocalOnlyPlaylists   int          `json:"local_only_playlists"`
	LocalOnlyAnnotations int          `json:"local_only_annotations"`
	ArchiveDir           string       `json:"archive_dir,omitempty"`
	Busy                 bool         `json:"busy"`
	LatestWork           *rpcSyncWork `json:"latest_work,omitempty"`
}

type rpcSyncConflictEntity struct {
	coresync.ConflictEntity
	SupportsBoth bool   `json:"supports_both"`
	Description  string `json:"description"`
	Summary      string `json:"summary"`
}

type rpcSyncArchive struct {
	Name  string `json:"name"`
	Title string `json:"title"`
}

func (d *Daemon) handleSyncRPC(req control.Invocation) {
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
	case "sync.status":
		d.handleSyncStatus(ctx, req, features)
	case "sync.action":
		d.handleSyncAction(ctx, req, features)
	case "sync.conflicts":
		d.handleSyncConflicts(ctx, req, features)
	case "sync.conflict_version":
		d.handleSyncConflictVersion(ctx, req, features)
	case "sync.archives":
		d.handleSyncArchives(ctx, req, features)
	case "sync.archive_text":
		d.handleSyncArchiveText(ctx, req, features)
	default:
		req.Respond(nil, &control.RPCError{Code: -32601, Message: "未知方法"})
	}
}

func (d *Daemon) handleSyncStatus(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	// 先读取后台任务状态，再读取 sync.toml 与库计数：
	// 任务完成标志严格晚于配置落盘写入，这样在 busy=false 时返回的状态一定已包含最新落盘结果。
	var busy bool
	var latestWork *rpcSyncWork
	if works, werr := features.Work(ctx); werr == nil {
		for _, w := range works {
			if strings.HasPrefix(w.Action, "batch.") || strings.HasPrefix(w.Action, "folder.") {
				continue
			}
			if w.State == "running" {
				busy = true
			}
			copyW := rpcSyncWork{
				TaskID:  w.ID,
				Action:  w.Action,
				State:   w.State,
				Message: w.Message,
			}
			latestWork = &copyW
		}
	}
	st, err := features.SyncStatus(ctx)
	if err != nil {
		req.Respond(nil, control.Failed(err))
		return
	}
	var localPlaylists, localAnnotations int
	if svc := d.session.Service(); svc != nil {
		localPlaylists, localAnnotations = svc.LocalOnlyCounts()
	}
	warnings := st.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	out := rpcSyncStatus{
		RequestedBackend:     string(st.RequestedBackend),
		ActualBackend:        string(st.ActualBackend),
		Configured:           st.Configured,
		Remote:               st.Remote,
		Branch:               st.Branch,
		Auth:                 st.Auth,
		AuthHint:             st.AuthHint,
		Auto:                 st.Auto,
		SyncAccounts:         st.SyncAccounts,
		KeyCached:            st.KeyCached,
		KeyMatchesRepo:       st.KeyMatchesRepo,
		KeyVersion:           st.KeyVersion,
		LastSyncAt:           formatRPCTime(st.LastSyncAt),
		LastResult:           st.LastResult,
		LastError:            st.LastError,
		KeyIssue:             st.KeyIssue,
		ConflictTx:           st.ConflictTx,
		Conflicts:            st.Conflicts,
		Warnings:             warnings,
		Summary:              st.Summary(),
		LocalOnlyPlaylists:   localPlaylists,
		LocalOnlyAnnotations: localAnnotations,
		ArchiveDir:           features.SyncArchiveDir(),
		Busy:                 busy,
		LatestWork:           latestWork,
	}
	req.Respond(out, nil)
}

func (d *Daemon) handleSyncAction(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Action     string `json:"action"`
		Remote     string `json:"remote"`
		Branch     string `json:"branch"`
		Passphrase string `json:"passphrase"`
		Token      string `json:"token"`
		TxID       string `json:"txid"`
		Entity     string `json:"entity"`
		Choice     string `json:"choice"`
		Auto       bool   `json:"auto"`
		Accounts   bool   `json:"accounts"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	action := strings.ToLower(strings.TrimSpace(params.Action))
	switch action {
	case "configure", "init", "join", "probe", "test", "now", "sync",
		"auto", "accounts", "token", "passphrase", "rotate", "forget",
		"choice", "resolve", "discard", "mode":
	default:
		req.Respond(nil, control.InvalidParams("未知同步操作"))
		return
	}
	work, err := features.SyncAction(ctx, action, session.SyncInput{
		Remote:     params.Remote,
		Branch:     params.Branch,
		Passphrase: params.Passphrase,
		Token:      params.Token,
		TxID:       params.TxID,
		Entity:     params.Entity,
		Choice:     params.Choice,
		Auto:       params.Auto,
		Accounts:   params.Accounts,
	})
	if err != nil {
		if errors.Is(err, session.ErrUnsupported) {
			req.Respond(nil, control.InvalidParams("不支持的同步操作"))
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(rpcSyncWork{
		TaskID:  work.ID,
		Action:  work.Action,
		State:   work.State,
		Message: work.Message,
	}, nil)
}

func (d *Daemon) handleSyncConflicts(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	index, err := features.SyncConflicts(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			req.Respond(map[string]any{
				"has_conflicts": false,
				"txid":          "",
				"entities":      []rpcSyncConflictEntity{},
				"choices":       map[string]string{},
			}, nil)
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	choices := map[string]string{}
	if rawChoices, cerr := features.ConflictChoices(ctx, index.TxID); cerr == nil {
		for k, v := range rawChoices {
			choices[k] = string(v)
		}
	}
	entities := make([]rpcSyncConflictEntity, 0, len(index.Entities))
	for _, entity := range index.Entities {
		entities = append(entities, rpcSyncConflictEntity{
			ConflictEntity: entity,
			SupportsBoth:   entity.SupportsBoth(),
			Description:    coresync.DescribeEntity(entity),
			Summary:        coresync.SummarizeConflict(entity),
		})
	}
	req.Respond(map[string]any{
		"has_conflicts": len(entities) > 0,
		"txid":          index.TxID,
		"created_at":    index.CreatedAt,
		"merge_head":    index.MergeHead,
		"entities":      entities,
		"choices":       choices,
	}, nil)
}

func (d *Daemon) handleSyncConflictVersion(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		TxID  string `json:"txid"`
		Index *int   `json:"index"`
		Side  string `json:"side"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	txid := strings.TrimSpace(params.TxID)
	side := strings.ToLower(strings.TrimSpace(params.Side))
	if txid == "" || params.Index == nil || *params.Index < 0 {
		req.Respond(nil, control.InvalidParams("缺少 txid 或有效 index"))
		return
	}
	if side != "local" && side != "remote" && side != "base" {
		req.Respond(nil, control.InvalidParams("side 必须为 local、remote 或 base"))
		return
	}
	content, err := features.ConflictVersion(ctx, txid, *params.Index, side)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			req.Respond(nil, &control.RPCError{Code: -32004, Message: "冲突版本不存在"})
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"txid":    txid,
		"index":   *params.Index,
		"side":    side,
		"content": content,
	}, nil)
}

func (d *Daemon) handleSyncArchives(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct{}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	list, err := features.Archives(ctx)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			req.Respond(map[string]any{
				"archives":    []rpcSyncArchive{},
				"archive_dir": features.SyncArchiveDir(),
			}, nil)
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	items := make([]rpcSyncArchive, 0, len(list))
	for _, a := range list {
		items = append(items, rpcSyncArchive{Name: a.Name, Title: a.Title})
	}
	req.Respond(map[string]any{
		"archives":    items,
		"archive_dir": features.SyncArchiveDir(),
	}, nil)
}

func (d *Daemon) handleSyncArchiveText(ctx context.Context, req control.Invocation, features *session.Features) {
	var params struct {
		Name string `json:"name"`
	}
	if err := control.DecodeParams(req.Params, &params); err != nil {
		req.Respond(nil, err)
		return
	}
	name := strings.TrimSpace(params.Name)
	if name == "" {
		req.Respond(nil, control.InvalidParams("缺少归档名称 name"))
		return
	}
	text, err := features.ArchiveText(ctx, name)
	if err != nil {
		if errors.Is(err, session.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			req.Respond(nil, &control.RPCError{Code: -32004, Message: "归档文件不存在"})
			return
		}
		req.Respond(nil, control.Failed(err))
		return
	}
	req.Respond(map[string]any{
		"name":    name,
		"content": text,
	}, nil)
}
