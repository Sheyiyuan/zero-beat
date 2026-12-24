# 后续待办与演进清单

> **基线说明**：本文档整理 `core/` 已完成纯逻辑接口（歌名别名、B 站双优先级防风控调度、取消收藏夹 300 条上限的分页/增量早停同步、B 站分 P / 合集 / 订阅收藏夹 / 稍后再看与 `OpenLink` 浏览分流）之后的**未完成前端接线、移动端 Media3 迁移方案及产品/架构待完善项**，用于后续分阶段排期落地。

---

## 一、本次 `core/` 新能力的跨端接线与契约同步（高优先）

核心纯逻辑与单测均已就绪，下列上层入口尚待接入：

### 1. `mobile/wire` 与 Dart 绑定同步

- **背景**：本次变更在 `core/` 侧新增了导出字段与枚举值，目前仅同步了 [project_test.go](../mobile/wire/project_test.go) 的 `BrowseKind` 枚举断言；在无 Dart 环境的构建机上尚未重新运行生成器。
- **待办项**：
  1. 评估并将以下 `core/` 新增字段投影到 `mobile/wire` 与 `mobile/rpc`：
     - `store.Song.CustomTitle` 与 `store.SongAnnotation.CustomTitle`（歌名别名）
     - `source.Track.PartCount`（多 P 视频分 P 总数）
     - `source.Playlist.ReadOnly`（区分只读订阅收藏夹/合集/稍后再看与可写云端歌单）
     - `session.LinkResult.BrowseRef`（`OpenLink` 识别到浏览页时透出 `BrowseRef`）
  2. 在 `mobile/rpc/` 新增别名读写方法（对应 `Features.CustomTitle` / `Features.SetCustomTitle`），并视需要暴露分页同步进度回调。
  3. 在具备 Flutter / Dart 工具链的环境下运行绑定生成与漂移检查：
     ```bash
     go -C mobile run ./tool/core-bindings/cmd/generate
     make check-mobile-bindings
     make check-mobile
     ```
     同步更新 `mobile/packages/zero_beat_core/schema.json`、`models.g.dart` 与 `test/fixtures/core.json`。

### 2. TUI 与 MCP 入口接线

- **MCP（[mcp.go](../tui/cmd/zero/mcp.go)）**：
  - 暴露本次新增的 Daemon RPC：`library.alias.get`、`library.alias.set`（支持 AI 批量清洗 B 站长标题为干净歌名别名）。
  - 补齐已存在但尚未暴露给 MCP 的高频曲库 RPC：`library.batch`（整张歌单直接播放/入队）、`library.batch.start`（向本地/云端歌单批量加歌或移歌）、`library.remote` / `library.import_remote`、`library.refs` / `library.refs.set`、`library.unlock`。
  - 同步更新 [zero-control-protocol.md](zero-control-protocol.md) 与 [SKILL.md](../skills/zero-events/SKILL.md)。
- **TUI（`tui/internal/tui/`）**：
  - **歌名别名**：列表、播放栏与歌词页优先显示 `DisplayTitle()`；歌曲菜单/快捷键增加「设置歌名别名」弹窗（留空清除，仅改歌名不动歌手）。
  - **B 站多 P 与合集**：
    - 列表行对 `PartCount > 1` 的视频展示 `[NP]` 徽标；
    - 歌曲菜单接入 `TrackProfiles` 返回的「查看全部 N 个分 P（`video-parts`）」与「合集（`season`）」入口，支持下钻选 P 播放、一键全部分 P 入队或挑 P 入歌单；
    - `Browse` 入口接入「订阅的收藏夹/合集（`collected`）」与「稍后再看（`watch-later`）」，远端导入页标注只读与可写状态。
  - **远端歌单懒加载进度**：接入 `Service.SyncRemotePlaylist` 的 `InitialPages` + 后台续拉与 `OnProgress` 进度提示（首屏立刻可播，顶部/底部非阻塞显示「已加载 X / Y 首 · 同步中」，支持取消）。
  - **`OpenLink` 跳转浏览页**：解析到 `LinkBrowse`（合集/系列/收藏夹/稍后再看/UP 主/分 P 链接）时自动打开对应 `Browse` 视图。

