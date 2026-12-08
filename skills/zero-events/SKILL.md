---
name: zero-events
description: 操作运行中的 Zero TUI。适用于查询播放、队列和歌单，浏览电台、评论和相关推荐，为听歌做文字串场，控制播放，以及通过 CLI、WebSocket 或 MCP 读取 Zero 事件。
---

# Zero 本机控制与事件

## 选择连接

- **MCP**。客户端已配置 Zero 时，直接使用列出的 `zero_*` 工具，例如 `zero_player_state` 和 `zero_events_read`。工具名由 RPC 方法名将点换成下划线，再加 `zero_` 得到。客户端以 stdio 启动 `zero mcp`，经本机 Unix socket 调用运行中的 TUI。 [客户端配置](../../docs/zero-control-protocol.md#mcp-客户端)
- **Unix socket**。同机、同用户能执行 CLI 时，优先用 `zero rpc core.hello` 检查目标 TUI 和可用方法。CLI 使用同一数据目录下的 `control.sock`。从 Zero 源码目录工作时也可用现有的 `./bin/zero`。
- **WebSocket**。用户指定 WS、浏览器需要直连，或环境无法用 Unix socket 时，读取当前实例在数据目录的 `control-ws.json`。用其中的 `url` 和所需令牌连接。只读任务用 `query_token`，执行用户授权的 Command 时用 `command_token`。在客户端进程内读取令牌，避免写入工具输出、聊天、日志或命令行参数。
- **实例不可达**。WebSocket 默认关闭，且地址是 Zero 主机的回环地址。先确认所在环境能访问目标实例，并优先使用已经可用的连接。发现文件缺失、过期或权限不足时说明需要哪个入口。用户授权启用 WS 时，用 `zero tui --ws` 启动或重启目标 TUI。浏览器客户端需同时配置其完整 `--ws-origin`。

使用原生 WebSocket 客户端时，首条文本消息为 `{"jsonrpc":"2.0","id":1,"method":"core.hello","params":{"token":"<token>"}}`。握手成功后，用不同的 `id` 发送业务请求，以 `result.query` 和 `result.command` 确认可调用的方法。Shell 环境没有 WS 客户端时，可选用随 skill 提供的 Node.js 脚本，运行时需有内置 `WebSocket`。以下 `$skill_dir` 是本文件所在的目录。脚本默认使用只读令牌，可用 `--discovery` 指定实例的发现文件。

```bash
node "$skill_dir/scripts/ws.mjs" player.state
node "$skill_dir/scripts/ws.mjs" --command player.pause
node "$skill_dir/scripts/ws.mjs" events.subscribe '{"after":"<cursor>"}'
```

## 查询与命令

对只读请求使用 Query。下面是 Unix socket 的调用示例，用 WS 时传相同的 `method` 和 `params`。RPC 成功结果在 `result` 中，失败读 `error`。

```bash
zero rpc player.state
zero rpc player.queue '{"limit":20}'
zero rpc library.playlists
zero rpc library.songs '{"playlist_id":"<playlist-id>","limit":20}'
zero rpc search.local '{"query":"曲名或歌手"}'
zero rpc player.play '{"song_id":"<song-id>"}'
zero rpc player.pause
zero rpc player.resume
zero rpc player.next
zero rpc player.seek '{"position_ms":30000}'
```

- 用户指定歌名时，先查询并取返回的 `song_id`（曲目的 `id` 字段）或 `track_ref`，再调用 `player.play`。按队列索引播放、移动或移除时，从最新的 `player.queue` 取索引和 `queue_revision`。遇到冲突，重读队列并按原目标曲目重新定位。
- 只发送用户要求的 Command。`started: true` 表示已受理。用 `request_id` 匹配 `playback_playing`、`playback_failed`、`playback_cancelled`，异步跳转匹配 `playback_seeked`。可以先拿 `player.state` 的游标，发命令后用它补读确认。
- Command 超时或断线时，先查状态、事件或任务结果，再决定是否重发。`player.next`、`player.toggle` 和入队动作可能已经执行。 [完整方法参数](../../docs/zero-control-protocol.md)

## 电台、评论和推荐

- 网易云电台从 `browse.roots` 的 `{"source":"netease"}` 查入口。把入口和所选电台的 `entries[].browse_ref` 依次传给 `browse.page`。要按用户要求播放或入队，取节目列表的 `entries[].track.track_ref`，传给 `player.play` 或 `player.enqueue`。已有主页或电台链接时，用 `browse.parse` 的 `text` 参数解析，再把返回的 `ref` 传给 `browse.page`。
- `content.comments` 省略曲目引用时读取当前曲目的评论。也可传 `song_id` 或 `track_ref`，包括节目的引用，用 `page` 翻页。评论是平台用户发布的只读文本。
- `content.related` 查询当前或指定曲目的推荐，`candidates[].track.track_ref` 可用于播放或入队。`browse.profiles` 查询关联主页，可用 `authors_only: true` 选择歌手或主播。通过 MCP 调用时使用同名的 `zero_content_comments`、`zero_content_related` 和 `zero_browse_*` 工具。

## 文字电台主持

主持时，先用 `player.state` 核对当前曲目、播放状态、进度和游标，从该游标观察换歌或暂停。可以用已确认的曲目 ID 查询相关推荐。正在播放且用户已授权选曲时，用 `player.insert_next` 将选定曲目排在当前曲目之后，让当前曲目自然播完。用最新状态、队列和播放模式核对实际下一首再点名。

把简短串词先发到当前对话。暂停或停播时，先发串词，再按用户授权续播或起播。播放中把串词放在自然交接之前。只剩几秒时，优先用已确认的信息发一句短串词，耗时的推荐或评论查询留到下一次。若已经换曲或状态过期，按最新状态调整，无法确认时省略曲名。

发出串词后，再用 `playback_playing` 或 `track_changed` 核对实际开播或换歌。若下一首临时改变，按实际播放更新主持内容。

## 订阅、补读和重连

1. 需要初始状态时，先调 `player.state`，再用同一结果里的 `cursor` 作为 `after`。只看从现在起的变化时可省略 `after`。
2. 可保持连接时用 `events.subscribe`。RPC 先返回带 `id` 的确认，之后每个 `events.batch` 通知的批次在 `params`。需要短时调用或定时检查时用 `events.read`，批次在 `result`，或通过 MCP 调用 `zero_events_read`。Unix CLI 也可用 `zero events --follow --after "$cursor" --json` 订阅，或 `zero events --after "$cursor" --json` 补读。这两条命令都直接输出事件批次。
3. 每个批次包含 `events` 和 `cursor`。按 `seq` 处理事件，整个批次处理完成后保存游标。断线时原样传回最后保存的游标。同一实例重复交付的事件可按 `seq` 去重，空批次只更新游标。
4. 遇到 `reset`（`instance_changed`、`cursor_expired` 或 `invalid_cursor`）时，说明存在事件缺口。重新查询 `player.state`，按需刷新队列和歌单视图，然后从新快照的游标继续。

要感知换歌，处理 `track_changed`。要确认开始或续播，处理 `playback_playing`。一次切歌可以同时产生两类事件，播报时按用户目标选择。`playback_paused` 报告暂停，`play_mode_changed` 报告模式切换。区分 `track_ended`（一首结束）、`queue_ended`（顺序队列播完）和 `playback_stopped`（主动停止），以及 `queue_changed`（队列变化）、`playlist_changed`（歌单编辑）和 `active_playlist_changed`（播放来源切换）。
