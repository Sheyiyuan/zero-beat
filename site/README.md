# site

zero-beat 单仓 Monorepo 内的 VitePress 文档站目录，统一发布到 <https://sheyiyuan.github.io/zero-beat/>。`core/`、`tui/`、`mobile/` 与 `site/` 同属本仓库，不再使用 Git submodule。

## 内容来源

- TUI 用户指南、参考、发布说明和截图：`../tui/docs/`。保留现有 `/guide/`、`/reference/`、`/changelog/` 和 `/images/` 地址。
- 移动端概览与开发文档：`../mobile/README.md` 和 `../mobile/docs/`，生成 `/gui/` 栏目（保留既有路由）。
- 移动端 SVG 预览、索引与 token：来自 `../mobile/design/`，复制静态资源至 `/gui-design/`；源码和生成脚本在 `../mobile/design/` 维护。
- 网站首页、导航、主题：本目录；品牌素材：仓库根目录 `../assets/`。
- 本机控制协议：从仓库根目录 `../docs/zero-control-protocol.md` 生成 `/reference/control-protocol`，保留一份协议原文。其余集成文档需要时链接到 GitHub。

构建直接读取当前仓库工作树中的文档。生成页面和图片不提交，也不直接编辑；页面的“在 GitHub 编辑本页”会指向本仓库对应源文件。未生成到网站的源码/设计链接使用当前提交的 GitHub 地址。

## 开发与构建

需要 Node.js 22、pnpm 10。直接克隆主仓库后即可在根目录构建（无需 `--recurse-submodules`）。

从仓库根目录执行：

```sh
make site-install
make site-dev
make site-build
```

也可以在本目录执行 `pnpm dev` 或 `pnpm build`；二者都先运行 `scripts/sync.mjs`。仅验证内容同步可运行 `node scripts/sync.mjs`。

主仓库 `.github/workflows/pages.yml` 在本站源码、文档或素材变更后部署。`SITE_BASE` 控制部署基础路径，GitHub 项目页使用 `/zero-beat/`。

迁移来源与历史备份见 [IMPORT.md](IMPORT.md)。
