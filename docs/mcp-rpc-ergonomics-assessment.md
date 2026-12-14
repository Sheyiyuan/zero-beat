# Zero MCP 与 RPC 调用体验评估及优化建议

> **评估背景**：基于一次真实 Agent 交互链路（本地搜歌 → 起播 → 获取歌词并鉴赏 → 插队下一首 → 获取下一首歌词并鉴赏）中的实际调用日志与源码核对，整理当前 MCP / CLI / Daemon RPC 链路的可优化项。
> **评估日期**：2026-12-14

---

## 1. 现状复盘（真实调用链路）

本次测试包含 3 个典型用户指令：
1. **“播放《残月》并分析鉴赏其歌词”**
   - `zero rpc search.local`（沙箱失败 → 提权审批重试）
   - `zero_player_play`（MCP，成功，返回 `{request_id: 1, started: true}`）
   - `zero rpc library.lyrics.get`（沙箱失败 → 提权审批重试）
   - `zero_player_state`（MCP，二次确认已起播）
2. **“下一首播放《理想挽歌》”**
   - `zero rpc search.local`（沙箱失败 → 提权审批重试）
   - `zero_player_insert_next`（MCP，成功，返回 `{changed: true, index: 51}`）
   - `zero_player_state`（MCP，确认当前曲目剩余时间与播放模式）
3. **“同样鉴赏一下（《理想挽歌》歌词）”**
   - `zero rpc library.lyrics.get`（沙箱失败 → 提权审批重试）

**核心观察**：
- 本应 100% 在 MCP 内静默完成的 3 轮听歌交互，实际产生了 **4 次沙箱只读报错 + 4 次用户审批打断 + 2 次额外的 `player.state` 确认往返**，且歌词返回体因同时携带两份文本导致上下文 token 翻倍。

---

## 2. 发现的问题与优化建议

### P0｜MCP 客户端工具集滞后 / 暴露不完整，导致被迫回退 CLI

- **现象**：
  - 源码 `zero-beat-tui/cmd/zero/mcp.go` 中已完整注册了 42 个工具（包含 `search.local`、`search.query`、`search.semantic`、`library.lyrics.get` 等），与 `skills/zero-events/SKILL.md` 描述一致。
  - 但实际运行态 MCP 会话中仅暴露了 **15 个旧工具**（`browse_*`、`content_*`、`events_read` 及部分 `player_*`），缺少最高频的搜歌与歌词工具，导致 Agent 被迫退回 `zero rpc` CLI。
- **可能原因**：
  1. 宿主机 MCP 客户端连接的是旧版 `/usr/bin/zero` 二进制，或升级后未重启/重载 MCP server 进程；
  2. 客户端侧手动配置了工具白名单/裁剪列表，且未包含新加入的 `search_*` 与 `library_*`。
- **优化建议**：
  1. **发布与升级链路**：升级 `zero` 二进制后，在文档或安装提示中明确提醒重启 MCP 客户端 / 重载 `zero mcp` 进程；`zero_core_info` 可同时返回 `mcp_tool_count` 或协议版本，方便快速排查“二进制已更新但 MCP 进程仍为旧版”的问题。
  2. **若客户端侧需要精简工具集**：优先保证 **`search.local`、`search.query`、`search.semantic`、`library.lyrics.get`** 处于默认启用集，其日常使用频率远高于 `browse_*`（电台浏览 4 件套）。

---

### P1｜CLI 客户端路径无条件触发 `os.MkdirAll`，加剧只读沙箱摩擦

- **代码位置**：`zero-beat-core/config/config.go`（`DataDir()` 第 31 行）
  ```go
  if err := os.MkdirAll(dir, 0o700); err != nil {
      return "", fmt.Errorf("config: 创建数据目录: %w", err)
  }
  ```
- **现象**：
  - 任何 CLI 命令（包括纯只读的 `zero rpc search.local` / `zero rpc library.lyrics.get`）在连接 `control.sock` 前都会调用 `config.DataDir()`，触发 `os.MkdirAll`。
  - 在只读文件系统或受限沙箱环境下，即使数据目录与 `control.sock` 已经存在，也会直接报 `config: 创建数据目录: mkdir ~/.config/zero-beat: read-only file system`。
- **优化建议**：
  - 将路径解析与目录创建解耦：
    - 提供只读的 `config.DataDirPath() (string, error)`（仅计算路径，不执行写操作），供 `zero rpc` / `zero events` / `zero stop` 等客户端连接已运行的 daemon 时使用；
    - 仅在真正需要拉起 `zero daemon` 或初始化数据库时调用 `EnsureDataDir()` 执行 `os.MkdirAll`。