### 3. Mobile Flutter 界面接线

- **歌名别名**：曲目菜单增加「修改歌名别名」弹窗，列表、播放页、锁屏通知与悬浮歌词优先展示别名（保留原视频标题于详情内）。
- **B 站多 P / 合集 / 稍后再看**：列表展示 `[NP]` 徽标；详情与菜单接入分 P 列表、合集、UP 主合集与系列、订阅收藏夹和稍后再看页面；链接粘贴/分享识别 `LinkBrowse` 并跳转内容页。
- **远端歌单分页懒加载**：导入大收藏夹时首屏立刻渲染可播，后台队列分页追加并展示非阻塞同步状态条。

---

## 二、移动端播放后端迁移至 Android Media3

### 1. 决策复审（为什么原不选 Media3 的前提已不成立）

参考 [ADR-0003](../mobile/docs/decisions/0003-playback.md) 与 [ADR-0001](../mobile/docs/decisions/0001-targets.md)，早期选择 `media_kit`（libmpv）的两条主要依据现已失效：

1. **Android `libmpv` 实际未提供 `loudnorm` / `alimiter`**：`media_kit_libs_android_audio` 预编译库几乎不带音频滤镜（见 [audio_filters.dart](../mobile/app/lib/engine/audio_filters.dart) 与 [18-android-device-validation.md](../mobile/docs/18-android-device-validation.md)），移动端背负了 libmpv 体积与后台复杂度却未拿到自动响度均衡，且正 dB 单曲补偿受限。
2. **桌面 GUI 已放弃**：移动端已收敛为 Android 优先交付，不再需要靠 `media_kit` 覆盖 Linux / macOS / Windows 桌面端。

### 2. 分阶段迁移方案

- **阶段 1：只替换播放引擎，保留现有 `ZeroAudioHandler`（变更半径最小）**
  - 在 Android 原生侧基于 `androidx.media3:media3-exoplayer` 实现轻量 `Media3EnginePlayer`（Kotlin + `MethodChannel` / `EventChannel`），在 Dart 侧实现 [EnginePlayer](../mobile/app/lib/engine/engine_player.dart) 接口直接替换 [MediaKitEnginePlayer](../mobile/app/lib/engine/media_kit_engine_player.dart)。
  - **不动 [android_audio.dart](../mobile/app/lib/platform/android_audio.dart)**（保留已完备测试的锁屏歌词、自定义按钮、封面修复与悬浮歌词联动）。
  - 顺带清理与增强：
    - 移除 `media_kit` / `media_kit_libs_android_audio` 依赖，缩减 APK 体积与构建摩擦；
    - SAF `content://` 直接交给 Media3 播放，移除手写 `fd://` 桥接；
    - 通过 `MediaItem.ClippingConfiguration` 与 `DefaultHttpDataSource` 对接片段播放和 B 站/网易云自定义 Headers；
    - 移除 [playback_host.dart](../mobile/app/lib/engine/playback_host.dart) 中 mpv 立方音量反解曲线，改用线性音量；
    - 挂载自定义 `AudioProcessor`（`GainLimiterAudioProcessor`），在 PCM 层实现 **单曲/全局正 dB 增益补偿 + tanh 软限幅**（并为后续移动端响度算法和倍速/无缝切歌留出抓手）。
  - 更新 [ADR-0003](../mobile/docs/decisions/0003-playback.md) 记录架构演进。
- **阶段 2（后续按需评估）**：
  - 评估冷门本地音频格式（APE / WMA / ALAC / DSD）及部分机型杜比 `ec-3` 软解兜底（是否引入 `media3-decoder-ffmpeg` 或保持清晰格式提示）；
  - 若未来遇到 Android 高版本后台限制，再评估是否将 `audio_service` 整合进 Media3 `MediaSessionService`。

---

## 三、AI Native 与 Core Daemon 待收口项

1. **AI 语义标签（`track_tags`）跨端同步与前端消费**
   - 将 [track_tags.go](../core/store/track_tags.go) 的结构化标签与摘要纳入 [snapshot.go](../core/sync/snapshot.go) 的 Git 同步；
   - 在 TUI 搜索页、Mobile RPC 与 Flutter 曲库/发现页接入按标签筛选和 AI 摘要展示，让 MCP 打标成果全端可用。
