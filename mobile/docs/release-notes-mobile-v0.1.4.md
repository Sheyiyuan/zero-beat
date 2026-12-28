# mobile-v0.1.4 测试补丁版（仅 Android）

修复后台播放切歌偶发 DNS 解析失败（`no such host`）问题，并优化网络重试与运行日志输出。

## 主要变更

- **修复后台自动切歌断网问题**：
  - `ZeroAudioHandler` 在 `buffering && playWhenReady` 期间维持 `playing: true`（同时保持 `processingState: buffering` 与 `speed: 0`），避免切歌缓冲瞬间释放 Android 前台服务与 WakeLock 后被系统后台网络防火墙切断 DNS。
  - 从暂停态通过耳机键或锁屏点击播放/切歌时，提前拉起前台服务状态。
- **网络重试退避与半开连接清理**：
  - 取流解析自动重试前主动清理 Go `http.DefaultTransport` 空闲连接，并增加 `600ms` 可取消短退避，降低切网或代理断链导致的连续失败与长卡顿。
- **运行日志细节加固**：
  - 消除日志中的重复前缀（`播放失败：播放失败：`、`响应较慢` 重复后缀）。
  - 补充网易云加密参数与设备标识脱敏，并按 UTF-8 边界将单条核心日志截断在 1 KiB 内。

## 安装说明

- 下载 `zero-beat-gui-0.1.4-android-arm64-release.apk` 直接覆盖安装即可（与固定 Release 签名一致，版本码 `0.1.4+5`）。
- 如需校验完整性，可核对同目录的 `.sha256` 文件。
