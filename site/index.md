---
layout: home

hero:
  name: zero-beat · 零拍
  text: B 站 + 网易云多端音乐播放器
  tagline: 终端 TUI 与 Android 移动端共用同一套曲库、播放与 Git 同步核心；在同一处搜索、收藏、排队、离线下载与逐行歌词。
  image:
    src: /assets/icons/appicon-round.svg
    alt: zero-beat 应用图标
  actions:
    - theme: brand
      text: 下载 Android APK（Releases）
      link: https://github.com/Sheyiyuan/zero-beat/releases
    - theme: alt
      text: 桌面终端安装
      link: '#downloads'
    - theme: alt
      text: 快速上手
      link: /guide/quickstart
    - theme: alt
      text: GitHub
      link: https://github.com/Sheyiyuan/zero-beat

features:
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M3 14h3a2 2 0 0 1 2 2v3a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-7a9 9 0 0 1 18 0v7a2 2 0 0 1-2 2h-1a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h3"/></svg>
    title: 双源登录与搜索
    details: B 站与网易云各自扫码登录，单源或合并搜索，混源队列，本地歌单可混装两平台曲目。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/><path d="M9 17v-5.5m0 2a1.75 1.75 0 1 0 0 .01"/><path d="M14 16v-5a1 1 0 0 1 1-1h1"/></g></svg>
    title: 本地音乐库
    details: 手动添加一个文件夹就是一个只读歌单：只扫当前层、可重扫、不监听；下载目录也能直接当文件夹歌单，不会重复。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><rect width="18" height="14" x="3" y="5" rx="2" ry="2"/><path d="M7 15h4m4 0h2M7 11h2m4 0h4"/></g></svg>
    title: 逐行歌词与歌词来源
    details: 平台歌词、本地 .lrc 与内嵌歌词、LRCLIB 依次兜底；匹配不准按 B 手动指定来源，偏移跟着当前来源走。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M12.83 2.18a2 2 0 0 0-1.66 0L2.6 6.08a1 1 0 0 0 0 1.83l8.58 3.91a2 2 0 0 0 1.66 0l8.58-3.9a1 1 0 0 0 0-1.83z"/><path d="M2 12a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 12"/><path d="M2 17a1 1 0 0 0 .58.91l8.6 3.91a2 2 0 0 0 1.65 0l8.58-3.9A1 1 0 0 0 22 17"/></g></svg>
    title: 混合歌单
    details: 一个歌单引用多个歌单，再追加自己的曲目；引用源会跟着更新，自己的改动不会动到原歌单。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M12 15V3m9 12v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10l5 5l5-5"/></g></svg>
    title: 下载与本地优先
    details: 界面里批量下载、统一管理，命令行也能下；断点续传，无损封装并写好歌曲信息，已下载的歌优先播本地。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M15 6a9 9 0 0 0-9 9V3"/><circle cx="18" cy="6" r="3"/><circle cx="6" cy="18" r="3"/></g></svg>
    title: 跨设备同步
    details: 歌单、键位与注释可同步到你自己的 git 仓库；文件夹歌单、仅本机歌单与本地歌词绑定留在本机，冲突逐项选择。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M12 22a1 1 0 0 1 0-20a10 9 0 0 1 10 9a5 5 0 0 1-5 5h-2.25a1.75 1.75 0 0 0-1.4 2.8l.3.4a1.75 1.75 0 0 1-1.4 2.8z"/><circle cx="13.5" cy="6.5" r=".5" fill="currentColor"/><circle cx="17.5" cy="10.5" r=".5" fill="currentColor"/><circle cx="6.5" cy="12.5" r=".5" fill="currentColor"/><circle cx="8.5" cy="7.5" r=".5" fill="currentColor"/></g></svg>
    title: 多彩主题
    details: 两套内置配色各有深浅变体，还能用 theme.toml 逐项覆盖颜色；快捷键全部可自定义。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><g fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2"><path d="M11 4.7a.7.7 0 0 0-1.2-.5L6.4 7.6A1.4 1.4 0 0 1 5.4 8H3a1 1 0 0 0-1 1v6a1 1 0 0 0 1 1h2.4a1.4 1.4 0 0 1 1 .4l3.4 3.4a.7.7 0 0 0 1.2-.5z"/><path d="M16 9a5 5 0 0 1 0 6m3.4 3.4a9 9 0 0 0 0-12.8"/></g></svg>
    title: 音量与响度
    details: 全局与单曲 dB 补偿，自动响度均衡可选。
  - icon: >-
        <svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24"><path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 19h8M4 17l6-6l-6-6"/></svg>
    title: 终端与移动端协同
    details: 终端 TUI 轻快顺手、接入系统媒体键；Android 移动端触屏交互、支持后台播放与锁屏控制，两端共用曲库与 Git 同步。
