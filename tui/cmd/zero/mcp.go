package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sheyiyuan/zero-beat/core/config"
	"github.com/sheyiyuan/zero-beat/core/control"
)

func runMCP(args []string) error {
	const usage = "用法: zero mcp"
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(os.Stderr, usage)
		return nil
	}
	if len(args) != 0 {
		return errors.New(usage)
	}
	dir, err := config.DataDirPath()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	err = newMCPServer(newDaemonMCPRPC(dir, control.EnsureOptions{})).Run(ctx, &mcp.StdioTransport{})
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func newDaemonMCPRPC(dir string, ensureOpts control.EnsureOptions) mcpRPC {
	return func(ctx context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		var result json.RawMessage
		err := callCoreRPC(ctx, dir, method, params, func(reply json.RawMessage) error {
			var response struct {
				Result json.RawMessage `json:"result"`
			}
			err := json.Unmarshal(reply, &response)
			result = response.Result
			return err
		}, ensureOpts)
		switch {
		case errors.Is(err, control.ErrNotRunning) && method == control.MethodCoreShutdown:
			return nil, errors.New("Zero Core Daemon 当前未运行")
		case errors.Is(err, control.ErrNotRunning):
			return nil, errors.New("无法连接 Zero Core Daemon，请确认 zero daemon 可正常启动")
		case errors.Is(err, control.ErrUnsupported):
			return nil, errors.New("Zero MCP 需要本机 Core Daemon 的 Unix socket")
		case err != nil:
			return nil, err
		default:
			return result, nil
		}
	}
}

type mcpRPC func(context.Context, string, json.RawMessage) (json.RawMessage, error)

