import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:file_selector/file_selector.dart';
import 'package:flutter/material.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path_provider/path_provider.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../platform/mobile_prefs.dart';
import '../shared/playback.dart';
import 'navigation.dart';
import 'playback_clip.dart';
import 'session.dart';

class LyricsBody extends ConsumerStatefulWidget {
  const LyricsBody({this.song, this.embedded = false, super.key});

  final Song? song;
  final bool embedded;

  @override
  ConsumerState<LyricsBody> createState() => _LyricsBodyState();
}

class _LyricsBodyState extends ConsumerState<LyricsBody> {
  int _version = 0;
  bool _showTranslation = true;

  @override
  Widget build(BuildContext context) {
    final api = ref.watch(coreApiProvider);
    final currentSong = ref.watch(
      playerProvider.select((view) => view.snapshot.current),
    );
    final effectiveSong = (widget.embedded || widget.song == null)
        ? currentSong
        : widget.song;
    if (effectiveSong == null) {
      return Center(
        child: Text(
          '暂无正在播放的歌曲',
          style: TextStyle(color: context.zero.muted, fontSize: 15),
        ),
      );
    }
    final durationMs = ref.watch(
      playbackClockProvider.select((clock) => clock.durationMs),
    );
    final active = currentSong?.id == effectiveSong.id;
    final duration = active && durationMs > 0
        ? durationMs
        : effectiveSong.durationMs;
    return AsyncFeature<LyricsResult>(
      target: '${effectiveSong.id}:$_version',
      load: () => api.lyrics(effectiveSong),
      builder: (context, data, reload) => _LyricsView(
        key: ValueKey('${effectiveSong.id}:$_version'),
        song: effectiveSong,
        data: data,
        active: active,
        durationMs: duration,
        embedded: widget.embedded,
        showTranslation: _showTranslation,
        onToggleTranslation: () =>
            setState(() => _showTranslation = !_showTranslation),
        onReload: () => setState(() => _version++),
      ),
    );
  }
}

int _lyricLineAt(List<LyricLine> lines, int offsetMs, int positionMs) {
  var current = -1;
  for (var i = 0; i < lines.length; i++) {
    if (lines[i].startMs + offsetMs <= positionMs) current = i;
  }
  return current;
}

String _formatOffsetSeconds(int ms) {
  final seconds = ms / 1000.0;
  final prefix = seconds > 0.001 ? '+' : '';
  return '$prefix${seconds.toStringAsFixed(1)}s';
}

LyricCandidate _noneLyricCandidate() => LyricCandidate(
  kind: BindingKind.valueNone,
  source: const SourceID(''),
  externalId: '',
  page: 1,
  cid: BigInt.zero,
  lrclibId: BigInt.zero,
  path: '',
  songId: '',
  title: '',
  artist: '',
  durationMs: 0,
  hasSynced: false,
  known: false,
  mark: '',
);

class _LyricsView extends ConsumerStatefulWidget {
  const _LyricsView({
    required this.song,
    required this.data,
    required this.active,
    required this.durationMs,
    required this.embedded,
    required this.showTranslation,
    required this.onToggleTranslation,
    required this.onReload,
    super.key,
  });

  final Song song;
  final LyricsResult data;
  final bool active;
  final int durationMs;
  final bool embedded;
  final bool showTranslation;
  final VoidCallback onToggleTranslation;
  final VoidCallback onReload;

  @override
  ConsumerState<_LyricsView> createState() => _LyricsViewState();
}