---

### P1｜`library.lyrics.get` 返回体冗余，Agent 上下文 Token 消耗翻倍

- **代码位置**：`zero-beat-core/daemon/rpc_semantic.go`（`rpcLyricsGetParams` / `rpcLyricsGetResult`）
- **现象**：
  - 当前 `library.lyrics.get` 无论调用方是否需要时间轴，都会同时返回完整的 `plain_text` 和 `synced_lrc` 两份正文，单首歌词体积几乎翻倍。
  - 在歌词鉴赏、情绪打标、语义总结等 Agent 场景中，`synced_lrc` 的时间戳完全属于噪音。
- **优化建议**：
  - 在 `rpcLyricsGetParams`（以及 MCP `mcpLibraryLyricsGetInput`）中新增可选参数：
    ```json
    {
      "song_id": "netease:3424464275:1",
      "format": "plain" // 可选: "plain" | "synced" | "both"，默认 "both" 保持向后兼容
    }
    ```
  - 并在 MCP 工具描述中提示 Agent：仅做歌词阅读/分析时传 `format: "plain"`，需按时间轴定位时再传 `synced` 或 `both`。

---

### P2｜播放控制类 RPC 返回信息过少，迫使 Agent 多打一次 `player.state`

- **代码位置**：`zero-beat-core/daemon/rpc_player.go`（`playerAccepted`、`handlePlayerPlay`、`handlePlayerInsertNext`）
- **现象**：
  - `player.play` 仅返回 `{"request_id": 1, "started": true}`；
  - `player.insert_next` 仅返回 `{"changed": true, "index": 51}`。
  - 为了准确向用户汇报“是否真的开始播放了”“当前还剩多久”“插队曲目信息”，Agent 每次执行完控制命令后几乎都必须额外追加一次 `player.state` 调用。
- **优化建议**：
  1. **`player.insert_next` / `player.enqueue` 附带轻量上下文**：在返回值中补充被插入曲目的简略元信息（`track`）、当前播放模式（`mode`）以及当前曲目的剩余时长/进度摘要（可选），省去二次查询。
  2. **`player.play` 增加可选短等待（或返回目标曲目摘要）**：至少在异步受理时一并返回解析出的目标 `track` 元信息；如条件允许，可支持短超时（如 300ms）等待起播确认，超时则降级返回 `started: true`。

---

### P2｜`shuffle` 模式下 `player.insert_next` 的行为语义不透明

- **现象**：
  - 当播放器处于 `mode: "shuffle"` 时，调用 `player.insert_next` 仅返回 `{"changed": true, "index": 51}`。
  - 从返回值无法直接判断：在随机模式下，下一首切歌时是否保证优先播放刚插入的 `index: 51`，还是仍会按随机顺序跳过。
- **优化建议**：
  - 在 `player.insert_next` 的返回结果中显式增加 `play_mode` 与 `effective_next`（布尔值，明确告知该曲目是否会在当前播放模式下作为实际下一首播放），避免 Agent 猜测并向用户做出错误承诺。

---

## 3. 优先级与落地清单

| 优先级 | 优化项 | 涉及模块 | 预期收益 |
| :--- | :--- | :--- | :--- |
| **P0** | 确保运行态 `zero mcp` 与最新二进制同步，默认暴露 `search_*` 与 `library.lyrics.get` | `zero-beat-tui/cmd/zero/mcp.go` / 部署环境 | 彻底打通纯 MCP 闭环，消除 CLI 回退与沙箱审批打断 |
| **P1** | 拆分 `DataDirPath()` 与 `EnsureDataDir()`，只读 RPC 客户端不盲目 `MkdirAll` | `zero-beat-core/config/config.go` | 提升受限/只读环境下 CLI 客户端的健壮性 |
| **P1** | `library.lyrics.get` 增加 `format: "plain" \| "synced" \| "both"` 参数 | `zero-beat-core/daemon/rpc_semantic.go`、`mcp.go` | 歌词场景减少 ~50% 工具返回 Token 消耗 |
| **P2** | `player.insert_next` 返回 `play_mode`、`effective_next` 与轻量曲目摘要 | `zero-beat-core/daemon/rpc_player.go` | 减少多余的 `player.state` 往返，消除 `shuffle` 模式语义歧义 |
| **P2** | `player.play` 返回目标曲目摘要（及可选短等待起播状态） | `zero-beat-core/daemon/rpc_player.go` | 降低 Agent 确认起播状态的调用轮次 |
