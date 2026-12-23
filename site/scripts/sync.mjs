// 从单仓各模块目录生成页面；本站维护导航与主题。
import fs from 'node:fs'
import path from 'node:path'
import { execFileSync } from 'node:child_process'

const repo = path.resolve(import.meta.dirname, '..', '..')
const site = path.join(repo, 'site')
const tui = path.join(repo, 'tui')
const mobile = path.join(repo, 'mobile')
const mobileDesign = path.join(mobile, 'design')
const mobileImages = path.join(mobile, 'docs/images')
const designAsset = /\.(svg|png|webp|html|css|js|json)$/i
const pages = []
const push = (source, src, dest, route) => pages.push({ source, src, dest, route })

for (const source of [tui, mobile]) {
  if (!fs.existsSync(path.join(source, 'docs'))) {
    throw new Error(`缺少 ${path.basename(source)}/docs 目录`)
  }
}

// 保留已发布的 TUI URL，旧书签和搜索结果继续有效。
for (const dir of ['guide', 'reference']) {
  for (const file of fs.readdirSync(path.join(tui, 'docs', dir)).sort()) {
    if (!file.endsWith('.md') || file === 'development.md') continue
    push(tui, `docs/${dir}/${file}`, `${dir}/${file}`, `/${dir}/${file.slice(0, -3)}`)
  }
}
for (const file of fs.readdirSync(path.join(tui, 'docs')).sort()) {
  const match = file.match(/^release-notes-(.+)\.md$/)
  if (match) push(tui, `docs/${file}`, `changelog/${match[1]}.md`, `/changelog/${match[1]}`)
}
push(repo, 'docs/zero-control-protocol.md', 'reference/control-protocol.md', '/reference/control-protocol')
push(mobile, 'README.md', 'gui/index.md', '/gui/')
function addGUIDocs(dir = '') {
  for (const entry of fs.readdirSync(path.join(mobile, 'docs', dir), { withFileTypes: true }).sort((a, b) => a.name.localeCompare(b.name))) {
    const rel = path.posix.join(dir, entry.name)
    if (entry.isDirectory()) addGUIDocs(rel)
    else if (entry.name.endsWith('.md')) {
      const dest = `gui/${rel.replace(/(^|\/)README\.md$/, '$1index.md')}`
      push(mobile, `docs/${rel}`, dest, `/${dest.replace(/index\.md$/, '').replace(/\.md$/, '')}`)
    }
  }
}
addGUIDocs()

const routeOf = new Map(pages.map(page => [path.join(page.source, page.src), page.route]))
const sources = [{
  root: repo,
  name: 'zero-beat',
  commit: execFileSync('git', ['-C', repo, 'rev-parse', 'HEAD'], { encoding: 'utf8' }).trim(),
}]
const manifest = pages.map(page => ({
  src: path.relative(repo, path.join(page.source, page.src)).split(path.sep).join('/'),
  dest: page.dest,
  route: page.route,
  title: titleOf(fs.readFileSync(path.join(page.source, page.src), 'utf8'), page.route),
}))

