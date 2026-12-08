# 模块迁移与双 Git 后端

早期模块迁移见[本地验证记录](implementation-validation.md)。本轮 TUI 变更和验证记录见 [v0.8.0 更新说明](../zero-beat-tui/docs/release-notes-v0.8.0.md)。

## 当前结构

zero-beat 是集成与发布主仓库，根目录管理 `go.work`、CI 与应用发布。core、TUI、GUI 是独立仓库，通过 Git 子模块固定版本；网站直接由主仓库管理。目录包括：

| 目录 | 职责 |
| --- | --- |
| zero-beat-core | 公开业务包、媒体类型、数据和同步 |
| zero-beat-tui | zero-beat-tui/cmd/zero、终端界面、桌面音频和媒体控制 |
| zero-beat-gui | Flutter 应用、原生 Core 桥接、RPC 与设计文档 |
| zero-beat-site | 主仓库普通目录：VitePress、导航、主题和文档生成 |

Core、TUI 和 GUI 的 Go 模块通过根 `go.work` 进行本地联调。原 GUI 仓库保留历史，导入来源见 [IMPORT](../zero-beat-gui/IMPORT.md)。

Core 提供共享 Session，TUI 和 GUI 各自接入界面和播放后端。GUI 独立打包，Dart 包标识为 `zero_beat_gui`。

迁移清单：原 `internal/{app,bili,config,cover,download,downloader,instance,library,lrclib,lyrics,netease,player,source,store,sync}` 移到 core 的公开包；纯媒体类型归 core/media，键位解析与校验归 core/keymap。原 `cmd/zero`、`internal/{audio,control,desktop,sysmedia,tui}` 与嵌入图标包归 TUI；TUI/internal/keymap 只适配 Bubble Tea 按键。网站源码位于主仓库 zero-beat-site，用户内容从 TUI/GUI 子模块生成，根 assets 提供品牌素材。网站迁移来源见 [IMPORT](../zero-beat-site/IMPORT.md)。

## 构建与发布

TUI 稳定安装包由集成仓库分发。Android 0.1.x 测试包由 GUI 仓库独立发布，桌面 GUI 暂缓。 [TUI Releases](https://github.com/Sheyiyuan/zero-beat/releases/latest) [GUI 测试版](https://github.com/Sheyiyuan/zero-beat-gui/releases)

- 所有命令统一从仓库根目录执行：`make help` 查看入口，`make check` 检查两个模块与文档，`make build` 输出 bin/zero。
- `make verify` 汇总本地验收：`check`、独立模块消费、四平台 core 依赖检查、站点构建；真实设备与托管 Git 服务仍需单独验证。
- 在主仓库运行 `make site-install` 或 `make site-build`。网站读取 `zero-beat-tui/docs/` 和 `zero-beat-gui/` 的文档，也把本仓库的[控制协议](zero-control-protocol.md)同步到 `/reference/control-protocol.html`。生成页面由 Pages 构建。
- `make tidy` 使用临时模块代理整理依赖；不在 go.mod 提交兄弟模块相对路径 replace。本地联调由 go.work 指向检出的 core；固定模块版本用于独立消费。
- `make check-modules` 在临时消费目录、GOWORK=off 下运行 test/vet/build。
- `python3 scripts/check-core-deps.py` 检查 Linux、macOS、Windows、Android 的核心依赖和编译；这不是 GUI 平台功能验收。
- 网易云依赖的第三方 replace 必须出现在每个消费模块，不能仅依赖 core 的 replace。
- TUI v0.8.0 使用包含网易云音轨 ID 校验的 Core v0.8.1。发布后续组件版本时，先确认固定的 Core 版本包含所需修复，更新 TUI 的 `go.mod`，并用 `GOWORK=off` 验证独立构建。 [Core v0.8.1](https://github.com/Sheyiyuan/zero-beat-core/tree/v0.8.1)
- 独立构建通过后，发布 TUI 组件标签 `v0.8.0`，更新主仓库的 Core 和 TUI 子模块指针，再由主仓库 `v0.8.0` 标签触发应用打包流水线。各组件标签位于各自的模块仓库根目录。
- TUI 继续使用 `zero` 命令、`zero_<version>_<os>_<arch>` 安装资产和 `releases/latest` 入口。GUI 通过独立仓库发布。
- 源码构建使用带子模块的集成仓库检出，从根目录运行 `make build`。TUI 的依赖包含 Go 模块替换，源码构建由检出的模块配置处理。 [安装指南](../zero-beat-tui/docs/guide/install.md)
- 当前检出没有 .aur 目录；外部 AUR 源码包维护者需更新构建工作目录，二进制包继续使用原资产名。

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

歌单和注释仍使用 v2 快照字段，时间单位不变；新建仓库元数据为 `meta.v=3`，允许无口令初始化，已有 v2 加密仓库普通同步时保留 v2。登录态仅在本机启用后参与同步，详见[同步指南](../zero-beat-tui/docs/guide/sync.md)。合并输入是固定提交的 base/local/remote，而非 Git index stages。同一实体双方不同修改需要选择；不同实体自动合并，删除与空文件不同。账号沿用 LWW，分叉成功生成两个父提交；无共同祖先的非空历史和多个最佳共同祖先明确拒绝。

受管文件在导入、覆盖导出前严格校验；未知字段和版本会停止写同步。所有同步仓库修改先持进程间锁。冲突记录固定提交和本地数据摘要；恢复时重新 fetch，输入改变后归档旧事务并重新计算，旧选择不会应用到新冲突。旧版冲突仍可查看或归档，但不能直接提交。

transaction.json 仅在本地保存阶段和提交 ID。首次加入在检出前记录 joining 阶段，重启后先完成保留本地数据的导入。未完成导入的合并恢复到导出后的本地父提交，再结合当前数据库重新计算；已导入但未推送的提交留待重试。最多三轮非快进重试，不 force push。切换后端只在操作边界发生。

换密钥前写入仅本机的 0600 恢复日志；重启后先检查远端是否已接受新 meta，再决定保留新密钥或恢复旧密钥。网络失败时保留日志，避免把不确定的 push 结果当成失败回滚。
