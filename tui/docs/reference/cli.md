# CLI 子命令

`zero` 不带参数即进入终端界面。全部子命令：

```bash
zero                        # 终端界面（等价 zero tui）
zero tui --ws               # 启动终端界面和本机 WebSocket，默认关闭
zero login bilibili         # 只扫码登录 B 站，保存 cookie
zero login netease          # 只扫码登录网易云，保存 cookie
zero play BV1GJ411x7h7      # headless 播放（B 站/网易云），验证音频链路
zero demo [view]            # 打印一帧示例界面（library/search/queue/lyrics/lyricbind/help/login/clip/picker/downloads/menu/about/selection/sync/conflicts/comments/related/profile/radio）
zero frame [选项]           # 读取运行中实例的当前帧（--ansi / --json / --delay / --stable）
zero events [选项]          # 读取播放事件（--after <游标> / --follow / --json）
zero rpc <方法> [JSON]      # 通过 Unix socket 调用结构化接口
zero mcp                    # 为标准 MCP 客户端提供本机 stdio 工具
zero +<按键> [--force]      # 向运行中实例注入按键（键名同 keymap.toml）
zero +type <文本>           # 向当前输入态灌入文本
zero clean-playlists        # 清空已导入的远端歌单，保留本地歌单
zero library add <路径>     # 添加本地文件夹为只读歌单并扫描
zero library list           # 列出文件夹歌单与扫描状态
zero library scan <ID或路径>  # 重新扫描文件夹歌单
zero library remove <ID>    # 移除文件夹歌单（不删音频文件）
zero lyrics show <歌曲ID>   # 打印当前生效的歌词来源与偏移
zero lyrics bind <歌曲ID> <目标>  # 绑定歌词来源（netease:ID / lrclib:ID / 路径 / song:ID）
zero lyrics unbind <歌曲ID> # 解除歌词绑定
zero theme [auto|dark|light]  # 查看/设置深/浅模式
zero theme palette <zero-red|hanpai-blue>  # 选择配色（佐洛红 / 半拍蓝）
zero theme --init|--check     # 生成/校验自定义颜色 theme.toml
zero desktop install        # 注册 Linux 应用菜单入口（含图标；uninstall 移除）
zero download <目标...>     # 下载单曲（-o 目录/文件，-q 档位，-j 并发数）
zero keymap --init          # 生成默认快捷键配置
zero keymap --check         # 校验快捷键配置
zero sync init --remote <url>   # 初始化/加入同步仓库（zero sync 查看全部子命令）
zero sync status|pull|push|conflicts|resolve|key rotate
zero sync --backend auto|cli|gogit pull # 本次调用覆盖同步后端
zero sync accounts on|off   # 开启/关闭本机登录态同步，默认关闭
zero --version              # 打印版本
```

`zero` 不带子命令时可用 `--help` / `-h` 查看用法。

评论、推荐、主页、电台示例和本机控制接口适用于 v0.8.0。`zero play program:2066770638` 或网易云节目链接可播放播客节目。 [v0.8.0 更新说明](../release-notes-v0.8.0.md)

## 本地库与歌词

```bash
zero library add ~/Music/专辑
zero library scan folder-1760000000000000000
zero library remove folder-1760000000000000000
zero lyrics show local:m:94c88d5d59fd276c2cb43f9cb5491f0a:1
zero lyrics bind bilibili:BV1xx411c7mD:1 netease:186016
zero lyrics bind bilibili:BV1xx411c7mD:1 ./晴天.lrc
zero lyrics unbind bilibili:BV1xx411c7mD:1
```

- 歌曲 ID 支持完整 ID（`bilibili:BV1xx411c7mD:1`）或「音源:外部ID[:分P]」简写。
- `lyrics bind` 会先取一次歌词并校验时间轴，取不到就报错且不落库。
- 绑定目标的写法：`netease:<歌曲ID>`、`lrclib:<记录ID>`、`song:<本地歌曲ID>`，或以 `/` `~` `.` 开头的本地 `.lrc` 路径。

## 控制通道

