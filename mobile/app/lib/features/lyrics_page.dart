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
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'navigation.dart';
import 'playback_clip.dart';
import 'session.dart';

part 'lyrics_line_renderer.dart';
part 'lyrics_controls.dart';
part 'lyrics_binding_body.dart';
part 'lyrics_clip_editor.dart';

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
    return (line.startMs +
            _localOffsetMs +
            _lyricLineDurationMs(widget.data.lines, index))
        .toDouble();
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

  void _toggleSelectAll() {
    final lines = widget.data.lines;
    final allSelected =
        lines.isNotEmpty && _selectedIndices.length == lines.length;
    setState(() {
      if (allSelected) {
        _selectedIndices.clear();
      } else {
        _selectedIndices
          ..clear()
          ..addAll(List<int>.generate(lines.length, (i) => i));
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

  void _onTapLine(int index, LyricLine line) {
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
      ref.read(transportProvider).seek(targetMs).catchError((Object _) {}),
    );
    WidgetsBinding.instance.addPostFrameCallback((_) => _reveal(index));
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
    showZeroToast(context, '已复制 ${sorted.length} 句歌词');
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
          showZeroToast(
            context,
            '歌词校时失败：${errorText(error)}',
            tone: ZeroToastTone.error,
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
          builder: (sheetContext, setSheetState) => _LyricsTuneSheet(
            source: widget.data.source,
            localOffsetMs: _localOffsetMs,
            lyricsDisabled: _lyricsDisabled,
            onSetOffset: (nextMs) => _setLocalOffset(nextMs, setSheetState),
            onAction: (action) {
              sheetAction = action;
              Navigator.pop(sheetContext);
            },
          ),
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
                if (widget.data.degraded) const _LyricsDegradedBanner(),
                Expanded(
                  child: lines.isEmpty
                      ? _LyricsEmptyState(
                          lyricsDisabled: _lyricsDisabled,
                          onRestoreAuto: _restoreAutoLyrics,
                          onOpenBinding: _openBindingPage,
                        )
                      : _LyricsScrollList(
                          controller: _scroll,
                          lines: lines,
                          lineKeys: _lineKeys,
                          localOffsetMs: _localOffsetMs,
                          livePosMs: _livePosMs,
                          fallbackStyle: _fallbackStyle,
                          currentLine: _currentLine,
                          selecting: _selecting,
                          selectedIndices: _selectedIndices,
                          showTranslation: widget.showTranslation,
                          onScrollNotification: _onScrollNotification,
                          onTapLine: _onTapLine,
                          onLongPressLine: _enterSelection,
                        ),
                ),
              ],
            ),
            if (!_selecting)
              _LyricsFloatingControls(
                hasLines: lines.isNotEmpty,
                following: _following,
                hasTranslation: hasTranslation,
                showTranslation: widget.showTranslation,
                onReturnToCurrent: _returnToCurrent,
                onToggleTranslation: widget.onToggleTranslation,
                onOpenTuneSheet: _openTuneSheet,
              ),
            if (_selecting)
              _LyricsSelectionBar(
                selectedCount: _selectedIndices.length,
                allSelected: allSelected,
                onToggleSelectAll: _toggleSelectAll,
                onCancel: _exitSelection,
                onCopy: _copySelectedLyrics,
              ),
          ],
        ),
      ),
    );
  }
}