func newMCPServer(call mcpRPC) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "zero", Version: version}, &mcp.ServerOptions{
		Instructions: "读取并操作常驻后台的 Zero Core Daemon（zero daemon，未运行时会按需自动拉起，无需预先打开 TUI）。可用 zero_core_info 查看核心状态、zero_auth_reload 热重载登录态、zero_history_recent / zero_history_events / zero_history_stats 查询最近播放、原始操作流水与听歌统计、zero_search_local / zero_search_semantic / zero_search_query / zero_source_open_link 查找曲目、播客、合集或浏览页面、zero_library_* 管理歌单、批量加歌/播歌、远端歌单导入、歌名别名与歌词/语义标签。发现栏目、排行榜、热门分区、播客电台与 B 站分 P/合集/稍后再看从 zero_browse_roots 或 zero_source_open_link / zero_browse_profiles 找到入口，用 zero_browse_page 打开下级页面或曲目列表，可导入页面可用 zero_library_import_browse 加入曲库，私人漫游可用 zero_player_fm 开启，红心喜欢与不喜欢跳过可用 zero_player_like / zero_player_fm_trash 反馈。将搜索、推荐、语义检索或节目返回的 song_id 或 track_ref 交给播放工具。评论是平台用户内容。",
	})
	type empty struct{}

	// Core 生命周期与账号会话
	addMCPTool[empty](server, call, control.MethodCoreInfo, "查看运行中的 Zero Core Daemon 版本、PID、数据目录、socket 与能力信息。", true)
	addMCPTool[empty](server, call, control.MethodCoreShutdown, "优雅关闭正在运行的 Zero Core Daemon。", false)
	addMCPTool[empty](server, call, control.MethodAuthReload, "从本地数据库热重载各音源账号会话（含登录、更新与登出清理），无需重启 Zero Core Daemon。", false)

	// 播放状态、队列与事件（只读）
	addMCPTool[empty](server, call, "player.state", "查看当前曲目、播放进度、队列摘要和事件游标。", true)
	addMCPTool[mcpQueueInput](server, call, "player.queue", "分页查看队列、当前索引和队列版本；传 from_current=true 可直接从当前播放曲目开始查看后续排歌。", true)
	addMCPTool[mcpEventInput](server, call, "events.read", "按游标补读播放、队列和歌单事件。", true)

	// 播放历史与听歌统计（只读）
	addMCPTool[mcpHistoryRecentInput](server, call, "history.recent", "分页查看最近播放记录（默认按曲目去重并附带历史总播次），含完整曲目信息、播放时长、结束原因、重播/暂停次数与是否切过单曲循环等行为信号。", true)
	addMCPTool[mcpHistoryEventsInput](server, call, "history.events", "分页查询原始播放与操作行为流水，支持按 song_id、play_id、event_type 与时间范围（since_ms/until_ms）过滤。", true)
	addMCPTool[mcpHistoryStatsInput](server, call, "history.stats", "聚合指定时间范围内的听歌时长、完播/切歌/中断/重播/单曲循环切换次数、热门歌曲、热门歌手与音源/事件分布。", true)

	// 内容、电台与浏览（只读）
	addMCPTool[mcpCommentsInput](server, call, "content.comments", "分页查看当前曲目或指定曲目（含电台节目）的评论，传入根评论 ID 可查看楼中楼回复。", true)
	addMCPTool[mcpRelatedInput](server, call, "content.related", "查看当前或指定曲目的相关推荐，结果含可播放的曲目引用。", true)
	addMCPTool[mcpBrowseRootsInput](server, call, "browse.roots", "列出已注册音源的发现与浏览入口（如网易云每日推荐、雷达、排行榜、私人漫游 FM、播客电台，以及 B 站音乐榜与热门分区）。", true)
	addMCPTool[mcpBrowsePageInput](server, call, "browse.page", "分页查看发现栏目、榜单、歌单、电台、节目列表或作者主页。条目可继续进入下级页面、交给播放工具，或在 importable 为 true 时通过 zero_library_import_browse 加入曲库。", true)
	addMCPTool[mcpBrowseParseInput](server, call, "browse.parse", "解析支持的主页或电台链接为浏览引用。", true)
	addMCPTool[mcpProfilesInput](server, call, "browse.profiles", "查看当前或指定曲目的歌手、主播等关联主页。", true)

	// 播放控制与队列管理
	addMCPTool[mcpPlayInput](server, call, "player.play", "播放曲目、推荐条目、电台节目或指定队列项。", false)
	addMCPTool[mcpPlayerFMInput](server, call, "player.fm", "开启个性化私人漫游 FM 播放（播完自动续播下一批推荐曲目）。", false)
	addMCPTool[mcpPlayerLikeInput](server, call, "player.like", "将当前或指定曲目标记为红心喜欢（默认 like=true）或取消喜欢（like=false）。", false)
	addMCPTool[mcpPlayerFMTrashInput](server, call, "player.fm_trash", "在私人 FM 中将当前或指定曲目移入垃圾桶（不喜欢），默认同时移除并跳过当前曲目（skip=true）。", false)
	addMCPTool[mcpQueueInsertInput](server, call, "player.enqueue", "将单首或批量曲目/节目（支持 items 数组按正序）追加到播放队列末尾。", false)
	addMCPTool[mcpQueueInsertInput](server, call, "player.insert_next", "将单首或批量曲目/节目（支持 items 数组按传入正序）排在当前曲目之后。注意：shuffle 随机模式采用预洗牌队列，排在当前曲目后的多首曲目会严格按顺序连播，无需为保序切换播放模式。", false)
	addMCPTool[empty](server, call, "player.pause", "暂停当前播放。", false)
	addMCPTool[empty](server, call, "player.resume", "继续当前播放。", false)
	addMCPTool[empty](server, call, "player.toggle", "切换播放或暂停状态。", false)
	addMCPTool[empty](server, call, "player.stop", "停止当前播放。", false)
	addMCPTool[empty](server, call, "player.next", "按当前播放模式切换下一首。", false)
	addMCPTool[empty](server, call, "player.prev", "按当前播放模式切换上一首。", false)
	addMCPSeekTool(server, call)
	addMCPVolumeTool(server, call)
	addMCPTool[mcpSpeedInput](server, call, control.MethodPlayerSpeed, "设置播放倍速（speed，范围 0.5 到 2.0，默认 1.0）。", false)
	addMCPTool[mcpModeInput](server, call, "player.mode", "切换播放模式：list_loop、loop_one、shuffle 或 ordered。注意：退出 shuffle 模式会恢复洗牌前的原队列顺序，切勿为保序而把 shuffle 切走。", false)
	addMCPTool[mcpQueueRemoveInput](server, call, "player.queue_remove", "按索引与队列版本从播放队列中移除指定曲目。", false)
	addMCPTool[mcpQueueMoveInput](server, call, "player.queue_move", "按索引、偏移量与队列版本移动队列中的曲目位置。", false)
	addMCPTool[empty](server, call, "player.queue_clear", "清空当前曲目之后的待播队列。", false)

	// 播放设置
	addMCPTool[empty](server, call, "settings.get", "查看当前播放设置，包括音量、倍速、静音、音质、响度均衡、本地优先、桌面通知与提示音、桌宠气泡/音乐卡片开关、补偿与定时关闭。", true)
	addMCPTool[mcpSettingsSetInput](server, call, "settings.set", "修改播放设置（speed/muted/auto_gain/local_first/desktop_notifications/notify_sound/notify_pet_bubble/notify_music_card/quality/comp_db/song_comp_db/sleep_minutes）。", false)

	// 搜索、链接解析与曲库管理
	addMCPTool[mcpSearchLocalInput](server, call, "search.local", "在本地曲库或指定歌单内按关键词分页搜索曲目；浏览挑歌时推荐传 compact=true 精简输出。", true)
	addMCPTool[mcpSearchQueryInput](server, call, "search.query", "在线搜索音源曲目、播客电台或声音节目（通过 kind 指定 track / radio / program），返回可播放的 track_ref 或可浏览的 browse_ref。", true)
	addMCPTool[mcpSearchSemanticInput](server, call, "search.semantic", "在本地曲库中按元数据、结构化标签、摘要与缓存歌词执行语义检索，返回含 song_id、track_ref 与歌词片段的命中条目。", true)
	addMCPTool[mcpOpenLinkInput](server, call, "source.open_link", "解析音源链接或曲目 ID，返回对应的 track_ref（单曲）或 browse_ref（合集、收藏夹、稍后再看、主页或电台等浏览页面）。", true)
	addMCPTool[empty](server, call, "library.playlists", "列出本地曲库中的所有歌单。", true)
	addMCPTool[mcpLibrarySongsInput](server, call, "library.songs", "分页查看指定歌单曲目，或传 sample=true 从指定歌单/全库（省略 playlist_id）随机抽样曲目；推荐传 compact=true 仅返回 id/title/artist/duration_ms 以防大列表撑爆上下文。", true)
	addMCPTool[mcpLibraryAliasGetInput](server, call, "library.alias.get", "获取指定或当前播放曲目的自定义歌名别名（custom_title）、原始标题与有效展示标题。", true)
	addMCPTool[mcpLibraryAliasSetInput](server, call, "library.alias.set", "为指定曲目设置自定义歌名别名（如清理冗长 B 站视频标题），传空字符串清除别名并恢复原标题。", false)
	addMCPTool[mcpLibraryLyricsGetInput](server, call, "library.lyrics.get", "获取指定或当前播放曲目的本机缓存歌词，未命中时默认触发 Read-Through 拉取并缓存。仅做歌词阅读/分析时推荐传 format=\"plain\" 节省上下文。", true)
	addMCPTool[mcpLibraryTagsGetInput](server, call, "library.tags.get", "获取指定或当前播放曲目的结构化语义标签、摘要、纯音乐标记与能量等级。", true)
	addMCPTool[mcpLibraryTagsSetInput](server, call, "library.tags.set", "为单首或批量曲目写入/更新结构化语义标签、摘要、纯音乐标记与能量等级。", false)
	addMCPTool[mcpLibraryTagsUntaggedInput](server, call, "library.tags.untagged", "分页列出曲库或指定歌单中尚未打标的曲目列表。", true)
	addMCPTool[mcpLibraryTagsListInput](server, call, "library.tags.list", "聚合曲库或指定歌单内的语义标签词频、能量等级分布、纯音乐/人声数量及已打标覆盖率。", true)
	addMCPTool[mcpLibraryBatchInput](server, call, "library.batch", "对整张歌单或一组曲目（song_ids/track_refs）执行批量播放动作：play（替换队列并起播）、enqueue（追加队尾）或 next（排在当前曲目之后）。", false)
	addMCPTool[mcpLibraryBatchStartInput](server, call, "library.batch.start", "启动后台批量歌单编辑任务，将指定歌单或一组曲目批量加入（add）或移除（remove）目标歌单（本地/混合/同源云端歌单），返回 task_id。移除远端歌单曲目默认仅改本地，需传 sync_cloud=true 或使用 cloud:<source>:<remote_id> 目标才回写平台。", false)
	addMCPTool[mcpLibraryRemoteInput](server, call, "library.remote", "列出指定音源的远端歌单/收藏夹/合集/稍后再看；传 write=true 仅返回可写入歌曲的云端歌单。", true)
	addMCPTool[mcpLibraryImportRemoteInput](server, call, "library.import_remote", "将 zero_library_remote 返回的远端歌单/收藏夹/合集/稍后再看导入本地曲库并刷新曲目。", false)
	addMCPTool[mcpLibraryPlaylistIDInput](server, call, "library.refs", "查看混合歌单（mixin）引用的源歌单列表。", true)
	addMCPTool[mcpLibraryRefsSetInput](server, call, "library.refs.set", "更新混合歌单（mixin）引用的源歌单 ID 列表。", false)
	addMCPTool[mcpLibraryCreateInput](server, call, "library.create", "创建本地歌单、混合歌单（mixin）或云端歌单（kind=cloud，需传 source，可选 private）。", false)
	addMCPTool[mcpLibraryRenameInput](server, call, "library.rename", "重命名指定歌单；对远端歌单传 sync_cloud=true 时同步重命名平台上的云端歌单。", false)
	addMCPTool[mcpLibraryDeleteInput](server, call, "library.delete", "删除指定歌单。对远端歌单默认仅删除本地镜像（平台原歌单保留）；传 sync_cloud=true 删除平台自建歌单，传 unsubscribe=true 取消平台收藏/订阅。", false)
	addMCPTool[mcpLibraryPlaylistIDInput](server, call, "library.refresh", "刷新指定远端或混合歌单的曲目内容。", false)
	addMCPTool[mcpLibraryPlaylistIDInput](server, call, "library.unlock", "将已导入的远端同步歌单解锁为普通本地歌单（保留曲目并停止远端同步）。", false)
	addMCPTool[mcpLibraryImportBrowseInput](server, call, "library.import_browse", "将可导入的浏览页面（如每日推荐、排行榜、电台、作者主页、B 站分 P/合集/系列/收藏夹/稍后再看或分区）作为动态远端歌单加入本地曲库。", false)
	addMCPTool[mcpLibraryPlaylistIDInput](server, call, "library.playlist.manage", "查看指定歌单的管理视图（包含已隐藏曲目以及多 P 视频的分集展开状态与可见统计）。", true)
	addMCPTool[mcpLibraryPlaylistHideInput](server, call, "library.playlist.hide", "在指定歌单内本地隐藏（hidden=true）或恢复/解锁显示（hidden=false）单首曲目或多 P 分集，严格不回源修改平台歌单。", false)
	addMCPTool[mcpLibraryVideoPartsInput](server, call, "library.video_parts", "查询视频的全部分 P 列表（优先命中 7 天本地缓存，可传 force_refresh=true 强制刷新）。", true)
	addMCPTool[mcpLibraryPartsModeInput](server, call, "library.playlist.parts_mode", "批量设置多 P 视频在指定歌单内的分集显示模式：all（全部解锁）、first_only（仅保留 P1）或 none（全部隐藏），严格不回源。", false)

	return server
}

