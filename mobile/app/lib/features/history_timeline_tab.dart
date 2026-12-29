import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import 'history_page.dart';

enum HistoryTimelineFilter { all, playback, queue, library }

enum TimelineEventTone { accent, positive, warning, danger, muted }

/// Visual descriptor for a single formatted activity event row.
class TimelineEventPresentation {
  const TimelineEventPresentation({
    required this.title,
    required this.subtitle,
    required this.icon,
    required this.tone,
    required this.category,
  });

  final String title;
  final String subtitle;
  final IconData icon;
  final TimelineEventTone tone;
  final HistoryTimelineFilter category;
}

/// Classifies an activity event type into one of the timeline filter buckets.
HistoryTimelineFilter timelineCategoryFor(String eventType) {
  return switch (eventType) {
    'queue_add' ||
    'queue_remove' ||
    'queue_reorder' ||
    'queue_clear' => HistoryTimelineFilter.queue,
    'playlist_add' ||
    'song_hide' ||
    'song_unhide' ||
    'alias_set' ||
    'clip_edit' => HistoryTimelineFilter.library,
    _ => HistoryTimelineFilter.playback,
  };
}

/// Formats any core activity event into a concise Chinese label and detail line.
TimelineEventPresentation describeTimelineEvent(ActivityEventItem item) {
  final payload = item.payload;
  final category = timelineCategoryFor(item.eventType);
  final songSummary = _songSummary(item);
  final detailParts = <String>[if (songSummary.isNotEmpty) songSummary];

  switch (item.eventType) {
    case 'play_start':
      final afterRestart = payload['after_restart'] == true;
      final origin = _originLabel(_str(payload['origin']));
      final gapMs = _int(payload['paused_gap_ms']);
      if (origin.isNotEmpty) detailParts.add(origin);
      if (afterRestart && gapMs > 0) {
        detailParts.add('暂停 ${formatListeningDuration(gapMs)} 后继续');
      } else if (item.positionMs > 0) {
        detailParts.add('从 ${formatClock(item.positionMs)} 起播');
      }
      return TimelineEventPresentation(
        title: afterRestart ? '重启续播' : '开始播放',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.play,
        tone: TimelineEventTone.accent,
        category: category,
      );
    case 'pause':
      final playedMs = _int(payload['played_ms']);
      if (item.positionMs > 0) {
        detailParts.add('停在 ${formatClock(item.positionMs)}');
      }
      if (playedMs > 0) detailParts.add('实听 ${formatClock(playedMs)}');
      return TimelineEventPresentation(
        title: '暂停播放',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.pause,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'resume':
      final afterRestart = payload['after_restart'] == true;
      if (item.positionMs > 0) {
        detailParts.add('从 ${formatClock(item.positionMs)} 继续');
      }
      return TimelineEventPresentation(
        title: afterRestart ? '暂停重启续播' : '继续播放',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.playCircle,
        tone: TimelineEventTone.positive,
        category: category,
      );
    case 'replay':
      final fromMs = _int(payload['from_ms']);
      final count = _int(payload['replay_count']);
      if (fromMs > 0) detailParts.add('从 ${formatClock(fromMs)} 回到开头');
      if (count > 0) detailParts.add('第 $count 次重播');
      return TimelineEventPresentation(
        title: '从头重播',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.restart,
        tone: TimelineEventTone.accent,
        category: category,
      );
    case 'seek':
      final fromMs = _int(payload['from_ms']);
      final toMs = _int(payload['to_ms'], fallback: item.positionMs);
      detailParts.add('${formatClock(fromMs)} → ${formatClock(toMs)}');
      return TimelineEventPresentation(
        title: '拖动进度',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.compare,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'track_complete':
      final clipEnd = _str(payload['reason']) == 'clip_end';
      final playedMs = _int(payload['played_ms']);
      if (playedMs > 0) detailParts.add('实听 ${formatClock(playedMs)}');
      return TimelineEventPresentation(
        title: clipEnd ? '片段播完' : '自然播完',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.check,
        tone: TimelineEventTone.positive,
        category: category,
      );
    case 'track_skip':
      final direction = _directionLabel(_str(payload['direction']));
      if (direction.isNotEmpty) detailParts.add(direction);
      final playedMs = _int(payload['played_ms']);
      if (playedMs > 0) detailParts.add('实听 ${formatClock(playedMs)}');
      return TimelineEventPresentation(
        title: '切歌跳过',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.next,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'play_stop':
      final playedMs = _int(payload['played_ms']);
      if (playedMs > 0) detailParts.add('实听 ${formatClock(playedMs)}');
      return TimelineEventPresentation(
        title: '停止播放',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.pauseCircle,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'play_failed':
      final err = _str(payload['error']);
      if (err.isNotEmpty) detailParts.add(err);
      return TimelineEventPresentation(
        title: '播放失败',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.alert,
        tone: TimelineEventTone.danger,
        category: category,
      );
    case 'mode_change':
      final from = _modeLabel(_str(payload['from']));
      final toRaw = _str(payload['to']);
      final to = _modeLabel(toRaw);
      final isRepeatOne = toRaw == 'repeat_one' || toRaw == 'loop_one';
      if (from.isNotEmpty && to.isNotEmpty) {
        detailParts.add('$from → $to');
      } else if (to.isNotEmpty) {
        detailParts.add('切至 $to');
      }
      return TimelineEventPresentation(
        title: isRepeatOne ? '切换单曲循环' : '切换播放模式',
        subtitle: detailParts.join(' · '),
        icon: isRepeatOne ? AppIcons.repeatOne : AppIcons.repeat,
        tone: isRepeatOne ? TimelineEventTone.accent : TimelineEventTone.muted,
        category: category,
      );
    case 'quality_change':
      final from = _qualityLabel(_str(payload['from']));
      final to = _qualityLabel(_str(payload['to']));
      if (from.isNotEmpty && to.isNotEmpty) detailParts.add('$from → $to');
      return TimelineEventPresentation(
        title: '切换音质',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.tune,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'sleep_timer_set':
      final minutes = (payload['minutes'] as num?)?.toDouble() ?? 0;
      if (minutes > 0) {
        final label = minutes == minutes.roundToDouble()
            ? '${minutes.round()} 分钟'
            : '${minutes.toStringAsFixed(1)} 分钟';
        detailParts.add('$label后自动停止');
      }
      return TimelineEventPresentation(
        title: minutes > 0 ? '设置定时关闭' : '取消定时关闭',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.timer,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'session_interrupted':
      final playedMs = _int(payload['played_ms']);
      if (item.positionMs > 0) {
        detailParts.add('中断在 ${formatClock(item.positionMs)}');
      }
      if (playedMs > 0) detailParts.add('实听 ${formatClock(playedMs)}');
      return TimelineEventPresentation(
        title: '硬退出中断',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.alert,
        tone: TimelineEventTone.warning,
        category: category,
      );
    case 'session_restore':
      final afterRestart = payload['after_restart'] == true;
      if (item.positionMs > 0) {
        detailParts.add('恢复到 ${formatClock(item.positionMs)}');
      }
      return TimelineEventPresentation(
        title: afterRestart ? '暂停重启续播' : '恢复上次播放',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.refresh,
        tone: TimelineEventTone.accent,
        category: category,
      );
    case 'session_start':
      return TimelineEventPresentation(
        title: '启动会话',
        subtitle: _clientLabel(item.client),
        icon: AppIcons.activity,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'session_stop':
      final state = _str(payload['state']);
      if (state == 'paused') detailParts.add('暂停态退出');
      return TimelineEventPresentation(
        title: '退出会话',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.logout,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'queue_add':
      final next = _str(payload['action']) == 'insert_next';
      return TimelineEventPresentation(
        title: next ? '设为下一首播放' : '加入播放队列',
        subtitle: detailParts.join(' · '),
        icon: next ? AppIcons.playNext : AppIcons.queue,
        tone: TimelineEventTone.accent,
        category: category,
      );
    case 'queue_remove':
      if (payload['was_current'] == true) detailParts.add('当前播放项');
      return TimelineEventPresentation(
        title: '移出播放队列',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.removeFromList,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'queue_reorder':
      final from = _int(payload['from_index'], fallback: -1);
      final to = _int(payload['to_index'], fallback: -1);
      if (from >= 0 && to >= 0) {
        detailParts.add('第 ${from + 1} 位 → 第 ${to + 1} 位');
      }
      return TimelineEventPresentation(
        title: '调整队列顺序',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.drag,
        tone: TimelineEventTone.muted,
        category: category,
      );
    case 'queue_clear':
      final removed = _int(payload['removed_count']);
      if (removed > 0) detailParts.add('清空 $removed 首待播曲目');
      return TimelineEventPresentation(
        title: '清空播放队列',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.delete,
        tone: TimelineEventTone.warning,
        category: category,
      );
    case 'playlist_add':
      return TimelineEventPresentation(
        title: '加入歌单',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.addToPlaylist,
        tone: TimelineEventTone.positive,
        category: category,
      );
    case 'song_hide':
      return TimelineEventPresentation(
        title: '本地隐藏',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.hide,
        tone: TimelineEventTone.warning,
        category: category,
      );
    case 'song_unhide':
      final unlocked = payload['unlocked'] == true;
      return TimelineEventPresentation(
        title: unlocked ? '解锁本地隐藏' : '取消本地隐藏',
        subtitle: detailParts.join(' · '),
        icon: unlocked ? AppIcons.unlock : AppIcons.show,
        tone: TimelineEventTone.positive,
        category: category,
      );
    case 'alias_set':
      final cleared = payload['cleared'] == true;
      final alias = _str(payload['custom_title']);
      if (!cleared && alias.isNotEmpty) detailParts.add('别名「$alias」');
      return TimelineEventPresentation(
        title: cleared ? '恢复原歌名' : '设置歌名别名',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.edit,
        tone: TimelineEventTone.accent,
        category: category,
      );
    case 'clip_edit':
      final cleared = payload['cleared'] == true;
      final startMs = _int(payload['start_ms']);
      final endMs = _int(payload['end_ms']);
      if (!cleared) detailParts.add(formatClipRangeLabel(startMs, endMs));
      return TimelineEventPresentation(
        title: cleared ? '清除播放片段' : '编辑播放片段',
        subtitle: detailParts.join(' · '),
        icon: AppIcons.clip,
        tone: TimelineEventTone.accent,
        category: category,
      );
    default:
      return TimelineEventPresentation(
        title: item.eventType.isEmpty ? '操作记录' : item.eventType,
        subtitle: detailParts.join(' · '),
        icon: AppIcons.activity,
        tone: TimelineEventTone.muted,
        category: category,
      );
  }
}

String _songSummary(ActivityEventItem item) {
  final title = item.songTitle.trim();
  final artist = item.songArtist.trim();
  if (title.isEmpty) return '';
  if (artist.isEmpty) return title;
  return '$title · $artist';
}

String _str(Object? value) => value?.toString().trim() ?? '';

int _int(Object? value, {int fallback = 0}) =>
    value is num ? value.toInt() : fallback;

String _modeLabel(String mode) => switch (mode) {
  'repeat_one' || 'loop_one' => '单曲循环',
  'list_loop' => '列表循环',
  'shuffle' => '随机播放',
  'ordered' => '顺序播放',
  _ => mode,
};

String _qualityLabel(String quality) => switch (quality) {
  'auto' => '自动',
  'lossless' => '无损',
  'high' => '高音质',
  'standard' => '标准',
  _ => quality,
};

String _originLabel(String origin) => switch (origin) {
  'playlist' => '来自歌单',
  'queue' => '来自队列',
  'search' => '来自搜索',
  'fm' => '来自电台',
  'link' => '来自链接',
  'history' => '来自播放记录',
  _ => '',
};

String _directionLabel(String direction) => switch (direction) {
  'next' => '下一首',
  'prev' => '上一首',
  'switch' => '主动切歌',
  _ => '',
};

String _clientLabel(String client) => switch (client) {
  'mobile' => '手机端',
  'tui' => '终端客户端',
  'daemon' => '后台服务',
  _ => client,
};

class HistoryTimelineTab extends ConsumerStatefulWidget {
  const HistoryTimelineTab({required this.active, super.key});

  final bool active;

  @override
  ConsumerState<HistoryTimelineTab> createState() => _HistoryTimelineTabState();
}

class _HistoryTimelineTabState extends ConsumerState<HistoryTimelineTab> {
  static const _fetchLimit = 200;

  HistoryTimelineFilter _filter = HistoryTimelineFilter.all;
  List<ActivityEventItem>? _events;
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
  void didUpdateWidget(covariant HistoryTimelineTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.active && !_initialized) {
      _initialized = true;
      _load();
    }
  }

  Future<void> _load() async {
    final generation = ++_generation;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final items = await ref
          .read(coreApiProvider)
          .historyEvents(limit: _fetchLimit);
      if (!mounted || generation != _generation) return;
      setState(() {
        _events = items;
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

  List<ActivityEventItem> get _filtered {
    final items = _events ?? const <ActivityEventItem>[];
    if (_filter == HistoryTimelineFilter.all) return items;
    return [
      for (final item in items)
        if (timelineCategoryFor(item.eventType) == _filter) item,
    ];
  }

  Color _toneColor(BuildContext context, TimelineEventTone tone) => switch (tone) {
    TimelineEventTone.accent => context.zero.accent,
    TimelineEventTone.positive => context.zero.positive,
    TimelineEventTone.warning => context.zero.warning,
    TimelineEventTone.danger => context.zero.danger,
    TimelineEventTone.muted => context.zero.muted,
  };

  @override
  Widget build(BuildContext context) {
    final bottomInset = FloatingBottomInset.of(context);
    final filtered = _filtered;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
          child: Row(
            children: [
              for (final filter in HistoryTimelineFilter.values)
                Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: Semantics(
                    identifier: SemanticsIds.historyTimelineFilter(filter.name),
                    child: ChoiceChip(
                      key: ValueKey('history-filter-${filter.name}'),
                      label: Text(_filterLabel(filter)),
                      selected: _filter == filter,
                      visualDensity: VisualDensity.compact,
                      labelStyle: TextStyle(
                        fontSize: 13,
                        fontWeight: _filter == filter
                            ? FontWeight.w600
                            : FontWeight.w500,
                        color: _filter == filter
                            ? context.zero.accent
                            : context.zero.muted,
                      ),
                      onSelected: (_) => setState(() => _filter = filter),
                    ),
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
            key: const Key('history-timeline-refresh'),
            onRefresh: _load,
            child: _buildBody(filtered, bottomInset),
          ),
        ),
      ],
    );
  }

  static String _filterLabel(HistoryTimelineFilter filter) => switch (filter) {
    HistoryTimelineFilter.all => '全部',
    HistoryTimelineFilter.playback => '播放',
    HistoryTimelineFilter.queue => '队列',
    HistoryTimelineFilter.library => '曲库',
  };

  Widget _buildBody(List<ActivityEventItem> items, double bottomInset) {
    if (_error != null && _events == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 48, 24, 24 + bottomInset),
        children: [
          Column(
            children: [
              Text(
                '读取操作时间线失败：${errorText(_error!)}',
                textAlign: TextAlign.center,
                style: TextStyle(color: context.zero.danger),
              ),
              const SizedBox(height: 10),
              TextButton(
                key: const Key('history-timeline-retry'),
                onPressed: _loading ? null : _load,
                child: const Text('重试'),
              ),
            ],
          ),
        ],
      );
    }
    if (_events == null) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(24, 64, 24, 24 + bottomInset),
        children: [
          Center(
            child: Text(
              '正在读取操作时间线…',
              style: TextStyle(color: context.zero.muted),
            ),
          ),
        ],
      );
    }
    if (items.isEmpty) {
      return ListView(
        physics: const AlwaysScrollableScrollPhysics(),
        padding: EdgeInsets.fromLTRB(28, 64, 28, 28 + bottomInset),
        children: [
          Column(
            children: [
              Icon(
                AppIcons.activity,
                size: 42,
                color: context.zero.muted.withValues(alpha: 0.55),
              ),
              const SizedBox(height: 12),
              Text(
                _filter == HistoryTimelineFilter.all ? '暂无操作记录' : '当前分类下暂无记录',
                key: const Key('history-timeline-empty'),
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
    return ListView.separated(
      key: PageStorageKey('history-timeline-${_filter.name}'),
      physics: const AlwaysScrollableScrollPhysics(),
      padding: EdgeInsets.only(bottom: 16 + bottomInset),
      itemCount: items.length,
      separatorBuilder: (_, _) =>
          const Divider(height: 1, indent: 64, endIndent: 20),
      itemBuilder: (context, index) {
        final item = items[index];
        final view = describeTimelineEvent(item);
        final color = _toneColor(context, view.tone);
        final timeLabel = formatHistoryClock(item.ts);
        final client = _clientLabel(item.client);
        final subtitle = view.subtitle.isNotEmpty
            ? view.subtitle
            : (client.isNotEmpty ? client : '');
        return Padding(
          key: ValueKey('timeline-event-${item.id}-$index'),
          padding: const EdgeInsets.fromLTRB(20, 11, 20, 11),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Container(
                width: 32,
                height: 32,
                alignment: Alignment.center,
                decoration: BoxDecoration(
                  color: color.withValues(alpha: 0.12),
                  borderRadius: BorderRadius.circular(10),
                ),
                child: Icon(view.icon, size: 16, color: color),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: Text(
                            view.title,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 14.5,
                              fontWeight: FontWeight.w600,
                              color: context.zero.text,
                            ),
                          ),
                        ),
                        if (timeLabel.isNotEmpty) ...[
                          const SizedBox(width: 8),
                          Text(
                            timeLabel,
                            style: TextStyle(
                              fontSize: 12,
                              color: context.zero.muted,
                            ),
                          ),
                        ],
                      ],
                    ),
                    if (subtitle.isNotEmpty) ...[
                      const SizedBox(height: 3),
                      Text(
                        subtitle,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 12.5,
                          height: 1.35,
                          color: context.zero.muted,
                        ),
                      ),
                    ],
                  ],
                ),
              ),
            ],
          ),
        );
      },
    );
  }
}