2. **播放历史与听歌统计（`play_history`）**
   - 在 `core/store` 新增 `play_history` 表（记录 `song_id`、`played_at`、`played_ms`、`completed`、`source_context`），由 `core/session/play.go` 在播放达阈值或完播时落库；
   - 提供「最近播放」虚拟歌单，并通过 Daemon RPC / MCP 暴露 `history.recent` / `history.stats` 供 AI 选曲去重与偏好分析。
3. **Core Daemon 三个近期隐患修复**
   - **账号热重载**：为 `core/daemon` 增加 `auth.*` 或 `auth.reload` 机制，避免常驻期间通过 `zero tui` / `zero login` 登录或退出后，Daemon 内存中的 `source.Registry` 仍持有旧 cookie。
   - **MPRIS 封面缓存**：[sync.go](../core/daemon/sync.go) 当前直接向 MPRIS 传原始封面 HTTP URL，应改走 `core/cover` 带 `Referer` 下载缓存为本地文件，避免 B 站等防盗链封面裂图。
   - **事件流命名与细分事件对齐**：统一 `core/daemon/sync.go` 实际事件名（`playback.track`、`queue.updated` 等）与 [zero-control-protocol.md](zero-control-protocol.md) / [SKILL.md](../skills/zero-events/SKILL.md)，并补齐 `track_ended`、`queue_ended`、`playback_failed` 等关键细分事件。

---

## 四、产品体验与工程减债清单

### 近期体验补齐
- **私人 FM 反馈闭环**：在 `core/netease/` 补齐红心喜欢与 `fm_trash`（不喜欢跳过）接口，串联到 `source` 可选能力、Daemon、MCP、TUI 与 Mobile。
- **TUI 体验收尾**：
  - 消费已解析的 `Line.Words` 实现终端 YRC 逐字高亮；
  - 补完 [ROADMAP.md](../ROADMAP.md) 中的列表「已下载 `↓` 标记」、下载页失败分区与一键重试；
  - 基于 `godbus` 增加可选的 Linux 桌面切歌/错误通知（`org.freedesktop.Notifications`）。

### 中长期产品能力
- **播客与长音频配套**：`0.5x–2.0x` 倍速播放（桌面 `ffmpeg atempo` / 移动端 Media3 `setPlaybackSpeed`）与播客单集播放进度记忆。
- **云端歌单完整写操作**：扩展 `source.PlaylistWriter` 支持移出歌曲、改名、取消收藏等。
- **本地曲库增强**：可选递归扫描子目录、本地音频内嵌封面提取与展示、`zero play <本地文件路径>` 直接起播。
- **跨源兜底与听感进阶**：无版权曲目跨源匹配兜底（`domain.Track` + `TrackSource`）、双解码器无缝切歌（Gapless）与交叉淡入（Crossfade）。

### 工程减债与真机验收
- **TUI 纯薄客户端收口**：将 `auth`、`download`、`sync`、`clip`、`lyrics.bind` 统一收拢到 `core/daemon` RPC（复用 `core/session/features.go`），移除 `tui/` 直连 SQLite / 独立 `source.Registry` 以及历史副本 `tui/internal/audio/`、`tui/internal/control/` 与旧嵌入式 RPC 代码。
- **Android 真机未闭环验收项**（见 [18-android-device-validation.md](../mobile/docs/18-android-device-validation.md)）：30 分钟锁屏后台稳定性、权限撤销/恢复、原生 `libav` 封装与 MediaStore 导出、多设备真实冲突同步。

---

## 五、兼容性与发布注意事项

- **`AnnotationFile.custom_title` 前向兼容**：
  - 未设置歌名别名时，`annotations/<song_id>.json` 由 `omitempty` 省略该字段，导出结果逐字节不变，与旧客户端完全兼容；
  - 一旦某台设备写入了非空 `custom_title`，旧版本客户端因 `decodeJSONStrict` 开启 `DisallowUnknownFields()` 会在同步树校验时返回 `ErrCorruptRepo`，需要所有同步设备升级到包含本改动的版本后再启用别名同步。
