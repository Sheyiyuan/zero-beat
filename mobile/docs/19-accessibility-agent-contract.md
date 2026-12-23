# 19 · 移动端无障碍与 Agent 操控契约

本文档定义零拍移动端（Android 优先，保留未来 iOS 扩展余地）面向屏幕阅读器（TalkBack / VoiceOver）、Android UIAutomator / `android layout` 以及外部自动化 Agent 的无障碍语义树契约。

实现入口与回归测试：

- 稳定标识符定义：[semantics_ids.dart](../app/lib/app/semantics_ids.dart)
- 启动语义开关：[main.dart](../app/lib/main.dart)
- 自动化回归测试：[accessibility_agent_test.dart](../app/test/accessibility_agent_test.dart)

---

## 1. 设计原则与稳定性承诺

1. **平台中立映射**：业务层统一通过 Flutter `Semantics(identifier: ...)` 暴露稳定节点标识，不编写平台特定的 View ID 注入代码：
   - **Android**：Flutter 引擎将 `Semantics.identifier` 映射为 `AccessibilityNodeInfo.viewIdResourceName`（UIAutomator / `android layout` 中的 `resource-id`）。
   - **iOS（未来扩展）**：Flutter 引擎将同一字段映射为 `accessibilityIdentifier`。
2. **命名规范与向后兼容**：
   - 固定控件采用 `zb.<domain>.<name>`（全小写下划线，例如 `zb.player.play_pause`）。
   - 列表项采用 `zb.<domain>.<kind>.<id>` 或 `zb.<kind>.<id>`（例如 `zb.library.playlist.<playlistId>`、`zb.queue.item.<songId>`、`zb.song.<songId>`、`zb.lyrics.line.<index>`）。
   - 已发布的 `zb.*` 标识符承诺**不随中文文案润色、图标更换或布局微调而破坏**；外部 Agent 与自动化脚本应优先按 `identifier` 定位，再结合 `label` / `value` / `selected` 读取状态。
3. **节点收敛**：复合控件通过 `MergeSemantics`（或 `Semantics(container: true, explicitChildNodes: true)`）将图标、标签与操作收敛到单一语义节点，避免 Agent 看到碎片化的文本与图标子节点。

---

## 2. 语义树激活方式

- **默认按需懒激活**：常规运行下，Flutter 仅在系统无障碍服务（TalkBack、UIAutomator 抓取器等）请求节点树时开启语义构建，避免日常播放的额外开销。
- **构建期强制常开开关**：在部分国产 ROM 后台限制、或自动化 Agent 冷启动首帧即需完整节点树的场景，可通过 Dart 编译常量在启动时立即调用 `SemanticsBinding.instance.ensureSemantics()`：

```bash
flutter build apk --release --dart-define=ZERO_FORCE_SEMANTICS=true
# 或调试运行
flutter run --dart-define=ZERO_FORCE_SEMANTICS=true
```

---

## 3. 稳定 `SemanticsIds` 清单

以下清单与 [semantics_ids.dart](../app/lib/app/semantics_ids.dart) 严格 1:1 对齐。

### 3.1 根壳与底部导航

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.navLibrary` | `zb.nav.library` | 底部导航「曲库」标签 |
| `SemanticsIds.navDiscover` | `zb.nav.discover` | 底部导航「发现」标签 |
| `SemanticsIds.navMine` | `zb.nav.mine` | 底部导航「我的」标签 |

### 3.2 断连冻结遮罩

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.connectionGate` | `zb.connection.gate` | 核心断开后的全屏冻结遮罩容器 |
| `SemanticsIds.connectionReconnect` | `zb.connection.reconnect` | 遮罩内「重新连接」主按钮 |