func addMCPTool[Input any](server *mcp.Server, call mcpRPC, method, description string, readOnly bool) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zero_" + strings.ReplaceAll(method, ".", "_"),
		Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input Input) (*mcp.CallToolResult, any, error) {
		params, err := json.Marshal(input)
		if err != nil {
			return nil, nil, err
		}
		result, err := call(ctx, method, params)
		if err != nil {
			return nil, nil, err
		}
		return nil, result, nil
	})
}

func addMCPSeekTool(server *mcp.Server, call mcpRPC) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zero_player_seek",
		Description: "跳转到当前曲目的指定毫秒位置（position_ms），或按相对毫秒偏移（delta_ms）跳转。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input mcpSeekInput) (*mcp.CallToolResult, any, error) {
		if input.PositionMS != nil && input.DeltaMS != nil {
			return nil, nil, errors.New("position_ms 与 delta_ms 不能同时提供")
		}
		var target *int64
		if input.DeltaMS != nil {
			stateRaw, err := call(ctx, "player.state", json.RawMessage(`{}`))
			if err != nil {
				return nil, nil, err
			}
			var state struct {
				PositionMS int64 `json:"position_ms"`
				DurationMS int64 `json:"duration_ms"`
			}
			if err := json.Unmarshal(stateRaw, &state); err != nil {
				return nil, nil, fmt.Errorf("解析当前播放进度失败: %w", err)
			}
			pos := state.PositionMS + *input.DeltaMS
			if pos < 0 {
				pos = 0
			}
			if state.DurationMS > 0 && pos > state.DurationMS {
				pos = state.DurationMS
			}
			target = &pos
		} else if input.PositionMS != nil {
			target = input.PositionMS
		}
		payload := struct {
			PositionMS *int64 `json:"position_ms,omitempty"`
		}{PositionMS: target}
		params, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, err
		}
		result, err := call(ctx, "player.seek", params)
		if err != nil {
			return nil, nil, err
		}
		return nil, result, nil
	})
}

