# Zero v1 架构蓝图（Linux 优先 · AI Native）

> `main` 分支自 `v0-main` 切分后进入 **v1.x** 开发线。v0.8.x 稳定版及 Android GUI 测试线保留在 `v0-main` 分支与 [v0 文档](https://sheyiyuan.github.io/zero-beat/v0/)。

## 核心定位

v1 将播放器拆分为**无头音频内核（Core Daemon）**与**四个完全平级的交互入口**：

```text
                ┌─ zero tui   (终端前端：随时 attach / detach，关窗不断音)
                ├─ zero gui   (Linux 桌面前端：纯视图与控制壳，不再与 TUI 互斥)
zero daemon ────┼─ zero mcp   (AI / Agent 一等入口：无需人先开 TUI)
(Core + Audio   └─ zero cli   (zero rpc / zero events / zero play 脚本入口)
 + MPRIS + SNI)
```

## 职责边界

### 1. Core Daemon（`zero daemon`）

- **状态与业务**：持有 `session.Session`、`player.Controller`、SQLite `store`、多音源解析（B 站 / 网易云 / 本地库）、歌词与 Git 同步。
- **音频引擎**：统一由 Core 持有 `ffmpeg` + `oto` 音频解码与输出（含响度均衡）；桌面 GUI 彻底移除 `media_kit`，退化为纯视图与控制客户端。
- **Linux 系统集成**：
  - **系统媒体（MPRIS）**：通过 `zero-beat-core/sysmedia` 经 D-Bus 对接桌面媒体面板与媒体键。
  - **系统托盘（SNI）**：通过纯 D-Bus（`StatusNotifierItem` + `DBusMenu`）提供托盘图标、播放状态、快捷控制以及「退出核心（`core.shutdown`）」入口，无需依赖 GTK/Flutter 窗口循环。
- **统一控制面**：通过本机 Unix socket（及可选 `--ws`）对外提供 JSON-RPC Query/Command 与带 `seq`/`cursor` 的事件流。

### 2. 生命周期与 UI 唤起约定

- **按需拉起，显式退出**：任意入口启动时若核心未运行则自动拉起 `zero daemon`。一旦启动即常驻后台，无论是否播放均不自动退出，仅通过托盘「退出」或 CLI/RPC `core.shutdown` 显式关闭。
- **GUI 窗口与托盘联动**：GUI 默认关窗即退出前端进程（下次点击托盘由 Core 按配置拉起 GUI 或 TUI）；若用户偏好设为“关闭时隐藏”，则 GUI 保持后台连接并由 Core 发送 `ui.activate` 事件唤起。
- **TUI 随时接入**：关闭终端窗口只断开 TUI 客户端，后台播放不中断，可随时重新 `attach`。
- **核心断开策略（前端本地配置）**：Core Daemon 在优雅退出前（托盘「退出」、`core.shutdown` 或信号退出）向所有订阅者广播 `core.shutting_down` 事件。前端断开后的响应策略由 **TUI / GUI 各自在本地配置**（`on_core_disconnect`，不归 Core 管理）：
  - `smart`（默认）：收到 `core.shutting_down` 时跟随关闭前端窗口；若为意外断开/失联，则冻结当前页面并弹出选择菜单（「重启核心并重连」或「关闭窗口」）。
  - `prompt`：无论主动退出还是意外断开，一律冻结页面并弹出「重启核心并重连 / 关闭窗口」菜单。
  - `quit`：无论何种原因断开，一律直接关闭前端窗口。

### 3. AI Native（MCP + Skill）演进方向

- **平级一等入口**：`zero mcp` 与 TUI / GUI / CLI 共用同一套控制面，Agent 可直接通过 MCP 拉起或连接后台核心。
- **全量 MCP 工具覆盖**：在 `v0.8.0` 已有 15 个电台/播放/浏览工具的基础上，补齐 `search.local`、`search.query`、`library.*`、`player.seek`、`player.mode`、`settings.set` 等 RPC 能力的 MCP 映射。

## 数据与同步兼容策略

- **同步仓库原则上向后兼容**：v1 继续兼容 `v0` 的歌单、混合歌单引用、单曲注释与 `keymap.toml` 同步仓库格式。
- **明确弃用登录凭证同步**：v1 不再提供账号登录态的加密同步。遇到旧仓库中已有的加密凭证文件（v2 / 加密 v3）时，v1 静默忽略并保留原文件（不破坏 `v0-main` 设备的继续使用），仅读写歌单/注释/键位快照并提示登录凭证同步已弃用。
- **开发期本机隔离**：v1 开发实验期如涉及 SQLite 表结构或控制协议调整，应使用独立的数据目录与 socket 路径，避免影响日常使用的 `v0-main` 本机库。
- **配置文件归属（文件级隔离）**：Core 与各前端不争抢同一配置文件：
  - **Core（共享领域配置）**：`zero-beat.db`（`settings` 表）、`lyrics.toml`、`sync.toml`。
  - **TUI（终端前端配置）**：`tui.toml`（含 `on_core_disconnect`）、`theme.toml`、`keymap.toml`（`core/sync` 仅出于 v0 仓库兼容透传同步 `keymap.toml`，Core 运行时不依赖它）。
  - **GUI（桌面前端配置）**：`gui_settings.json`（含 `closeAction`、`on_core_disconnect` 等）。
