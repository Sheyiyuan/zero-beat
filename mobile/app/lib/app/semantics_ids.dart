/// Stable, platform-neutral accessibility identifiers for mobile UI automation
/// and screen readers.
///
/// On Android, Flutter maps `Semantics(identifier: ...)` to
/// `AccessibilityNodeInfo.viewIdResourceName` (`resource-id`). On iOS, it maps
/// to `accessibilityIdentifier`.
///
/// Naming convention: `zb.<domain>.<name>` (or `zb.<domain>.<kind>.<id>` for
/// list items). Keep existing IDs stable once published so external agents and
/// tests do not break on label or layout tweaks.
abstract final class SemanticsIds {
  // Root shell & bottom navigation
  static const navLibrary = 'zb.nav.library';
  static const navDiscover = 'zb.nav.discover';
  static const navMine = 'zb.nav.mine';

  // Connection gate
  static const connectionGate = 'zb.connection.gate';
  static const connectionReconnect = 'zb.connection.reconnect';

  // Mini player bar & full player
  static const playerMiniBar = 'zb.player.mini_bar';
  static const playerOpen = 'zb.player.open';
  static const playerRestart = 'zb.player.restart';
  static const playerPlayPause = 'zb.player.play_pause';
  static const playerPrev = 'zb.player.prev';
  static const playerNext = 'zb.player.next';
  static const playerMode = 'zb.player.mode';
  static const playerQueue = 'zb.player.queue';
  static const playerSeek = 'zb.player.seek';
  static const playerVolume = 'zb.player.volume';
  static const playerVolumeMute = 'zb.player.volume_mute';
  static const playerVolumeToggle = 'zb.player.volume_toggle';
  static const playerLyrics = 'zb.player.lyrics';
  static const playerContent = 'zb.player.content';
  static const playerClip = 'zb.player.clip';
  static const playerParts = 'zb.player.parts';
  static const playerTags = 'zb.player.tags';
  static const playerLike = 'zb.player.like';
  static const playerFmTrash = 'zb.player.fm_trash';
  static const playerSpeed = 'zb.player.speed';
  static const playerMore = 'zb.player.more';

  // Playback queue
  static const queueSheet = 'zb.queue.sheet';
  static const queueClear = 'zb.queue.clear';
  static String queueItem(String songId) => 'zb.queue.item.$songId';

  // Library & playlists
  static const libraryLocalSearch = 'zb.library.local_search';
  static const libraryTools = 'zb.library.tools';
  static const librarySearch = 'zb.library.search';
  static const libraryPlayAll = 'zb.library.play_all';
  static const libraryRefresh = 'zb.library.refresh';
  static const librarySelectMode = 'zb.library.select_mode';
  static const libraryManage = 'zb.library.manage';
  static const libraryHistory = 'zb.library.history';
  static const libraryTags = 'zb.library.tags';
  static String playlistItem(String playlistId) =>
      'zb.library.playlist.$playlistId';
  static String songItem(String songId) => 'zb.song.$songId';

  // Discover
  static const discoverSearch = 'zb.discover.search';
  static const discoverRadio = 'zb.discover.radio';
  static String discoverRoot(String key) => 'zb.discover.root.$key';
  static String discoverSearchKind(String kind) =>
      'zb.discover.search_kind.$kind';

  // Browse
  static const browsePlayAll = 'zb.browse.play_all';
  static const browseImport = 'zb.browse.import';
  static const browseStartFm = 'zb.browse.start_fm';

  // Lyrics
  static const lyricsSearch = 'zb.lyrics.search';
  static const lyricsBind = 'zb.lyrics.bind';
  static const lyricsDisable = 'zb.lyrics.disable';
  static const lyricsRestoreAuto = 'zb.lyrics.restore_auto';
  static const lyricsTranslate = 'zb.lyrics.translate';
  static const lyricsCopy = 'zb.lyrics.copy';
  static const lyricsTune = 'zb.lyrics.tune';
  static String lyricsLine(int index) => 'zb.lyrics.line.$index';

  // Mine & feature entries
  static const mineHistory = 'zb.mine.history';
  static const mineAccounts = 'zb.mine.accounts';
  static const mineDownloads = 'zb.mine.downloads';
  static const mineSync = 'zb.mine.sync';
  static const mineTasks = 'zb.mine.tasks';
  static const mineSettings = 'zb.mine.settings';
  static const mineVersion = 'zb.mine.version';

  // Playback history, timeline & listening stats
  static const historyTabRecent = 'zb.history.tab.recent';
  static const historyTabTimeline = 'zb.history.tab.timeline';
  static const historyTabStats = 'zb.history.tab.stats';
  static const historyDedupeToggle = 'zb.history.recent.dedupe';
  static String historyTimelineFilter(String key) =>
      'zb.history.timeline.filter.$key';
  static String historyStatsRange(String key) => 'zb.history.stats.range.$key';

  // Settings
  static const settingsThemeMode = 'zb.settings.theme_mode';
  static const settingsAccent = 'zb.settings.accent';
  static const settingsHaptics = 'zb.settings.haptics';
  static const settingsLoudness = 'zb.settings.loudness';
  static const settingsQuality = 'zb.settings.quality';
  static const settingsLocalOnly = 'zb.settings.local_only';
  static const settingsLockscreenLyrics = 'zb.settings.lockscreen_lyrics';
  static const settingsLyricStyle = 'zb.settings.lyric_style';
  static const settingsDesktopLyrics = 'zb.settings.desktop_lyrics';

  // Sync / Accounts / Downloads
  static const syncNow = 'zb.sync.now';
  static const accountsRefresh = 'zb.accounts.refresh';
  static const downloadsClear = 'zb.downloads.clear';
}
