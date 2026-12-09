import fs from 'node:fs'
import path from 'node:path'
import { defineConfig } from 'vitepress'

// 侧栏由 pnpm sync 生成的 manifest 拼装，新增文档不用改这里
const manifest = JSON.parse(
  fs.readFileSync(path.resolve(import.meta.dirname, 'manifest.json'), 'utf8')
)

// GitHub Pages 项目页部署在 /<repo>/ 下；本地 dev 默认根路径。
const base = (process.env.SITE_BASE || '/').replace(/\/+$/, '/')

const order = {
  guide: [
    'install',
    'quickstart',
    'library',
    'playback',
    'download',
    'sync',
    'sysmedia',
    'theme',
    'limitations',
    'privacy',
  ],
  reference: ['keys', 'keymap', 'cli', 'control-protocol'],
}

function group(title, dir, ranked) {
  const items = manifest.filter((p) => p.route.startsWith(`/${dir}/`))
  const sorted = items.sort((a, b) => {
    const ka = ranked.indexOf(path.basename(a.route))
    const kb = ranked.indexOf(path.basename(b.route))
    return (ka < 0 ? 99 : ka) - (kb < 0 ? 99 : kb)
  })
  return { text: title, items: sorted.map((p) => ({ text: p.title, link: p.route })) }
}

const changelog = manifest
  .filter((p) => p.route.startsWith('/changelog/'))
  .sort((a, b) => b.route.localeCompare(a.route))
  .map((p) => ({ text: p.title, link: p.route }))

const guiReleaseLabel: Record<string, string> = {
  '/gui/release-notes-v0.1.1': 'v0.1.1 测试版发布说明',
  '/gui/release-notes-v0.1.0': 'v0.1.0 测试版发布说明',
}

const guiReleaseNotes = manifest
  .filter((p) => p.route.startsWith('/gui/release-notes-'))
  .sort((a, b) => b.route.localeCompare(a.route))
  .map((p) => ({ text: guiReleaseLabel[p.route] || p.title, link: p.route }))

export default defineConfig({
  lang: 'zh-CN',
  title: 'zero-beat 零拍',
  description: 'B 站 + 网易云多端音乐播放器（终端 TUI & Android 移动端）：双源搜索、混源队列、本地音乐库、逐行歌词与歌词来源绑定、下载与跨设备同步',
  // GitHub Pages 项目页部署在 /<repo>/ 下；本地 dev 默认根路径。
  base,
  // GitHub Pages 不做 clean URL 重写，统一输出 .html。
  cleanUrls: false,
  srcExclude: ['README.md', 'IMPORT.md'],
  lastUpdated: true,
  head: [
    ['link', { rel: 'icon', type: 'image/png', href: `${base}assets/icons/appicon-256.png` }],
    ['meta', { property: 'og:title', content: 'zero-beat · 零拍' }],
    ['meta', {
      property: 'og:description',
      content: 'B 站 + 网易云音乐终端播放器：双源搜索、混源队列、本地音乐库、逐行歌词与歌词来源绑定、跨设备同步',
    }],
  ],

  themeConfig: {
    logo: '/assets/icons/appicon-round.svg',
    siteTitle: 'zero-beat',
    nav: [
      {
        text: 'TUI 指南', activeMatch: '/guide/', items: [
          { text: '安装', link: '/guide/install' },
          { text: '快速上手', link: '/guide/quickstart' },
          { text: '跨设备同步', link: '/guide/sync' },
          { text: '已知限制', link: '/guide/limitations' },
        ]
      },
      {
        text: 'TUI 参考', activeMatch: '/reference/', items: [
          { text: '按键速查', link: '/reference/keys' },
          { text: 'CLI 与 MCP', link: '/reference/cli' },
          { text: '本机控制与事件协议', link: '/reference/control-protocol' },
        ],
      },
      { text: 'TUI 更新', activeMatch: '/changelog/', items: changelog.slice(0, 3) },
      { text: '移动端 / GUI', activeMatch: '/gui/', link: '/gui/' },
      { text: 'v0 文档', link: 'https://sheyiyuan.github.io/zero-beat/v0/' },
    ],
    sidebar: {
      '/gui/': [
        ...(guiReleaseNotes.length ? [{ text: '发布说明', items: guiReleaseNotes }] : []),
        {
          text: 'GUI（开发与验收）',
          items: manifest
            .filter(
              (p) =>
                p.route.startsWith('/gui/') &&
                !p.route.startsWith('/gui/decisions/') &&
                !p.route.startsWith('/gui/release-notes-')
            )
            .map((p) => ({ text: p.title, link: p.route })),
        },
        {
          text: '设计决策',
          items: manifest
            .filter((p) => p.route.startsWith('/gui/decisions/'))
            .map((p) => ({ text: p.title, link: p.route })),
        },
      ],
      '/': [
        group('用户手册', 'guide', order.guide),
        group('参考', 'reference', order.reference),
        { text: '发布说明', items: changelog },
      ],
    },
    socialLinks: [{ icon: 'github', link: 'https://github.com/Sheyiyuan/zero-beat' }],
    editLink: {
      pattern: ({ filePath }) => {
        // 此函数会被序列化到客户端，所有映射都在函数内，不能闭包引用 manifest。
        if (filePath === 'index.md') return 'https://github.com/Sheyiyuan/zero-beat/edit/main/zero-beat-site/index.md'
        if (filePath === 'reference/control-protocol.md') return 'https://github.com/Sheyiyuan/zero-beat/edit/main/docs/zero-control-protocol.md'
        if (filePath.startsWith('gui/')) {
          const source = filePath === 'gui/index.md' ? 'README.md' : 'docs/' + filePath.slice(4).replace(/(^|\/)index\.md$/, '$1README.md')
          return 'https://github.com/Sheyiyuan/zero-beat-gui/edit/main/' + source
        }
        const source = filePath.startsWith('changelog/')
          ? 'docs/release-notes-' + filePath.slice('changelog/'.length)
          : 'docs/' + filePath
        return 'https://github.com/Sheyiyuan/zero-beat-tui/edit/main/' + source
      },
      text: '在 GitHub 编辑本页',
    },
    footer: {
      message: 'AGPL-3.0 · 本项目不提供、不托管任何音源内容，音频与封面版权归 B 站、网易云及权利人所有。',
      copyright: 'zero-beat · 零拍 © 2026 Sheyiyuan',
    },
    search: { provider: 'local' },
    outline: { level: [2, 3], label: '本页目录' },
    docFooter: { prev: '上一页', next: '下一页' },
    darkModeTitle: '深色模式',
    returnToTopLabel: '回到顶部',
    sidebarMenuLabel: '目录',
    lastUpdatedText: '最后更新',
  },
})