---

## 各平台下载 {#downloads}

<div class="download-grid">
  <div class="download-card download-card--featured">
    <div class="download-card-head">
      <strong>Android 移动端</strong>
      <span class="download-badge download-badge--beta">mobile-v* / v0.1.2 测试版</span>
    </div>
    <p>Flutter 图形界面 + Go 核心，支持后台播放、锁屏媒体控制、下载与 Git 同步。仅提供 <code>arm64-v8a</code> 侧载安装包，统一在主仓库通过 <code>mobile-v*</code> 标签发布。</p>
    <div class="download-actions">
      <a class="download-btn download-btn--primary" href="https://github.com/Sheyiyuan/zero-beat/releases">前往 Releases 下载 APK</a>
      <a class="download-btn" href="./gui/release-notes-v0.1.2.html">发布说明</a>
    </div>
  </div>

  <div class="download-card">
    <div class="download-card-head">
      <strong>Linux / macOS（终端 TUI）</strong>
      <span class="download-badge">稳定版</span>
    </div>
    <p>一行脚本安装（需系统 <code>ffmpeg</code>）；Arch Linux 可通过 AUR 安装 <code>zero-beat-bin</code> 或 <code>zero-beat-git</code>。</p>
    <pre class="download-cmd"><code>curl -fsSLO https://github.com/Sheyiyuan/zero-beat/releases/latest/download/install.sh &amp;&amp; sh install.sh</code></pre>
    <div class="download-actions">
      <a class="download-btn" href="./guide/install.html">完整安装指南</a>
      <a class="download-btn" href="https://github.com/Sheyiyuan/zero-beat/releases/latest">GitHub Releases</a>
    </div>
  </div>

  <div class="download-card">
    <div class="download-card-head">
      <strong>Windows（终端 TUI）</strong>
      <span class="download-badge">预编译包</span>
    </div>
    <p>提供预编译 zip 压缩包，需自备 <code>ffmpeg</code> 与现代终端（如 Windows Terminal）。桌面端统一由 Core Daemon + TUI + MCP + CLI 承担，不再交付桌面 GUI。</p>
    <div class="download-actions">
      <a class="download-btn" href="https://github.com/Sheyiyuan/zero-beat/releases/latest">下载 Windows zip</a>
      <a class="download-btn" href="./gui/index.html">查看平台规划</a>
    </div>
  </div>
</div>

<div class="release-note">
  <strong>TUI v0.8.0</strong>
  <span>评论、相关推荐、用户与歌手主页、网易云电台及本机控制。</span>
  <a href="./changelog/v0.8.0.html">v0.8.0 更新说明 →</a>
</div>

