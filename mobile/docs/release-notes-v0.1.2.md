# v0.1.2 测试补丁版（仅 Android）

网易云旧歌单接口失效后，曲库歌单和公开歌单详情会加载失败。本版改用 WeAPI v6，并在网易云只返回部分曲目详情时按原顺序补全大歌单。

## 安装

**本版更换了测试签名。** 从 v0.1.1 升级前，请先同步或备份数据，再卸载旧版并安装。本机应用数据可能随卸载清除。

- `zero-beat-gui-0.1.2-android-arm64-release.apk` 推荐日常测试。
- `zero-beat-gui-0.1.2-android-arm64-debug.apk` 供调试，两种包使用相同签名。
- 支持 arm64-v8a，最低 Android 7.0（API 24）。每个 APK 都有对应的 SHA-256 校验文件。

## 对应源码

由本仓库 `v0.1.2` 标签和 [zero-beat-core `8c506e4`](https://github.com/Sheyiyuan/zero-beat-core/commit/8c506e49b706381b5317a1127c061fa390661d41) 构建。