function rewrite(link, from) {
  if (/^(?:[a-z][a-z\d+.-]*:|\/|#)/i.test(link)) return link
  const match = link.match(/^([^?#]*)(.*)$/)
  const target = path.resolve(path.dirname(from), decodeURIComponent(match[1]))
  const suffix = match[2]
  const page = routeOf.get(target) || routeOf.get(path.join(target, 'README.md'))
  if (page) return page + suffix
  const design = path.relative(mobileDesign, target)
  if (!design.startsWith('..') && !path.isAbsolute(design) && designAsset.test(target)) {
    if (!fs.existsSync(target)) throw new Error(`无效设计资源：${path.relative(repo, from)} -> ${link}`)
    return '/gui-design/' + design.split(path.sep).join('/') + suffix
  }
  const guiImg = path.relative(mobileImages, target)
  if (!guiImg.startsWith('..') && !path.isAbsolute(guiImg)) {
    if (!fs.existsSync(target)) throw new Error(`无效 GUI 图片：${path.relative(repo, from)} -> ${link}`)
    return '/images/gui/' + guiImg.split(path.sep).join('/') + suffix
  }
  const images = path.relative(path.join(tui, 'docs/images'), target)
  if (!images.startsWith('..') && !path.isAbsolute(images)) return '/images/' + images.split(path.sep).join('/') + suffix
  for (const root of [tui, repo]) {
    const asset = path.relative(path.join(root, 'assets'), target)
    if (!asset.startsWith('..') && !path.isAbsolute(asset)) return '/assets/' + asset.split(path.sep).join('/') + suffix
  }
  // 未选入网站的设计/源码链接指向本仓库的固定提交。
  const source = sources.find(({ root }) => target.startsWith(root + path.sep))
  if (!source || !fs.existsSync(target)) throw new Error(`无效链接：${path.relative(repo, from)} -> ${link}`)
  const rel = path.relative(source.root, target).split(path.sep).map(encodeURIComponent).join('/')
  const kind = fs.statSync(target).isDirectory() ? 'tree' : 'blob'
  return `https://github.com/Sheyiyuan/${source.name}/${kind}/${source.commit}/${rel}${suffix}`
}

// 只清理本站生成的目录，避免已移除文档残留在搜索索引和部署产物中。
for (const dir of ['guide', 'reference', 'adr', 'architecture', 'design', 'changelog', 'gui', 'public/images', 'public/assets', 'public/gui-design']) {
  fs.rmSync(path.join(site, dir), { recursive: true, force: true })
}
fs.cpSync(path.join(tui, 'docs/images'), path.join(site, 'public/images'), { recursive: true })
if (fs.existsSync(mobileImages)) {
  fs.cpSync(mobileImages, path.join(site, 'public/images/gui'), { recursive: true })
}
fs.cpSync(path.join(repo, 'assets'), path.join(site, 'public/assets'), { recursive: true })
if (fs.existsSync(mobileDesign)) {
  fs.cpSync(mobileDesign, path.join(site, 'public/gui-design'), {
    recursive: true,
    filter: src => fs.statSync(src).isDirectory() || designAsset.test(src),
  })
}

const linkRe = /(!?\[[^\]]*\]\()([^)\s]+)(\))/g
const imgRe = /(<img[^>]*\bsrc=")([^"]+)(")/g
for (const [index, page] of pages.entries()) {
  const from = path.join(page.source, page.src)
  const body = fs.readFileSync(from, 'utf8')
    .replace(linkRe, (_, pre, target, post) => pre + rewrite(target, from) + post)
    .replace(imgRe, (_, pre, target, post) => pre + rewrite(target, from) + post)
  const title = manifest[index].title
  const frontmatter = `---\ntitle: ${JSON.stringify(title)}\n---\n`
  const notice = page.source === mobile ? '\n::: info GUI 定位与发布\nzero-beat GUI 专注移动端（Android 优先，不优先考虑 iOS，保留未来移动扩展余地；不再交付桌面 GUI，桌面端由 Core Daemon + TUI + MCP + CLI 承担）。Android v0.1.x 测试版提供手机 arm64 安装包。 [GUI 测试版下载](https://github.com/Sheyiyuan/zero-beat/releases)\n:::\n\n' : ''
  const content = body.startsWith('---\n')
    ? body.replace(/^(---\n[\s\S]*?\n---\n)/, '$1' + notice)
    : frontmatter + notice + body
  const output = path.join(site, page.dest)
  fs.mkdirSync(path.dirname(output), { recursive: true })
  fs.writeFileSync(output, content)
}
fs.writeFileSync(path.join(site, '.vitepress/manifest.json'), JSON.stringify(manifest, null, 2) + '\n')

function titleOf(body, fallback) {
  return (body.match(/^#\s+(.+)$/m)?.[1] || fallback).trim()
}
console.log(`已同步 ${pages.length} 个页面：TUI 用户文档、本机控制协议与 GUI 开发文档`)
