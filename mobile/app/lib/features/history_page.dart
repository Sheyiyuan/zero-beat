import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import '../shared/song_tile.dart';
import 'history_stats_tab.dart';
import 'history_timeline_tab.dart';
import 'navigation.dart';
import 'session.dart';
import 'song_actions.dart';
import 'video_parts_sheet.dart';

enum _HistoryTab { recent, timeline, stats }

/// Pushes the standalone playback history, timeline & listening stats page.
Future<void> openHistoryPage(BuildContext context) {
  return openFeature(context, '播放记录', const HistoryPage());
}

/// Formats an epoch millisecond timestamp into a concise Chinese relative label.
String formatHistoryRelativeTime(int epochMs, {DateTime? now}) {
  if (epochMs <= 0) return '时间未知';
  final current = now ?? DateTime.now();
  final target = DateTime.fromMillisecondsSinceEpoch(epochMs);
  final diff = current.difference(target);
  if (diff.isNegative || diff.inSeconds < 60) return '刚刚';
  if (diff.inMinutes < 60) return '${diff.inMinutes} 分钟前';
  if (diff.inHours < 24 && current.day == target.day) {
    return '${diff.inHours} 小时前';
  }
  final hh = target.hour.toString().padLeft(2, '0');
  final mm = target.minute.toString().padLeft(2, '0');
  final todayStart = DateTime(current.year, current.month, current.day);
  final targetStart = DateTime(target.year, target.month, target.day);
  final dayDiff = todayStart.difference(targetStart).inDays;
  if (dayDiff == 1) return '昨天 $hh:$mm';
  if (dayDiff > 1 && dayDiff < 7) return '$dayDiff 天前';
  if (target.year == current.year) {
    return '${target.month}月${target.day}日 $hh:$mm';
  }
  return '${target.year}/${target.month}/${target.day}';
}

/// Formats an epoch millisecond timestamp as short `HH:mm` or `M/d HH:mm`.
String formatHistoryClock(int epochMs, {DateTime? now}) {
  if (epochMs <= 0) return '';
  final current = now ?? DateTime.now();
  final target = DateTime.fromMillisecondsSinceEpoch(epochMs);
  final hh = target.hour.toString().padLeft(2, '0');
  final mm = target.minute.toString().padLeft(2, '0');
  if (target.year == current.year &&
      target.month == current.month &&
      target.day == current.day) {
    return '$hh:$mm';
  }
  return '${target.month}/${target.day} $hh:$mm';
}

/// Formats a listening duration in milliseconds for stats and subtitles.
String formatListeningDuration(int ms) {
  if (ms <= 0) return '0 分钟';
  final totalSeconds = ms ~/ 1000;
  if (totalSeconds < 60) return '$totalSeconds 秒';
  final totalMinutes = totalSeconds ~/ 60;
  final hours = totalMinutes ~/ 60;
  final minutes = totalMinutes % 60;
  if (hours == 0) return '$minutes 分钟';
  if (minutes == 0) return '$hours 小时';
  return '$hours 小时 $minutes 分';
}

class HistoryPage extends StatefulWidget {
  const HistoryPage({super.key});

  @override
  State<HistoryPage> createState() => _HistoryPageState();
}

class _HistoryPageState extends State<HistoryPage> {
  _HistoryTab _tab = _HistoryTab.recent;
  bool _timelineVisited = false;
  bool _statsVisited = false;

  void _selectTab(_HistoryTab next) {
    if (_tab == next) return;
    setState(() {
      _tab = next;
      if (next == _HistoryTab.timeline) _timelineVisited = true;
      if (next == _HistoryTab.stats) _statsVisited = true;
    });
  }