`zero frame` / `zero +<按键>` / `zero +type` 通过本机 Unix socket（`~/.config/zero-beat/control.sock`，0600）驱动正在运行的 TUI，适合脚本或自动化测试驱动界面：

```bash
zero frame --stable 2 --json   # 等画面稳定后输出状态快照 + 纯文本帧
zero +down                     # 注入 down，并打印操作后的帧
zero +space                    # 播放 / 暂停
zero +type "周杰伦"            # 需要先打开搜索框、命令面板等输入态
```

- 只有同一数据目录下正在运行的 TUI 才能连接；没有实例时直接报错。
- `--force` 才允许删除、同步这类默认被拒的按键；`+type` 只接受输入态，避免字符落进全局快捷键。
- `--ansi` 保留颜色；和 `--json` 同用时帧里也保留 ANSI。
- 控制通道目前仅 macOS / Linux 可用。

## 播放事件

`zero events` 从正在运行的 TUI 读取事件，每行输出一个 JSON 对象。首次调用省略 `--after`，返回当前游标和空的 `events`。用 `--after` 补读这个游标之后的事件，用 `--follow` 保持连接并继续接收新事件。

```bash
zero events --json
zero events --after "$cursor" --json
zero events --follow --after "$cursor" --json
```

每批包含 `events` 和 `cursor`。处理成功后保存返回的 `cursor`，在下次读取或断线重连时原样传回。每个事件有 `seq`、`type`、`time` 和 `data`。

| `type` | 含义 |
| --- | --- |
| `track_changed`, `track_ended` | 起播新曲目、曲目自然播完或片段结束 |
| `playback_playing`, `playback_paused` | 开始或恢复播放、播放暂停 |
| `playback_buffering`, `playback_cancelled`, `playback_failed` | 加载曲目、取消起播请求、起播或播放最终失败 |
| `playback_stopped`, `playback_seeked` | 停止播放、跳转生效 |
| `queue_ended` | 顺序播放到队尾 |
| `play_mode_changed` | 播放模式切换 |
| `playback_settings_changed` | 音量、静音、音质等播放设置变化 |
| `queue_changed` | 播放队列发生变化 |
| `playlist_changed` | 曲库歌单发生变化 |
| `active_playlist_changed` | 正在播放的歌单来源切换 |
| `task_changed` | 歌单后台任务状态变化 |

播放模式值为 `list_loop`、`loop_one`、`shuffle` 或 `ordered`。`queue_changed` 的 `data` 含操作 `action` 与当前队列长度 `length`。`playlist_changed` 含 `action`、`playlist_id`、`title` 和 `count`。TUI 内的修改和本机 `zero library` 子命令提交的歌单更新都可触发通知。

每个 TUI 实例在内存里保留最近 256 条事件。实例重启、事件被覆盖或游标无效时，结果中的 `reset` 分别为 `instance_changed`、`cursor_expired` 或 `invalid_cursor`。返回的游标是当前末尾，客户端可从这里继续读取。

## 结构化控制

`zero rpc` 通过本机 Unix socket 发送 JSON-RPC 请求，并输出 JSON-RPC 响应。除 `core.shutdown` 外，若服务未运行，会按需启动 `zero daemon`。`events.subscribe` 会在响应之后继续逐行输出事件通知。

```bash
zero rpc core.hello
zero rpc player.state
zero rpc player.mode '{"mode":"ordered"}'
zero rpc events.subscribe
```

WebSocket 默认关闭。运行 `zero tui --ws` 后，TUI 在本机回环地址上选择一个空闲端口，在数据目录写入 `control-ws.json`，Unix 文件权限为 `0600`。文件包含连接 `url`、只读 `query_token` 和可执行命令的 `command_token`，实例正常退出时清理这份发现文件。

连接后先发送 `core.hello`，在 `params.token` 里放入所需权限对应的令牌。之后可调用同一组方法，订阅事件以 `events.batch` 通知接收。浏览器客户端需在启动 TUI 时用 `--ws-origin` 指定其完整 Origin，例如 `zero tui --ws --ws-origin http://127.0.0.1:3000`。

