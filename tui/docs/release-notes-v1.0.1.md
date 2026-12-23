# v1.0.1 更新说明

Zero v1.0.1 围绕真实 AI DJ / Agent 调用反馈，重点优化了 MCP 与 Daemon RPC 的人体工学、上下文 Token 效率与受限环境健壮性。

## MCP 与 RPC 优化

- **只读客户端路径解耦**：`zero rpc`、`zero events`、`zero mcp`、`zero stop` 等客户端改用只读 `config.DataDirPath()`，连接已运行的 `zero daemon` 时不再盲目执行 `os.MkdirAll`，消除只读沙箱下的目录创建报错。
- **歌词返回格式裁剪（省 ~50% Token）**：`library.lyrics.get`（MCP：`zero_library_lyrics_get`）新增可选参数 `format: "plain" | "synced" | "both"`（默认 `"both"` 保持向后兼容），歌词阅读与鉴赏时传 `"plain"` 即可省略冗余时间轴。
- **批量排歌与丰富返回体**：
  - `player.insert_next` 与 `player.enqueue` 支持单曲或 `items` 数组批量按传入正序排歌，返回 `track` / `tracks`、`inserted_count`、`play_mode`、`effective_next`、`consecutive_next` 与 `current_remaining_ms`，减少多余的 `player.state` 往返并明确 `shuffle` 预洗牌顺序连播语义。
  - `player.play` 受理返回中附带目标 `track` 与 `state`。
- **从当前位置查看队列**：`player.queue` 新增 `from_current: true`，直接以当前播放曲目为起点分页返回后续排歌。
- **精简曲库输出与随机抽样**：
  - `library.songs` 与 `search.local` 支持 `compact: true`（仅返回 `id`、`title`、`artist`、`duration_ms`），避免大歌单输出撑爆 Agent 上下文。
  - `library.songs` 支持 `sample: true`（可省略 `playlist_id` 从全库随机抽样，默认 30 首），解决语义标签冷启动与即兴荐歌需求。
