# 零拍 Flutter 移动端客户端

面向移动端的零拍 Flutter 客户端（**Android 优先**，不优先考虑 iOS，保留未来移动扩展余地；不再交付桌面 GUI，桌面端由 Core Daemon + TUI + MCP + CLI 承担）。客户端通过 Go Session、Dart RPC 与播放状态接入账号、歌单编辑／批量、搜索、歌词／片段、内容浏览、下载、同步和设置。Android 安装包在主仓库通过 `mobile-v*` 标签发布。

从仓库根目录运行：

```sh
source mobile/tool/dev-env.sh
make check-mobile
make mobile-android
```

Android 调试包位于 `app/build/app/outputs/flutter-apk/app-debug.apk`（同步产出 `app-release.apk`），当前构建目标为 arm64，使用项目专用 Gradle 缓存。启动脚本将仓库中的 Maven 初始化脚本链接到该缓存，不修改全局 Gradle 配置。`ZERO_BEAT_MAVEN_CENTRAL_MIRROR=''` 可关闭镜像替换。

Android 使用应用沙箱目录，队列恢复后不会自动播放，后台播放由前台服务维持，不依赖页面继续显示。

移动端从歌单列表进入曲目页，系统返回回到歌单列表。歌单每批加载 200 首，搜索按核心返回页数翻页。

连接丢失会停止旧播放并显示“重新连接”。重连刷新快照和列表，保留核心队列，不自动播放或重放未确认操作。“我的”使用当前握手信息。Android 播放前请求音频焦点；失焦、拔耳机及人工暂停不会触发音源重试。

Android 核心通信使用应用私有 Unix socket，避免系统选择器／后台空闲网络限制中断本机控制连接。2026-11-18 已在 Android 16 真机验证目录扫描、冷启动后授权读取、实际出声、旁挂翻译歌词、暂停时歌词跳转和短时后台媒体控制；完整进展与当前响度均衡限制见[Android 真机验收](../docs/18-android-device-validation.md)。设备页大小为 4KB，APK 的 16KB 对齐检查通过不代表 16KB 运行时已验证。

SAF 音频通过 ContentResolver 读取并暂存为私有可 seek 文件，核心仍保存 URI 身份。关闭资源句柄时清除缓存，进程重启后清理遗留文件；打开大文件需要额外空间和复制时间。Android 存储缓存回归从仓库根目录运行：

```sh
source mobile/tool/dev-env.sh
cd mobile/app/android
./gradlew :app:testDebugUnitTest -Ptarget-platform=android-arm64
```

真实动态库回归（先构建宿主机 `mobile/build/libzero.so`，仅用于测试，不构建桌面 GUI）：

```sh
make mobile-lib-host   # 等价于 (cd mobile && ./scripts/build-lib.sh build/libzero.so)
cd mobile/packages/zero_beat_rpc
LD_LIBRARY_PATH="$PWD/../../build" ZERO_BEAT_NATIVE_TEST=1 dart test test/native_integration_test.dart
```

测试使用临时数据目录。具体已通过项目、平台限制和待验证项见[完整验收记录](../docs/17-full-gui-parity.md)。

## 宿主机原生互通回归

不要对正在使用的 TUI 数据目录运行自动操作。TUI／移动端同步互通回归可在宿主机上构建 `mobile/build/libzero.so` 与临时 TUI 二进制后运行：

```sh
make mobile-lib-host
bash mobile/scripts/test-native-interop.sh test/tui_interop_test.dart
```

脚本使用 go-git 后端和独立临时数据目录。Android 实机仍需后台／锁屏 30 分钟、通知、耳机／焦点竞争、SAF 权限撤销与导出验证。

Android 的 `make mobile-android` 需要固定且验证过的 FFmpeg 源码，准备方式见[原生组件说明](../native/remux/README.md)。普通下载先保存到私有目录，菜单区分“导出到系统音乐”和“另存到指定位置”，导出失败保留原文件。