方法参数、权限与消息格式见[本机控制与事件协议](https://github.com/Sheyiyuan/zero-beat/blob/main/docs/zero-control-protocol.md)。

## MCP 接入

`zero mcp` 由 MCP 客户端以子进程方式启动，通过本机 Unix socket 连接 Zero Core Daemon，无需预先打开 TUI。将客户端的 `command` 配置为 `zero` 的绝对路径，`args` 配置为 `["mcp"]`。Linux 和 macOS 上可使用这一入口。 [MCP stdio 规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/transports#stdio)

- 用 `zero_content_comments` 分页读评论，传根评论的 `id` 字符串作为 `comment_id` 可分页读楼中楼回复。`include_replies: false` 关闭回复预览，`compact: true` 省略作者主页引用。用 `zero_content_related` 获取相关推荐。省略曲目引用时使用当前播放曲目。
- 用 `zero_browse_roots` 查找网易云电台入口，将返回的 `browse_ref` 交给 `zero_browse_page` 浏览电台和节目。节目或推荐的 `track_ref` 可交给 `zero_player_play`、`zero_player_enqueue` 或 `zero_player_insert_next`。
- 用 `zero_player_state` 读取当前状态和游标，用 `zero_events_read` 按游标补读播放事件。

## AI 文字串场

同机的 AI 客户端可用 `zero-events` Skill 观察切歌、了解曲目与推荐，并在用户授权后安排下一首。Skill 在对话中发文字串词，Zero 负责播放和事件反馈。 [Skill 源码](https://github.com/Sheyiyuan/zero-beat/tree/main/skills/zero-events)

## 环境变量

| 变量 | 作用 |
| --- | --- |
| `ZERO_THEME` | 临时指定深浅模式（`auto` / `dark` / `light`），优先级高于数据库里的 `theme` 设置 |
| `ZERO_THEME_PALETTE` | 临时指定配色（`zero-red` / `hanpai-blue`），优先级高于数据库里的 `theme_palette` 设置 |
| `ZERO_MOUSE` | 设为 `0` 关闭鼠标接管，终端自身的右键菜单与拖选恢复 |
| `ZERO_SYSMEDIA` | 设为 `0` 关闭 Linux MPRIS 系统媒体注册 |
| `ZERO_SYNC_BACKEND` | 同步后端 `auto` / `cli` / `gogit`；优先级低于命令行 `--backend`，高于 `sync.toml` |

## 数据位置

| 路径 | 内容 |
| --- | --- |
| `~/.config/zero-beat/zero-beat.db` | SQLite：歌曲、歌单、队列、设置、登录态 |
| `~/.config/zero-beat/control.sock` | TUI 控制通道（仅实例运行时存在，0600） |
| `~/.config/zero-beat/control-ws.json` | 显式开启 WebSocket 后生成的回环地址和访问令牌 |
| `~/.config/zero-beat/keymap.toml` | 自定义快捷键 |
| `~/.config/zero-beat/theme.toml` | 自定义主题颜色（可选，0600） |
| `~/.config/zero-beat/sync.toml` | 同步配置（0600） |
| `~/.config/zero-beat/sync-key` | 派生密钥（0600） |
| `~/.config/zero-beat/sync-token` | HTTPS 令牌兜底（0600，可选） |
| `~/.config/zero-beat/sync/archive/` | 冲突落选版本归档 |
| `~/.config/zero-beat/cache/covers` | 系统媒体面板封面缓存（64 MiB 上限） |
| `~/Music/zero-beat` | 下载目录（`-o` 可覆盖） |

## 实例锁

同一数据目录只允许一个 TUI 实例，锁文件记录 PID；`zero download` / `zero sync` 等 CLI 子命令不占实例锁。

## 相关页面

- 主题、配色与自定义颜色见[主题](../guide/theme.md)。
- 下载参数详解见[下载与本地优先](../guide/download.md)。
- 同步子命令见[跨设备同步](../guide/sync.md)。