class _LyricsViewState extends ConsumerState<_LyricsView>
    with SingleTickerProviderStateMixin {
  static const _autoReturnDelay = Duration(milliseconds: 4500);
  static const _offsetDebounce = Duration(milliseconds: 350);

  final ScrollController _scroll = ScrollController();
  late List<GlobalKey> _lineKeys;
  late int _localOffsetMs;
  late int _committedOffsetMs;
  late final CoreApi _api;

  late final Ticker _ticker;
  late final ValueNotifier<double> _livePosMs;
  double _anchorPosMs = 0;
  Duration _anchorElapsed = Duration.zero;
  Duration _lastTickElapsed = Duration.zero;
  bool _isPlaying = false;
  LyricFallbackStyle _fallbackStyle = LyricFallbackStyle.smoothFade;

  bool _following = true;
  bool _selecting = false;
  bool _tuneSheetOpen = false;
  int _autoScrollDepth = 0;
  int _currentLine = -1;
  int? _tappedLine;
  int? _tappedTargetMs;
  final Set<int> _selectedIndices = <int>{};

  Timer? _autoReturnTimer;
  Timer? _offsetTimer;
  int _offsetSeq = 0;
  int? _pendingOffsetMs;

  bool get _autoReturnPaused => _selecting || _tuneSheetOpen;
  bool get _lyricsDisabled =>
      widget.data.binding?.kind == BindingKind.valueNone;
  bool get _hasTranslation =>
      widget.data.lines.any((line) => line.translation.trim().isNotEmpty);

  bool get _needsLiveSweep {
    if (!widget.active || !_isPlaying || _selecting) return false;
    if (_currentLine < 0 || _currentLine >= widget.data.lines.length) {
      return false;
    }
    if (_fallbackStyle == LyricFallbackStyle.plain) {
      return false;
    }
    final endMs = _activeLineEndMs(_currentLine);
    return _livePosMs.value < endMs;
  }

  double _activeLineEndMs(int index) {
    final line = widget.data.lines[index];
    if (line.words.isNotEmpty) {
      var maxEnd = line.endMs > line.startMs ? line.endMs : line.startMs;
      for (final w in line.words) {
        final wEnd = w.startMs + (w.durationMs > 0 ? w.durationMs : 0);
        if (wEnd > maxEnd) maxEnd = wEnd;
      }
      return (maxEnd + _localOffsetMs).toDouble();
    }
    return (line.startMs + _localOffsetMs + _lineDurationMs(index)).toDouble();
  }

  @override
  void initState() {
    super.initState();
    _api = ref.read(coreApiProvider);
    _localOffsetMs = widget.data.offsetMs;
    _committedOffsetMs = widget.data.offsetMs;
    final initialPos = widget.active
        ? ref.read(playbackClockProvider).positionMs.toDouble()
        : 0.0;
    _anchorPosMs = initialPos;
    _livePosMs = ValueNotifier<double>(initialPos);
    _ticker = createTicker(_onTick);
    _lineKeys = List<GlobalKey>.generate(
      widget.data.lines.length,
      (_) => GlobalKey(),
    );
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      _onPosition(ref.read(playbackClockProvider).positionMs, forceReveal: true);
    });
  }

  @override
  void didUpdateWidget(_LyricsView oldWidget) {
    super.didUpdateWidget(oldWidget);
    final linesChanged = !identical(oldWidget.data.lines, widget.data.lines);
    if (oldWidget.song.id != widget.song.id || linesChanged) {
      _autoReturnTimer?.cancel();
      _offsetTimer?.cancel();
      _pendingOffsetMs = null;
      _localOffsetMs = widget.data.offsetMs;
      _committedOffsetMs = widget.data.offsetMs;
      _following = true;
      _selecting = false;
      _selectedIndices.clear();
      _currentLine = -1;
      _tappedLine = null;
      _tappedTargetMs = null;
      _syncClockAnchor(ref.read(playbackClockProvider).positionMs);
      _syncTicker();
      _lineKeys = List<GlobalKey>.generate(
        widget.data.lines.length,
        (_) => GlobalKey(),
      );
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _onPosition(
          ref.read(playbackClockProvider).positionMs,
          forceReveal: true,
        );
      });
    } else if (oldWidget.active != widget.active) {
      _syncClockAnchor(ref.read(playbackClockProvider).positionMs);
      _syncTicker();
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        _onPosition(ref.read(playbackClockProvider).positionMs);
      });
    }
  }

  @override
  void dispose() {
    _ticker.dispose();
    _livePosMs.dispose();
    _autoReturnTimer?.cancel();
    if (_offsetTimer?.isActive == true && _pendingOffsetMs != null) {
      _offsetTimer?.cancel();
      final pending = _pendingOffsetMs!;
      unawaited(
        _api
            .lyricOffset(widget.song.id, widget.data.offsetKey, pending)
            .catchError((Object _) {}),
      );
    } else {
      _offsetTimer?.cancel();
    }
    _scroll.dispose();
    super.dispose();
  }

  void _syncClockAnchor(int positionMs) {
    final effective = widget.active ? positionMs.toDouble() : 0.0;
    _anchorPosMs = effective;
    _anchorElapsed = _ticker.isActive ? _lastTickElapsed : Duration.zero;
    if (_livePosMs.value != effective) {
      _livePosMs.value = effective;
    }
  }

  void _syncTicker() {
    final shouldRun = _needsLiveSweep;
    if (shouldRun && !_ticker.isActive) {
      _lastTickElapsed = Duration.zero;
      _anchorElapsed = Duration.zero;
      _ticker.start();
    } else if (!shouldRun && _ticker.isActive) {
      _ticker.stop();
      _lastTickElapsed = Duration.zero;
      _anchorElapsed = Duration.zero;
      _anchorPosMs = _livePosMs.value;
    }
  }

  void _onTick(Duration elapsed) {
    _lastTickElapsed = elapsed;
    final deltaMs =
        (elapsed - _anchorElapsed).inMicroseconds /
        Duration.microsecondsPerMillisecond;
    var nextPos = _anchorPosMs + (deltaMs > 0 ? deltaMs : 0.0);
    if (widget.durationMs > 0 && nextPos > widget.durationMs) {
      nextPos = widget.durationMs.toDouble();
    }
    if (_currentLine >= 0 && _currentLine < widget.data.lines.length) {
      final endMs = _activeLineEndMs(_currentLine);
      if (nextPos >= endMs) {
        nextPos = endMs;
        if ((nextPos - _livePosMs.value).abs() >= 0.5) {
          _livePosMs.value = nextPos;
        }
        _syncTicker();
        return;
      }
    }
    if ((nextPos - _livePosMs.value).abs() >= 0.5) {
      _livePosMs.value = nextPos;
    }
  }

  void _onPosition(int positionMs, {bool forceReveal = false}) {
    _syncClockAnchor(positionMs);
    final position = widget.active ? positionMs : 0;
    var next = _lyricLineAt(widget.data.lines, _localOffsetMs, position);
    final tapped = _tappedLine;
    final tappedTarget = _tappedTargetMs;
    if (tapped != null && tappedTarget != null) {
      // Audio decoders can land slightly before the exact tapped timestamp on
      // packet boundaries while paused; keep the tapped line highlighted until
      // playback actually advances past it or moves elsewhere.
      if (position >= tappedTarget - 300 && position <= tappedTarget + 200) {
        next = tapped;
      } else {
        _tappedLine = null;
        _tappedTargetMs = null;
      }
    }
    if (next == _currentLine && !forceReveal) {
      _syncTicker();
      return;
    }
    if (next != _currentLine) {
      setState(() => _currentLine = next);
    }
    _syncTicker();
    if (_following && next >= 0) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _reveal(next));
    }
  }

  Future<void> _reveal(int index) async {
    if (!mounted || index < 0 || index >= _lineKeys.length) return;
    final targetContext = _lineKeys[index].currentContext;
    if (targetContext == null) return;
    _autoScrollDepth++;
    try {
      await Scrollable.ensureVisible(
        targetContext,
        alignment: 0.35,
        duration: MediaQuery.of(context).disableAnimations
            ? Duration.zero
            : const Duration(milliseconds: 280),
        curve: Curves.easeOutCubic,
      );
    } finally {
      _autoScrollDepth = (_autoScrollDepth - 1).clamp(0, 1 << 20);
    }
  }

  void _scheduleAutoReturn() {
    _autoReturnTimer?.cancel();
    if (_autoReturnPaused || _following) return;
    _autoReturnTimer = Timer(_autoReturnDelay, () {
      if (!mounted || _following || _autoReturnPaused) return;
      _returnToCurrent();
    });
  }

  void _returnToCurrent() {
    _autoReturnTimer?.cancel();
    if (!_following) {
      setState(() => _following = true);
    }
    final position = ref.read(playbackClockProvider).positionMs;
    final current = _lyricLineAt(
      widget.data.lines,
      _localOffsetMs,
      widget.active ? position : 0,
    );
    if (current != _currentLine) {
      setState(() => _currentLine = current);
    }
    if (current >= 0) {
      WidgetsBinding.instance.addPostFrameCallback((_) => _reveal(current));
    }
  }

  void _enterSelection(int index) {
    HapticFeedback.selectionClick();
    _autoReturnTimer?.cancel();
    setState(() {
      _selecting = true;
      _selectedIndices.add(index);
    });
    _syncTicker();
  }

  void _toggleLineSelection(int index) {
    setState(() {
      if (!_selectedIndices.add(index)) {
        _selectedIndices.remove(index);
      }
    });
  }

  void _exitSelection({bool restoreFollowing = false}) {
    setState(() {
      _selecting = false;
      _selectedIndices.clear();
      if (restoreFollowing) _following = true;
    });
    _syncTicker();
    if (restoreFollowing) {
      _returnToCurrent();
    } else if (!_following) {
      _scheduleAutoReturn();
    }
  }

  Future<void> _copySelectedLyrics() async {
    if (_selectedIndices.isEmpty) return;
    final sorted = _selectedIndices.toList()..sort();
    final buffer = <String>[];
    for (final index in sorted) {
      if (index < 0 || index >= widget.data.lines.length) continue;
      final line = widget.data.lines[index];
      final text = line.text.trim();
      final translation = line.translation.trim();
      if (widget.showTranslation && translation.isNotEmpty) {
        buffer.add('$text\n$translation');
      } else {
        buffer.add(text);
      }
    }
    if (buffer.isEmpty) return;
    await Clipboard.setData(ClipboardData(text: buffer.join('\n')));
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(content: Text('已复制 ${sorted.length} 句歌词')),
    );
    _exitSelection(restoreFollowing: true);
  }

  void _setLocalOffset(int nextMs, [StateSetter? setSheetState]) {
    final clamped = nextMs.clamp(-60000, 60000);
    _tappedLine = null;
    _tappedTargetMs = null;
    setState(() => _localOffsetMs = clamped);
    setSheetState?.call(() {});
    _onPosition(ref.read(playbackClockProvider).positionMs, forceReveal: true);
    _pendingOffsetMs = clamped;
    _offsetTimer?.cancel();
    final seq = ++_offsetSeq;
    _offsetTimer = Timer(_offsetDebounce, () async {
      final targetMs = _pendingOffsetMs;
      if (targetMs == null) return;
      _pendingOffsetMs = null;
      try {
        await _api.lyricOffset(widget.song.id, widget.data.offsetKey, targetMs);
        if (!mounted) return;
        if (seq == _offsetSeq) {
          _committedOffsetMs = targetMs;
        }
      } catch (error) {
        if (!mounted) return;
        if (seq == _offsetSeq) {
          setState(() => _localOffsetMs = _committedOffsetMs);
          setSheetState?.call(() {});
          _onPosition(
            ref.read(playbackClockProvider).positionMs,
            forceReveal: true,
          );
          ScaffoldMessenger.of(context).showSnackBar(
            SnackBar(content: Text('歌词校时失败：${errorText(error)}')),
          );
        }
      }
    });
  }

  Future<void> _openTuneSheet() async {
    _autoReturnTimer?.cancel();
    setState(() => _tuneSheetOpen = true);
    String? sheetAction;
    try {
      await showModalBottomSheet<void>(
        context: context,
        useRootNavigator: false,
        showDragHandle: true,
        isScrollControlled: true,
        builder: (sheetContext) => StatefulBuilder(
          builder: (sheetContext, setSheetState) {
            return Consumer(
              builder: (sheetContext, sheetRef, _) {
                final fallbackStyle = sheetRef.watch(
                  mobilePrefsProvider.select((p) => p.lyricFallbackStyle),
                );
                return SafeArea(
                  top: false,
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        Row(
                          children: [
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(
                                    '歌词校时与来源',
                                    style: Theme.of(
                                      sheetContext,
                                    ).textTheme.titleMedium,
                                  ),
                                  const SizedBox(height: 4),
                                  Text(
                                    '来源：${widget.data.source.isEmpty ? '自动匹配' : widget.data.source} · 偏移 ${_formatOffsetSeconds(_localOffsetMs)}',
                                    style: TextStyle(
                                      color: sheetContext.zero.muted,
                                      fontSize: 13,
                                    ),
                                  ),
                                ],
                              ),
                            ),
                            TextButton(
                              onPressed: _localOffsetMs == 0
                                  ? null
                                  : () => _setLocalOffset(0, setSheetState),
                              child: const Text('重置偏移'),
                            ),
                          ],
                        ),
                        const SizedBox(height: 16),
                        Row(
                          children: [
                            for (final (label, delta) in const [
                              ('-0.5s', -500),
                              ('-0.1s', -100),
                              ('+0.1s', 100),
                              ('+0.5s', 500),
                            ]) ...[
                              if (delta != -500) const SizedBox(width: 8),
                              Expanded(
                                child: OutlinedButton(
                                  style: OutlinedButton.styleFrom(
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 4,
                                    ),
                                    minimumSize: const Size(0, 44),
                                  ),
                                  onPressed: () => _setLocalOffset(
                                    _localOffsetMs + delta,
                                    setSheetState,
                                  ),
                                  child: Text(label),
                                ),
                              ),
                            ],
                          ],
                        ),
                        const SizedBox(height: 16),
                        const Divider(height: 1),
                        const SizedBox(height: 12),
                        Text(
                          '歌词高亮效果',
                          style: Theme.of(sheetContext).textTheme.titleSmall,
                        ),
                        const SizedBox(height: 4),
                        Text(
                          '逐字歌词默认逐字推进；普通歌词可选择兜底高亮方式',
                          style: TextStyle(
                            color: sheetContext.zero.muted,
                            fontSize: 12,
                          ),
                        ),
                        const SizedBox(height: 10),
                        SegmentedButton<LyricFallbackStyle>(
                          showSelectedIcon: false,
                          style: const ButtonStyle(
                            visualDensity: VisualDensity.compact,
                          ),
                          segments: [
                            for (final style in LyricFallbackStyle.values)
                              ButtonSegment<LyricFallbackStyle>(
                                value: style,
                                label: Text(style.label),
                              ),
                          ],
                          selected: {fallbackStyle},
                          onSelectionChanged: (selection) {
                            if (selection.isEmpty) return;
                            unawaited(
                              sheetRef
                                  .read(mobilePrefsProvider.notifier)
                                  .setLyricFallbackStyle(selection.first),
                            );
                          },
                        ),
                        const SizedBox(height: 16),
                        const Divider(height: 1),
                        const SizedBox(height: 8),
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.lyricsBind,
                            child: ListTile(
                              contentPadding: EdgeInsets.zero,
                              leading: const Icon(AppIcons.lyrics),
                              title: const Text('更换歌词来源'),
                              subtitle: const Text(
                                '搜索在线歌词、导入 LRC 或指定本机歌曲歌词',
                              ),
                              trailing: const Icon(
                                AppIcons.chevronRight,
                                size: 18,
                              ),
                              onTap: () {
                                sheetAction = 'bind';
                                Navigator.pop(sheetContext);
                              },
                            ),
                          ),
                        ),
                        if (_lyricsDisabled)
                          MergeSemantics(
                            child: Semantics(
                              identifier: SemanticsIds.lyricsRestoreAuto,
                              child: ListTile(
                                contentPadding: EdgeInsets.zero,
                                leading: const Icon(AppIcons.restart),
                                title: const Text('恢复自动查找歌词'),
                                subtitle: const Text('取消关闭，按默认策略自动匹配歌词'),
                                onTap: () {
                                  sheetAction = 'restore';
                                  Navigator.pop(sheetContext);
                                },
                              ),
                            ),
                          )
                        else
                          MergeSemantics(
                            child: Semantics(
                              identifier: SemanticsIds.lyricsDisable,
                              child: ListTile(
                                contentPadding: EdgeInsets.zero,
                                leading: const Icon(AppIcons.lyricsOff),
                                title: const Text('关闭此曲歌词（设为无歌词）'),
                                subtitle: const Text('不再自动匹配歌词，可随时恢复'),
                                onTap: () {
                                  sheetAction = 'disable';
                                  Navigator.pop(sheetContext);
                                },
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
                );
              },
            );
          },
        ),
      );
    } finally {
      if (mounted) {
        setState(() => _tuneSheetOpen = false);
        if (!_following && !_selecting) {
          _scheduleAutoReturn();
        }
      }
    }
    if (!mounted) return;
    switch (sheetAction) {
      case 'bind':
        await _openBindingPage();
      case 'disable':
        await _disableLyricsForSong();
      case 'restore':
        await _restoreAutoLyrics();
    }
  }

  Future<void> _disableLyricsForSong() async {
    await perform(context, () async {
      await _api.bindLyrics(widget.song, _noneLyricCandidate());
      if (mounted) widget.onReload();
    });
  }

  Future<void> _restoreAutoLyrics() async {
    await perform(context, () async {
      await _api.unbindLyrics(widget.song.id);
      if (mounted) widget.onReload();
    });
  }

  Future<void> _openBindingPage() async {
    await openFeature(
      context,
      '歌词来源',
      LyricBindingBody(song: widget.song),
    );
    if (mounted) widget.onReload();
  }

  bool _onScrollNotification(ScrollNotification notification) {
    if (_autoScrollDepth > 0) return false;
    final isUserMotion =
        notification is ScrollStartNotification ||
        notification is ScrollUpdateNotification ||
        (notification is UserScrollNotification &&
            notification.direction != ScrollDirection.idle);
    if (!isUserMotion) return false;
    if (_following) {
      setState(() => _following = false);
    }
    if (!_autoReturnPaused) {
      _scheduleAutoReturn();
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(
      playbackClockProvider,
      (_, clock) => _onPosition(clock.positionMs),
    );
    ref.listen(
      playerProvider.select(
        (v) => v.snapshot.state == PlaybackStatus.valuePlaying,
      ),
      (prev, next) {
        _isPlaying = next;
        if (next && prev != true) {
          _syncClockAnchor(ref.read(playbackClockProvider).positionMs);
        }
        _syncTicker();
      },
    );
    final fallbackStyle = ref.watch(
      mobilePrefsProvider.select((p) => p.lyricFallbackStyle),
    );
    final isPlaying = ref.watch(
      playerProvider.select(
        (v) => v.snapshot.state == PlaybackStatus.valuePlaying,
      ),
    );
    _fallbackStyle = fallbackStyle;
    _isPlaying = isPlaying;
    _syncTicker();
    final scheme = Theme.of(context).colorScheme;
    final lines = widget.data.lines;
    final hasTranslation = _hasTranslation;
    final allSelected =
        lines.isNotEmpty && _selectedIndices.length == lines.length;

    return PopScope(
      canPop: !_selecting,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && _selecting) {
          _exitSelection();
        }
      },
      child: ColoredBox(
        color: widget.embedded ? Colors.transparent : context.zero.canvas,
        child: Stack(
          children: [
            Column(
              children: [
                if (widget.data.degraded)
                  Padding(
                    padding: const EdgeInsets.fromLTRB(20, 8, 20, 4),
                    child: Container(
                      width: double.infinity,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 8,
                      ),
                      decoration: BoxDecoration(
                        color: context.zero.warning.withValues(alpha: 0.12),
                        borderRadius: BorderRadius.circular(12),
                      ),
                      child: Text(
                        '所选歌词暂不可用，已自动查找其他歌词；原来的选择已保留。',
                        style: TextStyle(
                          color: context.zero.warning,
                          fontSize: 12,
                        ),
                      ),
                    ),
                  ),
                Expanded(
                  child: lines.isEmpty
                      ? Center(
                          child: Padding(
                            padding: const EdgeInsets.all(24),
                            child: Column(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Text(
                                  _lyricsDisabled
                                      ? '已关闭此歌曲歌词'
                                      : '暂无同步歌词，可尝试更换来源。',
                                  style: TextStyle(
                                    color: context.zero.muted,
                                    fontSize: 15,
                                  ),
                                ),
                                const SizedBox(height: 16),
                                if (_lyricsDisabled)
                                  Wrap(
                                    spacing: 12,
                                    runSpacing: 8,
                                    alignment: WrapAlignment.center,
                                    children: [
                                      MergeSemantics(
                                        child: Semantics(
                                          identifier:
                                              SemanticsIds.lyricsRestoreAuto,
                                          child: FilledButton.tonal(
                                            onPressed: _restoreAutoLyrics,
                                            child: const Text('恢复自动查找'),
                                          ),
                                        ),
                                      ),
                                      MergeSemantics(
                                        child: Semantics(
                                          identifier: SemanticsIds.lyricsBind,
                                          child: OutlinedButton(
                                            onPressed: _openBindingPage,
                                            child: const Text('切换歌词来源'),
                                          ),
                                        ),
                                      ),
                                    ],
                                  )
                                else
                                  MergeSemantics(
                                    child: Semantics(
                                      identifier: SemanticsIds.lyricsBind,
                                      child: FilledButton.tonal(
                                        onPressed: _openBindingPage,
                                        child: const Text('更换歌词来源'),
                                      ),
                                    ),
                                  ),
                              ],
                            ),
                          ),
                        )
                      : LayoutBuilder(
                          builder: (context, constraints) {
                            final topPad = (constraints.maxHeight * 0.18).clamp(
                              32.0,
                              120.0,
                            );
                            final bottomPad = (constraints.maxHeight * 0.35)
                                .clamp(120.0, 240.0);
                            return ShaderMask(
                              shaderCallback: (bounds) => const LinearGradient(
                                begin: Alignment.topCenter,
                                end: Alignment.bottomCenter,
                                stops: [0.0, 0.08, 0.88, 1.0],
                                colors: [
                                  Colors.transparent,
                                  Colors.black,
                                  Colors.black,
                                  Colors.transparent,
                                ],
                              ).createShader(bounds),
                              blendMode: BlendMode.dstIn,
                              child: NotificationListener<ScrollNotification>(
                                onNotification: _onScrollNotification,
                                child: SingleChildScrollView(
                                  controller: _scroll,
                                  padding: EdgeInsets.fromLTRB(
                                    0,
                                    topPad,
                                    0,
                                    bottomPad,
                                  ),
                                  child: Column(
                                    crossAxisAlignment:
                                        CrossAxisAlignment.stretch,
                                    children: [
                                      for (
                                        var index = 0;
                                        index < lines.length;
                                        index++
                                      )
                                        _buildLine(
                                          context,
                                          scheme,
                                          index,
                                          lines[index],
                                        ),
                                    ],
                                  ),
                                ),
                              ),
                            );
                          },
                        ),
                ),
              ],
            ),
            if (!_selecting && lines.isNotEmpty)
              Positioned(
                left: 20,
                right: 20,
                bottom: 16,
                child: SafeArea(
                  top: false,
                  child: Row(
                    children: [
                      if (!_following)
                        _LyricPillButton(
                          onPressed: _returnToCurrent,
                          child: const Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(AppIcons.restart, size: 15),
                              SizedBox(width: 6),
                              Text('回到当前行'),
                            ],
                          ),
                        ),
                      const Spacer(),
                      if (hasTranslation) ...[
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.lyricsTranslate,
                            toggled: widget.showTranslation,
                            child: Tooltip(
                              message: widget.showTranslation ? '隐藏译文' : '显示译文',
                              child: _LyricPillButton(
                                active: widget.showTranslation,
                                onPressed: widget.onToggleTranslation,
                                child: const Text(
                                  '译',
                                  style: TextStyle(
                                    fontSize: 14,
                                    fontWeight: FontWeight.w700,
                                  ),
                                ),
                              ),
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                      ],
                      MergeSemantics(
                        child: Semantics(
                          identifier: SemanticsIds.lyricsTune,
                          child: Tooltip(
                            message: '歌词校时与来源',
                            child: _LyricPillButton(
                              onPressed: _openTuneSheet,
                              child: const Icon(AppIcons.tune, size: 17),
                            ),
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            if (!_selecting && lines.isEmpty)
              Positioned(
                right: 20,
                bottom: 16,
                child: SafeArea(
                  top: false,
                  child: MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.lyricsTune,
                      child: Tooltip(
                        message: '歌词校时与来源',
                        child: _LyricPillButton(
                          onPressed: _openTuneSheet,
                          child: const Icon(AppIcons.tune, size: 17),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            if (_selecting)
              Positioned(
                left: 16,
                right: 16,
                bottom: 12,
                child: SafeArea(
                  top: false,
                  child: Material(
                    color: scheme.surfaceContainerHigh,
                    elevation: 3,
                    borderRadius: BorderRadius.circular(20),
                    child: Padding(
                      padding: const EdgeInsets.fromLTRB(14, 10, 12, 10),
                      child: Row(
                        children: [
                          Expanded(
                            child: Wrap(
                              spacing: 4,
                              crossAxisAlignment: WrapCrossAlignment.center,
                              children: [
                                Text(
                                  '已选 ${_selectedIndices.length} 句',
                                  style: TextStyle(
                                    color: context.zero.text,
                                    fontWeight: FontWeight.w600,
                                    fontSize: 13,
                                  ),
                                ),
                                TextButton(
                                  style: TextButton.styleFrom(
                                    visualDensity: VisualDensity.compact,
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 8,
                                    ),
                                  ),
                                  onPressed: () => setState(() {
                                    if (allSelected) {
                                      _selectedIndices.clear();
                                    } else {
                                      _selectedIndices
                                        ..clear()
                                        ..addAll(
                                          List<int>.generate(
                                            lines.length,
                                            (i) => i,
                                          ),
                                        );
                                    }
                                  }),
                                  child: Text(allSelected ? '全不选' : '全选'),
                                ),
                                TextButton(
                                  style: TextButton.styleFrom(
                                    visualDensity: VisualDensity.compact,
                                    padding: const EdgeInsets.symmetric(
                                      horizontal: 8,
                                    ),
                                  ),
                                  onPressed: _exitSelection,
                                  child: const Text('取消'),
                                ),
                              ],
                            ),
                          ),
                          const SizedBox(width: 8),
                          MergeSemantics(
                            child: Semantics(
                              identifier: SemanticsIds.lyricsCopy,
                              child: FilledButton.icon(
                                style: FilledButton.styleFrom(
                                  minimumSize: const Size(0, 42),
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: 16,
                                  ),
                                ),
                                onPressed: _selectedIndices.isEmpty
                                    ? null
                                    : _copySelectedLyrics,
                                icon: const Icon(AppIcons.copy, size: 16),
                                label: const Text('复制歌词'),
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  Widget _buildLine(
    BuildContext context,
    ColorScheme scheme,
    int index,
    LyricLine line,
  ) {
    final isCurrent = index == _currentLine;
    final isSelected = _selecting && _selectedIndices.contains(index);
    final baseColor = isCurrent
        ? scheme.primary
        : scheme.onSurface.withValues(alpha: _selecting ? 0.72 : 0.44);
    final translationColor = isCurrent
        ? scheme.onSurface.withValues(alpha: 0.78)
        : scheme.onSurface.withValues(alpha: _selecting ? 0.56 : 0.36);

    return MergeSemantics(
      key: _lineKeys[index],
      child: Semantics(
        identifier: SemanticsIds.lyricsLine(index),
        selected: _selecting ? isSelected : isCurrent,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 2),
          child: Material(
            color: isSelected
                ? scheme.primaryContainer.withValues(alpha: 0.75)
                : Colors.transparent,
            borderRadius: BorderRadius.circular(14),
            child: InkWell(
              borderRadius: BorderRadius.circular(14),
              onTap: () {
                if (_selecting) {
                  _toggleLineSelection(index);
                  return;
                }
                if (!widget.active) return;
                final targetMs = (line.startMs + _localOffsetMs).clamp(
                  0,
                  widget.durationMs > 0 ? widget.durationMs : 1 << 30,
                );
                _autoReturnTimer?.cancel();
                setState(() {
                  _following = true;
                  _currentLine = index;
                  _tappedLine = index;
                  _tappedTargetMs = targetMs;
                });
                _syncClockAnchor(targetMs);
                _syncTicker();
                unawaited(
                  ref
                      .read(transportProvider)
                      .seek(targetMs)
                      .catchError((Object _) {}),
                );
                WidgetsBinding.instance.addPostFrameCallback(
                  (_) => _reveal(index),
                );
              },
              onLongPress: () => _enterSelection(index),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 14,
                  vertical: 10,
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (_selecting) ...[
                      Padding(
                        padding: const EdgeInsets.only(top: 3, right: 10),
                        child: Icon(
                          isSelected
                              ? Icons.check_circle_rounded
                              : Icons.radio_button_unchecked_rounded,
                          size: 20,
                          color: isSelected
                              ? scheme.primary
                              : scheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          _buildLineText(
                            context,
                            scheme,
                            index,
                            line,
                            isCurrent,
                            baseColor,
                          ),
                          if (widget.showTranslation &&
                              line.translation.trim().isNotEmpty) ...[
                            const SizedBox(height: 4),
                            Text(
                              line.translation,
                              style: TextStyle(
                                fontSize: isCurrent ? 15 : 14,
                                height: 1.4,
                                color: translationColor,
                              ),
                            ),
                          ],
                        ],
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }

  double _wordProgress(LyricWord word, double posMs) {
    final start = word.startMs + _localOffsetMs;
    if (word.durationMs <= 0) {
      return posMs >= start ? 1.0 : 0.0;
    }
    return ((posMs - start) / word.durationMs).clamp(0.0, 1.0);
  }

  int _lineDurationMs(int index) {
    final lines = widget.data.lines;
    final line = lines[index];
    final int rawDuration;
    if (line.endMs > line.startMs) {
      rawDuration = line.endMs - line.startMs;
    } else if (index + 1 < lines.length &&
        lines[index + 1].startMs > line.startMs) {
      rawDuration = lines[index + 1].startMs - line.startMs;
    } else {
      rawDuration = 4000;
    }
    return rawDuration.clamp(500, 15000);
  }

  Widget _buildLineText(
    BuildContext context,
    ColorScheme scheme,
    int index,
    LyricLine line,
    bool isCurrent,
    Color baseColor,
  ) {
    final activeColor = scheme.primary;
    final dimColor = scheme.onSurface.withValues(alpha: 0.42);
    final textStyle = TextStyle(
      fontSize: isCurrent ? 22 : 17,
      height: 1.4,
      fontWeight: isCurrent ? FontWeight.w700 : FontWeight.w500,
      color: baseColor,
    );

    Widget content;
    if (isCurrent && !_selecting) {
      // 1. Word-level YRC sweep (enabled unless plain mode is chosen).
      if (line.words.isNotEmpty &&
          _fallbackStyle != LyricFallbackStyle.plain) {
        content = ValueListenableBuilder<double>(
          valueListenable: _livePosMs,
          builder: (context, posMs, _) {
            return Text.rich(
              TextSpan(
                children: [
                  for (final word in line.words)
                    TextSpan(
                      text: word.text,
                      style: TextStyle(
                        color: Color.lerp(
                          dimColor,
                          activeColor,
                          Curves.easeOut.transform(_wordProgress(word, posMs)),
                        ),
                      ),
                    ),
                ],
              ),
              key: Key('lyric-yrc-line-$index'),
            );
          },
        );
      } else if (line.words.isEmpty &&
          _fallbackStyle == LyricFallbackStyle.smoothFade) {
        // 2. Default plain-LRC fallback: smooth whole-line deepening into the
        // theme accent color proportional to line progress.
        final lineStart = line.startMs + _localOffsetMs;
        final lineDuration = _lineDurationMs(index);
        final startColor = Color.lerp(
          scheme.onSurface.withValues(alpha: 0.52),
          activeColor,
          0.25,
        )!;
        content = ValueListenableBuilder<double>(
          valueListenable: _livePosMs,
          builder: (context, posMs, _) {
            final t = ((posMs - lineStart) / lineDuration).clamp(0.0, 1.0);
            final color = Color.lerp(
              startColor,
              activeColor,
              Curves.easeOut.transform(t),
            );
            return Text(
              line.text,
              key: Key('lyric-fade-line-$index'),
              style: TextStyle(color: color),
            );
          },
        );
      } else if (line.words.isEmpty &&
          _fallbackStyle == LyricFallbackStyle.lineSweep) {
        // 3. Optional plain-LRC fallback: per-character left-to-right sweep
        // that naturally tracks exact text width and wrapped multi-line flow.
        final lineStart = line.startMs + _localOffsetMs;
        final lineDuration = _lineDurationMs(index);
        final chars = line.text.characters.toList(growable: false);
        content = chars.isEmpty
            ? Text(line.text)
            : ValueListenableBuilder<double>(
                valueListenable: _livePosMs,
                builder: (context, posMs, _) {
                  final t = ((posMs - lineStart) / lineDuration).clamp(
                    0.0,
                    1.0,
                  );
                  const feather = 2.2;
                  final total = chars.length.toDouble();
                  final head = t * (total + feather);
                  return Text.rich(
                    TextSpan(
                      children: [
                        for (var i = 0; i < chars.length; i++)
                          TextSpan(
                            text: chars[i],
                            style: TextStyle(
                              color: Color.lerp(
                                dimColor,
                                activeColor,
                                ((head - i) / feather).clamp(0.0, 1.0),
                              ),
                            ),
                          ),
                      ],
                    ),
                    key: Key('lyric-sweep-line-$index'),
                  );
                },
              );
      } else {
        content = Text(line.text);
      }
    } else {
      content = Text(line.text);
    }

    // Keep AnimatedDefaultTextStyle permanently at the outer level so fontSize
    // and fontWeight always animate smoothly when switching active lines.
    return AnimatedDefaultTextStyle(
      duration: Duration(
        milliseconds: _fallbackStyle == LyricFallbackStyle.plain ? 140 : 260,
      ),
      curve: _fallbackStyle == LyricFallbackStyle.plain
          ? Curves.linear
          : Curves.easeOutCubic,
      style: textStyle,
      child: content,
    );
  }
}

class _LyricPillButton extends StatelessWidget {
  const _LyricPillButton({
    required this.child,
    this.onPressed,
    this.active = false,
  });

  final Widget child;
  final VoidCallback? onPressed;
  final bool active;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final enabled = onPressed != null;
    final bg = active
        ? scheme.primaryContainer
        : scheme.surfaceContainerHigh.withValues(alpha: enabled ? 0.9 : 0.55);
    final fg = active
        ? scheme.onPrimaryContainer
        : scheme.onSurface.withValues(alpha: enabled ? 0.88 : 0.36);
    return Material(
      color: bg,
      shape: const StadiumBorder(),
      clipBehavior: ui.Clip.antiAlias,
      child: InkWell(
        onTap: onPressed,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 40, minHeight: 38),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
            child: DefaultTextStyle.merge(
              style: TextStyle(
                color: fg,
                fontSize: 13,
                fontWeight: FontWeight.w600,
              ),
              child: IconTheme.merge(
                data: IconThemeData(color: fg),
                child: Center(widthFactor: 1, child: child),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class LyricBindingBody extends ConsumerStatefulWidget {
  const LyricBindingBody({required this.song, super.key});

  final Song song;

  @override
  ConsumerState<LyricBindingBody> createState() => _LyricBindingBodyState();
}

class _LyricBindingBodyState extends ConsumerState<LyricBindingBody> {
  late final TextEditingController input = TextEditingController(
    text: songDisplayTitle(widget.song),
  );
  late String query = songDisplayTitle(widget.song);
  String filter = '';

  @override
  void dispose() {
    input.dispose();
    super.dispose();
  }

  Future<void> _bind(LyricCandidate candidate) async {
    await perform(context, () async {
      final api = ref.read(coreApiProvider);
      final preview = await api.previewLyrics(widget.song, candidate);
      if (!mounted) return;
      if (await confirmAction(
        context,
        '使用「${preview.label}」',
        '${preview.count} 行\n${preview.lines.take(5).map((l) => l.text).join('\n')}',
      )) {
        await api.bindLyrics(widget.song, candidate);
        if (mounted) Navigator.pop(context);
      }
    });
  }

  Future<void> _importLrc() async {
    await perform(context, () async {
      final file = await openFile(
        acceptedTypeGroups: [
          const XTypeGroup(label: 'LRC 歌词', extensions: ['lrc']),
        ],
      );
      if (file == null) return;
      var bindingPath = file.path;
      if (Platform.isAndroid) {
        final dir = Directory(
          '${(await getApplicationSupportDirectory()).path}/lyrics-imports',
        );
        await dir.create(recursive: true);
        bindingPath = '${dir.path}/${DateTime.now().microsecondsSinceEpoch}.lrc';
        await file.saveTo(bindingPath);
      }
      await _bind(
        LyricCandidate(
          kind: BindingKind.valueLocalFile,
          source: SourceID.valueLocal,
          externalId: '',
          page: 1,
          cid: BigInt.zero,
          lrclibId: BigInt.zero,
          path: bindingPath,
          songId: '',
          title: file.name,
          artist: '',
          durationMs: 0,
          hasSynced: false,
          known: false,
          mark: '本地',
        ),
      );
    });
  }

  Future<void> _useLocalSongLyrics() async {
    await perform(context, () async {
      final songs = (await ref.read(coreApiProvider).localSearch(''))
          .where((song) => song.source.value == 'local')
          .toList();
      if (!mounted) return;
      final selected = await showModalBottomSheet<Song>(
        context: context,
        useRootNavigator: false,
        showDragHandle: true,
        builder: (sheetContext) => SafeArea(
          top: false,
          child: songs.isEmpty
              ? const Padding(
                  padding: EdgeInsets.all(24),
                  child: Text('曲库中还没有本机音频文件。'),
                )
              : ListView(
                  shrinkWrap: true,
                  children: [
                    for (final song in songs)
                      ListTile(
                        title: Text(songDisplayTitle(song)),
                        subtitle: song.artist.isEmpty
                            ? null
                            : Text(song.artist),
                        onTap: () => Navigator.pop(sheetContext, song),
                      ),
                  ],
                ),
        ),
      );
      if (selected != null) {
        await _bind(
          LyricCandidate(
            kind: BindingKind.valueLocalSong,
            source: SourceID.valueLocal,
            externalId: '',
            page: 1,
            cid: BigInt.zero,
            lrclibId: BigInt.zero,
            path: '',
            songId: selected.id,
            title: selected.title,
            artist: selected.artist,
            durationMs: selected.durationMs,
            hasSynced: false,
            known: false,
            mark: '本机曲目',
          ),
        );
      }
    });
  }

  Future<void> _bindByLinkOrId() async {
    await perform(context, () async {
      final value = await askText(
        context,
        '指定歌词来源',
        hint: '歌曲链接或 LRCLIB:数字 ID',
      );
      if (value == null || value.isEmpty) return;
      LyricCandidate candidate;
      if (value.toLowerCase().startsWith('lrclib:')) {
        final id = BigInt.tryParse(value.split(':').last);
        if (id == null || id <= BigInt.zero) {
          throw const FormatException('LRCLIB ID 无效');
        }
        candidate = LyricCandidate(
          kind: BindingKind.valueLrclib,
          source: SourceID(''),
          externalId: '',
          page: 1,
          cid: BigInt.zero,
          lrclibId: id,
          path: '',
          songId: '',
          title: value,
          artist: '',
          durationMs: 0,
          hasSynced: false,
          known: false,
          mark: 'LRCLIB',
        );
      } else {
        final link = await ref.read(coreApiProvider).openLink(value);
        final song = link.song;
        if (song == null || link.kind != 'track') {
          throw const FormatException('请输入歌曲或分 P 链接');
        }
        candidate = LyricCandidate(
          kind: BindingKind.valueSource,
          source: song.source,
          externalId: song.remoteId,
          page: song.page,
          cid: song.cid,
          lrclibId: BigInt.zero,
          path: '',
          songId: '',
          title: song.title,
          artist: song.artist,
          durationMs: song.durationMs,
          hasSynced: false,
          known: false,
          mark: '平台',
        );
      }
      await _bind(candidate);
    });
  }

  Future<void> _disableLyrics() async {
    await perform(context, () async {
      await ref
          .read(coreApiProvider)
          .bindLyrics(widget.song, _noneLyricCandidate());
      if (mounted) Navigator.pop(context);
    });
  }

  Future<void> _restoreAuto() async {
    await perform(context, () async {
      await ref.read(coreApiProvider).unbindLyrics(widget.song.id);
      if (mounted) Navigator.pop(context);
    });
  }

  Future<void> _showMoreSources() async {
    final action = await showModalBottomSheet<String>(
      context: context,
      useRootNavigator: false,
      showDragHandle: true,
      builder: (sheetContext) => SafeArea(
        top: false,
        child: ListView(
          shrinkWrap: true,
          children: [
            ListTile(
              leading: const Icon(AppIcons.folderOpen),
              title: const Text('导入歌词文件（LRC）'),
              subtitle: const Text('从设备选取本地 .lrc 歌词文件'),
              onTap: () => Navigator.pop(sheetContext, 'lrc'),
            ),
            ListTile(
              leading: const Icon(AppIcons.local),
              title: const Text('使用本机歌曲的歌词'),
              subtitle: const Text('复用曲库中本机音频关联的歌词'),
              onTap: () => Navigator.pop(sheetContext, 'local_song'),
            ),
            ListTile(
              leading: const Icon(AppIcons.link),
              title: const Text('输入歌曲链接或歌词 ID'),
              subtitle: const Text('粘贴歌曲链接或 LRCLIB:数字 ID'),
              onTap: () => Navigator.pop(sheetContext, 'link'),
            ),
            const Divider(height: 1),
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.lyricsDisable,
                child: ListTile(
                  leading: const Icon(AppIcons.lyricsOff),
                  title: const Text('关闭此曲歌词（设为无歌词）'),
                  subtitle: const Text('不再自动匹配或显示歌词，可随时恢复'),
                  onTap: () => Navigator.pop(sheetContext, 'none'),
                ),
              ),
            ),
            ListTile(
              leading: const Icon(AppIcons.restart),
              title: const Text('恢复自动查找歌词'),
              subtitle: const Text('取消手动绑定，按默认策略自动匹配'),
              onTap: () => Navigator.pop(sheetContext, 'auto'),
            ),
          ],
        ),
      ),
    );
    if (action == null || !mounted) return;
    switch (action) {
      case 'lrc':
        await _importLrc();
      case 'local_song':
        await _useLocalSongLyrics();
      case 'link':
        await _bindByLinkOrId();
      case 'none':
        await _disableLyrics();
      case 'auto':
        await _restoreAuto();
    }
  }

  @override
  Widget build(BuildContext context) => Column(
    children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 12, 8),
        child: Row(
          children: [
            Expanded(
              child: Semantics(
                identifier: SemanticsIds.lyricsSearch,
                container: true,
                child: TextField(
                  controller: input,
                  textInputAction: TextInputAction.search,
                  onChanged: (_) => setState(() {}),
                  onSubmitted: (v) => setState(() => query = v.trim()),
                  decoration: InputDecoration(
                    hintText: '搜索歌词',
                    prefixIcon: const Icon(AppIcons.search, size: 20),
                    suffixIcon: input.text.isEmpty
                        ? null
                        : IconButton(
                            tooltip: '清空',
                            onPressed: () {
                              input.clear();
                              setState(() {});
                            },
                            icon: const Icon(AppIcons.close, size: 18),
                          ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 4),
            IconButton(
              tooltip: '更多来源',
              onPressed: _showMoreSources,
              icon: const Icon(AppIcons.more),
            ),
          ],
        ),
      ),
      SizedBox(
        height: 44,
        child: ListView(
          scrollDirection: Axis.horizontal,
          padding: const EdgeInsets.symmetric(horizontal: 16),
          children: [
            for (final entry in const {
              '': '全部',
              'netease': '网易云',
              'lrclib': 'LRCLIB',
            }.entries)
              Padding(
                padding: const EdgeInsets.only(right: 8),
                child: ChoiceChip(
                  label: Text(entry.value),
                  selected: filter == entry.key,
                  onSelected: (_) => setState(() => filter = entry.key),
                ),
              ),
          ],
        ),
      ),
      const SizedBox(height: 4),
      Expanded(
        child: AsyncFeature<List<LyricCandidate>>(
          target: '$query:$filter',
          load: () => ref
              .read(coreApiProvider)
              .lyricCandidates(widget.song, query, filter: filter),
          builder: (context, data, reload) => data.isEmpty
              ? const Center(child: Text('未找到候选歌词，可尝试调整关键词或点击右上角更多来源'))
              : ListView.separated(
                  itemCount: data.length,
                  separatorBuilder: (_, _) =>
                      const Divider(height: 1, indent: 16, endIndent: 16),
                  itemBuilder: (context, index) {
                    final c = data[index];
                    final meta = <String>[
                      if (c.artist.trim().isNotEmpty) c.artist.trim(),
                      if (c.durationMs > 0) formatClock(c.durationMs),
                      if (c.mark.trim().isNotEmpty) c.mark.trim(),
                    ].join(' · ');
                    return ListTile(
                      title: Row(
                        children: [
                          if (c.hasSynced) ...[
                            Container(
                              padding: const EdgeInsets.symmetric(
                                horizontal: 6,
                                vertical: 1,
                              ),
                              decoration: BoxDecoration(
                                color: context.zero.accentSoft,
                                borderRadius: BorderRadius.circular(5),
                              ),
                              child: Text(
                                '同步',
                                style: TextStyle(
                                  fontSize: 11,
                                  fontWeight: FontWeight.w600,
                                  color: context.zero.accent,
                                ),
                              ),
                            ),
                            const SizedBox(width: 6),
                          ],
                          Expanded(
                            child: Text(
                              c.title,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                        ],
                      ),
                      subtitle: meta.isEmpty
                          ? null
                          : Text(
                              meta,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                      trailing: const Icon(AppIcons.chevronRight, size: 18),
                      onTap: () => _bind(c),
                    );
                  },
                ),
        ),
      ),
    ],
  );
}

Future<void> showClipEditorSheet(BuildContext context, Song song) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: false,
    isScrollControlled: true,
    showDragHandle: true,
    constraints: BoxConstraints(
      maxHeight: MediaQuery.sizeOf(context).height * 0.88,
    ),
    builder: (context) => ClipEditor(song: song, sheet: true),
  );
}

String _formatClockTenth(int ms) {
  final safe = ms < 0 ? 0 : ms;
  final tenths = (safe / 100).round();
  final totalSeconds = tenths ~/ 10;
  final tenth = tenths % 10;
  final minutes = totalSeconds ~/ 60;
  final seconds = totalSeconds % 60;
  return '$minutes:${seconds.toString().padLeft(2, '0')}.$tenth';
}

double? _parseTimeInput(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return null;
  if (!trimmed.contains(':')) {
    final val = double.tryParse(trimmed);
    return (val != null && val.isFinite) ? val : null;
  }
  final parts = trimmed.split(':');
  if (parts.length == 2) {
    final minutes = int.tryParse(parts[0].trim());
    final seconds = double.tryParse(parts[1].trim());
    if (minutes == null ||
        minutes < 0 ||
        seconds == null ||
        !seconds.isFinite ||
        seconds < 0) {
      return null;
    }
    return minutes * 60.0 + seconds;
  }
  if (parts.length == 3) {
    final hours = int.tryParse(parts[0].trim());
    final minutes = int.tryParse(parts[1].trim());
    final seconds = double.tryParse(parts[2].trim());
    if (hours == null ||
        hours < 0 ||
        minutes == null ||
        minutes < 0 ||
        seconds == null ||
        !seconds.isFinite ||
        seconds < 0) {
      return null;
    }
    return hours * 3600.0 + minutes * 60.0 + seconds;
  }
  return null;
}

class ClipEditor extends ConsumerStatefulWidget {
  const ClipEditor({required this.song, this.sheet = false, super.key});

  final Song song;
  final bool sheet;

  @override
  ConsumerState<ClipEditor> createState() => _ClipEditorState();
}

class _ClipEditorState extends ConsumerState<ClipEditor> {
  final TextEditingController start = TextEditingController();
  final TextEditingController end = TextEditingController();
  late final CoreApi api;
  String token = '';
  bool invalidated = false;
  StreamSubscription<PlayerView>? subscription;
  bool initialized = false;
  bool settled = false;
  bool busy = false;
  bool previewed = false;
  bool _previewApplied = false;
  ClipUiOverride? _overrideBeforePreview;
  String? _previewPlaybackId;
  late final DisplayedClipController _clips;

  @override
  void initState() {
    super.initState();
    api = ref.read(coreApiProvider);
    _clips = ref.read(displayedClipProvider.notifier);
    subscription = api.states.listen((view) {
      if (view.snapshot.current?.id != widget.song.id &&
          !invalidated &&
          mounted) {
        setState(() => invalidated = true);
      }
    });
  }

  @override
  void dispose() {
    subscription?.cancel();
    if (previewed && !settled && !invalidated) {
      unawaited(
        api
            .editClip(widget.song.id, 'cancel', token: token)
            .catchError((Object _) {}),
      );
    }
    start.dispose();
    end.dispose();
    super.dispose();
  }

  void _rollbackPreview() {
    if (!_previewApplied || settled) return;
    _previewApplied = false;
    _clips.rollbackPreview(
      songId: widget.song.id,
      playbackId: _previewPlaybackId,
      previous: _overrideBeforePreview,
    );
  }

  Future<void> _act(String action) async {
    if (busy || invalidated || token.isEmpty) return;
    final issue = _validationIssue(_durationSeconds(ref));
    if (issue != null && (action == 'save' || action == 'preview')) {
      return;
    }
    final playbackId = ref.read(playerProvider).playbackId;
    setState(() => busy = true);
    await perform(context, () async {
      if (action == 'clear') {
        ref.read(interruptionPolicyProvider).noteUserTransport();
        await api.editClip(widget.song.id, 'clear', token: token);
        if (!mounted) return;
        _clips.afterClipEdit(
          songId: widget.song.id,
          playbackId: playbackId,
          action: 'clear',
          startMs: 0,
          endMs: 0,
        );
        settled = true;
        if (mounted) Navigator.pop(context);
        if (mounted) setState(() => busy = false);
        return;
      }
      final a = _parseTimeInput(start.text);
      if (a == null || !a.isFinite) {
        throw const FormatException('请输入有效开始时间');
      }
      final endText = end.text.trim();
      final parsedEnd = endText.isEmpty ? null : _parseTimeInput(endText);
      if (endText.isNotEmpty && (parsedEnd == null || !parsedEnd.isFinite)) {
        throw const FormatException('请输入有效结束时间');
      }
      final startMs = (a * 1000).round();
      final endMs = endText.isEmpty ? 0 : (parsedEnd! * 1000).round();
      if (action == 'preview' && !previewed) {
        _overrideBeforePreview = ref.read(clipUiOverrideProvider);
        _previewPlaybackId = playbackId;
      }
      if (action == 'preview') previewed = true;
      ref.read(interruptionPolicyProvider).noteUserTransport();
      await api.editClip(
        widget.song.id,
        action,
        token: token,
        positionMs: startMs,
        clip: Clip(startMs: startMs, endMs: endMs),
      );
      if (!mounted) return;
      if (action == 'save' || action == 'preview') {
        final applied = _clips.afterClipEdit(
          songId: widget.song.id,
          playbackId: playbackId,
          action: action,
          startMs: startMs,
          endMs: endMs,
        );
        if (action == 'preview' && applied) _previewApplied = true;
      }
      if (action != 'preview') {
        settled = true;
        if (mounted) Navigator.pop(context);
      }
    });
    if (mounted) setState(() => busy = false);
  }

  double _durationSeconds(WidgetRef ref) {
    final view = ref.read(playerProvider).snapshot;
    final active = !invalidated && view.current?.id == widget.song.id;
    final ms = active && view.durationMs > 0
        ? view.durationMs
        : widget.song.durationMs;
    return ms / 1000.0;
  }

  String? _validationIssue(double duration) {
    final a = _parseTimeInput(start.text);
    if (a == null || !a.isFinite || a < 0) {
      return '请输入有效的开始时间（如 0:15.0 或 15）。';
    }
    final endText = end.text.trim();
    if (endText.isEmpty) return null;
    final b = _parseTimeInput(endText);
    if (b == null || !b.isFinite) {
      return '请输入有效的结束时间（如 1:30.0 或 90）。';
    }
    if (b <= a) {
      return '结束时间必须晚于开始时间。';
    }
    if (duration > 0 && b > duration) {
      return '结束时间不能超过歌曲总时长 ${_formatClockTenth((duration * 1000).round())}。';
    }
    return null;
  }

  void _setStartSeconds(double value, double duration) {
    final clamped = duration > 0
        ? value.clamp(0.0, duration)
        : (value < 0 ? 0.0 : value);
    setState(() {
      start.text = clamped.toStringAsFixed(1);
    });
  }

  void _setEndSeconds(double? value, double duration) {
    if (value == null) {
      setState(() => end.text = '');
      return;
    }
    final clamped = duration > 0
        ? value.clamp(0.0, duration)
        : (value < 0 ? 0.0 : value);
    setState(() {
      end.text = (duration > 0 && clamped >= duration - 0.05)
          ? ''
          : clamped.toStringAsFixed(1);
    });
  }

  Future<void> _editTimeDialog({
    required String title,
    required double? currentSeconds,
    required bool allowEmpty,
    required double duration,
    required ValueChanged<double?> onApply,
  }) async {
    final initial = currentSeconds == null
        ? ''
        : _formatClockTenth((currentSeconds * 1000).round());
    final value = await askText(
      context,
      title,
      initial: initial,
      hint: allowEmpty
          ? '支持 mm:ss、mm:ss.d 或秒数；留空为原曲结尾'
          : '支持 mm:ss、mm:ss.d 或纯秒数',
    );
    if (value == null || !mounted) return;
    if (value.isEmpty && allowEmpty) {
      onApply(null);
      return;
    }
    final parsed = _parseTimeInput(value);
    if (parsed == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(content: Text('时间格式无效，请输入如 1:23.5 或 83.5')),
      );
      return;
    }
    onApply(parsed);
  }

  @override
  Widget build(BuildContext context) {
    final currentId = ref.watch(
      playerProvider.select((view) => view.snapshot.current?.id),
    );
    final clock = ref.watch(playbackClockProvider);
    final active = !invalidated && currentId == widget.song.id;
    final durationMs = active && clock.durationMs > 0
        ? clock.durationMs
        : widget.song.durationMs;
    final duration = durationMs / 1000.0;
    final unknownDuration = durationMs <= 0;
    final currentPosSec = (active ? clock.positionMs : 0) / 1000.0;

    return PopScope(
      canPop: !busy,
      onPopInvokedWithResult: (didPop, _) {
        if (didPop) _rollbackPreview();
      },
      child: AsyncFeature<(String, Clip)>(
        load: () => api.beginClip(widget.song.id),
        builder: (context, result, reload) {
          final data = result.$2;
          if (!initialized) {
            token = result.$1;
            start.text = (data.startMs / 1000).toStringAsFixed(1);
            end.text = data.endMs == 0
                ? ''
                : (data.endMs / 1000).toStringAsFixed(1);
            initialized = true;
          }
          final issue = _validationIssue(duration);
          final max = duration > 0 ? duration : 600.0;
          final parsedStart = _parseTimeInput(start.text) ?? 0.0;
          final a = parsedStart.clamp(0.0, max);
          final parsedEnd = end.text.trim().isEmpty
              ? null
              : _parseTimeInput(end.text);
          final b = (parsedEnd ?? (duration > 0 ? duration : a + 1)).clamp(
            a,
            max,
          );
          final canEdit = !busy && active;
          final canSave = canEdit && issue == null;
          final hasClip =
              a > 0.05 || (parsedEnd != null && parsedEnd > 0);

          return Column(
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 4, 12, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            songDisplayTitle(widget.song),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: Theme.of(context).textTheme.titleMedium,
                          ),
                          const SizedBox(height: 2),
                          Text(
                            '${sourceShortLabel(widget.song.source)}'
                            '${unknownDuration ? ' · 暂未获取时长' : ' · 总时长 ${formatClock(durationMs)}'}',
                            style: TextStyle(
                              color: context.zero.muted,
                              fontSize: 12,
                            ),
                          ),
                        ],
                      ),
                    ),
                    TextButton(
                      onPressed: canEdit && hasClip ? () => _act('clear') : null,
                      child: const Text('清除片段'),
                    ),
                  ],
                ),
              ),
              if (busy) const LinearProgressIndicator(minHeight: 2),
              Expanded(
                child: ListView(
                  padding: const EdgeInsets.fromLTRB(20, 8, 20, 16),
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 14,
                        vertical: 10,
                      ),
                      decoration: BoxDecoration(
                        color: context.zero.surfaceMuted,
                        borderRadius: BorderRadius.circular(14),
                      ),
                      child: Row(
                        children: [
                          Icon(
                            AppIcons.waveform,
                            size: 16,
                            color: context.zero.accent,
                          ),
                          const SizedBox(width: 8),
                          Text(
                            active
                                ? '当前 ${_formatClockTenth(clock.positionMs)}'
                                : '当前未在播放此曲',
                            style: TextStyle(
                              fontWeight: FontWeight.w600,
                              color: context.zero.text,
                              fontSize: 14,
                            ),
                          ),
                          const Spacer(),
                          Text(
                            '仅影响播放，不改原文件',
                            style: TextStyle(
                              color: context.zero.muted,
                              fontSize: 12,
                            ),
                          ),
                        ],
                      ),
                    ),
                    if (!active) ...[
                      const SizedBox(height: 10),
                      Text(
                        '歌曲已切换，请返回后重新打开片段编辑。',
                        style: TextStyle(
                          color: context.zero.danger,
                          fontSize: 13,
                        ),
                      ),
                    ],
                    if (issue != null) ...[
                      const SizedBox(height: 10),
                      Text(
                        issue,
                        style: TextStyle(
                          color: context.zero.danger,
                          fontSize: 13,
                        ),
                      ),
                    ],
                    if (!unknownDuration) ...[
                      const SizedBox(height: 16),
                      RangeSlider(
                        min: 0,
                        max: duration,
                        values: RangeValues(a, b.clamp(0, duration)),
                        labels: RangeLabels(
                          _formatClockTenth((a * 1000).round()),
                          end.text.trim().isEmpty
                              ? '原曲结尾'
                              : _formatClockTenth((b * 1000).round()),
                        ),
                        onChanged: !canEdit
                            ? null
                            : (v) => setState(() {
                                start.text = v.start.toStringAsFixed(1);
                                end.text = v.end >= duration - 0.05
                                    ? ''
                                    : v.end.toStringAsFixed(1);
                              }),
                      ),
                    ],
                    const SizedBox(height: 12),
                    _ClipPointCard(
                      valueKey: const Key('clip-start'),
                      label: '开始时间',
                      displayText: _formatClockTenth((a * 1000).round()),
                      enabled: canEdit,
                      onTapTime: () => _editTimeDialog(
                        title: '输入开始时间',
                        currentSeconds: a,
                        allowEmpty: false,
                        duration: duration,
                        onApply: (v) {
                          if (v != null) _setStartSeconds(v, duration);
                        },
                      ),
                      onMinus: () => _setStartSeconds(a - 0.5, duration),
                      onPlus: () => _setStartSeconds(a + 0.5, duration),
                      onSetCurrent: () =>
                          _setStartSeconds(currentPosSec, duration),
                    ),
                    const SizedBox(height: 12),
                    _ClipPointCard(
                      valueKey: const Key('clip-end'),
                      label: '结束时间',
                      displayText: end.text.trim().isEmpty
                          ? '原曲结尾'
                          : _formatClockTenth((b * 1000).round()),
                      enabled: canEdit,
                      onTapTime: () => _editTimeDialog(
                        title: '输入结束时间',
                        currentSeconds: parsedEnd,
                        allowEmpty: true,
                        duration: duration,
                        onApply: (v) => _setEndSeconds(v, duration),
                      ),
                      onMinus: () => _setEndSeconds(
                        (parsedEnd ?? (duration > 0 ? duration : a + 1)) - 0.5,
                        duration,
                      ),
                      onPlus: () => _setEndSeconds(
                        (parsedEnd ?? (duration > 0 ? duration : a)) + 0.5,
                        duration,
                      ),
                      onSetCurrent: () =>
                          _setEndSeconds(currentPosSec, duration),
                      extraAction: end.text.trim().isEmpty
                          ? null
                          : TextButton(
                              style: TextButton.styleFrom(
                                visualDensity: VisualDensity.compact,
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 8,
                                ),
                              ),
                              onPressed: canEdit
                                  ? () => _setEndSeconds(null, duration)
                                  : null,
                              child: const Text('到结尾'),
                            ),
                    ),
                  ],
                ),
              ),
              SafeArea(
                top: false,
                child: Padding(
                  padding: const EdgeInsets.fromLTRB(20, 8, 20, 16),
                  child: Row(
                    children: [
                      Expanded(
                        child: OutlinedButton(
                          onPressed: canSave ? () => _act('preview') : null,
                          child: const Text('试听片段'),
                        ),
                      ),
                      const SizedBox(width: 12),
                      Expanded(
                        child: FilledButton(
                          onPressed: canSave ? () => _act('save') : null,
                          child: const Text('保存片段'),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ],
          );
        },
      ),
    );
  }
}

class _ClipPointCard extends StatelessWidget {
  const _ClipPointCard({
    required this.valueKey,
    required this.label,
    required this.displayText,
    required this.enabled,
    required this.onTapTime,
    required this.onMinus,
    required this.onPlus,
    required this.onSetCurrent,
    this.extraAction,
  });

  final Key valueKey;
  final String label;
  final String displayText;
  final bool enabled;
  final VoidCallback onTapTime;
  final VoidCallback onMinus;
  final VoidCallback onPlus;
  final VoidCallback onSetCurrent;
  final Widget? extraAction;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.fromLTRB(16, 12, 12, 12),
      decoration: BoxDecoration(
        color: context.zero.surfaceMuted,
        borderRadius: BorderRadius.circular(16),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Text(
                label,
                style: TextStyle(color: context.zero.muted, fontSize: 13),
              ),
              const SizedBox(width: 12),
              InkWell(
                key: valueKey,
                borderRadius: BorderRadius.circular(8),
                onTap: enabled ? onTapTime : null,
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 4,
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        displayText,
                        style: TextStyle(
                          fontSize: 20,
                          fontWeight: FontWeight.w700,
                          color: context.zero.text,
                          fontFeatures: const [FontFeature.tabularFigures()],
                        ),
                      ),
                      const SizedBox(width: 4),
                      Icon(
                        AppIcons.edit,
                        size: 14,
                        color: context.zero.muted,
                      ),
                    ],
                  ),
                ),
              ),
              const Spacer(),
              ?extraAction,
            ],
          ),
          const SizedBox(height: 10),
          Row(
            children: [
              OutlinedButton(
                style: OutlinedButton.styleFrom(
                  minimumSize: const Size(0, 38),
                  padding: const EdgeInsets.symmetric(horizontal: 12),
                ),
                onPressed: enabled ? onMinus : null,
                child: const Text('-0.5s'),
              ),
              const SizedBox(width: 8),
              OutlinedButton(
                style: OutlinedButton.styleFrom(
                  minimumSize: const Size(0, 38),
                  padding: const EdgeInsets.symmetric(horizontal: 12),
                ),
                onPressed: enabled ? onPlus : null,
                child: const Text('+0.5s'),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: FilledButton.tonal(
                  style: FilledButton.styleFrom(
                    minimumSize: const Size(0, 38),
                    padding: const EdgeInsets.symmetric(horizontal: 12),
                  ),
                  onPressed: enabled ? onSetCurrent : null,
                  child: const Text('设为当前'),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}