### 3.3 迷你播放栏与全屏正在播放页

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.playerMiniBar` | `zb.player.mini_bar` | 底部迷你播放栏容器；有曲目时挂载自定义切歌动作 |
| `SemanticsIds.playerOpen` | `zb.player.open` | 迷你播放栏曲目信息点击区（`label` 为歌名/歌手，`value` 为缓冲/片段/提示，打开全屏播放页） |
| `SemanticsIds.playerRestart` | `zb.player.restart` | 从头播放按钮（迷你栏与全屏页共用） |
| `SemanticsIds.playerPlayPause` | `zb.player.play_pause` | 播放 / 暂停按钮（`label` 随状态在「播放」/「暂停」间切换） |
| `SemanticsIds.playerPrev` | `zb.player.prev` | 全屏页「上一首」按钮 |
| `SemanticsIds.playerNext` | `zb.player.next` | 全屏页「下一首」按钮 |
| `SemanticsIds.playerMode` | `zb.player.mode` | 播放模式按钮（`label: 播放模式`，`value` 为当前模式中文名：`顺序播放` / `列表循环` / `单曲循环` / `随机播放`） |
| `SemanticsIds.playerQueue` | `zb.player.queue` | 播放队列入口按钮（迷你栏与全屏页底栏共用） |
| `SemanticsIds.playerSeek` | `zb.player.seek` | 播放进度滑块（`label: 播放进度`，`value` 格式为 `mm:ss / mm:ss`） |
| `SemanticsIds.playerVolume` | `zb.player.volume` | 媒体音量滑块（`label: 媒体音量`，系统音量模式 `value` 为 `NN% (level/max)`，核心音量模式为 `NN%` 或 `静音，NN%`） |
| `SemanticsIds.playerVolumeMute` | `zb.player.volume_mute` | 静音 / 取消静音按钮 |
| `SemanticsIds.playerVolumeToggle` | `zb.player.volume_toggle` | 全屏页底栏音量浮层开关按钮（展开/收起音量滑块浮层） |
| `SemanticsIds.playerLyrics` | `zb.player.lyrics` | 全屏页「歌词」舞台切换按钮 |
| `SemanticsIds.playerContent` | `zb.player.content` | 全屏页「评论 · 相关」弹窗入口按钮 |
| `SemanticsIds.playerClip` | `zb.player.clip` | 全屏页「片段」入口按钮（或当前生效片段胶囊） |
| `SemanticsIds.playerMore` | `zb.player.more` | 全屏页歌曲更多操作菜单按钮 |

### 3.4 播放队列弹窗

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.queueSheet` | `zb.queue.sheet` | 播放队列底部弹窗容器 |
| `SemanticsIds.queueClear` | `zb.queue.clear` | 「清空队列」按钮 |
| `SemanticsIds.queueItem(songId)` | `zb.queue.item.<songId>` | 队列行容器；当前播曲目 `selected=true` 且 `value='正在播放'`，并挂载「从队列移除」自定义动作 |

### 3.5 曲库、歌单与歌曲行

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.libraryLocalSearch` | `zb.library.local_search` | 曲库顶栏「搜索本地曲库」按钮 |
| `SemanticsIds.libraryTools` | `zb.library.tools` | 曲库／歌单顶栏「管理曲库」菜单按钮 |
| `SemanticsIds.librarySearch` | `zb.library.search` | 本地曲库搜索输入框容器 |
| `SemanticsIds.libraryPlayAll` | `zb.library.play_all` | 歌单详情顶栏「播放全部 / 播放歌单」按钮 |
| `SemanticsIds.libraryRefresh` | `zb.library.refresh` | 歌单详情「刷新歌单」按钮 |
| `SemanticsIds.librarySelectMode` | `zb.library.select_mode` | 歌单详情「多选 / 取消多选」切换按钮 |
| `SemanticsIds.playlistItem(playlistId)` | `zb.library.playlist.<playlistId>` | 歌单列表行；挂载「更多操作」自定义动作 |
| `SemanticsIds.songItem(songId)` | `zb.song.<songId>` | 歌曲列表行；`label` 聚合播放状态、歌名、歌手、来源与时长，当前播曲目带 `'正在播放'` 且 `selected=true` |

### 3.6 发现页

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.discoverSearch` | `zb.discover.search` | 发现页搜索输入框容器 |
| `SemanticsIds.discoverRadio` | `zb.discover.radio` | 发现页电台主入口（`netease:radios` 项，或核心未提供发现入口时的「发现与电台」兜底入口） |
| `SemanticsIds.discoverRoot(key)` | `zb.discover.root.<key>` | 发现页各平台浏览入口项（例如 `zb.discover.root.netease.daily`、`zb.discover.root.bilibili.ranking`） |
| `SemanticsIds.discoverSearchKind(kind)` | `zb.discover.search_kind.<kind>` | 发现页搜索类型筛选胶囊（`track` 歌曲 / `radio` 播客 / `program` 声音） |