func addMCPVolumeTool(server *mcp.Server, call mcpRPC) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "zero_player_volume",
		Description: "设置播放音量（volume，范围 0 到 1）或静音开关（muted）。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input mcpVolumeInput) (*mcp.CallToolResult, any, error) {
		if input.Volume == nil && input.Muted == nil {
			result, err := call(ctx, "player.volume", json.RawMessage(`{}`))
			if err != nil {
				return nil, nil, err
			}
			return nil, result, nil
		}
		var result json.RawMessage
		if input.Volume != nil {
			params, err := json.Marshal(struct {
				Volume float64 `json:"volume"`
			}{Volume: *input.Volume})
			if err != nil {
				return nil, nil, err
			}
			res, err := call(ctx, "player.volume", params)
			if err != nil {
				return nil, nil, err
			}
			result = res
		}
		if input.Muted != nil {
			params, err := json.Marshal(struct {
				Key   string `json:"key"`
				Value bool   `json:"value"`
			}{Key: "muted", Value: *input.Muted})
			if err != nil {
				return nil, nil, err
			}
			res, err := call(ctx, "settings.set", params)
			if err != nil {
				return nil, nil, err
			}
			result = res
		}
		return nil, result, nil
	})
}

type mcpTrackRef struct {
	Extra      map[string]any `json:"extra,omitempty" jsonschema:"音源返回的扩展定位信息"`
	Source     string         `json:"source" jsonschema:"音源，例如 netease 或 bilibili"`
	ExternalID string         `json:"external_id" jsonschema:"平台曲目标识，电台节目使用 program:<节目 ID>"`
	Page       int            `json:"page,omitempty" jsonschema:"分 P 编号，从 1 开始"`
	CID        string         `json:"cid,omitempty" jsonschema:"B 站 CID，使用十进制字符串"`
}

type mcpSongInput struct {
	SongID   string       `json:"song_id,omitempty" jsonschema:"已保存的曲目 ID，与 track_ref 二选一"`
	TrackRef *mcpTrackRef `json:"track_ref,omitempty" jsonschema:"来自搜索、推荐或电台节目列表的曲目引用"`
}

type mcpQueueInsertInput struct {
	SongID   string         `json:"song_id,omitempty" jsonschema:"单曲入队时的曲目 ID（与 track_ref、items 互斥）"`
	TrackRef *mcpTrackRef   `json:"track_ref,omitempty" jsonschema:"单曲入队时的曲目引用（与 song_id、items 互斥）"`
	Items    []mcpSongInput `json:"items,omitempty" jsonschema:"批量入队/插队列表，按传入正序依次排列（与单曲参数互斥）"`
}

type mcpCommentsInput struct {
	mcpSongInput
	Page           int    `json:"page,omitempty" jsonschema:"评论或回复页码，从 1 开始"`
	CommentID      string `json:"comment_id,omitempty" jsonschema:"根评论的 id 字符串，传入后分页读取该评论下的回复"`
	Compact        bool   `json:"compact,omitempty" jsonschema:"设为 true 时省略评论作者的主页引用 author_ref，默认保留"`
	IncludeReplies *bool  `json:"include_replies,omitempty" jsonschema:"是否包含一层回复预览，默认开启，关闭后仍返回回复数"`
}

