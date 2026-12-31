import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../shared/brand_mark.dart';
import '../shared/playback.dart';
import '../shared/song_tile.dart';
import 'history_page.dart';
import 'navigation.dart';
import 'session.dart';

enum HistoryStatsRange { all, last7Days, last30Days }

class HistoryStatsTab extends ConsumerStatefulWidget {
  const HistoryStatsTab({required this.active, super.key});

  final bool active;

  @override
  ConsumerState<HistoryStatsTab> createState() => _HistoryStatsTabState();
}

class _HistoryStatsTabState extends ConsumerState<HistoryStatsTab> {
  HistoryStatsRange _range = HistoryStatsRange.all;
  ListeningStats? _stats;
  Object? _error;
  bool _loading = false;
  bool _initialized = false;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    if (widget.active) {
      _initialized = true;
      _load();
    }
  }

  @override
  void didUpdateWidget(covariant HistoryStatsTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.active && !_initialized) {
      _initialized = true;
      _load();
    }
  }

  int _sinceMsFor(HistoryStatsRange range) {
    final nowMs = DateTime.now().millisecondsSinceEpoch;
    return switch (range) {
      HistoryStatsRange.all => 0,
      HistoryStatsRange.last7Days =>
        nowMs - const Duration(days: 7).inMilliseconds,
      HistoryStatsRange.last30Days =>
        nowMs - const Duration(days: 30).inMilliseconds,
    };
  }

  Future<void> _load() async {
    final generation = ++_generation;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final result = await ref
          .read(coreApiProvider)
          .historyStats(sinceMs: _sinceMsFor(_range), topLimit: 10);
      if (!mounted || generation != _generation) return;
      setState(() {
        _stats = result;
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

  void _selectRange(HistoryStatsRange next) {
    if (_range == next) return;
    setState(() => _range = next);
    _load();
  }

  Future<void> _playRankedSong(RankedSongStat stat) async {
    if (stat.songId.isEmpty) return;
    await perform(
      context,
      () => ref.read(transportProvider).playSongId(stat.songId),
      source: '听歌统计',
    );
  }

  @override
  Widget build(BuildContext context) {
    final bottomInset = FloatingBottomInset.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
          child: Wrap(
            spacing: 8,
            children: [
              for (final range in HistoryStatsRange.values)
                Semantics(
                  identifier: SemanticsIds.historyStatsRange(_rangeKey(range)),
                  child: ChoiceChip(
                    key: ValueKey('history-stats-range-${_rangeKey(range)}'),
                    label: Text(_rangeLabel(range)),
                    selected: _range == range,
                    visualDensity: VisualDensity.compact,
                    labelStyle: TextStyle(
                      fontSize: 13,
                      fontWeight: _range == range
                          ? FontWeight.w600
                          : FontWeight.w500,
                      color: _range == range
                          ? context.zero.accent
                          : context.zero.muted,
                    ),
                    onSelected: (_) => _selectRange(range),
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
            key: const Key('history-stats-refresh'),
            onRefresh: _load,
            child: _buildBody(bottomInset),
          ),
        ),
      ],
    );
  }

  static String _rangeKey(HistoryStatsRange range) => switch (range) {
    HistoryStatsRange.all => 'all',
    HistoryStatsRange.last7Days => '7d',
    HistoryStatsRange.last30Days => '30d',
  };

  static String _rangeLabel(HistoryStatsRange range) => switch (range) {
    HistoryStatsRange.all => '全部',
    HistoryStatsRange.last7Days => '近 7 天',
    HistoryStatsRange.last30Days => '近 30 天',
  };

  Widget _buildBody(double bottomInset) {
    final stats = _stats;
    if (_error != null && stats == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 48, 24, 24 + bottomInset),
        children: [
          Column(
            children: [
              Text(
                '读取听歌统计失败：${errorText(_error!)}',
                textAlign: TextAlign.center,
                style: TextStyle(color: context.zero.danger),
              ),
              const SizedBox(height: 10),
              TextButton(
                key: const Key('history-stats-retry'),
                onPressed: _loading ? null : _load,
                child: const Text('重试'),
              ),
            ],
          ),
        ],
      );
    }
    if (stats == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 64, 24, 24 + bottomInset),
        children: [
          Center(
            child: Text(
              '正在汇总听歌统计…',
              style: TextStyle(color: context.zero.muted),
            ),
          ),
        ],
      );
    }
    if (stats.totalPlays == 0 &&
        stats.topSongs.isEmpty &&
        stats.bySource.isEmpty) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(28, 64, 28, 28 + bottomInset),
        children: [
          Column(
            children: [
              Icon(
                AppIcons.stats,
                size: 42,
                color: context.zero.muted.withValues(alpha: 0.55),
              ),
              const SizedBox(height: 12),
              Text(
                '所选时间范围内暂无听歌数据',
                key: const Key('history-stats-empty'),
                style: TextStyle(
                  fontSize: 16,
                  fontWeight: FontWeight.w600,
                  color: context.zero.text,
                ),
              ),
            ],
          ),
        ],
      );
    }

    final completionRate = stats.totalPlays > 0
        ? '${(stats.completedCount * 100 / stats.totalPlays).round()}%'
        : '--';
    final sourceTotal = stats.bySource.values.fold<int>(0, (a, b) => a + b);

    return ListView(
      key: const PageStorageKey('history-stats-list'),
      physics: const AlwaysScrollableScrollPhysics(),
      padding: EdgeInsets.fromLTRB(20, 10, 20, 24 + bottomInset),
      children: [
        Row(
          children: [
            Expanded(
              child: _MetricCard(
                key: const Key('stats-metric-duration'),
                label: '总收听时长',
                value: formatListeningDuration(stats.totalPlayedMs),
                hint: '共听过 ${stats.uniqueSongs} 首不同曲目',
                highlight: true,
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: _MetricCard(
                key: const Key('stats-metric-plays'),
                label: '总播放',
                value: '${stats.totalPlays} 次',
                hint: '完播率 $completionRate',
              ),
            ),
          ],
        ),
        const SizedBox(height: 10),
        Material(
          color: context.zero.surface,
          borderRadius: BorderRadius.circular(18),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 14),
            child: Row(
              children: [
                Expanded(
                  child: _BehaviorStatCell(
                    key: const Key('stats-behavior-repeat-one'),
                    label: '切单曲循环',
                    value: '${stats.repeatOneSwitches}',
                    color: context.zero.accent,
                  ),
                ),
                _VerticalDivider(),
                Expanded(
                  child: _BehaviorStatCell(
                    key: const Key('stats-behavior-replay'),
                    label: '从头重播',
                    value: '${stats.replayCount}',
                    color: context.zero.text,
                  ),
                ),
                _VerticalDivider(),
                Expanded(
                  child: _BehaviorStatCell(
                    key: const Key('stats-behavior-interrupted'),
                    label: '硬退出中断',
                    value: '${stats.interruptedCount}',
                    color: stats.interruptedCount > 0
                        ? context.zero.warning
                        : context.zero.text,
                  ),
                ),
              ],
            ),
          ),
        ),
        if (sourceTotal > 0) ...[
          const SizedBox(height: 20),
          const GroupLabel('来源分布'),
          _SourceDistributionCard(
            bySource: stats.bySource,
            total: sourceTotal,
          ),
        ],
        if (stats.topSongs.isNotEmpty) ...[
          const SizedBox(height: 20),
          const GroupLabel('最常收听曲目'),
          InsetGroup(
            dividerIndent: 52,
            children: [
              for (var i = 0; i < stats.topSongs.length; i++)
                _TopSongTile(
                  rank: i + 1,
                  stat: stats.topSongs[i],
                  onTap: () => _playRankedSong(stats.topSongs[i]),
                ),
            ],
          ),
        ],
        if (stats.topArtists.isNotEmpty) ...[
          const SizedBox(height: 20),
          const GroupLabel('最常收听歌手 / UP 主'),
          InsetGroup(
            dividerIndent: 52,
            children: [
              for (var i = 0; i < stats.topArtists.length; i++)
                _TopArtistTile(rank: i + 1, stat: stats.topArtists[i]),
            ],
          ),
        ],
      ],
    );
  }
}

