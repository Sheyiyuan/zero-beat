# Zero v1 架构蓝图（Linux 优先 · AI Native）

> `main` 分支自 `v0-main` 切分后进入 **v1.x** 开发线。v0.8.x 稳定版及 Android GUI 测试线保留在 `v0-main` 分支与 [v0 文档](https://sheyiyuan.github.io/zero-beat/v0/)。

## 核心定位

v1 将播放器拆分为**无头音频内核（Core Daemon）**与**四个完全平级的交互入口**：

```text
                ┌─ zero tui   (终端前端：随时 attach / detach，关窗不断音)
                ├─ zero gui   (Linux 桌面前端：不再与 TUI 互斥)
zero daemon ────┼─ zero mcp   (AI / Agent 一等入口：无需人先开 TUI)
(Core + Audio   └─ zero cli   (zero rpc / zero events / zero play 脚本入口)
 + MPRIS + SNI)
```

## 职责边界

### 1. Core Daemon（`zero daemon`）

- **状态与业务**：持有 `session.Session`、`player.Controller`、SQLite `store`、多音源解析（B 站 / 网易云 / 本地库）、歌词与 Git 同步。
- **音频引擎**：统一由 Core 持有音频解码与输出（`ffmpeg` + `oto` / 响度均衡），前端不再各自维护播放引擎。
- **Linux 系统集成**：
  - **系统媒体（MPRIS）**：通过 `zero-beat-core/sysmedia` 经 D-Bus 对接桌面媒体面板与媒体键。
  - **系统托盘（SNI）**：通过纯 D-Bus（`StatusNotifierItem` + `DBusMenu`）提供托盘图标、播放状态、快捷控制以及「退出核心（`core.shutdown`）」入口，无需依赖 GTK/Flutter 窗口循环。
- **统一控制面**：通过本机 Unix socket（及可选 `--ws`）对外提供 JSON-RPC Query/Command 与带 `seq`/`cursor` 的事件流。

### 2. 生命周期约定

- **按需拉起**：任意入口（`zero tui`、`zero gui`、`zero mcp`、`zero rpc`）启动时检查控制端点；若核心未运行，则自动拉起 `zero daemon`。
- **后台保活**：关闭 TUI 或退出 GUI 仅断开该前端会话，正在播放的音乐由 Core 继续维持；通过托盘、MPRIS 或重新打开任意前端均可随时接管。
- **退出条件**：收到明确的强制退出指令（托盘菜单 / `core.shutdown`），或所有长连接会话断开且当前处于非播放空闲状态时，Core 优雅释放锁并退出。

### 3. AI Native（MCP + Skill）演进方向

- **全量 MCP 工具覆盖**：在 `v0.8.0` 已有 15 个电台/播放/浏览工具的基础上，补齐 `search.local`、`search.query`、`library.*`、`player.seek`、`player.mode`、`settings.set` 等 RPC 能力的 MCP 映射。
- **无头 AI 电台**：Agent 可直接通过 `zero mcp` 独立拉起后台播放、查询评论与推荐、编排队列并订阅事件游标做串场。

## 与 v0 的数据隔离

v1 开发期如涉及 SQLite 表结构或控制协议的破坏性调整，应使用独立的数据目录与 socket 路径，避免影响日常使用的 `v0-main` 曲库与同步仓库。
