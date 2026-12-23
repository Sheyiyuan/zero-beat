# 单仓 Monorepo 布局与双 Git 后端

早期模块迁移见[本地验证记录](implementation-validation.md)。早期 TUI 变更和验证记录见 [v0.8.0 更新说明](../tui/docs/release-notes-v0.8.0.md)。

## 当前结构

zero-beat 采用传统单仓库 Monorepo 结构，由根目录单一 `go.mod`（`module github.com/sheyiyuan/zero-beat`）、`Makefile` 与 CI 统一管理，不再使用 Git submodule 或 `go.work`。顶级目录包括：

| 目录 | 职责 |
| --- | --- |
| `core/` | 共享业务内核：公开业务包、媒体类型、数据、会话、Daemon 与同步 |
| `tui/` | `tui/cmd/zero`、终端界面、MCP、CLI、桌面音频与媒体控制 |
| `mobile/` | Flutter 移动端客户端（Android 优先，不优先考虑 iOS，保留未来移动扩展余地，不再交付桌面 GUI）、原生 Core 桥接、RPC 与设计文档 |
| `site/` | VitePress 文档站：导航、主题和文档生成 |

`core/`、`tui/` 与 `mobile/` 的 Go 代码共用根目录单一 `go.mod`，直接通过 `github.com/sheyiyuan/zero-beat/core/...` 等包路径引用，无需跨仓模块替换或工作区联调。原 GUI 仓库保留历史，导入来源见 [IMPORT](../mobile/IMPORT.md)。

Core 提供共享 Session，TUI 和移动端各自接入界面和播放后端。移动端独立构建 APK，Flutter 应用包标识为 `zero_beat_gui`。

包边界沿用既有分层：原 `internal/{app,bili,config,cover,download,downloader,instance,library,lrclib,lyrics,netease,player,source,store,sync}` 位于 `core/` 公开包；纯媒体类型归 `core/media`，键位解析与校验归 `core/keymap`。`tui/cmd/zero`、`tui/internal/{audio,control,desktop,sysmedia,tui}` 与嵌入图标包归 `tui/`；`tui/internal/keymap` 只适配 Bubble Tea 按键。网站源码位于 `site/`，用户内容从 `tui/docs/` 与 `mobile/` 生成，根 `assets/` 提供品牌素材。网站迁移来源见 [IMPORT](../site/IMPORT.md)。

## 构建与发布

桌面主线（Core Daemon + TUI + MCP + CLI）与移动端（Android APK）统一在本仓库发布：桌面主线使用 `v1.x.y` 标签触发 GoReleaser 发布并更新 `releases/latest`；Android APK 使用 `mobile-v*` 标签触发 `.github/workflows/release-android.yml` 发布至本仓库 Releases（不覆盖桌面 `releases/latest`）。 [Releases](https://github.com/Sheyiyuan/zero-beat/releases)

- 所有命令统一从仓库根目录执行：`make help` 查看入口，`make check` 执行格式化、vet、测试与文档链接检查，`make build` 输出 `bin/zero`。
- `make verify` 汇总本地验收：`check`、四平台 core 依赖边界检查（`check-deps`）与站点构建（`check-site`）；真实设备与托管 Git 服务仍需单独验证。
- 移动端开发与构建目标：`make check-mobile-bindings`（Go/Dart 数据契约与生成漂移检查）、`make check-mobile`（移动端 Go/Dart/Flutter 全量检查）、`make mobile-lib-host`（构建宿主机测试用 `mobile/build/libzero.so`）、`make mobile-android`（构建 16KB 对齐原生库与 Android APK）。
- 在仓库根运行 `make site-install` 或 `make site-build`。网站读取 `tui/docs/` 和 `mobile/` 的文档，也把本仓库的[控制协议](zero-control-protocol.md)同步到 `/reference/control-protocol.html`。生成页面由 Pages 工作流构建，不提交至仓库。
- `make tidy` 直接在根目录执行 `go mod tidy` 整理单一 `go.mod` / `go.sum`。
- `python3 scripts/check-core-deps.py`（即 `make check-deps`）检查 Linux、macOS、Windows、Android 的 `core/` 依赖边界与编译；这不是移动端平台功能验收。
- 桌面主线发版：验证 `make verify` 与 `make release-check` 通过后，推送 `v1.x.y` 标签触发 GoReleaser，继续使用 `zero` 命令、`zero_<version>_<os>_<arch>` 安装资产和 `releases/latest` 入口。
- 移动端发版：验证 `make check-mobile` 与真机回归后，推送 `mobile-v*` 标签触发 `.github/workflows/release-android.yml` 构建并发布 Android arm64 APK。
- 源码构建直接克隆本仓库，从根目录运行 `make build`，无需 `--recurse-submodules`。 [安装指南](../tui/docs/guide/install.md)
- 当前检出没有 `.aur` 目录；外部 AUR 源码包维护者需同步适配单仓根构建，二进制包继续使用原资产名。

## 同步配置

```toml
remote = "https://github.com/example/music-sync.git"
branch = "main"
auto = true
sync_accounts = false # 登录态同步默认关闭，需在每台设备上手动开启
backend = "auto"
# go-git SSH 可选项；加密私钥请通过 SSH agent 解锁。
# ssh_key = "/home/me/.ssh/id_ed25519"
# known_hosts = "/home/me/.ssh/known_hosts"
```

`zero sync --backend gogit pull` 或 `zero sync pull --backend gogit` 可覆盖本次调用。优先级：命令参数 > ZERO_SYNC_BACKEND > sync.toml > auto。Linux/macOS 的 auto 探测可用 Git 后优先 CLI，Windows/Android 优先 go-git。每次操作固定后端，网络、认证和冲突失败不会切换后端。

HTTPS token 继续使用 sync-token 文件。CLI 保留 credential helper 与 GIT_SSH_COMMAND；go-git 使用 token、SSH agent 或私钥，并验证 known_hosts，不执行这两种外部 Git 认证配置。首次 SSH 连接需先提供可信主机密钥。状态页显示请求的后端与上次实际后端。

## 数据与恢复

歌单和注释仍使用 v2 快照字段，时间单位不变；新建仓库元数据为 `meta.v=3`，允许无口令初始化，已有 v2 加密仓库普通同步时保留 v2。登录态仅在本机启用后参与同步，详见[同步指南](../tui/docs/guide/sync.md)。合并输入是固定提交的 base/local/remote，而非 Git index stages。同一实体双方不同修改需要选择；不同实体自动合并，删除与空文件不同。账号沿用 LWW，分叉成功生成两个父提交；无共同祖先的非空历史和多个最佳共同祖先明确拒绝。

受管文件在导入、覆盖导出前严格校验；未知字段和版本会停止写同步。所有同步仓库修改先持进程间锁。冲突记录固定提交和本地数据摘要；恢复时重新 fetch，输入改变后归档旧事务并重新计算，旧选择不会应用到新冲突。旧版冲突仍可查看或归档，但不能直接提交。

transaction.json 仅在本地保存阶段和提交 ID。首次加入在检出前记录 joining 阶段，重启后先完成保留本地数据的导入。未完成导入的合并恢复到导出后的本地父提交，再结合当前数据库重新计算；已导入但未推送的提交留待重试。最多三轮非快进重试，不 force push。切换后端只在操作边界发生。

换密钥前写入仅本机的 0600 恢复日志；重启后先检查远端是否已接受新 meta，再决定保留新密钥或恢复旧密钥。网络失败时保留日志，避免把不确定的 push 结果当成失败回滚。