  @override
  Widget build(BuildContext context) {
    return Column(
      key: const Key('history-page'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 4, 16, 10),
          child: SegmentedButton<_HistoryTab>(
            key: const Key('history-tab-switcher'),
            showSelectedIcon: false,
            style: SegmentedButton.styleFrom(
              visualDensity: VisualDensity.compact,
              selectedBackgroundColor: context.zero.accentSoft,
              selectedForegroundColor: context.zero.accent,
              side: BorderSide(color: context.zero.line),
              textStyle: const TextStyle(
                fontSize: 13,
                fontWeight: FontWeight.w600,
              ),
            ),
            segments: [
              ButtonSegment<_HistoryTab>(
                value: _HistoryTab.recent,
                label: Semantics(
                  identifier: SemanticsIds.historyTabRecent,
                  child: const Text(
                    '最近播放',
                    key: Key('history-tab-recent'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ),
              ButtonSegment<_HistoryTab>(
                value: _HistoryTab.timeline,
                label: Semantics(
                  identifier: SemanticsIds.historyTabTimeline,
                  child: const Text(
                    '操作时间线',
                    key: Key('history-tab-timeline'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ),
              ButtonSegment<_HistoryTab>(
                value: _HistoryTab.stats,
                label: Semantics(
                  identifier: SemanticsIds.historyTabStats,
                  child: const Text(
                    '听歌统计',
                    key: Key('history-tab-stats'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
              ),
            ],
            selected: {_tab},
            onSelectionChanged: (next) {
              if (next.isNotEmpty) _selectTab(next.first);
            },
          ),
        ),
        const Divider(height: 1),
        Expanded(
          child: IndexedStack(
            index: _tab.index,
            children: [
              const _HistoryRecentTab(),
              HistoryTimelineTab(active: _timelineVisited),
              HistoryStatsTab(active: _statsVisited),
            ],
          ),
        ),
      ],
    );
  }
}

class _HistoryRecentTab extends ConsumerStatefulWidget {
  const _HistoryRecentTab();

  @override
  ConsumerState<_HistoryRecentTab> createState() => _HistoryRecentTabState();
}

class _HistoryRecentTabState extends ConsumerState<_HistoryRecentTab> {
  static const _pageLimit = 100;

  bool _dedupe = true;
  List<RecentPlayEntry>? _entries;
  Object? _error;
  bool _loading = true;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    final generation = ++_generation;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final api = ref.read(coreApiProvider);
      final items = await api.historyRecent(
        limit: _pageLimit,
        dedupe: _dedupe,
      );
      if (!mounted || generation != _generation) return;
      setState(() {
        _entries = items;
        _loading = false;
      });
    } catch (error) {
      if (!mounted || generation != _generation) return;
      setState(() {
        _error = error;
        _loading = false;
      });
    }
  }

  void _setDedupe(bool dedupe) {
    if (_dedupe == dedupe) return;
    setState(() => _dedupe = dedupe);
    _load();
  }

  String _recentMetaText(RecentPlayEntry entry) {
    final ts = entry.endedAt > 0 ? entry.endedAt : entry.startedAt;
    final parts = <String>[formatHistoryRelativeTime(ts)];
    if (_dedupe) {
      if (entry.playCount > 0) parts.add('累计 ${entry.playCount} 次');
    } else {
      final reason = _endReasonLabel(entry.endReason);
      if (reason.isNotEmpty) parts.add(reason);
      if (entry.playedMs > 0) {
        parts.add('实听 ${formatClock(entry.playedMs)}');
      }
    }
    if (entry.switchedRepeatOne) parts.add('切单曲循环');
    if (entry.replayCount > 0) parts.add('重播 ×${entry.replayCount}');
    if (entry.afterRestart) parts.add('重启续播');
    return parts.join(' · ');
  }

  static String _endReasonLabel(String reason) {
    return switch (reason) {
      'completed' => '已播完',
      'skipped' => '切歌',
      'interrupted' => '硬退出中断',
      'stopped' => '已停止',
      'failed' => '播放失败',
      'playing' => '播放中',
      _ => '',
    };
  }

  Future<void> _playEntry(RecentPlayEntry entry) async {
    await perform(
      context,
      () => ref.read(transportProvider).playSong(entry.song),
      source: '播放记录',
    );
  }

  @override
  Widget build(BuildContext context) {
    final currentSongId = ref.watch(
      playerProvider.select((view) => view.snapshot.current?.id),
    );
    final entries = _entries;
    final bottomInset = FloatingBottomInset.of(context);
    final countText = entries == null
        ? '最近播放'
        : _dedupe
        ? '最近 ${entries.length} 首'
        : '最近 ${entries.length} 条流水';

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(20, 8, 16, 8),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  countText,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: FontWeight.w500,
                    color: context.zero.muted,
                  ),
                ),
              ),
              Semantics(
                identifier: SemanticsIds.historyDedupeToggle,
                child: Wrap(
                  spacing: 6,
                  children: [
                    ChoiceChip(
                      key: const Key('history-mode-dedupe'),
                      label: const Text('按曲去重'),
                      selected: _dedupe,
                      visualDensity: VisualDensity.compact,
                      labelStyle: TextStyle(
                        fontSize: 12.5,
                        fontWeight: _dedupe ? FontWeight.w600 : FontWeight.w500,
                        color: _dedupe
                            ? context.zero.accent
                            : context.zero.muted,
                      ),
                      onSelected: (_) => _setDedupe(true),
                    ),
                    ChoiceChip(
                      key: const Key('history-mode-stream'),
                      label: const Text('播放流水'),
                      selected: !_dedupe,
                      visualDensity: VisualDensity.compact,
                      labelStyle: TextStyle(
                        fontSize: 12.5,
                        fontWeight: !_dedupe
                            ? FontWeight.w600
                            : FontWeight.w500,
                        color: !_dedupe
                            ? context.zero.accent
                            : context.zero.muted,
                      ),
                      onSelected: (_) => _setDedupe(false),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
        SizedBox(
          height: 2,
          child: _loading ? const LinearProgressIndicator(minHeight: 2) : null,
        ),
        Expanded(
          child: RefreshIndicator(
            key: const Key('history-recent-refresh'),
            onRefresh: _load,
            child: _buildListBody(entries, currentSongId, bottomInset),
          ),
        ),
      ],
    );
  }

  Widget _buildListBody(
    List<RecentPlayEntry>? entries,
    String? currentSongId,
    double bottomInset,
  ) {
    if (_error != null && entries == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 48, 24, 24 + bottomInset),
        children: [
          Column(
            children: [
              Text(
                '读取播放记录失败：${errorText(_error!)}',
                textAlign: TextAlign.center,
                style: TextStyle(color: context.zero.danger),
              ),
              const SizedBox(height: 10),
              TextButton(
                key: const Key('history-recent-retry'),
                onPressed: _loading ? null : _load,
                child: const Text('重试'),
              ),
            ],
          ),
        ],
      );
    }
    if (entries == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 64, 24, 24 + bottomInset),
        children: [
          Center(
            child: Text(
              '正在读取播放记录…',
              style: TextStyle(color: context.zero.muted),
            ),
          ),
        ],
      );
    }
    if (entries.isEmpty) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(28, 64, 28, 28 + bottomInset),
        children: [
          Column(
            children: [
              Icon(
                AppIcons.history,
                size: 44,
                color: context.zero.muted.withValues(alpha: 0.55),
              ),
              const SizedBox(height: 12),
              Text(
                '还没有播放记录',
                key: const Key('history-recent-empty'),
                style: TextStyle(
                  fontSize: 16,
                  fontWeight: FontWeight.w600,
                  color: context.zero.text,
                ),
              ),
              const SizedBox(height: 6),
              Text(
                '播放过的曲目会自动记录在这里，支持按曲去重或查看完整流水。',
                textAlign: TextAlign.center,
                style: TextStyle(color: context.zero.muted, fontSize: 13),
              ),
            ],
          ),
        ],
      );
    }
    return ListView.separated(
      key: PageStorageKey('history-recent-list-$_dedupe'),
      physics: const AlwaysScrollableScrollPhysics(),
      padding: EdgeInsets.only(bottom: 16 + bottomInset),
      itemCount: entries.length,
      separatorBuilder: (_, _) =>
          const Divider(height: 1, indent: 76, endIndent: 20),
      itemBuilder: (context, index) {
        final entry = entries[index];
        final song = entry.song;
        Future<void> openMenu() => showSongMenu(context, ref, song);
        return SongTile(
          key: ValueKey('history-recent-${entry.playId}-$index'),
          song: song,
          current: currentSongId == song.id,
          doubleTapToPlay: false,
          extraSubtitle: _recentMetaText(entry),
          onPartsTap: song.partCount > 1
              ? () => showVideoPartsSheet(context, ref, song: song)
              : null,
          onTap: () => _playEntry(entry),
          onLongPress: openMenu,
          customSemanticsActions: {
            const CustomSemanticsAction(label: '歌曲操作'): openMenu,
          },
          trailing: SongActions(song: song),
        );
      },
    );
  }
}
