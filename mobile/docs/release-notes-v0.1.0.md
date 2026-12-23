# v0.1.0 测试版（仅 Android）

状态：预发布测试包。桌面安装包暂缓。TUI / core v0.8.0 仍未发布，主仓库 `releases/latest` 继续指向 TUI v0.7.0。

## 安装

- 产物：`zero-beat-gui-0.1.0-android-arm64.apk`
- 架构：arm64-v8a
- 最低系统：Android 7.0（API 24）
- 签名：调试密钥，供侧载测试，不是应用商店包
- 安装：把 APK 拷到手机后允许未知来源，或执行 `adb install -r zero-beat-gui-0.1.0-android-arm64.apk`

## 这版包含

- 手机曲库、搜索、播放、歌词、队列、账号、下载与同步页面
- 大歌单按页读取，界面只保留一段曲目窗口
- 播放进度单独推送，进度刷新不再重发整份队列
- 系统媒体进度跟随播放头更新

## 这版不包含

- Linux、macOS、Windows 桌面安装包
- 应用商店签名与 AAB
- Android 自动响度均衡（当前播放库没有 loudnorm）
- 联合验收后的 TUI / core v0.8.0

初步稳定测试不等于全部功能验收。锁屏 30 分钟、通知触控、耳机打断、授权撤销和原生下载导出仍待后续验证。

## 源码

GUI 源码即本标签。APK 里的 Go 核心来自集成仓库 `go.work` 指向的 [zero-beat-core `fd113786da95a2b4b167aaac47a86b6314cd21e2`](https://github.com/Sheyiyuan/zero-beat-core/commit/fd113786da95a2b4b167aaac47a86b6314cd21e2)，不是已发布的模块标签 `v0.8.0`。AGPL 对应源码以该提交和本标签为准。
