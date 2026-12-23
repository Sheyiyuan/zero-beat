# v1.0.0 更新说明

Zero v1.0.0 正式开启面向 **Linux 桌面** 的 **AI Native** 架构：将音频播放、曲库与系统集成抽离为独立常驻的 **Core Daemon（`zero daemon`）**，使 `zero tui`、`zero mcp`、`zero rpc` / `zero events` 与 Linux 桌面 GUI 成为完全平级的对等入口。

> 如需 v0.8.x 跨平台稳定版（含 macOS / Windows）或 Android GUI 测试线，请切换至 `v0-main` 分支与 [v0 文档](https://sheyiyuan.github.io/zero-beat/v0/)。

## Core Daemon 与 Linux 系统集成

- **独立常驻内核（`zero daemon` / `zero stop`）**：由核心统一持有播放会话、`ffmpeg + oto` 音频引擎、SQLite 曲库、Linux MPRIS 与纯 D-Bus SNI 系统托盘（`StatusNotifierItem` + `DBusMenu`，无需 GTK/Flutter 依赖）。
- **按需自动拉起，显式关闭**：任意入口（`zero tui`、`zero mcp`、`zero rpc`、`zero events`、`zero play`）启动时自动探测并在后台拉起 `zero daemon`；常驻后台仅在托盘「退出」或 `zero stop` / `core.shutdown` 时优雅退出。
- **精准缓冲状态机**：音频引擎在 `ffmpeg` 真正吐出第一帧 PCM 前保持 `buffering`，避免网络建连静音期前端提前读秒后进度回退。

## TUI 薄客户端化与断开策略

- **无锁多开、关窗不断音**：`zero tui` 移除本地单实例锁、音频引擎与 MPRIS，改为直连 `zero daemon` 的薄客户端；关闭终端窗口仅断开连接，后台播放不中断，随时重新 `attach` 无缝恢复进度与歌词。
- **核心断开策略（前端本地配置）**：核心优雅退出前广播 `core.shutting_down` 事件；TUI 通过 `<DataDir>/tui.toml` 中的 `on_core_disconnect`（或 `ZERO_TUI_ON_CORE_DISCONNECT`）支持三种策略：
  - `smart`（默认）：核心主动退出时跟随关闭；意外失联时冻结页面并弹出「重启核心并重连 (`r`) / 关闭窗口 (`q`/`Esc`)」模态菜单。
  - `prompt`：任何断开均冻结弹窗。
  - `quit`：任何断开均直接退出。

## AI Native：42 个 MCP 工具、歌词缓存与语义查找

- **42 个全量 MCP 工具**：`zero mcp` 无需人先开 TUI 即可直接拉起并操控后台核心，覆盖播放控制、队列管理、评论/相关推荐、电台/主页浏览、曲库管理、设置以及歌词与语义检索。
- **本机歌词持久化缓存（`lyric_cache`）**：播过即缓（Read-Through，纯本机不进 Git 同步），切回老歌秒开且支持离线歌词；换绑/解绑歌词自动失效，扫描本地文件夹时顺手缓存同目录 `.lrc` / 内嵌歌词。
- **结构化标签与歌词全文查找**：新增 `library.lyrics.get`、`library.tags.get/set/untagged` 与 `search.semantic`，支持按标签、纯音乐、能量值、歌单以及中文歌词片段组合检索并返回上下文 `lyric_snippet`。

## 数据隔离与同步兼容

- **无损兼容 v0 本机库**：直接读取现有 `~/.config/zero-beat/zero-beat.db`；新增 `ZERO_DATA_DIR` 环境变量支持多环境隔离。
- **同步仓库向后兼容、弃用登录凭证同步**：继续兼容 `v0` 的歌单、混合歌单引用、单曲注释与 `keymap.toml` 同步；v1 明确弃用登录凭证加密同步，遇到旧仓库 `v2`/加密 `v3` 凭证文件时静默忽略并字节级原样保留，不破坏 `v0-main` 设备使用。
- **网易云协议修复**：歌词、歌单详情与电台节目取流全面切至 `weapi`，避免上游 `linuxapi` 网关 502。