> Android APK 现统一在主仓库通过 `mobile-v*` 标签发布（历史 v0.1.2 补丁版修复了网易云歌单加载并更换了测试签名；旧版用户升级前请先同步或备份数据，再卸载旧版并安装）。 [v0.1.2 发布说明](/gui/release-notes-v0.1.2) · [GitHub Releases](https://github.com/Sheyiyuan/zero-beat/releases)

<img src="/assets/readme/hero.svg" alt="zero-beat 零拍：两个平台，为你同频" style="width:100%;border-radius:12px" />

## TUI 界面

<ShotCarousel />

## Android 移动端预览（测试版）

与 TUI 共用 `core/` 曲库、播放与跨设备同步能力；Android `arm64-v8a` 安装包统一在主仓库通过 `mobile-v*` 标签发布。详见 [移动端开发概览](/gui/) 与 [v0.1.2 发布说明](/gui/release-notes-v0.1.2)。

<div class="gui-preview-grid">
<div class="gui-preview-card">

![Android GUI 首页（深色主题）](/images/gui/android-home-dark.png)

<div class="gui-preview-caption"><strong>首页 · 深色</strong><span>双源曲库与底部播放环</span></div>
</div>
<div class="gui-preview-card">

![Android GUI 首页（浅色主题）](/images/gui/android-home-light.png)

<div class="gui-preview-caption"><strong>首页 · 浅色</strong><span>佐洛红浅色主题适配</span></div>
</div>
<div class="gui-preview-card">

![Android GUI 播放页](/images/gui/android-playing.png)

<div class="gui-preview-caption"><strong>播放与歌词</strong><span>进度环、封面与逐行歌词</span></div>
</div>
<div class="gui-preview-card">

![Android GUI 歌单页](/images/gui/android-playlist.png)

<div class="gui-preview-caption"><strong>歌单详情</strong><span>混源歌单与曲目操作</span></div>
</div>
<div class="gui-preview-card">

![Android GUI 我的页面](/images/gui/android-mine.png)

<div class="gui-preview-caption"><strong>我的</strong><span>账号状态、下载与同步入口</span></div>
</div>
</div>

## AI 电台与本机控制

v0.8.0 可把正在播放的 Zero TUI 接到 AI 客户端。Linux 和 macOS 上，将 Zero 可执行文件的绝对路径填入客户端的 `command`，参数设为 `["mcp"]`。启动 TUI 后，客户端可以读取当前歌曲、评论和推荐，生成文字串场，并将选中的推荐排到下一首。 [MCP 接入](/reference/cli#mcp-接入) · [Zero Skill](https://github.com/Sheyiyuan/zero-beat/tree/main/skills/zero-events)

脚本可使用 `zero rpc` 查询状态，用 `zero events --follow` 实时接收切歌、暂停和队列变化，断线后按游标补读。需要 WebSocket 时，启动 TUI 时加 `--ws` 开启本机监听。 [本机控制与事件协议](/reference/control-protocol)

## 文档地图

- 用户先看 [安装](/guide/install) → [快速上手](/guide/quickstart) → [按键速查](/reference/keys)。
- 功能专题包括 [曲库与歌单](/guide/library)、[播放与歌词](/guide/playback)、[下载](/guide/download)、[跨设备同步](/guide/sync)、[系统媒体](/guide/sysmedia)和[主题与配色](/guide/theme)。
- 配置与接口见[自定义快捷键](/reference/keymap)、[CLI 子命令](/reference/cli)和[本机控制与事件协议](/reference/control-protocol)。
- 图形客户端见 [GUI 开发概览](/gui/)和[双端设计预览](/gui/15-design-preview)。
- 使用边界见[已知限制](/guide/limitations)和[数据与隐私](/guide/privacy)。

## 免责声明

本项目仅供学习、研究与技术交流，不用于商业用途。B 站与网易云的音频、视频、封面、商标等内容版权归对应平台及权利人所有，本项目不托管任何音源内容；使用可能遇到账号风控、封禁、接口失效或数据丢失，风险自担。完整条款见[数据与隐私](/guide/privacy#免责声明)。

许可证：[AGPL-3.0](https://github.com/Sheyiyuan/zero-beat/blob/main/LICENSE)。
