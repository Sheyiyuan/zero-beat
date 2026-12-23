# ADR-0001：目标平台

- 状态：接受（已修订）
- 日期：2026-11-16
- 修订：
  - 2026-11-16（Windows 改为 P7 候选；macOS 纳入 P1；iOS 仍不做）
  - 2026-12-23（**收窄为移动端交付**：Android 为 P0；放弃 Linux / macOS / Windows 桌面 GUI；保留未来 iOS 扩展余地但不优先）

## 背景

zero-beat 起初是 Go 写的终端播放器，GUI 最初同时面向移动端（Android）和桌面图形环境（Linux / macOS，以及 P7 候选 Windows）。

随着 v1 架构演进（见主仓库 [v1 架构蓝图](../../../docs/v1-architecture.md)），项目对端分工重新做了聚焦：

- **桌面端**：统一收敛为 **Core Daemon（`zero daemon`）+ TUI + MCP + CLI**。桌面后台常驻、MPRIS、SNI 系统托盘、音频输出与 AI Agent 接入全部由 Core Daemon 与终端/协议入口承担，无需再并行维护一套 Flutter 桌面窗口、托盘、GTK/Ayatana、macOS 公证或 Windows sidecar 代码与发布流水线。
- **移动端**：手机没有终端环境，真正需要图形客户端、触屏导航、前台服务后台播放与系统媒体通知控制。
- **iOS**：依然存在 macOS/Xcode 构建成本与 AGPL / App Store 分发合规约束，因此当前不优先，但不再与桌面 GUI 绑定，在移动端架构上保留未来扩展余地。

## 决策（2026-12-23 修订）

- **端分工明确**：桌面端 = Core Daemon + TUI + MCP + CLI；GUI = 移动端客户端，**不再交付桌面 GUI**。
- **Android 为 P0**：GUI 当前唯一实际构建、测试与发布的移动交付目标。
- **iOS 暂不优先，保留未来移动扩展余地**：当前不编译、不适配、不测试，也不承诺上架 App Store；但在代码边界上清理桌面耦合，保持移动端可演进性。
- **放弃桌面 GUI（Linux / macOS / Windows）**：不再构建或分发 Linux 桌面 bundle、macOS DMG 或 Windows 安装包；移除 Flutter 桌面运行器、托盘/窗口管理等桌面 GUI 交付负担。历史规划文档 [10-windows](../10-windows.md)、[11-macos](../11-macos.md) 与 [ADR-0008](0008-macos.md) 标记归档保留。
- **保留宿主机 `libzero.so` 测试能力**：Linux 宿主机继续保留 `scripts/build-lib.sh` 与 `scripts/test-native-interop.sh`，用于运行 Go/Dart 原生 RPC 集成测试和 TUI/GUI 同步互通回归；这仅作为自动化测试基础设施，不代表交付 Linux 桌面 GUI。
- 单仓 Monorepo 布局：移动端位于 `zero-beat` 根目录下的 `mobile/`，与 `core/`、`tui/`、`site/` 并列，共用根目录单一 `go.mod`（`github.com/sheyiyuan/zero-beat`）；原独立 GUI 仓库只保留历史，导入来源见 [IMPORT](../../IMPORT.md)。

## 后果

- 工程与发布聚焦于 Android 真机体验（后台播放、通知/锁屏、离线下载封装、SAF 本地曲库与 Git 跨设备同步），不再为 Linux GTK/Ayatana、macOS 非沙盒公证或 Windows sidecar 分散精力。
- 不再存在桌面端 GUI 与 TUI 共享数据目录及 `instance.lock` 互斥的维护成本；桌面与移动端只通过 Git 同步仓库互通数据。
- Linux CI / 开发机不再需要安装 GTK、libayatana-appindicator 或运行 `flutter build linux`，只需 Go/C 工具链（构建宿主机测试用 `libzero.so`）及 Flutter + Android SDK/NDK（构建 Android APK）。
- 未来若启动 iOS 适配，可在当前精简后的移动端 UI 与共享 Go 核心契约上单独评估构建与分发方式，无需背负桌面窗口逻辑。

## 历史备选与演进记录

- **2026-11-16 方案（Android + Linux + macOS，Windows P7，iOS 不做）**：曾计划由 Flutter 同时覆盖三端桌面并共享 TUI 本地目录与实例锁；随着 v1 确立「桌面端 = Core Daemon + TUI + MCP + CLI」的分工，该桌面 GUI 方案已于 2026-12-23 放弃。
- **桌面 GUI 改接 Core Daemon**：虽可移除桌面 `media_kit`，但仍需维护桌面 UI、窗口/托盘适配与跨平台打包，收益低于把桌面体验集中投入到 Core Daemon + TUI + MCP + CLI，因此放弃。
- **立刻同时做 iOS + Android**：成本与合规风险仍不成比例，故保持 Android 优先、iOS 不优先但保留未来扩展余地。
