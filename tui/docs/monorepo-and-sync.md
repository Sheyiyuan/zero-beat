# 单仓 Monorepo 布局与双 Git 后端

早期模块迁移的检查记录见[本地验证记录](implementation-validation.md)。

## 当前结构

zero-beat 采用传统单仓库 Monorepo 结构，由根目录单一 `go.mod`（`module github.com/sheyiyuan/zero-beat`）、`Makefile` 与 CI 统一管理，不再使用 Git submodule 或 `go.work`。顶级目录包括：

| 目录 | 职责 |
| --- | --- |
| `core/` | 共享业务内核：公开业务包、媒体类型、数据、会话、Daemon 与同步 |
| `tui/` | `tui/cmd/zero`、终端界面、MCP、CLI、桌面音频与媒体控制 |
| `mobile/` | Flutter 移动端客户端（Android 优先，不再交付桌面 GUI）、原生 Core 桥接、RPC 与设计文档 |
| `site/` | VitePress 网站包、站点配置和文档生成脚本 |

`core/`、`tui/` 与 `mobile/` 的 Go 代码共用根目录单一 `go.mod`，无需跨仓模块替换或工作区联调。集成结构以仓库根目录的[单仓布局文档](../../docs/monorepo-and-sync.md)为准。

`core/` 不依赖 TUI、Bubble Tea、oto 或 DBus。移动端独立构建 Android APK，Flutter 应用包标识使用 `zero_beat_gui`。

包边界沿用既有分层：原 `internal/{app,bili,config,cover,download,downloader,instance,library,lrclib,lyrics,netease,player,source,store,sync}` 位于 `core/` 公开包；纯媒体类型归 `core/media`，键位解析与校验归 `core/keymap`。`tui/cmd/zero`、`tui/internal/{audio,control,desktop,sysmedia,tui}` 与嵌入图标包归 `tui/`；`tui/internal/keymap` 只适配 Bubble Tea 按键。网站位于 `site/`，用户文档从 `tui/docs/` 与 `mobile/` 生成，根目录 `assets/` 提供品牌素材。

## 构建与发布

桌面主线安装包由本仓库通过 `v1.x.y` 标签触发 GoReleaser 发布；Android 移动端 APK 在本仓库通过 `mobile-v*` 标签发布。 [v0.8.0 更新说明](release-notes-v0.8.0.md)

- 所有命令统一从仓库根目录执行：`make help` 查看入口，`make check` 执行格式化、vet、测试与文档链接检查，`make build` 输出 `bin/zero`。
- `make verify` 汇总本地验收：`check`、四平台 `core/` 依赖检查（`check-deps`）与站点构建（`check-site`）；真实设备与托管 Git 服务仍需单独验证。
- 站点统一用 `make site-install` / `make site-build` 构建（内部调用 `pnpm`）；TUI 文档来源为 `tui/docs/`，移动端开发文档来源为 `mobile/`，TUI 原网址保持不变，移动端开发文档沿用 `/gui/`。生成页面不提交。
- `make tidy` 在根目录执行 `go mod tidy` 整理单一 `go.mod` / `go.sum`。
- `python3 scripts/check-core-deps.py`（即 `make check-deps`）检查 Linux、macOS、Windows、Android 的 `core/` 依赖边界与编译；这不是移动端平台功能验收。
- 桌面主线继续使用 `zero` 命令、`zero_<version>_<os>_<arch>` 安装资产和 `releases/latest` 入口；Android APK 使用 `mobile-v*` 标签发布至同一仓库 Releases。
- 从源码构建时，在仓库根目录直接运行 `make build`（或 `go build -o bin/zero ./tui/cmd/zero`）。
- 当前检出没有 `.aur` 目录；外部 AUR 源码包维护者需同步适配单仓根构建，二进制包继续使用原资产名。

## 同步配置

```toml
remote = "https://github.com/example/music-sync.git"
branch = "main"
auto = true
sync_accounts = false # 登录态同步默认关闭，每台设备单独启用
backend = "auto"
# go-git SSH 可选项；加密私钥请通过 SSH agent 解锁。
# ssh_key = "/home/me/.ssh/id_ed25519"
# known_hosts = "/home/me/.ssh/known_hosts"
```

`zero sync --backend gogit pull` 或 `zero sync pull --backend gogit` 可覆盖本次调用。优先级：命令参数 > ZERO_SYNC_BACKEND > sync.toml > auto。Linux/macOS 的 auto 探测可用 Git 后优先 CLI，Windows/Android 优先 go-git。每次操作固定后端，网络、认证和冲突失败不会切换后端。

HTTPS token 继续使用 sync-token 文件。CLI 保留 credential helper 与 GIT_SSH_COMMAND；go-git 使用 token、SSH agent 或私钥，并验证 known_hosts，不执行这两种外部 Git 认证配置。首次 SSH 连接需先提供可信主机密钥。状态页显示请求的后端与上次实际后端。

## 数据与恢复

歌单和注释仍沿用 v2 快照字段与时间单位；新仓库元数据为 `meta.v=3`，支持无口令初始化，已有 v2 加密仓库普通同步时保留 v2。登录态仅在本机启用后参与同步，详见[同步指南](guide/sync.md)。合并输入是固定提交的 base/local/remote，而非 Git index stages。同一实体双方不同修改需要选择；不同实体自动合并，删除与空文件不同。账号沿用 LWW，分叉成功生成两个父提交；无共同祖先的非空历史和多个最佳共同祖先明确拒绝。

受管文件在导入、覆盖导出前严格校验；未知字段和版本会停止写同步。所有同步仓库修改先持进程间锁。冲突记录固定提交和本地数据摘要；恢复时重新 fetch，输入改变后归档旧事务并重新计算，旧选择不会应用到新冲突。旧版冲突仍可查看或归档，但不能直接提交。

transaction.json 仅在本地保存阶段和提交 ID。首次加入在检出前记录 joining 阶段，重启后先完成保留本地数据的导入。未完成导入的合并恢复到导出后的本地父提交，再结合当前数据库重新计算；已导入但未推送的提交留待重试。最多三轮非快进重试，不 force push。切换后端只在操作边界发生。

换密钥前写入仅本机的 0600 恢复日志；重启后先检查远端是否已接受新 meta，再决定保留新密钥或恢复旧密钥。网络失败时保留日志，避免把不确定的 push 结果当成失败回滚。
