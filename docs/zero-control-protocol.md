# Zero 本机控制与事件协议

CLI、本机 WebSocket 和 MCP 工具通过本机播放会话读状态、发命令和读取事件。Unix socket 与 WebSocket 共用方法定义、权限判断、事件日志和游标。键盘、媒体键和自然播放引起的变化也写入这份日志。 [TUI 架构](../ARCHITECTURE.md)

通过 `zero rpc <方法> [JSON 参数]` 调用 Unix socket 的结构化接口，通过 `zero events` 读取事件批次。除 `core.shutdown` 外，若服务未运行，CLI 会按需启动 `zero daemon`。`zero frame`、`zero +<按键>` 和 `zero +type` 继续走 TUI 控制入口。 [TUI CLI](../tui/docs/reference/cli.md#控制通道) [GUI RPC](../mobile/docs/02-rpc.md#已实现方法api-1)

## 请求类型

| 类型 | 契约 |
| --- | --- |
| **Query** | 只读取播放、队列、曲库、设置或任务状态。可以查询远端数据，也可以保持一条事件读流。 |
| **Command** | 请求变更播放、队列、曲库、设置或任务状态。服务器返回执行结果，异步操作先返回受理结果。 |
| **Event** | 报告已经发生的状态变化。客户端按实例内的事件序号和游标消费。 |

服务端为每个方法固定 Query 或 Command 类别。监控客户端可以只获得 Query 权限。`core.hello` 管理连接握手，返回协议版本及本连接可用的方法。它位于业务方法之外。`events.subscribe` 是流式 Query，订阅的建立和结束属于连接生命周期。

Unix socket 位于 Zero 数据目录下的 `control.sock`。WebSocket **默认关闭**。执行 `zero tui --ws` 后，TUI 在 `127.0.0.1` 上选择空闲端口，在数据目录写入发现文件 `control-ws.json`，Unix 文件权限为 `0600`。文件提供 `url`、`query_token` 和 `command_token`。客户端发送 `core.hello` 并在 `params.token` 提交对应令牌。浏览器通过启动参数 `--ws-origin` 允许指定 Origin。TUI 正常退出时清理发现文件。

```json
{"jsonrpc":"2.0","id":1,"method":"core.hello","params":{"token":"<query-token>"}}
```

Query 可以重新读取。Command 超时或断线后，客户端先用状态、任务结果或事件确认执行情况，再决定是否重发。尤其是 `player.next`、`player.toggle` 和入队操作，重复执行会产生新的动作。

## MCP 客户端

`zero mcp` 使用官方 Go SDK 提供标准输入输出（stdio）服务，经本机 Unix socket 调用 Zero Core Daemon，无需预先打开 TUI。在支持 `mcpServers` 的客户端配置 Zero 的绝对路径。

```json
{
  "mcpServers": {
    "zero": {
      "command": "/home/me/.local/bin/zero",
      "args": ["mcp"]
    }
  }
}
```

工具名以 `zero_` 开头，方法名中的点换成下划线，例如 `content.comments` 对应 `zero_content_comments`、`library.alias.set` 对应 `zero_library_alias_set`、`history.recent` 对应 `zero_history_recent`。`zero mcp` 已暴露核心生命周期/账号热重载、播放控制与队列、播放历史与听歌统计、设置、搜索/链接解析、歌单/批量编辑/远端导入/混合引用/别名/本地隐藏与多 P 分集管理/歌词缓存/语义标签以及发现与浏览等 65 个常用工具；客户端可从工具列表读取实际可用的方法和输入。MCP 的 `zero_events_read` 支持按游标补读；实时订阅使用下面的 Unix socket 或 WebSocket 接口。 [MCP 入口](../tui/cmd/zero/mcp.go)

## Query 清单

| 方法 | 输入与结果 |
| --- | --- |
| `core.info` | 返回运行中 Core Daemon 的 `version`、`pid`、`data_dir`、`socket_path`、可选 `ws_addr` 与 `capabilities`。 |
| `player.state` | 返回当前曲目、播放状态、`position_ms`、`duration_ms`、模式、音量、倍速（`speed`，默认 `1.0`）、静音、当前歌单、`fm_source`（处于私人 FM 时为音源 ID，否则为空）、队列摘要和 `cursor`。快照与游标取自同一会话状态点。 |
| `player.queue` | 按 `offset`、`limit` 分页返回队列项和当前索引，并返回 `queue_revision`。 |
| `player.like_status` | 查询指定（`song_id` 或 `track_ref`）或当前曲目的红心喜欢状态，返回 `{song_id, liked, supported}`。 |
| `events.read` | 按可选的 `after` 游标补读一批事件。 |
| `events.subscribe` | 按可选的 `after` 游标先补读，再推送后续事件。连接关闭时结束订阅。 |
| `settings.get` | 读取音量、倍速（`speed`）、静音、音质、响度均衡、本地优先、桌面通知（`desktop_notifications`）和睡眠定时等播放设置。 |
| `library.playlists` | 读取本机已保存的歌单及导入副本。 |
| `library.songs` | 按 `playlist_id`、`offset`、`limit` 读取歌单曲目，支持 `compact: true` 精简字段与 `sample: true` 随机抽样。混合歌单返回已保存引用展开后的曲目；设置了歌名别名时 `title` 返回展示名并附带 `custom_title`、`original_title`。 |
| `library.alias.get` | 读取指定或当前播放曲目的自定义歌名别名，返回 `{song_id, custom_title, original_title?, display_title?}`。 |
| `library.lyrics.get` | 获取指定或当前播放曲目的本机缓存歌词，支持 `fetch`（默认 `true`）与 `format`（`plain` / `synced` / `both`）。 |
| `library.tags.get`、`library.tags.untagged`、`library.tags.list` | 读取指定/当前曲目的结构化语义标签，分页列出曲库/歌单中尚未打标的曲目，或聚合全库/指定歌单（`playlist_id`、`limit`）的标签词频、能量等级分布、纯音乐/人声数及打标覆盖率。 |
| `library.refs` | 读取混合歌单的引用列表。 |
| `library.remote` | 列出指定音源的远端歌单/收藏夹/合集/稍后再看，传 `write: true` 可筛选可写目标。 |
| `library.playlist.manage` | 读取指定歌单的管理视图（含本地隐藏项与多 P 分集展开状态）。 |
| `library.video_parts` | 读取指定视频的全部分 P 缓存（未命中或 `force_refresh: true` 时拉取并落盘）。 |
| `search.local` | 搜索本机已保存的曲目（含自定义歌名别名），可限定歌单并支持 `compact: true`。 |
| `search.query` | 按关键词、页码、可选音源和类型（`track` / `radio` / `program`）搜索在线内容。结果提供可播放的曲目引用或可浏览引用。 |
| `search.semantic` | 在本机曲库按元数据、歌名别名、结构化标签、摘要与缓存歌词执行语义检索。 |
| `source.open_link` | 解析支持的链接或曲目 ID，单曲返回 `kind: "track"`（含 `ref` 与 `song`），合集/收藏夹/稍后再看/主页/电台等浏览链接返回 `kind: "browse"`（含 `browse_ref`）。 |
| `content.comments` | 分页查询评论或楼中楼回复。可传 `song_id` 或 `track_ref`、`page`（默认 1）、`comment_id`、`compact` 和 `include_replies`。使用平台默认排序和分页大小，返回 `track_ref`、`comments`、`page`、`has_more` 和 `notice`。 |
| `content.related` | 用可选的 `song_id` 或 `track_ref` 查询相关推荐，可用 `size` 限制为 1–100 条。从 `candidates[].track.track_ref` 取可播放的引用。 |
| `browse.roots` | 用可选的 `source` 筛选浏览入口，返回带 `browse_ref` 的 `entries`。 |
| `browse.page` | 传 `browse_ref`（`source`、`kind`、可选 `id`）和可选 `page`（默认 1）。页面结果含 `entries`、`page` 和 `has_more`。 |
| `browse.parse` | 传 `text` 解析支持的主页或电台链接，返回可传给 `browse.page` 的 `ref`。 |
| `browse.profiles` | 用可选的 `song_id` 或 `track_ref` 查询曲目关联主页，可传 `authors_only: true` 只看歌手或主播。 |
| `tasks.list`、`tasks.batch_result`、`tasks.folder_result` | 读取后台任务列表、进度和结果。 |
| `history.recent` | 分页查看最近播放记录（`limit` 默认 50 最大 200、`offset`、`dedupe` 默认 `true`），返回 `{items, dedupe, total}`，每项含 `play_id`、完整 `song`、播放时长、结束原因、历史总播次与重播/暂停/切单曲循环等行为特征。 |
| `history.events` | 分页查询原始播放与操作行为流水（`limit` 默认 100 最大 500、`offset`、`song_id`、`play_id`、`event_type`、`since_ms`、`until_ms`），返回 `{items, total}`，其中 `payload` 解析为 JSON 对象。 |
| `history.stats` | 聚合指定时间窗口（`since_ms`、`until_ms`、`top_limit` 默认 10 最大 50）内的听歌时长、完播/切歌/中断/重播/单曲循环切换次数、`top_songs`、`top_artists`、`by_source` 与 `by_event_type`。 |

公开的 `library.playlists`、`library.songs` 与限歌单的 `search.local` 使用本机已保存的视图。现有 Core 的相关方法可能补建默认或推荐歌单、刷新远端内容或重扫目录。宿主启动时完成歌单初始化，主动刷新和重扫分别通过 `library.refresh` 与 `library.folder.start` 执行。共用 Query 调用只读路径，会话凭据的保存由宿主单独处理。 [歌单初始化](../core/app/library.go) [曲目读取](../core/session/library.go) [限歌单搜索与会话保存](../core/session/features.go)

`content.comments`、`content.related` 和 `browse.profiles` 省略曲目引用时使用当前曲目，显式指定时在 `song_id` 与 `track_ref` 中选一种。评论是只读的平台用户内容。网易云播客节目可以查询评论和所属电台，相关推荐按音源和曲目类型提供。 [内容查询实现](../tui/internal/tui/content_rpc.go)

### 读取评论和回复

将根评论的 `id` 字符串作为 `comment_id` 传回同一曲目，`comments` 即为该楼的回复，平台提供根评论时还会返回 `root_comment`。例如 `zero rpc content.comments '{"comment_id":"12345","page":2}'` 查询当前曲目该楼的第二页回复。

评论的 `likes` 为十进制字符串。按平台提供的信息，评论还可包含 `parent_id`、`root_id`、`author_level`、`author_badges`、`location`、`hot`、`pinned`、`up_liked` 和引用摘要 `quoted`。引用可含 `id`、`author` 和 `content`，已删除时标记 `deleted: true` 并省略原文。

默认保留可用的作者主页引用和一层 `replies` 预览。`compact: true` 省略 `author_ref`。`include_replies: false` 关闭预览，仍返回 `reply_count` 和所请求的回复页。两个选项也适用于 `root_comment`。 [后台内容查询实现](../core/daemon/rpc_content.go)

### 浏览网易云电台

1. 用 `zero rpc browse.roots '{"source":"netease"}'` 查找入口。
2. 将入口的 `entries[].browse_ref` 作为 `browse.page` 的 `browse_ref` 参数。选择一个电台，再传该电台条目的 `browse_ref` 打开节目列表。
3. 取所选节目的 `entries[].track.track_ref`，作为 `player.play` 或 `player.enqueue` 的 `track_ref` 参数。查询该期评论时，同一个引用也可以传给 `content.comments`。

## Command 清单

| 方法 | 输入与行为 |
| --- | --- |
| `core.shutdown` | 请求 Core Daemon 优雅退出，返回 `{shutting_down: true}`。 |
| `auth.reload` | 从本地持久化存储热重载各音源账号会话（含登录、更新与登出清理），无需重启 `zero daemon`。返回 `{reloaded, accounts}`，其中 `reloaded` 为发生变化的音源 ID 列表，`accounts` 为各支持登录音源的 `{source, name, logged_in, user_id?, username?}` 摘要。 |
| `player.play` | 从 `song_id`、`track_ref`、`queue_index` 中选择一种曲目定位方式，可带 `start_at_ms`。 |
| `player.pause`、`player.resume`、`player.toggle` | 暂停、继续或切换当前播放状态。 |
| `player.stop` | 停止播放，保留队列。 |
| `player.next`、`player.prev` | 按 TUI 的播放模式切换上下首。 |
| `player.seek` | 按 `position_ms` 跳转到当前曲目的绝对位置。 |
| `player.volume` | 设置 `volume`，范围为 `0–1`。 |
| `player.speed` | 设置播放倍速 `speed`，范围为 `0.5–2.0`（默认 `1.0`），返回 `{"speed": ...}` 并持久化。 |
| `player.mode` | 设置 `mode`，可用值为 `list_loop`、`loop_one`、`shuffle`、`ordered`。 |
| `player.fm` | 开启指定音源（可选 `source`）或默认音源的个性化私人漫游 FM 播放。 |
| `player.like` | 将指定（`song_id` 或 `track_ref`）或当前曲目标记为红心喜欢（默认 `like: true`）或取消喜欢（`like: false`），返回 `{song_id, liked, track}`。 |
| `player.fm_trash` | 在私人 FM 中将指定（`song_id` 或 `track_ref`）或当前曲目移入垃圾桶（不喜欢）；默认 `skip: true` 在远端成功后从队列移除该曲目并自动切下一首或触发 FM 续播，返回 `{song_id, trashed, skipped, started, request_id?, track?}`。 |
| `settings.set` | 用 `{key,value}` 更新播放偏好（也支持直接传 `{"desktop_notifications":true}` 或 `{"speed":1.25}`）。支持 `speed`、`muted`、`auto_gain`、`local_first`、`desktop_notifications`、`comp_db`、`song_comp_db`、`sleep_minutes` 和 `quality`。音质可设为 `auto`、`high` 或 `lossless`。 |
| `player.enqueue`、`player.insert_next` | 将曲目追加到队尾，或插到当前曲目之后。 |
| `player.queue_move`、`player.queue_remove` | 移动或移除队列项。 |
| `player.queue_clear` | 清空待播队列，保留正在播放或暂停的当前曲目。 |
| `library.batch` | 对一张歌单或一组曲目执行 `play`、`enqueue` 或 `next`。`play` 替换队列并起播。 |
| `library.create`、`library.rename`、`library.delete`、`library.remove_song`、`library.refresh` | 创建、改名、删除歌单、移出单曲或刷新歌单内容。`library.create` 支持 `kind: "cloud"`（需传 `source`，可选 `private: true`）在平台新建云端歌单并导入本地镜像；`library.rename` / `library.remove_song` 对远端歌单默认仅操作本地，传 `sync_cloud: true` 才回写平台；`library.delete` 对远端歌单默认仅删除本地镜像（平台原歌单保留），传 `sync_cloud: true` 删除平台自建歌单，传 `unsubscribe: true` 取消平台收藏/订阅。 |
| `library.batch.start` | 对 `target` 歌单批量 `add` 或 `remove`，返回 `task_id`。用 `playlist_id` 或显式曲目列表选择输入。`target` 为 `cloud:<source>:<remote_id>` 时同时支持云端 `add` 与 `remove`；对本地远端歌单 ID 执行 `remove` 默认仅本地移除，需传 `sync_cloud: true` 才同步移除云端曲目。 |
| `library.refs.set`、`library.import_remote`、`library.import_browse`、`library.unlock` | 更新混合歌单引用、导入远端歌单或可导入浏览页面（如排行榜/电台/分 P/合集/收藏夹/稍后再看），或将同步歌单转为本地歌单。 |
| `library.alias.set` | 为 `song_id` 设置或清除（空字符串）自定义歌名别名，自动刷新运行中快照与 MPRIS/托盘显示标题。 |
| `library.tags.set` | 为单首或批量曲目写入结构化语义标签、摘要、纯音乐标记与能量等级。 |
| `library.playlist.hide` | 在指定歌单内本地隐藏（`hidden: true`）或恢复/解锁（`hidden: false`）单曲或多 P 分集，严格不回源。 |
| `library.playlist.parts_mode` | 批量设置多 P 视频在指定歌单中的分集模式（`all` / `first_only` / `none`），严格不回源。 |
| `library.folder.start` | `action` 取 `add`、`rescan` 或 `replace`。添加时传 `path`，重扫时传 `playlist_id`，更换目录时传两者。返回 `task_id`。 |
| `tasks.cancel` | 请求取消指定的后台任务。 |

播放和入队命令可直接使用推荐或节目返回的 `track_ref`。曲目信息缺失时，Zero 会尝试通过音源详情补齐。详情暂不可用时，仍可按引用继续处理播放或入队。

使用队列索引的命令携带 `player.queue` 返回的 `queue_revision`。队列已变动时返回冲突，客户端重新读取队列后再定位目标。删除当前项时队列还有曲目就接着播，队列为空则停止。 [TUI 队列移除](../tui/internal/tui/model.go)

TUI 等待流解析或编辑播放片段时，暂停、继续、播放切换和跳转命令会返回状态冲突。

## Event 清单

事件外层为 `{seq, type, time, data}`。`seq` 在同一实例中递增，`time` 为 UTC 时间。下表的 `track` 含 `id`、`title`、可选 `custom_title`、`artist`、`source`。除保留历史命名的 `active_playlist_changed` 外，Core Daemon 事件名统一采用点分命名（`<domain>.<event>`）。

| 事件 | 触发条件与 `data` |
| --- | --- |
| `playback.track` | 当前曲目变化（起播、换歌或清空当前曲目）。含 `track`、`playlist_id`、`duration_ms`。 |
| `playback.state` | 播放状态跳变（`idle`、`buffering`、`playing`、`paused`、`ended`、`failed`）。含 `state`、`position_ms`、`duration_ms`、`track`、`playlist_id`。正常匀速播放时的进度推进不会刷出该事件。 |
| `playback.seeked` | 进度跳转已生效。含 `track`、`previous_position_ms`、`position_ms`、`duration_ms`、`state`。 |
| `playback.mode` | 播放模式实际变化。含 `previous_mode`、`mode`。 |
| `playback.settings` | 音量、倍速（`speed`）、静音、音质、响度均衡、本地优先、桌面通知、补偿或睡眠定时等设置实际变化。`changes` 包含变化的字段。 |
| `playback.failed` | 播放器进入失败态（`failed`）时触发（离散去重，停留在失败态不会重复广播）。含 `track`、`notice`、`playlist_id`。 |
| `track.ended` | 当前曲目自然播完或选定片段播完。含 `track`、`playlist_id`、`reason`（`natural_end` 或 `clip_end`）。 |
| `queue.updated` | 队列成员或顺序变化。含 `length`、`index`、`queue_revision`。 |
| `queue.ended` | 曲目播完且无下一首可自动续播（如顺序模式播到队尾），紧跟最后一首曲目的 `track.ended`。含 `track`、`playlist_id`、`length`、`mode`。 |
| `library.changed` | 歌单或曲库发生变化。含 `action`（`created`、`updated`、`tracks_changed`、`deleted`、`cloud_tracks_added`、`cloud_tracks_removed`），按需含 `playlist_id`、`title`、`count`。 |
| `active_playlist_changed` | 队列关联的播放歌单变化（保留历史命名）。含 `previous_playlist_id`、`playlist_id`，空字符串表示无关联歌单。 |
| `task.changed` | 歌单或文件夹后台任务状态变化。含 `task_id`、`kind`、`state`，失败时含 `message`。 |
| `ui.activate` | 托盘点击等场景触发，用于唤起隐藏的 GUI 客户端。`data` 为 `{}`。 |
| `core.shutting_down` | Core Daemon 优雅退出前广播，含 `reason`（`signal` 或 `shutdown`）。 |

一次操作可以产生多条事件，例如播放整张歌单会改变队列、歌单来源和当前曲目。自然播完后自动切到下一首时，依次记录 `track.ended`、`playback.track` 和 `playback.state`；单曲循环同一首时记录 `track.ended` 和 `playback.state`；顺序模式播到队尾时依次记录 `track.ended`、`queue.ended` 和 `playback.state`（`state: "ended"`）。`library.changed.count` 在 `cloud_tracks_added` 中表示本次新增数，其他场景通常为歌单曲目数。 [事件常量](../core/control/events.go) [守护进程事件同步](../core/daemon/sync.go)

## 消息和重连

结构化请求采用 JSON-RPC 信封。现有 CLI 通过 `control.sock` 发送 `{kind: ...}` 请求，由原控制入口解析。共用协议按请求信封分派，并复用同一份事件日志。 [控制协议定义](../core/control/control.go)

RPC 的 `id` 配对单次请求和响应。返回 `started: true` 表示异步播放请求已受理，`request_id` 对应本次播放请求；客户端可结合 `playback.track`、`playback.state`、`playback.failed` 观察最终状态。跳转成功时通过 `playback.seeked` 确认。顺序模式在队尾请求下一首时，可以返回 `started: false`。后台任务用 `task_id` 查询状态和结果，并可通过 `task.changed` 跟踪状态变更。

```jsonl
{"jsonrpc":"2.0","id":7,"method":"player.next","params":{}}
{"jsonrpc":"2.0","id":7,"result":{"request_id":42,"started":true}}
```

`events.read` 返回一个批次。实时订阅在确认后推送相同的批次。WebSocket 用 `events.batch` 通知承载，批次放在 `params`。每条 WebSocket 连接维护一条订阅，再次调用 `events.subscribe` 时从新的 `after` 位置替换订阅。Unix socket 可以用独立长连接承载订阅，`zero events --follow` 将批次逐行输出到 stdout。

```json
{
  "events": [
    {
      "seq": 81,
      "type": "playback.mode",
      "time": "2026-12-08T02:00:00Z",
      "data": {"previous_mode": "list_loop", "mode": "ordered"}
    }
  ],
  "cursor": "<opaque-cursor>"
}
```

1. 要建立初始状态时，先调用 `player.state`，再用该快照的游标订阅。只关心此后的变化时，可以省略 `after`，第一批返回当前游标。
2. 按序处理批次，处理成功后保存 `cursor`。断线后用最后保存的游标补读或重新订阅。
3. 收到 `reset` 时，从 `player.state` 取得新快照和游标，按需重读队列与歌单，然后续订。

当前每个 Core Daemon 实例在内存中保留最近 256 条事件。旧实例游标、已被覆盖的游标和无效游标分别返回 `instance_changed`、`cursor_expired`、`invalid_cursor`。当前 CLI 在重置批次返回新的末尾游标，可从该点继续监听。连续播放进度适合用 `player.state` 查询或即时通知，事件日志用于可补读的离散状态变化。 [事件缓冲区](../core/control/events.go) [CLI 游标用法](../tui/docs/reference/cli.md#播放事件)
