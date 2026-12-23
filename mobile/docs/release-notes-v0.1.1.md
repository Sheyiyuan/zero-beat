# v0.1.1 测试补丁版（仅 Android）

状态：预发布测试补丁包（仅 Android arm64）。桌面安装包暂缓。TUI / core v0.8.0 仍未发布，主仓库 `releases/latest` 继续指向 TUI v0.7.0。

## 安装

- 产物（均采用测试调试密钥签名，可互相覆盖安装，非应用商店包）：
  - `zero-beat-gui-0.1.1-android-arm64-release.apk`（**推荐日常测试**：AOT 编译、去除调试符号与 Vulkan 校验层，体积更小、运行更流畅）
  - `zero-beat-gui-0.1.1-android-arm64-debug.apk`（调试版：含 Flutter 调试运行态，便于连接 DevTools 排查问题）
- 架构：arm64-v8a
- 最低系统：Android 7.0（API 24）
- 安装：把 APK 拷到手机后允许未知来源覆盖安装，或执行 `adb install -r zero-beat-gui-0.1.1-android-arm64-release.apk`

## 本版修复

- **修复网易云歌词偶发解析报错**（`invalid character '<' looking for beginning of value`）：歌词接口由旧 `linuxapi` 改为 `weapi/song/lyric`，校验 HTTP 状态码并对非 JSON / HTML 响应给出明确提示。
- **修复移动端瞬态播放提示不消失的问题**（「正在缓冲，请稍候」「正在重试…」「网络较慢」等）：核心层在起播成功、停止、切歌与暂停时主动清理瞬态提示，RPC 重置清空状态，移动端「我的」页同步清除并去重显示。

## 延续自 v0.1.0 的功能

- 手机曲库、搜索、播放、歌词、队列、账号、下载与同步页面
- 大歌单按页读取，界面只保留一段曲目窗口
- 播放进度单独推送，进度刷新不再重发整份队列
- 系统媒体通知与进度条跟随播放头更新

## 这版不包含

- Linux、macOS、Windows 桌面安装包
- 应用商店签名与 AAB
- Android 自动响度均衡（当前播放库没有 loudnorm）
- 联合验收后的 TUI / core v0.8.0

初步稳定测试不等于全部功能验收。锁屏 30 分钟、通知触控、耳机打断、授权撤销和原生下载导出仍待后续验证。

## 源码

- GUI 源码：即本标签 `v0.1.1`（核心修复提交 [`d617035`](https://github.com/Sheyiyuan/zero-beat-gui/commit/d617035ceccb3f8582540214f6b1183568c1706e) 及后续文档与版本更新）。
- Go 核心：APK 里的 Go 核心来自集成仓库 `go.work` 指向的 [zero-beat-core `ad4abe22e025b991c2b0b74825b48d6efd788533`](https://github.com/Sheyiyuan/zero-beat-core/commit/ad4abe22e025b991c2b0b74825b48d6efd788533)（包含 [`a50e5bb`](https://github.com/Sheyiyuan/zero-beat-core/commit/a50e5bb627bd1a7a9f3084abbb1d02f3e1d07e1) 与 [`ad4abe2`](https://github.com/Sheyiyuan/zero-beat-core/commit/ad4abe22e025b991c2b0b74825b48d6efd788533) 两项修复），不是已发布的模块标签 `v0.8.0`。AGPL 对应源码以该提交和 `v0.1.1` 标签为准。