type mcpRelatedInput struct {
	mcpSongInput
	Size int `json:"size,omitempty" jsonschema:"最多返回的条数，范围 1 到 100"`
}

type mcpProfilesInput struct {
	mcpSongInput
	AuthorsOnly bool `json:"authors_only,omitempty" jsonschema:"只返回曲目作者或节目主播"`
}

type mcpBrowseRootsInput struct {
	Source string `json:"source,omitempty" jsonschema:"可选音源，例如 netease 或 bilibili"`
}

type mcpBrowseRef struct {
	Source string `json:"source" jsonschema:"浏览入口返回的音源，例如 netease 或 bilibili"`
	Kind   string `json:"kind" jsonschema:"浏览页面类型，例如 daily、radar、toplist、fm、radios、radio、playlist、artist、user、popular、ranking、region、regions、video-parts、season、series、favorite、watch-later、collected、user-collections 等"`
	ID     string `json:"id,omitempty" jsonschema:"浏览入口返回的标识（部分类型不需要）"`
}

type mcpBrowsePageInput struct {
	BrowseRef mcpBrowseRef `json:"browse_ref" jsonschema:"浏览入口或上一页返回的引用"`
	Page      int          `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
}

type mcpBrowseParseInput struct {
	Text string `json:"text" jsonschema:"主页或电台链接"`
}

type mcpPlayInput struct {
	mcpSongInput
	QueueIndex    *int   `json:"queue_index,omitempty" jsonschema:"队列的零基索引，和 song_id 或 track_ref 只选一个"`
	QueueRevision string `json:"queue_revision,omitempty" jsonschema:"按队列索引播放时，传入当前队列版本"`
	StartAtMS     int64  `json:"start_at_ms,omitempty" jsonschema:"从指定毫秒位置起播"`
}

type mcpPlayerFMInput struct {
	Source string `json:"source,omitempty" jsonschema:"可选音源，例如 netease；省略时使用首个支持私人 FM 的音源"`
}

type mcpPlayerLikeInput struct {
	mcpSongInput
	Like *bool `json:"like,omitempty" jsonschema:"是否红心喜欢：true（默认）为红心喜欢，false 为取消喜欢"`
}

type mcpPlayerFMTrashInput struct {
	mcpSongInput
	Skip *bool `json:"skip,omitempty" jsonschema:"标记不喜欢后若该曲目正在播放是否立即跳过，默认 true"`
}

type mcpSeekInput struct {
	PositionMS *int64 `json:"position_ms,omitempty" jsonschema:"绝对播放位置（毫秒），与 delta_ms 二选一"`
	DeltaMS    *int64 `json:"delta_ms,omitempty" jsonschema:"相对当前位置的偏移（毫秒，可正可负），与 position_ms 二选一"`
}

type mcpVolumeInput struct {
	Volume *float64 `json:"volume,omitempty" jsonschema:"目标音量，范围 0 到 1"`
	Muted  *bool    `json:"muted,omitempty" jsonschema:"静音开关，true 为静音，false 为取消静音"`
}

type mcpSpeedInput struct {
	Speed float64 `json:"speed" jsonschema:"目标播放倍速，范围 0.5 到 2.0（例如 0.75、1.0、1.25、1.5、2.0）"`
}

type mcpModeInput struct {
	Mode string `json:"mode" jsonschema:"播放模式：list_loop、loop_one、shuffle 或 ordered"`
}

type mcpQueueRemoveInput struct {
	Index         int    `json:"index" jsonschema:"要移除的队列零基索引"`
	QueueRevision string `json:"queue_revision" jsonschema:"当前队列版本（来自 player.queue 或 player.state）"`
}

type mcpQueueMoveInput struct {
	Index         int    `json:"index" jsonschema:"要移动的队列零基索引"`
	Delta         int    `json:"delta" jsonschema:"移动偏移量（负数向前、正数向后）"`
	QueueRevision string `json:"queue_revision" jsonschema:"当前队列版本（来自 player.queue 或 player.state）"`
}

type mcpSettingsSetInput struct {
	Key   string `json:"key" jsonschema:"设置键：speed、muted、auto_gain、local_first、desktop_notifications、notify_sound、notify_pet_bubble、notify_music_card、quality、comp_db、song_comp_db 或 sleep_minutes"`
	Value any    `json:"value" jsonschema:"设置值：布尔（muted/auto_gain/local_first/desktop_notifications/notify_sound/notify_pet_bubble/notify_music_card）、字符串（quality: auto/high/lossless）或数字（speed/comp_db/song_comp_db/sleep_minutes）"`
}

type mcpSearchLocalInput struct {
	Query      string `json:"query,omitempty" jsonschema:"搜索关键词（匹配歌名、歌手或专辑）"`
	PlaylistID string `json:"playlist_id,omitempty" jsonschema:"可选歌单 ID，限定在指定歌单内搜索"`
	Offset     int    `json:"offset,omitempty" jsonschema:"零基起始偏移"`
	Limit      int    `json:"limit,omitempty" jsonschema:"每页返回的曲目数量，默认 50，最大 200"`
	Compact    bool   `json:"compact,omitempty" jsonschema:"为 true 时仅返回 id、title、artist、duration_ms 精简字段，推荐浏览挑歌时启用"`
}

type mcpSearchQueryInput struct {
	Query  string `json:"query" jsonschema:"搜索关键词"`
	Source string `json:"source,omitempty" jsonschema:"可选音源限定，例如 netease 或 bilibili"`
	Kind   string `json:"kind,omitempty" jsonschema:"搜索类型：track（默认，歌曲/视频）、radio（播客/电台）或 program（声音/节目）"`
	Page   int    `json:"page,omitempty" jsonschema:"页码，从 1 开始"`
}

type mcpOpenLinkInput struct {
	Text string `json:"text" jsonschema:"音源链接或曲目标识"`
}

type mcpLibrarySongsInput struct {
	PlaylistID string `json:"playlist_id,omitempty" jsonschema:"歌单 ID；当 sample 为 true 时可省略以从全库随机抽样"`
	Offset     int    `json:"offset,omitempty" jsonschema:"零基起始偏移（sample 为 true 时忽略）"`
	Limit      int    `json:"limit,omitempty" jsonschema:"返回数量，常规默认 50、sample 默认 30，最大 200"`
	Compact    bool   `json:"compact,omitempty" jsonschema:"为 true 时仅返回 id、title、artist、duration_ms 精简字段，大幅减少上下文占用"`
	Sample     bool   `json:"sample,omitempty" jsonschema:"为 true 时从指定歌单或全库随机抽样曲目，适合即兴荐歌或语义标签冷启动"`
}

type mcpLibraryCreateInput struct {
	Title     string   `json:"title" jsonschema:"新歌单标题"`
	Kind      string   `json:"kind,omitempty" jsonschema:"歌单类型：local（默认）、mixin 或 cloud（在对应音源平台创建云端歌单并导入本地镜像）"`
	Source    string   `json:"source,omitempty" jsonschema:"当 kind 为 cloud 时的音源标识，例如 netease 或 bilibili"`
	Private   bool     `json:"private,omitempty" jsonschema:"当 kind 为 cloud 时是否创建为隐私歌单/私密收藏夹，默认 false"`
	LocalOnly bool     `json:"local_only,omitempty" jsonschema:"是否仅本地保存（不参与同步）"`
	Refs      []string `json:"refs,omitempty" jsonschema:"当 kind 为 mixin 时引用的源歌单 ID 列表"`
}

type mcpLibraryRenameInput struct {
	PlaylistID string `json:"playlist_id" jsonschema:"歌单 ID"`
	Title      string `json:"title" jsonschema:"新的歌单标题"`
	SyncCloud  bool   `json:"sync_cloud,omitempty" jsonschema:"当目标为远端歌单时是否同步重命名平台云端歌单，默认 false"`
}

type mcpLibraryDeleteInput struct {
	PlaylistID  string `json:"playlist_id" jsonschema:"歌单 ID"`
	SyncCloud   bool   `json:"sync_cloud,omitempty" jsonschema:"当目标为远端歌单时是否同时删除平台上的云端歌单（不可逆），默认 false 仅删除本地镜像"`
	Unsubscribe bool   `json:"unsubscribe,omitempty" jsonschema:"当目标为他人远端歌单/收藏夹时是否取消平台收藏/订阅并移除本地镜像，默认 false"`
}

type mcpLibraryPlaylistIDInput struct {
	PlaylistID string `json:"playlist_id" jsonschema:"歌单 ID"`
}

type mcpLibraryPlaylistHideInput struct {
	PlaylistID string       `json:"playlist_id" jsonschema:"歌单 ID"`
	SongID     string       `json:"song_id,omitempty" jsonschema:"要隐藏或恢复的曲目 ID（如 bilibili:BV...:2），与 track_ref 二选一"`
	TrackRef   *mcpTrackRef `json:"track_ref,omitempty" jsonschema:"要隐藏或解锁的曲目引用（与 song_id 二选一）"`
	Hidden     bool         `json:"hidden" jsonschema:"true 为本地隐藏，false 为取消隐藏（未入歌单的多 P 子项将自动解锁入歌单）"`
}

type mcpLibraryVideoPartsInput struct {
	Source       string `json:"source,omitempty" jsonschema:"音源标识，例如 bilibili（传 BV 号时可省略）"`
	ExternalID   string `json:"external_id" jsonschema:"平台视频 ID（如 BV 号）"`
	ForceRefresh bool   `json:"force_refresh,omitempty" jsonschema:"是否忽略本地 7 天缓存强制刷新分 P 列表"`
}

type mcpLibraryPartsModeInput struct {
	PlaylistID string `json:"playlist_id" jsonschema:"歌单 ID"`
	Source     string `json:"source,omitempty" jsonschema:"音源标识，例如 bilibili（传 BV 号时可省略）"`
	ExternalID string `json:"external_id" jsonschema:"平台视频 ID（如 BV 号）"`
	Mode       string `json:"mode" jsonschema:"分 P 模式：all（全部解锁）、first_only（仅保留 P1）或 none（全部隐藏）"`
}

type mcpLibraryImportBrowseInput struct {
	BrowseRef mcpBrowseRef `json:"browse_ref" jsonschema:"可导入的浏览页面引用（browse.page 返回 importable=true）"`
	Title     string       `json:"title,omitempty" jsonschema:"可选自定义歌单标题，省略时自动使用页面标题"`
}

type mcpLibraryAliasGetInput struct {
	SongID string `json:"song_id,omitempty" jsonschema:"曲目 ID，省略时默认查询当前正在播放的曲目"`
}

type mcpLibraryAliasSetInput struct {
	SongID      string `json:"song_id" jsonschema:"曲目 ID"`
	CustomTitle string `json:"custom_title" jsonschema:"新的自定义歌名别名；传空字符串表示清除别名并恢复原标题"`
}

type mcpLibraryBatchInput struct {
	Action     string        `json:"action" jsonschema:"批量播放动作：play（替换队列并起播）、enqueue（追加队尾）或 next（排在当前曲目之后）"`
	PlaylistID string        `json:"playlist_id,omitempty" jsonschema:"整张歌单 ID（与 song_ids / track_refs 互斥）"`
	SongIDs    []string      `json:"song_ids,omitempty" jsonschema:"已保存的曲目 ID 列表（与 playlist_id 互斥）"`
	TrackRefs  []mcpTrackRef `json:"track_refs,omitempty" jsonschema:"在线曲目引用列表（与 playlist_id 互斥）"`
}

type mcpLibraryBatchStartInput struct {
	Action     string        `json:"action" jsonschema:"批量歌单编辑动作：add（加入目标歌单）或 remove（从目标歌单移除）"`
	Target     string        `json:"target" jsonschema:"目标歌单 ID，或 cloud:<source>:<remote_id> 格式的云端歌单标识（add 与 remove 均支持）"`
	SyncCloud  bool          `json:"sync_cloud,omitempty" jsonschema:"当 action 为 remove 且 target 为本地远端歌单 ID 时是否同步从平台云端歌单移除，默认 false 仅本地移除"`
	PlaylistID string        `json:"playlist_id,omitempty" jsonschema:"作为来源的整张歌单 ID（与 song_ids / track_refs 互斥）"`
	SongIDs    []string      `json:"song_ids,omitempty" jsonschema:"已保存的曲目 ID 列表（与 playlist_id 互斥）"`
	TrackRefs  []mcpTrackRef `json:"track_refs,omitempty" jsonschema:"在线曲目引用列表（与 playlist_id 互斥）"`
}

type mcpLibraryRemoteInput struct {
	Source string `json:"source" jsonschema:"音源标识，例如 netease 或 bilibili"`
	Write  bool   `json:"write,omitempty" jsonschema:"为 true 时仅返回支持写入歌曲的云端歌单，默认 false 返回全部可导入远端歌单/收藏夹"`
}

type mcpRemotePlaylistRef struct {
	ID       string `json:"id" jsonschema:"远端歌单的本地稳定 ID（来自 zero_library_remote 返回项的 id）"`
	Source   string `json:"source" jsonschema:"音源标识，例如 netease 或 bilibili"`
	RemoteID string `json:"remote_id" jsonschema:"平台侧歌单/收藏夹/合集 ID（来自 zero_library_remote 返回项的 remote_id）"`
	Title    string `json:"title" jsonschema:"歌单标题"`
}

type mcpLibraryImportRemoteInput struct {
	Remote mcpRemotePlaylistRef `json:"remote" jsonschema:"要导入的远端歌单对象（直接传入 zero_library_remote 返回的条目）"`
}

type mcpLibraryRefsSetInput struct {
	PlaylistID string   `json:"playlist_id" jsonschema:"混合歌单（mixin）ID"`
	Refs       []string `json:"refs" jsonschema:"引用的源歌单 ID 列表（传空数组将清空引用）"`
}

type mcpQueueInput struct {
	Offset      int  `json:"offset,omitempty" jsonschema:"零基起始偏移；当 from_current 为 true 时表示相对于当前索引的偏移"`
	Limit       int  `json:"limit,omitempty" jsonschema:"每页返回的队列项数量"`
	FromCurrent bool `json:"from_current,omitempty" jsonschema:"为 true 时自动以当前播放曲目索引为起点，方便直接查看接下来要播的歌"`
}

type mcpEventInput struct {
	After string `json:"after,omitempty" jsonschema:"上次收到的事件游标"`
}

type mcpLibraryLyricsGetInput struct {
	SongID string `json:"song_id,omitempty" jsonschema:"曲目 ID，省略时默认获取当前正在播放的曲目"`
	Fetch  *bool  `json:"fetch,omitempty" jsonschema:"未命中本地歌词缓存时是否自动拉取并写入缓存，默认 true"`
	Format string `json:"format,omitempty" jsonschema:"返回格式：plain（仅纯文本，推荐用于歌词阅读与鉴赏）、synced（仅带时间轴 LRC）或 both（默认）"`
}

type mcpLibraryTagsGetInput struct {
	SongID string `json:"song_id,omitempty" jsonschema:"曲目 ID，省略时默认查询当前正在播放的曲目"`
}

type mcpTrackTagItem struct {
	SongID       string   `json:"song_id" jsonschema:"曲目 ID"`
	Tags         []string `json:"tags,omitempty" jsonschema:"结构化标签列表（如场景、情绪、流派、语言等）"`
	Summary      string   `json:"summary,omitempty" jsonschema:"一句话曲目语义摘要"`
	Instrumental *bool    `json:"instrumental,omitempty" jsonschema:"是否为纯音乐（true 纯音乐 / false 非纯音乐 / 省略未知）"`
	Energy       string   `json:"energy,omitempty" jsonschema:"能量等级（如 low、medium、high）"`
}

type mcpLibraryTagsSetInput struct {
	SongID       string            `json:"song_id,omitempty" jsonschema:"单条打标时的曲目 ID（与 items 二选一）"`
	Tags         []string          `json:"tags,omitempty" jsonschema:"单条打标时的结构化标签列表"`
	Summary      string            `json:"summary,omitempty" jsonschema:"单条打标时的一句话语义摘要"`
	Instrumental *bool             `json:"instrumental,omitempty" jsonschema:"单条打标时是否为纯音乐"`
	Energy       string            `json:"energy,omitempty" jsonschema:"单条打标时的能量等级"`
	Items        []mcpTrackTagItem `json:"items,omitempty" jsonschema:"批量打标条目列表（与单条参数二选一）"`
}

type mcpLibraryTagsUntaggedInput struct {
	PlaylistID string `json:"playlist_id,omitempty" jsonschema:"可选歌单 ID，限定统计指定歌单内未打标的曲目"`
	Limit      int    `json:"limit,omitempty" jsonschema:"每页返回的曲目数量，默认 50，最大 200"`
	Offset     int    `json:"offset,omitempty" jsonschema:"零基起始偏移"`
}

type mcpLibraryTagsListInput struct {
	PlaylistID string `json:"playlist_id,omitempty" jsonschema:"可选歌单 ID，限定统计指定歌单内的标签分布"`
	Limit      int    `json:"limit,omitempty" jsonschema:"最多返回的高频标签数量，默认 100，最大 500"`
}

type mcpSearchSemanticInput struct {
	Query        string   `json:"query,omitempty" jsonschema:"语义、歌词或元数据检索词（支持空格分隔多词 AND 匹配与中文歌词片段）"`
	Tags         []string `json:"tags,omitempty" jsonschema:"按结构化标签过滤"`
	MatchAnyTag  bool     `json:"match_any_tag,omitempty" jsonschema:"为 true 时满足任意一个 tag 即命中，默认 false（需全部满足）"`
	Instrumental *bool    `json:"instrumental,omitempty" jsonschema:"是否只匹配纯音乐（true）或非纯音乐（false）"`
	Energy       string   `json:"energy,omitempty" jsonschema:"按能量等级过滤（如 low、medium、high）"`
	PlaylistID   string   `json:"playlist_id,omitempty" jsonschema:"可选歌单 ID，限定检索范围"`
	Source       string   `json:"source,omitempty" jsonschema:"可选音源过滤，例如 netease、bilibili、local"`
	HasLyrics    *bool    `json:"has_lyrics,omitempty" jsonschema:"是否只匹配已缓存歌词（true）或无歌词（false）的曲目"`
	Limit        int      `json:"limit,omitempty" jsonschema:"每页返回的命中数量，默认 50，最大 200"`
	Offset       int      `json:"offset,omitempty" jsonschema:"零基起始偏移"`
}

type mcpHistoryRecentInput struct {
	Limit  int   `json:"limit,omitempty" jsonschema:"返回条数，默认 50，最大 200"`
	Offset int   `json:"offset,omitempty" jsonschema:"零基起始偏移"`
	Dedupe *bool `json:"dedupe,omitempty" jsonschema:"是否按曲目去重，默认 true；传 false 返回完整播放流水"`
}

type mcpHistoryEventsInput struct {
	Limit     int    `json:"limit,omitempty" jsonschema:"返回条数，默认 100，最大 500"`
	Offset    int    `json:"offset,omitempty" jsonschema:"零基起始偏移"`
	SongID    string `json:"song_id,omitempty" jsonschema:"按曲目 ID 过滤"`
	PlayID    string `json:"play_id,omitempty" jsonschema:"按单次播放 ID（play_id）过滤"`
	EventType string `json:"event_type,omitempty" jsonschema:"按事件类型过滤（如 play_start、pause、resume、replay、seek、track_complete、track_skip、mode_change 等）"`
	SinceMS   int64  `json:"since_ms,omitempty" jsonschema:"起始毫秒时间戳（含）"`
	UntilMS   int64  `json:"until_ms,omitempty" jsonschema:"结束毫秒时间戳（含）"`
}

type mcpHistoryStatsInput struct {
	SinceMS  int64 `json:"since_ms,omitempty" jsonschema:"起始毫秒时间戳（含），省略表示不限起点"`
	UntilMS  int64 `json:"until_ms,omitempty" jsonschema:"结束毫秒时间戳（含），省略表示不限终点"`
	TopLimit int   `json:"top_limit,omitempty" jsonschema:"热门歌曲与热门歌手榜单条数，默认 10，最大 50"`
}
