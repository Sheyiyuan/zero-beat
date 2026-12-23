# zero-beat GUI · 零拍图形客户端

面向移动端的 [zero-beat](https://github.com/Sheyiyuan/zero-beat) 图形客户端（**Android 优先**，不优先考虑 iOS，保留未来移动扩展余地；不再交付桌面 GUI，桌面端由 Core Daemon + TUI + MCP + CLI 承担）。

界面采用 **Flutter** 构建，复用公开 Go `session` SDK 的曲库、搜索、登录、下载、跨设备同步与播放队列决策，音频输出由 Dart 侧的 `media_kit`（libmpv）驱动。

> **发布状态**：Android **`v0.1.2` 测试补丁版**修复网易云歌单加载。安装前请先同步或备份数据，旧版用户需卸载旧 APK 后重新安装。详见 [v0.1.2 发布说明](docs/release-notes-v0.1.2.md)。后续 Android 版本统一在本仓库以 `mobile-v*` 标签发布。 [Releases](https://github.com/Sheyiyuan/zero-beat/releases)
> 移动端已收窄为 Android 优先交付（不再交付桌面 GUI，详见 [ADR-0001](docs/decisions/0001-targets.md)）。桌面端由本仓库的 Core Daemon + TUI + MCP + CLI 经 `v1.x.y` 标签发布。 [桌面 TUI 稳定版](https://github.com/Sheyiyuan/zero-beat/releases/latest)

---

## 界面预览（Android 实机截图）

| 曲库主页（浅色） | 曲库主页（深色） | 正在播放 |
| :---: | :---: | :---: |
| <img src="docs/images/android-home-light.png" width="230" alt="Android 曲库主页浅色主题" /> | <img src="docs/images/android-home-dark.png" width="230" alt="Android 曲库主页深色主题" /> | <img src="docs/images/android-playing.png" width="230" alt="Android 正在播放页面" /> |
| 多音源歌单列表与底部播放栏 | 深色主题、来源图标与环形进度条 | 封面、音源标签、歌词/片段与播放控制 |

| 歌单详情 | 我的与同步 |
| :---: | :---: |
| <img src="docs/images/android-playlist.png" width="230" alt="Android 歌单详情页" /> | <img src="docs/images/android-mine.png" width="230" alt="Android 我的与同步页面" /> |
| 大歌单分页加载、多选批量操作 | 下载管理、Git 自动同步与账号状态 |

---

## 核心特性

- **多音源统一曲库**：支持 B 站、网易云音乐与本地音乐歌单，支持平台歌单导入、混合歌单与大歌单分页读取。
- **歌词与内容浏览**：实时滚动歌词、评论与相关推荐、歌手／UP 主主页、播客电台与节目播放。
- **后台播放与系统媒体控制**：Android 支持后台持续播放、系统媒体通知与锁屏控制（`audio_service`）。
- **Git 跨设备同步**：与 zero-beat TUI 共用同一套同步仓库格式（新建 `meta.v=3`，兼容已有 v2 加密仓库），支持歌单、歌词偏移与单曲增益同步；登录态同步默认关闭，按设备单独启用。
- **离线下载**：Go 核心共享传输，Android 端通过原生 libav 无损封装并写入歌名／歌手／专辑元数据，无需外部 `ffmpeg` 可执行文件。

---

## 快速安装与本地开发

### 安装 Android 测试包（侧载）

当前测试版提供 `arm64-v8a` 调试签名 APK，要求 **Android 7.0（API 24）及以上**：

1. 从 Release 页面下载 `zero-beat-gui-0.1.2-android-arm64-release.apk`（推荐日常测试，体积更小更流畅；如需连接 Flutter DevTools 排障可下载 `-debug.apk`）。
2. 从 v0.1.1 升级时，先同步或备份数据，再卸载旧版。随后在手机上打开 APK 并允许「安装未知来源应用」，也可通过 USB 使用 `adb` 安装。

```bash
adb install zero-beat-gui-0.1.2-android-arm64-release.apk
```

> 调试密钥签名仅供侧载测试，覆盖安装时请保留同一签名渠道。当前验收进度与已知边界见 [完整功能验收](docs/17-full-gui-parity.md) 与 [Android 设备验收](docs/18-android-device-validation.md)。

### 本地源码构建

在仓库 `zero-beat/` 根目录加载局部开发工具链后即可构建：

```bash
source mobile/tool/dev-env.sh
make check-mobile        # 运行 Go 与 Dart 测试及契约检查
make mobile-android      # 一次性构建 Android arm64 原生库与 release / debug 双 APK
make mobile-lib-host     # 仅构建宿主机 mobile/build/libzero.so（供原生 RPC / 同步互通测试）
```

- Android arm64 构建会校验固定 FFmpeg 源码、编译原生 `libzeroremux.so` 与 Go 核心，并验证 APK 的依赖闭包与 16KB 页对齐。
- 运行方式及隔离测试数据目录方法见 [应用说明](app/README.md) 与 [开发环境配置](docs/12-development-environment.md)。

---

## 目标平台矩阵

| 平台 | 优先级 | 当前状态 | 说明 |
| --- | --- | --- | --- |
| Android | P0 | **测试版已发布（v0.1.2）** | 当前唯一移动交付目标：触屏曲库与播放、后台播放、媒体通知/锁屏、跨设备同步 |
| iOS | 暂不优先 | 保留未来扩展余地 | 当前不编译、不适配、不测试，架构上保留未来移动扩展余地 |
| Linux / macOS / Windows 桌面 | **不再交付 GUI** | 已归档 | 桌面端由 Core Daemon + TUI + MCP + CLI 承担；宿主机仅保留 `libzero.so` 供原生测试（历史文档见 [10-windows](docs/10-windows.md)、[11-macos](docs/11-macos.md)） |

---

## 和 zero-beat 的关系

- **端分工**：桌面端采用 Core Daemon + TUI + MCP + CLI；GUI 专注移动端（Android 优先，不再交付桌面 GUI）。
- **数据共享**：Android 使用应用沙箱目录；与桌面端（TUI / Core Daemon）之间通过 Git 同步仓库共享歌单、歌词偏移与单曲增益，登录态同步默认关闭（v1 已弃用）。
- **本地布局**：本目录作为单仓库 Monorepo `zero-beat` 的 `mobile/`，与 `core/`、`tui/`、`site/` 并列，共用根目录单一 `go.mod`（`github.com/sheyiyuan/zero-beat`）；历史导入来源见 [IMPORT.md](IMPORT.md)。
- **代码复用**：移动端通过公开 `session` 门面使用核心，**不 import `internal/`**，也不 fork/复制。核心对 oto / Bubble Tea 的传递依赖已在 TUI 阶段移除。
- **同步不 fork**：git CLI / go-git 两个后端都放在 `core/sync` 包里，移动端默认使用 go-git；仓库格式与合并逻辑只有一份。
- **界面独立**：桌面端继续由 TUI / MCP / CLI 演进；GUI 专注移动端触控交互、导航与返回栈。
- **单进程沙箱运行**：Android 应用在独立沙箱内单进程运行，不与桌面 TUI 共享数据目录，无需桌面实例锁。

---

## 架构一览

```text
┌────────────────── Flutter App（移动端单进程：Android 优先） ──────────────┐
│  移动端 UI（触控优先）             audio_service / 通知 / 锁屏 / 音频焦点  │
│        │                                   │                             │
│        └──────────────┬────────────────────┘                             │
│                       │ 引擎命令 / 播放状态                               │
│                 media_kit（libmpv）                                       │
│                       │                                                   │
│        Go 核心（Android: libzero.so；宿主机测试同用 libzero.so）          │
│        session（session/DTO/Engine）· store · app · player · sync        │
└───────────────────────────────┬──────────────────────────────────────────┘
                                │ NDJSON / JSON-RPC（Android 私有 Unix socket，随机 token）
                                │
             UI 与 Go 核心同进程，RPC 只是语言边界
```

> 宿主机（Linux）保留 `scripts/build-lib.sh` 构建 `build/libzero.so`，仅用于运行原生 RPC 集成测试与 TUI/GUI 同步互通回归（`scripts/test-native-interop.sh`），不再构建或分发桌面 GUI 应用。

### 关键架构决策

| 决策 | 内容 | 记录 |
| --- | --- | --- |
| 平台范围 | 收窄为移动端交付（Android P0）；放弃桌面 GUI；保留未来 iOS 扩展余地但不优先 | [ADR-0001](docs/decisions/0001-targets.md) |
| 技术栈 | Flutter UI + Go 核心（c-shared `libzero.so`）+ 本机 NDJSON RPC | [ADR-0002](docs/decisions/0002-stack.md) |
| 模块边界 | zero-beat 新增公开 `session` / `sync`；GUI 不 import `internal/` | [ADR-0006](docs/decisions/0006-module-boundary.md) |
| 播放 | Go `player.Controller` 保留队列/模式/重试；Dart 用 media_kit 做音频引擎，loudnorm 保留 | [ADR-0003](docs/decisions/0003-playback.md) |
| Android 下载 | Go 共享传输；原生 libav 无损封装并写入歌名／歌手／专辑，不执行外部 ffmpeg | [ADR-0009](docs/decisions/0009-android-download.md) |
| 进程与生命周期 | Android 单进程 + 前台服务；桌面实例锁与托盘/小窗部分已随桌面 GUI 放弃归档 | [ADR-0004](docs/decisions/0004-single-instance.md) |
| 数据与同步 | SQLite 本机；共用 core 同步格式与默认关闭的登录态同步；移动端使用 go-git，业务失败不中途切换 | [ADR-0005](docs/decisions/0005-sync.md) |
| macOS（已废弃） | 历史 macOS 桌面方案，随放弃桌面 GUI 归档 | [ADR-0008](docs/decisions/0008-macos.md) |

### 复用边界

| 通过 `session` 复用（Go） | 重写（Flutter/Dart） | 平台适配 |
| --- | --- | --- |
| `store`（SQLite、迁移、队列持久化） | 全部移动端 UI 与导航 | 数据目录（Android 应用沙箱） |
| `app`（搜索、解析、歌词、歌单、登录、下载） | 播放引擎（media_kit） | `sync`：go-git 后端 |
| `source` / `source/bilibili` / `netease` | Android 通知/锁屏/焦点（audio_service） | 下载完成处理器：Android 原生 libav |
| `player.Controller`（队列、模式、预取、重试） | 设置、主题、登录二维码与本机网页登录 | 本地音频访问与导出（Android SAF / MediaStore） |
| `sync` / `library` / `lyrics` | 触控手势与返回栈管理 | 宿主机原生测试（`build-lib.sh` + `test-native-interop.sh`） |

---

## 文档索引

| 文档 | 内容 |
| --- | --- |
| [v0.1.2 发布说明](docs/release-notes-v0.1.2.md) | 修复网易云歌单加载，包含新签名安装说明 |
| [v0.1.1 发布说明](docs/release-notes-v0.1.1.md) | Android arm64 测试补丁版的修复内容、安装范围与对应源码 |
| [v0.1.0 发布说明](docs/release-notes-v0.1.0.md) | Android arm64 首个测试包的安装范围、未包含内容和对应源码 |
| [00-overview](docs/00-overview.md) | 目标、非目标、术语、兼容承诺、设计原则 |
| [01-architecture](docs/01-architecture.md) | 进程模型、层次、启动序列、播放数据流、失败处理 |
| [02-rpc](docs/02-rpc.md) | 传输、信封、方法/事件清单、DTO 规则、安全 |
| [03-playback](docs/03-playback.md) | 播放分工、loudnorm、片段、Android/macOS/Windows 系统组件 |
| [04-sync-and-data](docs/04-sync-and-data.md) | sync v2 字节契约、三方合并/提交历史、SQLite、Android 下载与存储 |
| [05-lock-and-lifecycle](docs/05-lock-and-lifecycle.md) | 历史桌面实例锁、窗口/托盘生命周期（桌面 GUI 已归档）与移动端生命周期 |
| [06-build-release](docs/06-build-release.md) | 工具链、Android 构建、宿主机测试库、签名、CI、AGPL |
| [07-roadmap](docs/07-roadmap.md) | 阶段拆分、验收标准、估算 |
| [08-risks](docs/08-risks.md) | 风险清单与缓解、go/no-go 检查点 |
| [09-evaluation](docs/09-evaluation.md) | Wails / Flutter / 纯 Dart 的对比与结论 |
| [10-windows](docs/10-windows.md) | [已归档] 历史 Windows 桌面 GUI 规划 |
| [11-macos](docs/11-macos.md) | [已归档] 历史 macOS 桌面 GUI 规划 |
| [12-development-environment](docs/12-development-environment.md) | 本机 Flutter、Android SDK、NDK 与 JDK 配置说明 |
| [13-product-and-interaction](docs/13-product-and-interaction.md) | 桌面／移动端两套交互、页面、状态与常用快捷键 |
| [14-implementation-plan](docs/14-implementation-plan.md) | D0–D5 实施清单、依赖关系与 GUI 发布验收 |
| [17-full-gui-parity](docs/17-full-gui-parity.md) | 本轮功能矩阵、自动检查和设备验收状态 |
| [18-android-device-validation](docs/18-android-device-validation.md) | Android 16 扫描／出声／歌词验收、后台连接与 SAF 修复、设备待验证项目 |
| [19-accessibility-agent-contract](docs/19-accessibility-agent-contract.md) | 移动端无障碍语义树、稳定 `zb.*` 标识、自定义动作与 Agent 操控契约 |
| [15-design-preview](docs/15-design-preview.md) | 十三张 SVG 画板、四套配色与预览入口 |
| [设计预览](design/index.html) / [设计规范](design/README.md) | 离线切换桌面与移动端画板、共享视觉 token |
| [Dart 数据契约](packages/zero_beat_core/README.md) | 扩展 DTO、生成与校验、与当前 core 的对应边界 |
| [应用说明](app/README.md) | 本地运行、调试命令与隔离测试数据目录 |
| [decisions/](docs/decisions/) | ADR-0001 ~ ADR-0009 |
| [迁移指南](../docs/monorepo-and-sync.md) | 模块布局、版本标签、双 Git 后端 |
| [TUI 架构](../ARCHITECTURE.md) | 现有 TUI 的分层与模块清单 |
| [IMPORT.md](IMPORT.md) | 从原 GUI 仓库导入的来源记录 |

---

## 许可与声明

与 zero-beat 一致，本项目采用 [AGPL-3.0](LICENSE) 开源许可。Go 核心以 c-shared（`libzero.so`）形式随 Android App 分发，整个应用按 AGPL 发布；不分发闭源构建。

本项目仅供学习、研究与技术交流，不用于商业用途。B 站与网易云音乐的音频、封面、商标等内容版权归对应平台及权利人所有。