class _MetricCard extends StatelessWidget {
  const _MetricCard({
    required this.label,
    required this.value,
    required this.hint,
    this.highlight = false,
    super.key,
  });

  final String label;
  final String value;
  final String hint;
  final bool highlight;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: context.zero.surface,
      borderRadius: BorderRadius.circular(18),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              label,
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: FontWeight.w500,
                color: context.zero.muted,
              ),
            ),
            const SizedBox(height: 6),
            Text(
              value,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 20,
                fontWeight: FontWeight.w700,
                letterSpacing: -0.3,
                color: highlight ? context.zero.accent : context.zero.text,
              ),
            ),
            const SizedBox(height: 4),
            Text(
              hint,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 11.5, color: context.zero.muted),
            ),
          ],
        ),
      ),
    );
  }
}

class _BehaviorStatCell extends StatelessWidget {
  const _BehaviorStatCell({
    required this.label,
    required this.value,
    required this.color,
    super.key,
  });

  final String label;
  final String value;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          value,
          style: TextStyle(
            fontSize: 17,
            fontWeight: FontWeight.w700,
            color: color,
          ),
        ),
        const SizedBox(height: 3),
        Text(
          label,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: TextStyle(fontSize: 11.5, color: context.zero.muted),
        ),
      ],
    );
  }
}

class _VerticalDivider extends StatelessWidget {
  @override
  Widget build(BuildContext context) {
    return Container(width: 1, height: 28, color: context.zero.line);
  }
}

