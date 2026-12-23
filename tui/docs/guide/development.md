# 开发与发布

## 本地开发

所有命令都在仓库根目录（含单一 `go.mod` 与 `Makefile` 的目录）执行，无需进入子目录单独维护模块依赖。

```bash
make help          # 查看全部入口
make check         # gofmt + vet + 测试 + 文档链接
make build         # 输出 bin/zero
make run           # 直接运行 TUI
./bin/zero demo    # 不联网看界面
```

| 目标 | 用途 |
| --- | --- |
| `make check` | fmt-check、vet、测试、文档链接、`git diff --check` |
| `make check-deps` | Linux/macOS/Windows/Android 的 `core/` 依赖边界与编译 |
| `make check-docs` | 只检查 Markdown 本地链接与空白错误 |
| `make check-mobile-bindings` | Go/Dart 数据契约、生成漂移与静态分析（需 Dart） |
| `make check-mobile` | 移动端绑定检查 + Go/Dart/Flutter 全量测试 |
| `make mobile-lib-host` | 构建宿主机 `mobile/build/libzero.so`（供原生 RPC / 同步互通测试） |
| `make mobile-android` | 构建 16KB 对齐的 `libzero.so` 与 Android APK |
| `make site-install` / `site-build` | 站点依赖与生产构建（不需要进子目录） |
| `make verify` | `check` + `check-deps` + `check-site` |
| `make tidy` | 在根目录执行 `go mod tidy` 整理 `go.mod` / `go.sum` |
| `make clean` / `distclean` | 清构建产物 / 连站点 `node_modules` 一起清 |

站点源文件位于 `site/`，统一从根目录用 `make site-build` 触发；`pnpm -C site ...` 仍然可用。

UI 的单元测试会校验整帧尺寸（每行宽度、总行数）与关键字，改布局时先跑 `go test ./tui/internal/tui`。

本地音乐库相关逻辑分布在 `core/library`（扫描、标签与身份）、`core/source/local`（取流与本地歌词）与 `core/lyrics`（LRC、编码与翻译）；改扫描或歌词匹配时先跑 `go test ./core/library ./core/source/local ./core/lyrics`。

运行中的 TUI 也可以用 `zero frame` 读当前帧、`zero +<按键>` / `zero +type` 注入输入，适合脚本或 agent 验证界面；见 [CLI 子命令](../reference/cli.md#控制通道)。

CI（GitHub Actions `ci.yml`）在 push 到 main 与 PR 上执行：gofmt、`make vet`、`make test`、`CGO_ENABLED=0 make build`、`core/` 平台依赖检查、强制 go-git 同步回归、文档链接检查、`sh -n scripts/install.sh`、`goreleaser check`。

## 发布

桌面主线安装包使用 `v1.x.y` 标签触发 GoReleaser 发布；Android 移动端 APK 在同一仓库使用 `mobile-v*` 标签发布。 [v0.8.0 更新说明](../release-notes-v0.8.0.md)

```bash
make check
go test -race ./core/... ./tui/...
make verify
make release-check
# 桌面主线发版：推送 v1.x.y 标签
# Android 移动端发版：推送 mobile-v* 标签
# 详细规则见 ../monorepo-and-sync.md
```

发布前手工过一遍：本地文件夹歌单的添加/重扫/更换目录、下载目录复用身份、本地歌词的编码与翻译、`B` 绑定与失效降级、offset 随来源、双设备同步的仅本机数据保留；以及登录态过期后的自动退出与歌单冻结、单曲补偿、自动响度均衡、双设备首次加入、SSH/HTTPS 切换、歌单冲突的本地/远程/保留两者、换口令、Linux 系统媒体面板与封面。发布说明样例见 [v0.7.0](../release-notes-v0.7.0.md)。

v0.8.0 的内容回归覆盖评论翻页与推荐操作、`u` 当前作者（单人直接进入／多人选择）、`O` 评论作者、主页返回与电台节目播放。同步覆盖默认关闭登录态、每设备启用、v3 无口令初始化与已有 v2 仓库兼容。

本机控制使用临时数据目录和本地测试曲目验收。核对 Unix socket 上的快照与命令、事件补读和实例重启恢复、WebSocket 的只读与控制令牌、MCP 工具、曲目元数据补齐以及网易云音轨 ID 匹配。 [CLI 接入](../reference/cli.md#结构化控制)

GitHub Actions 的 `Release` 工作流会用 GoReleaser 构建：

- Linux / macOS / Windows（Windows 为未验证的交叉编译产物）
- amd64 / arm64
- tar.gz / zip
- `checksums.txt`
- 带 `scripts/install.sh` 的压缩包

产物上传到 GitHub Release；Homebrew tap 暂未自动发布。当前检出没有历史文档所述 `.aur/`；外部 `zero-beat-git` 源码包需要适配单仓布局，`zero-beat-bin` 继续使用原资产名。本次不代表外部 AUR 已更新。

## 分层与契约

模块分层、数据流与事件循环约束见 [ARCHITECTURE.md](../../ARCHITECTURE.md)；已定下来的决策与理由见 [ADR 索引](../adr/README.md)。

单仓结构、构建发布与双后端配置见[单仓布局与同步指南](../monorepo-and-sync.md)。