### 3.7 歌词与来源绑定

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.lyricsSearch` | `zb.lyrics.search` | 歌词候选搜索输入框容器 |
| `SemanticsIds.lyricsBind` | `zb.lyrics.bind` | 歌词页 / 调校面板「更换来源」按钮 |
| `SemanticsIds.lyricsTranslate` | `zb.lyrics.translate` | 歌词页「译」翻译显示开关按钮（仅当前歌词含译文时显示） |
| `SemanticsIds.lyricsCopy` | `zb.lyrics.copy` | 歌词页多选态「复制歌词」按钮 |
| `SemanticsIds.lyricsTune` | `zb.lyrics.tune` | 歌词页调校与来源面板按钮（打开偏移与换源浮层） |
| `SemanticsIds.lyricsLine(index)` | `zb.lyrics.line.<index>` | 第 `index` 行歌词；当前高亮行 `selected=true`，其余为 `false`，点击可跳转至该句时间点，长按进入多选复制 |

### 3.8 我的与功能入口

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.mineAccounts` | `zb.mine.accounts` | 「账号与登录」入口项 |
| `SemanticsIds.mineDownloads` | `zb.mine.downloads` | 「下载管理」入口项 |
| `SemanticsIds.mineSync` | `zb.mine.sync` | 「曲库同步」入口项 |
| `SemanticsIds.mineTasks` | `zb.mine.tasks` | 「任务与操作结果」入口项（位于下载管理页与曲库同步页） |
| `SemanticsIds.mineSettings` | `zb.mine.settings` | 「设置」入口项 |
| `SemanticsIds.mineVersion` | `zb.mine.version` | 「版本信息」入口项 |

### 3.9 设置页

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.settingsThemeMode` | `zb.settings.theme_mode` | 外观「主题」设置项 |
| `SemanticsIds.settingsAccent` | `zb.settings.accent` | 外观「自定义强调色」设置项 |
| `SemanticsIds.settingsHaptics` | `zb.settings.haptics` | 外观「触摸振动」开关 |
| `SemanticsIds.settingsLoudness` | `zb.settings.loudness` | 播放「自动响度均衡」开关 |
| `SemanticsIds.settingsQuality` | `zb.settings.quality` | 播放「音质」设置项 |
| `SemanticsIds.settingsLocalOnly` | `zb.settings.local_only` | 播放「优先使用本地下载」开关 |

### 3.10 同步 / 账号 / 下载页操作

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.syncNow` | `zb.sync.now` | 曲库同步页「立即同步」主按钮 |
| `SemanticsIds.accountsRefresh` | `zb.accounts.refresh` | 账号页「刷新账号状态」按钮 |
| `SemanticsIds.downloadsClear` | `zb.downloads.clear` | 下载管理页「全部取消」按钮 |

### 3.11 浏览页（Browse）

| 常量 / 方法 | 稳定 ID | 所在控件 / 说明 |
| --- | --- | --- |
| `SemanticsIds.browsePlayAll` | `zb.browse.play_all` | 浏览页「播放全部」主按钮 |
| `SemanticsIds.browseImport` | `zb.browse.import` | 可导入浏览页「加入曲库」/「已在曲库」按钮 |
| `SemanticsIds.browseStartFm` | `zb.browse.start_fm` | 私人漫游页「开启私人漫游」主按钮 |