class _SourceDistributionCard extends StatelessWidget {
  const _SourceDistributionCard({
    required this.bySource,
    required this.total,
  });

  final Map<String, int> bySource;
  final int total;

  Color _colorFor(BuildContext context, String source, int index) {
    final branded = BrandMark.accent(context, source);
    if (branded != null) return branded;
    if (source == 'local') return context.zero.positive;
    return index.isEven ? context.zero.accent : context.zero.muted;
  }

  @override
  Widget build(BuildContext context) {
    final entries =
        bySource.entries.where((e) => e.value > 0).toList()
          ..sort((a, b) => b.value.compareTo(a.value));
    return Material(
      key: const Key('stats-source-distribution'),
      color: context.zero.surface,
      borderRadius: BorderRadius.circular(18),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            ClipRRect(
              borderRadius: BorderRadius.circular(5),
              child: SizedBox(
                height: 8,
                child: Row(
                  children: [
                    for (var i = 0; i < entries.length; i++)
                      Expanded(
                        flex: entries[i].value,
                        child: Container(
                          color: _colorFor(context, entries[i].key, i),
                        ),
                      ),
                  ],
                ),
              ),
            ),
            const SizedBox(height: 12),
            Wrap(
              spacing: 16,
              runSpacing: 8,
              children: [
                for (var i = 0; i < entries.length; i++)
                  Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Container(
                        width: 8,
                        height: 8,
                        decoration: BoxDecoration(
                          color: _colorFor(context, entries[i].key, i),
                          shape: BoxShape.circle,
                        ),
                      ),
                      const SizedBox(width: 6),
                      Text(
                        '${sourceLabel(context, SourceID(entries[i].key))} '
                        '${(entries[i].value * 100 / total).round()}% '
                        '(${entries[i].value})',
                        style: TextStyle(
                          fontSize: 12.5,
                          color: context.zero.text,
                        ),
                      ),
                    ],
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}

class _TopSongTile extends StatelessWidget {
  const _TopSongTile({
    required this.rank,
    required this.stat,
    required this.onTap,
  });

  final int rank;
  final RankedSongStat stat;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final subtitleParts = <String>[
      if (stat.artist.trim().isNotEmpty) stat.artist.trim(),
      '播放 ${stat.playCount} 次',
      if (stat.playedMs > 0) formatListeningDuration(stat.playedMs),
      if (stat.replayCount > 0) '重播 ${stat.replayCount} 次',
    ];
    return ListTile(
      key: ValueKey('stats-top-song-${stat.songId}'),
      contentPadding: const EdgeInsets.fromLTRB(16, 2, 12, 2),
      leading: SizedBox(
        width: 24,
        child: Text(
          '$rank',
          textAlign: TextAlign.center,
          style: TextStyle(
            fontSize: 15,
            fontWeight: FontWeight.w700,
            color: rank <= 3 ? context.zero.accent : context.zero.muted,
          ),
        ),
      ),
      title: Text(
        stat.displayTitle.isEmpty ? '未命名曲目' : stat.displayTitle,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(
          fontSize: 15,
          fontWeight: FontWeight.w500,
          color: context.zero.text,
        ),
      ),
      subtitle: Row(
        children: [
          if (stat.source.isNotEmpty) ...[
            PlatformSourceIcon(source: SourceID(stat.source), size: 15),
            const SizedBox(width: 6),
          ],
          Expanded(
            child: Text(
              subtitleParts.join(' · '),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 12, color: context.zero.muted),
            ),
          ),
        ],
      ),
      trailing: Icon(AppIcons.play, size: 16, color: context.zero.muted),
      onTap: onTap,
    );
  }
}

class _TopArtistTile extends StatelessWidget {
  const _TopArtistTile({required this.rank, required this.stat});

  final int rank;
  final RankedArtistStat stat;

  @override
  Widget build(BuildContext context) {
    final meta = <String>[
      '播放 ${stat.playCount} 次',
      if (stat.uniqueSongs > 0) '${stat.uniqueSongs} 首',
      if (stat.playedMs > 0) formatListeningDuration(stat.playedMs),
    ];
    return ListTile(
      key: ValueKey('stats-top-artist-$rank'),
      contentPadding: const EdgeInsets.fromLTRB(16, 2, 16, 2),
      leading: SizedBox(
        width: 24,
        child: Text(
          '$rank',
          textAlign: TextAlign.center,
          style: TextStyle(
            fontSize: 15,
            fontWeight: FontWeight.w700,
            color: rank <= 3 ? context.zero.accent : context.zero.muted,
          ),
        ),
      ),
      title: Text(
        stat.artist.trim().isEmpty ? '未知歌手' : stat.artist.trim(),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(
          fontSize: 15,
          fontWeight: FontWeight.w500,
          color: context.zero.text,
        ),
      ),
      subtitle: Text(
        meta.join(' · '),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(fontSize: 12, color: context.zero.muted),
      ),
    );
  }
}
