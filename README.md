# zero-beat · 零拍

零拍是面向 Linux 桌面的 AI Native 多源音乐播放器，支持 B 站、网易云音乐与本地曲库。

> **分支说明**：当前 `main` 分支已进入 **v1.x** 开发线（桌面端：Linux 优先的 Core Daemon + 平级 TUI / MCP / CLI 架构；移动端：`mobile/` 客户端，Android 优先，不再交付桌面 GUI；见 [v1 架构蓝图](docs/v1-architecture.md)）。如需 **v0.8.x 稳定版**或早期 **Android 测试版**，请切换至 `v0-main` 分支或访问 [v0 文档](https://sheyiyuan.github.io/zero-beat/v0/)。

[网页文档](https://sheyiyuan.github.io/zero-beat/) · [v0 历史文档](https://sheyiyuan.github.io/zero-beat/v0/) · [下载稳定版](https://github.com/Sheyiyuan/zero-beat/releases/latest)

## v1 演进方向（main）

- **Core Daemon 独立宿主**：由 `zero` 核心统一持有播放会话、音频输出、Linux MPRIS 与 SNI 系统托盘，任意入口按需拉起，关窗不中断播放。
- **桌面端平级接入**：`zero tui`、`zero mcp` 与 `zero rpc` / `zero events` 共用同一套结构化控制与事件游标协议。 [控制协议](docs/zero-control-protocol.md)
- **移动端独立图形客户端**：`mobile/` 专注移动端（Android 优先，不优先考虑 iOS，保留未来移动扩展余地，不再交付桌面 GUI），通过共享 `core/` 与 Git 同步仓库和桌面端互通曲库。
- **AI 电台与工具链**：以 `zero mcp` 作为 AI 一等入口，配合 [Zero Events Skill](skills/zero-events/SKILL.md) 实现选曲、队列编排与事件驱动串场。

## 仓库结构

本仓库采用单一 Monorepo 结构与根目录单一 `go.mod`（`module github.com/sheyiyuan/zero-beat`），不再使用 Git submodule 或 `go.work`：

| 路径 | 职责 |
| --- | --- |
| `core/` | 共享 Go 业务内核：app/store/source/player/sync/media/session/daemon 等 |
| `tui/` | 桌面终端应用、Core Daemon 入口、MCP 与 CLI（`tui/cmd/zero`） |
| `mobile/` | Flutter 移动端客户端（Android 优先，不优先考虑 iOS，保留未来移动扩展余地，不再交付桌面 GUI）与原生 Go 桥接 |
| `site/` | VitePress 文档站；读取 `tui/` 与 `mobile/` 文档生成页面 |
| `docs/`、`assets/` | 集成、架构与发布文档，以及网站品牌素材 |
| `scripts/`、`Makefile` | 统一检查、构建、打包与发布 |

## 从源码运行

```bash
git clone https://github.com/Sheyiyuan/zero-beat.git
cd zero-beat
make build
./bin/zero
```

## 构建与检查

```bash
make help
make check                  # fmt / vet / 测试 / 文档链接
make check-deps             # 四平台 core 依赖边界与编译
make check-mobile-bindings  # Go/Dart 数据契约与生成漂移检查（需 Dart）
make check-mobile           # 移动端绑定 + Go/Dart/Flutter 测试
make mobile-lib-host        # 构建宿主机 build/libzero.so（供原生 RPC / 同步互通测试）
make mobile-android         # 构建 16KB 对齐的 libzero.so 与 Android APK
make build                  # 构建 bin/zero
make run                    # 直接运行 TUI
make verify                 # check + check-deps + 站点构建
make site-build             # 构建 site/
make version
```

发布约定：桌面主线使用 `v1.x.y` 标签触发 GoReleaser 打包；Android APK 在本仓库使用 `mobile-v*` 标签触发构建并发布至主仓库 Releases。 [发布步骤](docs/monorepo-and-sync.md#构建与发布)

## 数据与文档

- TUI 用户文档、截图与发布说明在 `tui/docs/` 维护；
- 移动端开发文档、设计与数据契约在 `mobile/` 维护，网站区分已验证准备项与待实现功能；
- 网站从当前仓库读取源文档，生成页面不提交；编辑链接直接指向本仓库对应源文件；
- 网站文件、文档或素材更新时，主仓库 Pages 工作流重新构建；
- 根目录 `docs/` 保留集成与架构文档，网站维护方式见 [site/README.md](site/README.md)；
- 同步默认不包含登录态；新建仓库使用支持无口令初始化的 v3，已有 v2 加密仓库仍可使用。TUI 与移动端共用 `core/` 的数据与同步实现。

## 许可

[AGPL-3.0](LICENSE)。打包发布需同时提供对应源码版本。