---

## 4. 自定义语义动作与非手势兜底

所有依赖横滑、长按或拖拽的交互，均提供无障碍标准动作或显式按钮兜底，Agent 无需模拟坐标滑动即可完成操作：

| 场景 | 挂载节点 | `CustomSemanticsAction` | 非手势替代路径 |
| --- | --- | --- | --- |
| 迷你播放栏切歌 | `zb.player.mini_bar` | `上一首`、`下一首` | 打开全屏页点击 `zb.player.prev` / `zb.player.next` |
| 全屏封面切歌 | 全屏页封面 `SwipeToSkip`（`label: "<歌名> 封面"`） | `上一首`、`下一首` | 点击 `zb.player.prev` / `zb.player.next` |
| 歌单更多操作 | `zb.library.playlist.<playlistId>` | `更多操作`（打开歌单底部菜单，含播放/刷新/重命名/移除） | 进入歌单详情后点击顶栏 `zb.library.tools` |
| 歌单内歌曲移除与操作 | `zb.song.<songId>`（在歌单详情内） | `更多操作`、`从歌单移除` | 点击行尾「歌曲操作」菜单中的「从当前歌单移除」 |
| 队列曲目移除 | `zb.queue.item.<songId>` | `从队列移除` | 横滑行项（支持撤销）或点击行尾「歌曲操作」菜单中的「从队列移除」 |

### 滑块无障碍调节机制（`SeekBar` 与 `VolumeControl`）

Android TalkBack / UIAutomator 触发 `SemanticsAction.increase` / `SemanticsAction.decrease`（或 `ACTION_SET_PROGRESS`）时，Flutter `Slider` **直接调用 `onChanged` 而不会调用 `onChangeStart` / `onChangeEnd`**：

- **进度条（`zb.player.seek`）**：
  - 仅在 `onChangeStart` 时进入本地拖拽锁定态（`_dragging = true`），防止外部位置事件覆盖手指拖动。
  - 当 `_dragging == false` 时，`onChanged` 立即调用 `_commitSeek(value)` 向核心发送 `seek` 并短暂缓冲 `_pendingSeek`（至多 600ms 或核心确认到位后释放），**绝不会把滑块锁死在 `_drag` 上**，后续播放时钟仍正常驱动进度条。
- **音量条（`zb.player.volume`）**：
  - 系统音量模式（Android `STREAM_MUSIC`）在 `onChanged` 中即时写入系统媒体音量并更新状态。
  - 核心音量兜底模式同样区分 `_dragging`：非拖拽触发的 `onChanged` 直接提交 `transport.setVolume(value)`，避免仅改本地预览而不落盘。

---

## 5. 高频刷新抑制与断连冻结语义

1. **高频视觉元素剥离语义**：
   - 进度条两侧的已播/总时长文本（`SeekBar`）、音量条右侧百分比文本（`VolumeControl`）、迷你栏环形进度环（`PlayProgressRing`）、全屏模糊封面背景（`CoverBackdrop`）及非交互式装饰角标均通过 `ExcludeSemantics` 排除出语义树，状态统一由父控件 `Semantics.value` 播报。
   - 这样可以避免播放期间每帧/每秒产生大量无意义节点刷新，降低 Android 无障碍树遍历噪声与 Agent 轮询抖动。
2. **断连冻结屏蔽底层树**：
   - 当与 Go 核心的连接断开时（`connectionProvider == false`），`ZeroBeatApp` 的 `_ConnectionGate` 通过 `ExcludeSemantics(excluding: true)` + `ExcludeFocus` + `AbsorbPointer` 同时屏蔽底层整个主界面，并呈现 `zb.connection.gate` 遮罩及 `zb.connection.reconnect` 按钮。
   - Agent 在断连期间只会看到重连遮罩，不会误读或误点底层已被冻结的导航与播放按钮；重连恢复后底层语义树自动重新暴露。
