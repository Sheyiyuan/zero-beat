# core

zero-beat 共享 Go 业务内核，位于仓库根目录单一模块 `github.com/sheyiyuan/zero-beat` 下的 `core/`（包路径前缀 `github.com/sheyiyuan/zero-beat/core/...`）。

- 公开 `app`、`store`、`source`、`player`、`sync`、`media`、`keymap`、`session`、`daemon` 等业务包；`tui/` 与 `mobile/` 直接使用这些包，不跨目录引用内部实现。
- `media` 提供引擎输入、状态与事件类型；音频输出实现可由桌面 Core Daemon 或移动端引擎提供。
- `keymap` 提供稳定动作、TOML 校验与通用键表示；Bubble Tea 转换位于 `tui/`。
- `sync` 共用快照、加密与三方合并逻辑，支持系统 Git 和 go-git。

在仓库根目录运行 `make check` 执行格式化、vet 与测试；运行 `make check-deps` 验证 Linux / macOS / Windows / Android 四平台的 `core/` 依赖边界与编译。下载功能在桌面保留 ffmpeg 行为，Android 移动端使用 `mobile/native/remux` 原生 libav 封装处理器。
