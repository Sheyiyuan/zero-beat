# 构建与发布

移动端客户端已收窄为移动端交付（**Android 优先**，不优先考虑 iOS，保留未来移动扩展余地；不再交付桌面 GUI，见 [ADR-0001](decisions/0001-targets.md)）。Android arm64 APK 在本仓库通过 `mobile-v*` 标签触发 `.github/workflows/release-android.yml` 发布；桌面端（Core Daemon + TUI + MCP + CLI）由本仓库的 `v1.x.y` 标签触发 GoReleaser 发布并更新 `releases/latest`。 [Releases](https://github.com/Sheyiyuan/zero-beat/releases)

## 当前构建与测试入口

在仓库根目录：

```sh
source mobile/tool/dev-env.sh
make check-mobile-bindings # Go/Dart 类型契约与生成漂移检查（需 Dart）
make check-mobile          # 契约检查 + 移动端 Go 测试 + RPC Dart 测试 + flutter test
make mobile-android        # 构建原生 libzeroremux.so、16KB 对齐 libzero.so 与 Android arm64 APK
make mobile-lib-host       # 仅构建宿主机 mobile/build/libzero.so（供原生 RPC 与同步互通测试）
```

`mobile-android` 使用 `mobile/scripts/build-apk.sh`：先校验固定 FFmpeg 7.1.1 源码并构建原生 `libzeroremux.so`，再以 NDK r28c/API 24 构建当前 Go 核心，最后一次性构建并校验 arm64 `release` 与 `debug` 两个 APK（可通过 `ZERO_APK_MODES` 指定单个模式）。项目显式过滤插件 ABI，不依赖 Flutter target-platform 自动过滤。所有原生库必须通过 `mobile/scripts/check-apk.py` 的 AArch64、NEEDED 依赖闭包、ELF LOAD 16KB 与 zipalign 检查。推送 `mobile-v*` 标签到主仓库时，GitHub Actions（`.github/workflows/release-android.yml`）会自动构建并发布双包至本仓库 Releases。

宿主机（Linux）不再构建桌面 Flutter bundle，仅保留 `mobile/scripts/build-lib.sh`（可通过 `make mobile-lib-host` 调用）生成 `mobile/build/libzero.so`，配合 `mobile/scripts/test-native-interop.sh` 运行 Go/Dart 原生 RPC 集成测试和 TUI/移动端同步互通回归：

```sh
make mobile-lib-host
bash mobile/scripts/test-native-interop.sh test/tui_interop_test.dart
```

首次构建 Android APK 前先按[原生组件说明](../native/remux/README.md)取得并验证 FFmpeg 源码。NDK、Flutter、Java、Gradle 配置只由 `mobile/tool/dev-env.sh` 的局部环境控制。Maven 初始化脚本保留 Plugin Portal、Google 和项目仓库，仅替换 Maven Central；`ZERO_BEAT_MAVEN_CENTRAL_MIRROR=''` 可关闭替换。

| 本地产物 | 路径（相对 `mobile/`） | 说明 |
| --- | --- | --- |
| Android arm64 release / debug APK | `app/build/app/outputs/flutter-apk/` | 移动端交付产物 |
| Android 原生库 | `app/android/app/src/main/jniLibs/arm64-v8a/` | `libzero.so`、`libzeroremux.so` |
| 原生可重链接输入 | `build/remux-arm64/relink/` | Android 封装器构建产物 |
| 宿主机测试核心 | `build/libzero.so` | 仅用于原生 RPC / 互通测试 |

运行及回归方式见[应用说明](../app/README.md)。实际通过状态见[完整功能验收](17-full-gui-parity.md)；历史首批报告不代表最新构建。

## 模块与入口

`core/`、`tui/`、`mobile/` 位于同一个 Monorepo，共用仓库根目录单一 `go.mod`（`module github.com/sheyiyuan/zero-beat`），不再使用 Git submodule 或 `go.work`。移动端直接引用公开 `core/session` 和业务包。从仓库根目录运行 `make check` 与 `make check-deps` 验证 Go 测试与四平台 `core/` 依赖边界。

c-shared 导出 `ZeroStart`、`ZeroStop`、`ZeroFree`。Dart 在工作 isolate 启动核心，复制结果并释放 C 内存；只有成功启动的运行时拥有关闭权。凭据只在内存，重新连接不重复启动核心，失败按逆序释放资源。

## 已归档桌面平台

Linux / macOS / Windows 桌面 GUI 构建与打包方案已随 [ADR-0001](decisions/0001-targets.md) 修订归档，不再作为构建与发布目标；历史参考记录保留在 [10-windows](10-windows.md) 与 [11-macos](11-macos.md)。

## Flutter 核心依赖

| 依赖 | 用途 |
| --- | --- |
| `media_kit` + `media_kit_libs_android_audio` | Android 音频播放（libmpv） |
| `audio_service` / `audio_session` | Android 通知、锁屏、前台服务与音频焦点 |
| `file_selector` | Android 本地 `.lrc` 歌词导入等文件选择 |
| `path_provider` | Android 应用沙箱数据目录 |
| `dart:io Socket` | Android 私有 Unix socket（及宿主机原生测试）NDJSON RPC，与 02-rpc 传输约定一致 |
| `flutter_riverpod` | 状态管理 |
| `dart:ffi` | 加载 `libzero.so` 并调用 `ZeroStart` / `ZeroStop` / `ZeroFree` |

注意：不引入 `flutter_ffmpeg`；播放不依赖 ffmpeg 可执行文件，Android 离线下载使用原生 libav 封装处理器（`libzeroremux.so`）。不再引入桌面窗口、托盘或系统媒体插件（如 `window_manager`、`tray_manager`、`smtc_windows`、`local_notifier`）。

## Android Manifest

- 权限：`INTERNET`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_MEDIA_PLAYBACK`、`POST_NOTIFICATIONS`、`WAKE_LOCK`；
- `audio_service` 的 Service/Receiver 声明；
- `android:launchMode="singleTask"`；
- `minSdk 24`、`targetSdk 36`；与当前 Flutter 基线对齐。

## CI

| Job | 内容 |
| --- | --- |
| Linux Host / Checks | Go 单测 + Dart/RPC 契约与单元测试 + `flutter analyze` / `flutter test` + 宿主机 `libzero.so` 原生互通回归 |
| Android Release | `libzeroremux.so` + `libzero.so` + Android arm64 APK 构建与 `check-apk.py` 16KB / 依赖闭包校验（`.github/workflows/release-android.yml`） |

- 缓存 Go module、Flutter SDK 与 Gradle 缓存；
- Session/RPC 回归覆盖旧结果、播放代次、终态去重、最多一次重试、双向调用和断线恢复；
- 同步回归覆盖 v2/v3 样本、未知字段写前保护与 go-git 合并/恢复测试；
- Android 真机锁屏 30 分钟及无外部 ffmpeg 下载/离线验证为阶段必需验收，记录结果；模拟器冒烟不能替代它们；
- 不建 Linux / macOS / Windows 桌面 GUI 打包 job；iOS 当前不优先，不建 iOS job。

## 版本与兼容

- App 版本：语义化版本，使用本仓库 `mobile-v*` 标签发布，独立于桌面端 `v1.x.y`；
- 核心版本：与同仓库当前 `core/` 提交一致；
- `api`：RPC 协议版本，破坏性变更才升；
- `repo`：同步仓库版本，必须与 `core/sync` 的 `meta.v` 对齐；
- `core/` 同步或会话逻辑变更时，跑「同一仓库 TUI/移动端双端同步」互通测试（`mobile/scripts/test-native-interop.sh`）。

移动端仅按 Android 验收进度通过 `mobile-v*` 标签发布。桌面端（Core Daemon + TUI + MCP + CLI）遵循本仓库 `v1.x.y` 发布流程。 [构建与发布说明](../../docs/monorepo-and-sync.md#构建与发布)

## 发布物

| 产物 | 内容 |
| --- | --- |
| Android APK（release / debug） | arm64-v8a（含 16KB 对齐 `libzero.so` 与 `libzeroremux.so`） |
| 校验和 | SHA256 |
| 源码 | 本仓库 `mobile-v*` 标签对应源码（含同仓 `core/`）+ 固定 FFmpeg 源码指引（AGPL 要求） |

## 许可证

AGPL-3.0。Go 核心以 c-shared（`libzero.so`）形式随 Android App 分发，整个应用按 AGPL 分发；「关于」页放源码链接与许可证。Android 分发渠道（侧载 / F-Droid 等）与 AGPL 兼容；iOS 当前不优先，未来若启动评估需单独审视分发合规性。
