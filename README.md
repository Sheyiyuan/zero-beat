# zero-beat · 零拍

零拍是在终端里听 B 站、网易云音乐和本地歌曲的播放器。本仓库通过 Git 子模块集成 Core、TUI 和 GUI，负责统一构建、应用打包与网站发布。

[网页文档](https://sheyiyuan.github.io/zero-beat/) · [下载 TUI 稳定版](https://github.com/Sheyiyuan/zero-beat/releases/latest) · [Android 测试包](https://github.com/Sheyiyuan/zero-beat-gui/releases)

## TUI v0.8.0

安装入口提供 Linux、macOS 和 Windows 构建。Android GUI v0.1.2 测试包独立分发，修复了网易云歌单加载并更换了测试签名。旧版 Android 用户请先同步或备份数据，再卸载旧版并安装。 [Android v0.1.2 发布说明](zero-beat-gui/docs/release-notes-v0.1.2.md)

- **评论、推荐和播客电台**。用 `i` 读评论、`I` 找相关推荐、`u` 打开当前曲目作者主页。页头菜单和 `N` 命令面板可打开网易云播客／电台并将节目入队。
- **脚本控制与播放事件**。`zero rpc` 通过 Unix socket 查状态、查队列和控制播放。`zero events --follow` 实时订阅，`zero events --after <cursor>` 从游标补读。WebSocket 默认关闭，需要时用 `zero tui --ws` 启用本机连接。 [控制协议](docs/zero-control-protocol.md)
- **AI 电台**。在运行 TUI 后，以 `zero mcp` 为 MCP 客户端的启动命令。AI 可查询曲目、评论和相关推荐，选下一首并按事件核对交接。 [Zero Events Skill](skills/zero-events/SKILL.md)
- **同步**。登录态同步默认关闭。新建同步仓库使用支持无口令初始化的 v3，已有 v2 加密仓库可继续同步。

[v0.8.0 更新说明](zero-beat-tui/docs/release-notes-v0.8.0.md) · [v0.7.2 历史补丁](https://github.com/Sheyiyuan/zero-beat/releases/tag/v0.7.2)

## 仓库关系

| 路径 | 仓库 | 职责 |
| --- | --- | --- |
| `zero-beat-core/` | [zero-beat-core](https://github.com/Sheyiyuan/zero-beat-core) | 共享 Go 模块：app/store/source/player/sync/media 等 |
| `zero-beat-tui/` | [zero-beat-tui](https://github.com/Sheyiyuan/zero-beat-tui) | TUI 应用，通过 Go module 依赖 Core |
| `zero-beat-gui/` | [zero-beat-gui](https://github.com/Sheyiyuan/zero-beat-gui) | Flutter GUI，Android 测试包独立发布，桌面安装包暂缓 |
| `zero-beat-site/` | 本仓库普通目录 | VitePress 网站；读取 TUI/GUI 子模块文档 |
| `docs/`、`assets/` | 本仓库 | 集成、架构与发布文档，以及网站品牌素材 |
| `scripts/`、`Makefile` | 本仓库 | 统一检查、构建、打包与发布 |

TUI 依赖 core 的方式是 **Go module**，不是把 core 源码放进 TUI；本仓库的 `go.work` 只在本地联调时把 `zero-beat-core` 指到子模块。

## 从源码运行

```bash
git clone --recurse-submodules git@github.com:Sheyiyuan/zero-beat.git
cd zero-beat
make build
./bin/zero
```

## 构建与检查

```bash
make help
make check        # fmt/vet/两模块测试/文档链接
make check-gui-bindings # Go/Dart 数据契约与生成漂移检查（需 Dart）
make build        # bin/zero
make run          # 直接运行 TUI
make verify       # check + 独立模块 + 四平台依赖 + 站点构建
make site-build   # 构建 zero-beat-site
make version
```

准备 TUI 发布时，先确认 Core 依赖版本包含本次修复，再发布 TUI 组件标签并更新本仓库的子模块指针。主仓库的应用版本标签触发 GitHub Actions 打包。 [发布步骤](docs/monorepo-and-sync.md#构建与发布)

## 数据与文档

- TUI 用户文档、截图与发布说明只在 `zero-beat-tui/docs/` 维护；
- GUI 开发文档、桌面／移动端两套设计与数据契约在 `zero-beat-gui/` 维护，网站区分已验证准备项与待实现功能；
- 网站读取本仓库锁定的子模块版本，生成页面不提交；编辑链接返回对应源仓库；
- 网站文件或组件子模块指针更新时，主仓库 Pages 工作流重新构建；
- 主仓库 `docs/` 保留集成与发布说明，网站维护方式见 [zero-beat-site/README.md](zero-beat-site/README.md)；
- 同步默认不包含登录态；新建仓库使用支持无口令初始化的 v3，已有 v2 加密仓库仍可使用。TUI 与 GUI 共用 core 的数据/同步实现。

## 许可

[AGPL-3.0](LICENSE)。各子模块保留自己的 LICENSE；打包发布需同时提供对应源码版本。
