# 概览

## 背景

zero-beat 是一个 Go 写的多源音乐播放器，拥有完整的曲库、歌单、搜索、登录、下载、歌词与跨设备同步能力。在 v1 端分工中：

- **桌面端** = **Core Daemon + TUI + MCP + CLI**：统一承接桌面后台播放、音频输出、MPRIS、系统托盘与 AI 工具链；
- **移动端** = **`mobile/` 客户端**：面向没有终端环境的移动设备，提供触屏交互、后台持续播放、系统媒体通知与锁屏控制。

GUI 的目标不是替代 TUI，也不再交付桌面 GUI（详见 [ADR-0001](decisions/0001-targets.md) 2026-12-23 修订）。当前以 **Android 为 P0 交付目标**，不优先考虑 iOS，同时在架构上保留未来向其他移动端扩展的余地。历史桌面规划文档 [10-windows](10-windows.md) 与 [11-macos](11-macos.md) 已归档保留。

Android APK 在本仓库使用 `mobile-v*` 标签发布（早期 v0.1.x 测试包记录保留在发布说明中）；桌面端（Core Daemon + TUI + MCP + CLI）由本仓库的 `v1.x.y` 标签发布。评论、相关推荐、主页与播客电台已在共享核心、TUI 和移动端接入。 [Releases](https://github.com/Sheyiyuan/zero-beat/releases) [桌面 TUI 稳定版](https://github.com/Sheyiyuan/zero-beat/releases/latest)

## 目标用户与场景

- 在 Android 手机上听 B 站/网易云与本地音乐，锁屏/通知里能控制，通勤时离线听已下载的歌；
- 同时是桌面端（Core Daemon + TUI + MCP + CLI）用户：手机与桌面通过 Git 同步仓库保持歌单、歌词偏移与单曲增益一致。

## 目标（移动端）

- Android（P0）：曲库、歌单、搜索、队列、播放、歌词、扫码登录、离线下载、Git 同步、后台播放、媒体通知/锁屏、本地音乐访问与导出。
- 内容浏览：评论、B 站相关推荐、网易云相似歌曲、用户／歌手主页、公开歌单、播客电台与节目播放；复用 core 可选接口，通过 Session / RPC 提供给 Flutter。
- Android 下载：Go 共享传输，原生 libav 无损封装并写入歌名／歌手／专辑元数据，无需外部 `ffmpeg` 可执行文件（[ADR-0009](decisions/0009-android-download.md)）。
- 数据与同步：移动端在应用沙箱内保存独立 SQLite 数据；与桌面端共用 core 同步格式，新建 v3、兼容已有 v2 加密仓库；写入后受支持的桌面 TUI / Core 能正常读取。
- 播放：保留自动响度均衡（loudnorm）、全局/单曲增益、片段播放、断点续播、预取与失败重试。

## 非目标

- 桌面 GUI（Linux / macOS / Windows）：不再交付，桌面端统一由 Core Daemon + TUI + MCP + CLI 承担（历史归档见 [10-windows](10-windows.md)、[11-macos](11-macos.md)）。
- iOS：当前不优先，不编译、不适配、不测试，仅保留未来移动扩展余地。
- 替换 TUI，或让 TUI 变成 GUI 的客户端。
- 外部播放器投送、Android Auto。
- HLS/DASH 清单及不完整媒体碎片的下载。
- 插件系统、主题商店、在线歌词编辑。

## 兼容承诺

| 契约 | 承诺 |
| --- | --- |
| sync 仓库 | 保留 v2 歌单／注释字段与单位；元数据由 core 管理，新仓库 v3 支持无口令初始化，已有 v2 加密仓库兼容；不承诺未知字段透传，写前严格校验 |
| SQLite | 仅由 Go 核心在应用沙箱内打开和迁移；Flutter 不直接读写 |
| 数据目录 | Android 使用应用沙箱目录，与桌面端不共享本地目录，跨端只通过 Git 同步仓库互通 |
| 交互与键位 | 桌面 TUI `keymap.toml` 保持原语义；移动端 GUI 采用触控优先设计 |
| 宿主机原生测试 | Linux 宿主机保留 `scripts/build-lib.sh` 构建 `libzero.so` 与 `scripts/test-native-interop.sh` 互通测试，仅作自动化测试设施 |
| 无障碍与 Agent 操控 | 移动端稳定语义标识（`zb.*`）、自定义动作与断连冻结语义保持向后兼容，详见 [19-accessibility-agent-contract](19-accessibility-agent-contract.md) |

## 术语

| 术语 | 含义 |
| --- | --- |
| **core** | Go 核心；Android 与宿主机原生测试均编为 `libzero.so`，在 App / 测试进程内运行 |
| **engine** | Dart 侧音频引擎，封装 media_kit/libmpv，实现 Go `player.Engine` 的远端版本 |
| **controller** | Go `player.Controller`，负责队列、模式、预取、重试、持久化 |
| **repo** | 同步用的 git 仓库（`sync/repo`），跨设备唯一契约 |
| **device state** | 队列、下载、音量、模式、外观偏好等只跟设备走的数据 |
| **桌面端** | 集成仓库发布的 Core Daemon + TUI + MCP + CLI |

## 设计原则

1. **单一数据源**：SQLite 和 sync 仓库只由 Go 核心写；Flutter 只通过 RPC 读写业务数据。
2. **播放决策留在 Go**：复用 `player.Controller`；session 保留异步请求号和重试预算，RPC 事件带播放代次，补跨语言乱序/超时测试。
3. **播放输出留在 Dart**：解码、输出设备、音频焦点、通知、锁屏、后台，全部交给移动端平台生态。
4. **模块边界**：GUI 只依赖公开 `session` / `sync`，核心依赖树不含 oto/Bubble Tea；不复制同步代码（见 [ADR-0006](decisions/0006-module-boundary.md)）。
5. **平台差异用 build tag 和依赖注入解决**，不向业务层泄漏平台细节，同时保留未来移动扩展余地。
6. **以真机和自动化回归为准**：先验证播放协议、后台/loudnorm、Android 离线下载、go-git 分叉合并与宿主机 TUI/GUI 互通，不将原型通过视为产品完成。

## 成功标准

- 手机锁屏 30 分钟播放不中断，通知/耳机键可控；
- 手机在无外部 ffmpeg 的环境完成两音源支持样本的下载、封装、取消/续传与飞行模式播放；
- 手机与桌面端同步后，可同步歌单、歌词偏移、单曲补偿一致；分叉合并保留双方祖先，再次同步无内容变化；
- 同一首歌在移动端 GUI 与桌面端上的响度听感接近（A/B 主观 + 响度计）；
- 断网/换网/链接过期时至多自动重试一次；仍失败则停止并提示。快速切歌不会被旧解析/事件覆盖；RPC 断线后停止旧播放，重连不自动起播。
