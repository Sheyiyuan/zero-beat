---
name: zero-events
description: 操作 Zero Core Daemon（zero daemon）。适用于查询播放、队列、设置和歌单，本地/在线搜索与链接解析，浏览电台、评论和相关推荐，为听歌做文字串场，控制播放与守护进程生命周期，以及通过 MCP、CLI 或 WebSocket 读取 Zero 事件。
---

# Zero 本机控制与事件

Zero v1 采用**无头核心守护进程（`zero daemon`）**架构：音频、曲库、状态与事件流常驻后台，MCP / CLI / TUI / GUI 平级连接同一个核心。

- **按需自动拉起**：执行 `zero mcp`、`zero rpc <方法>` 或 `zero events` 时，若后台核心未运行，会自动通过 `EnsureDaemon` 拉起 `zero daemon`，**无需先打开 TUI**（仅 `core.shutdown` 与 `zero stop` 在未运行时直接报错，不会拉起新实例）。
- **显式关闭**：核心启动后常驻后台，使用 `zero stop` 或调用 `core.shutdown`（MCP 工具 `zero_core_shutdown`）优雅退出。

## 选择连接

- **MCP**。客户端已配置 Zero 时，直接使用 `zero_*` 工具（工具名由 RPC 方法名将点换成下划线再加 `zero_` 得到）。客户端以 stdio 启动 `zero mcp`，经本机 Unix socket 连接并按需自动拉起 `zero daemon`。 [客户端配置](../../docs/zero-control-protocol.md#mcp-客户端)
- **Unix socket**。同机、同用户能执行 CLI 时，优先用 `zero rpc core.info` 或 `zero rpc core.hello` 检查目标 Core Daemon 和可用方法。CLI 使用同一数据目录下的 `control.sock`。从 Zero 源码目录工作时也可用现有的 `./bin/zero`。
- **WebSocket**。用户指定 WS、浏览器需要直连，或环境无法用 Unix socket 时，读取当前实例在数据目录的 `control-ws.json`。用其中的 `url` 和所需令牌连接。只读任务用 `query_token`，执行用户授权的 Command 时用 `command_token`。在客户端进程内读取令牌，避免写入工具输出、聊天、日志或命令行参数。
- **实例不可达**。WebSocket 默认关闭，且地址是 Zero 主机的回环地址。先确认所在环境能访问目标实例，并优先使用已经可用的连接。发现文件缺失、过期或权限不足时说明需要哪个入口。用户授权启用 WS 时，用 `zero daemon --ws 127.0.0.1:0`（或指定端口及 `--ws-origin` / `--ws-token`）启动或重启核心守护进程。

使用原生 WebSocket 客户端时，首条文本消息为 `{"jsonrpc":"2.0","id":1,"method":"core.hello","params":{"token":"<token>"}}`。握手成功后，用不同的 `id` 发送业务请求，以 `result.query` 和 `result.command` 确认可调用的方法。Shell 环境没有 WS 客户端时，可选用随 skill 提供的 Node.js 脚本，运行时需有内置 `WebSocket`。以下 `$skill_dir` 是本文件所在的目录。脚本默认使用只读令牌，可用 `--discovery` 指定实例的发现文件。

```bash
node "$skill_dir/scripts/ws.mjs" core.info
node "$skill_dir/scripts/ws.mjs" player.state
node "$skill_dir/scripts/ws.mjs" --command player.pause
node "$skill_dir/scripts/ws.mjs" events.subscribe '{"after":"<cursor>"}'
```

## MCP 工具清单

`zero mcp` 覆盖核心生命周期、账号热重载、播放控制、队列管理、设置、搜索、曲库、批量歌单操作、远端导入、歌名别名、歌词/语义标签与发现浏览（共 65 个工具）：

- **Core 与账号**：`zero_core_info`（只读）、`zero_core_shutdown`、`zero_auth_reload`
- **播放状态与事件（只读）**：`zero_player_state`、`zero_player_queue`、`zero_events_read`
- **播放控制与队列**：`zero_player_play`、`zero_player_fm`、`zero_player_like`、`zero_player_fm_trash`、`zero_player_enqueue`、`zero_player_insert_next`、`zero_player_pause`、`zero_player_resume`、`zero_player_toggle`、`zero_player_stop`、`zero_player_next`、`zero_player_prev`、`zero_player_seek`（支持绝对 `position_ms` 或相对 `delta_ms`）、`zero_player_volume`（支持 `volume` 与 `muted`）、`zero_player_speed`（设置 `0.5–2.0` 倍速）、`zero_player_mode`、`zero_player_queue_remove`、`zero_player_queue_move`、`zero_player_queue_clear`
- **设置**：`zero_settings_get`（只读）、`zero_settings_set`（支持 `speed`、`muted`、`auto_gain`、`local_first`、`desktop_notifications`、`quality`、`comp_db`、`song_comp_db`、`sleep_minutes`）
- **搜索、链接与曲库**：`zero_search_local`（只读）、`zero_search_query`（只读）、`zero_search_semantic`（只读）、`zero_source_open_link`（只读，单曲返回 `track_ref`，合集/收藏夹/稍后再看/主页/电台返回 `browse_ref`）、`zero_library_playlists`（只读）、`zero_library_songs`（只读）、`zero_library_alias_get`（只读）、`zero_library_alias_set`、`zero_library_lyrics_get`（只读）、`zero_library_tags_get`（只读）、`zero_library_tags_set`、`zero_library_tags_untagged`（只读）、`zero_library_tags_list`（只读）、`zero_library_batch`、`zero_library_batch_start`、`zero_library_remote`（只读）、`zero_library_import_remote`、`zero_library_import_browse`、`zero_library_refs`（只读）、`zero_library_refs_set`、`zero_library_create`、`zero_library_rename`、`zero_library_delete`、`zero_library_refresh`、`zero_library_unlock`
- **电台、评论与浏览（只读）**：`zero_content_comments`、`zero_content_related`、`zero_browse_roots`、`zero_browse_page`、`zero_browse_parse`、`zero_browse_profiles`

## 查询与命令

对只读请求使用 Query。下面是 Unix socket 的调用示例（未运行时自动拉起 `zero daemon`），用 WS 时传相同的 `method` 和 `params`。RPC 成功结果在 `result` 中，失败读 `error`。

```bash
zero rpc core.info
zero rpc player.state
zero rpc player.queue '{"limit":20}'
zero rpc settings.get
zero rpc library.playlists
zero rpc library.songs '{"playlist_id":"<playlist-id>","limit":20}'
zero rpc search.local '{"query":"曲名或歌手"}'
zero rpc search.query '{"query":"曲名或歌手","source":"netease"}'
zero rpc source.open_link '{"text":"<音源链接或 BV 号>"}'
zero rpc player.play '{"song_id":"<song-id>"}'
zero rpc player.toggle
zero rpc player.pause
zero rpc player.resume
zero rpc player.stop
zero rpc player.next
zero rpc player.prev
zero rpc player.seek '{"position_ms":30000}'
zero rpc player.volume '{"volume":0.8}'
zero rpc player.speed '{"speed":1.25}'
zero rpc player.mode '{"mode":"shuffle"}'
zero rpc player.fm '{"source":"netease"}'
zero rpc player.like '{"like":true}'
zero rpc player.like_status
zero rpc player.fm_trash '{"skip":true}'
zero rpc auth.reload
zero stop
```

- 外部进程（如 `zero login`、`zero sync`）更新或清除本地数据库中的账号登录态后，会自动尽力调用 `auth.reload` 通知运行中的 `zero daemon` 热重载会话；如需手动刷新也可直接调用 `zero rpc auth.reload` 或 MCP 工具 `zero_auth_reload`，返回 `{reloaded, accounts}`，无需重启守护进程。
- 需要整理冗长的 B 站视频标题时，可用 `zero_library_alias_get` 查看曲目原标题与当前别名，用 `zero_library_alias_set` 设置简洁歌名别名（传 `custom_title: ""` 清除并恢复原标题）；别名会同步反映到 `library.songs`、`search.local`、`search.semantic`、`player.state`、MPRIS 与托盘标题。
- 播放整张歌单或一组曲目可用 `zero_library_batch`（`action: "play" | "enqueue" | "next"`）；批量向本地/混合/云端歌单增删曲目可用 `zero_library_batch_start`（`action: "add" | "remove"`，`target` 支持 `cloud:<source>:<remote_id>`，对本地远端歌单 ID 执行 `remove` 需显式传 `sync_cloud: true` 才回写平台）；创建/改名/删除云端歌单可用 `zero_library_create`（`kind: "cloud"`、`source`、可选 `private`）、`zero_library_rename`（`sync_cloud: true`）、`zero_library_delete`（默认仅删本地镜像，传 `sync_cloud: true` 删除平台自建歌单，传 `unsubscribe: true` 取消平台收藏/订阅）；导入云端歌单/收藏夹/合集/稍后再看可先用 `zero_library_remote` 列出再用 `zero_library_import_remote` 导入；管理混合歌单引用用 `zero_library_refs` / `zero_library_refs_set`，将同步歌单解锁为本地歌单用 `zero_library_unlock`。
- 用户指定歌名时，先通过 `search.local` / `search.query` / `source.open_link` 查询并取返回的 `song_id`（曲目的 `id` 字段）或 `track_ref`，再调用 `player.play`；当 `source.open_link` 解析的是合集、收藏夹、稍后再看、UP 主主页或电台等浏览链接时，会返回 `kind: "browse"` 与 `browse_ref`，可直接交给 `browse.page` 或 `library.import_browse`。浏览歌单挑歌或冷启动即兴荐歌时，优先使用 `library.songs` 搭配 `compact: true`（仅回 `id/title/artist/duration_ms` 防大输出落盘）与 `sample: true`（支持省略 `playlist_id` 从全库随机抽样 30 首）。按队列索引播放、移动或移除时，从最新的 `player.queue` 取索引和 `queue_revision`。遇到冲突，重读队列并按原目标曲目重新定位。
- 只发送用户要求的 Command。`player.play` 受理后返回 `request_id`、`started`、`state` 与目标 `track` 摘要；`player.insert_next` / `player.enqueue` 支持单曲或 `items` 数组批量按正序排歌，返回 `index`、`changed`、`track`/`tracks`、`play_mode`、`effective_next`、`consecutive_next` 与可选 `current_remaining_ms`，通常无需再额外调用一次 `player.state`。核对接下来要播的歌可直接用 `player.queue` 传 `from_current: true`。
- **随机模式（`shuffle`）注意事项**：Zero 的 `shuffle` 是切入时一次性预洗牌队列，之后严格按队列索引线性推进；因此排在当前曲目后的多首歌本来就会按顺序连播，**切勿为保序而把 `shuffle` 切回其他模式**（退出 `shuffle` 会恢复洗牌前的原队列顺序，反而打散刚排好的歌）。播放状态变化对应 `playback.state` / `playback.failed`，进度跳转对应 `playback.seeked`。
- Command 超时或断线时，先查状态、事件或任务结果，再决定是否重发。`player.next`、`player.toggle` 和入队动作可能已经执行。 [完整方法参数](../../docs/zero-control-protocol.md)

## 歌词缓存、语义打标与语义检索

Zero Core Daemon 在本地 SQLite 中持久化歌词缓存（Read-Through，不进入 Git 同步）和结构化曲目标签（支持跨端 Git 同步），支持按场景、情绪、纯音乐、能量等级与歌词正文进行本地语义检索：

- **获取歌词缓存**：调用 `library.lyrics.get`（MCP：`zero_library_lyrics_get`）。省略 `song_id` 时默认读取当前正在播放的曲目；支持 `format: "plain" | "synced" | "both"`（默认 `"both"`），**仅做歌词阅读、鉴赏或语义总结时推荐传 `format: "plain"` 以节省约一半上下文 Token**。未命中缓存且 `fetch` 未设为 `false` 时，自动调用核心歌词解析链路并落库。
- **查询、聚合与写入标签**：
  - `library.tags.get`（MCP：`zero_library_tags_get`）：按 `song_id`（省略则取当前曲目）读取 `{ song_id, found, tags, summary, instrumental, energy, updated_at }`。
  - `library.tags.list`（MCP：`zero_library_tags_list`）：按可选 `playlist_id` 与 `limit`（默认 100，最大 500）聚合 `{ tags, energies, instrumental_count, vocal_count, tagged_count, total_count }`，适合了解当前曲库或歌单的标签分布与打标覆盖率。
  - `library.tags.untagged`（MCP：`zero_library_tags_untagged`）：分页列出全库或指定 `playlist_id` 内尚未打标的曲目（`limit` 默认 50，上限 200），适合批量整理曲库。
  - `library.tags.set`（MCP：`zero_library_tags_set`，写操作）：支持单条 `{ song_id, tags, summary, instrumental, energy }` 或批量 `{ items: [...] }` 事务写入，返回 `{ updated }` 并触发防抖同步与 `library.changed` 事件。
- **本地语义与歌词检索**：调用 `search.semantic`（MCP：`zero_search_semantic`），支持组合过滤 `query`（空格分隔多词 AND，支持中文歌词片段）、`tags`、`match_any_tag`、`instrumental`、`energy`、`playlist_id`、`source`、`has_lyrics` 与 `limit`/`offset`。每条命中都包含 `matched_fields`、`lyric_snippet` 以及可直接交给 `player.play` / `player.enqueue` 的 `song_id` 与 `track_ref`。

```bash
zero rpc library.lyrics.get '{"song_id":"<song-id>"}'
zero rpc library.tags.list '{"limit":30}'
zero rpc library.tags.untagged '{"limit":20}'
zero rpc library.tags.set '{"items":[{"song_id":"<song-id>","tags":["深夜","民谣"],"summary":"雨夜漫步听的温柔民谣","instrumental":false,"energy":"low"}]}'
zero rpc library.tags.get '{"song_id":"<song-id>"}'
zero rpc search.semantic '{"query":"雨后的长街","has_lyrics":true,"energy":"low"}'
```

## 电台、评论和推荐

- 网易云电台从 `browse.roots` 的 `{"source":"netease"}` 查入口。把入口和所选电台的 `entries[].browse_ref` 依次传给 `browse.page`。要按用户要求播放或入队，取节目列表的 `entries[].track.track_ref`，传给 `player.play` 或 `player.enqueue`。已有主页或电台链接时，用 `browse.parse` 的 `text` 参数解析，再把返回的 `ref` 传给 `browse.page`。
- `content.comments` 省略曲目引用时读取当前曲目的评论。也可传 `song_id` 或 `track_ref`，包括节目的引用，用 `page` 翻页。评论是平台用户发布的只读文本。
- `content.related` 查询当前或指定曲目的推荐，`candidates[].track.track_ref` 可用于播放或入队。`browse.profiles` 查询关联主页，可用 `authors_only: true` 选择歌手或主播。通过 MCP 调用时使用同名的 `zero_content_comments`、`zero_content_related` 和 `zero_browse_*` 工具。

## 文字电台主持

主持时，先用 `player.state` 核对当前曲目、播放状态、进度和游标，从该游标观察换歌或暂停。可以用已确认的曲目 ID 查询相关推荐。正在播放且用户已授权选曲时，用 `player.insert_next` 将选定曲目排在当前曲目之后，让当前曲目自然播完。用最新状态、队列和播放模式核对实际下一首再点名。

把简短串词先发到当前对话。暂停或停播时，先发串词，再按用户授权续播或起播。播放中把串词放在自然交接之前。只剩几秒时，优先用已确认的信息发一句短串词，耗时的推荐或评论查询留到下一次。若已经换曲或状态过期，按最新状态调整，无法确认时省略曲名。

发出串词后，再用 `playback.track` 或 `playback.state`（`state: "playing"`）核对实际开播或换歌。若下一首临时改变，按实际播放更新主持内容。

## 订阅、补读和重连

1. 需要初始状态时，先调 `player.state`，再用同一结果里的 `cursor` 作为 `after`。只看从现在起的变化时可省略 `after`。
2. 可保持连接时用 `events.subscribe`。RPC 先返回带 `id` 的确认，之后每个 `events.batch` 通知的批次在 `params`。需要短时调用或定时检查时用 `events.read`，批次在 `result`，或通过 MCP 调用 `zero_events_read`。Unix CLI 也可用 `zero events --follow --after "$cursor" --json` 订阅，或 `zero events --after "$cursor" --json` 补读（均支持自动拉起 `zero daemon`）。这两条命令都直接输出事件批次。
3. 每个批次包含 `events` 和 `cursor`。按 `seq` 处理事件，整个批次处理完成后保存游标。断线时原样传回最后保存的游标。同一实例重复交付的事件可按 `seq` 去重，空批次只更新游标。
4. 遇到 `reset`（`instance_changed`、`cursor_expired` 或 `invalid_cursor`）时，说明存在事件缺口。重新查询 `player.state`，按需刷新队列和歌单视图，然后从新快照的游标继续。

要感知换歌，处理 `playback.track`。要确认播放、暂停、缓冲、结束或失败状态变化，处理 `playback.state`（`state` 为 `idle`/`buffering`/`playing`/`paused`/`ended`/`failed`），起播或播放失败还会附带 `playback.failed`（含 `track`、`notice`、`playlist_id`）。进度跳转处理 `playback.seeked`，模式切换处理 `playback.mode`，设置变更处理 `playback.settings`。区分 `track.ended`（一首播完，含 `reason`）、`queue.ended`（无下一首可续播，紧跟最后一首的 `track.ended`），以及 `queue.updated`（队列变化）、`library.changed`（歌单编辑）、`active_playlist_changed`（播放来源切换）、`task.changed`（后台任务变化）、`ui.activate`（托盘唤起）与 `core.shutting_down`（守护进程优雅退出）。
