import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/session.dart';
import 'playback.dart';

class LiveSeekBar extends ConsumerWidget {
  const LiveSeekBar({
    required this.onSeek,
    this.stacked = false,
    this.status,
    super.key,
  });

  final ValueChanged<int> onSeek;
  final bool stacked;
  final Widget? status;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(playbackClockProvider);
    return SeekBar(
      positionMs: clock.positionMs,
      durationMs: clock.durationMs,
      onSeek: onSeek,
      stacked: stacked,
      status: status,
    );
  }
}

class LiveClipSubtitle extends ConsumerWidget {
  const LiveClipSubtitle({
    required this.clipStartMs,
    required this.clipEndMs,
    this.style,
    super.key,
  });

  final int clipStartMs;
  final int clipEndMs;
  final TextStyle? style;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final positionSecond = ref.watch(
      playbackClockProvider.select((clock) => clock.positionMs ~/ 1000),
    );
    final text = playbackClipSubtitle(
      clipStartMs: clipStartMs,
      clipEndMs: clipEndMs,
      positionMs: positionSecond * 1000,
    );
    if (text == null) return const SizedBox.shrink();
    return Text(
      text,
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: style,
    );
  }
}

class SeekBar extends StatefulWidget {
  const SeekBar({
    required this.positionMs,
    required this.durationMs,
    required this.onSeek,
    this.stacked = false,
    this.status,
    super.key,
  });

  final int positionMs;
  final int durationMs;
  final ValueChanged<int> onSeek;

  /// Put the elapsed/total labels under a full-width track instead of beside
  /// it. Used by the now-playing page where the bar spans the column.
  final bool stacked;

  /// Optional centered status widget (e.g. buffering/notice label) displayed
  /// between the elapsed and total timestamps in [stacked] mode without
  /// changing vertical layout height.
  final Widget? status;

  @override
  State<SeekBar> createState() => _SeekBarState();
}

class _SeekBarState extends State<SeekBar> {
  static const _seekSettleTimeout = Duration(milliseconds: 600);
  static const _seekSettleToleranceMs = 1500;

  bool _dragging = false;
  double? _drag;
  double? _pendingSeek;
  Timer? _pendingTimer;

  @override
  void didUpdateWidget(covariant SeekBar oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.durationMs <= 0) {
      _dragging = false;
      _drag = null;
      _clearPendingSeek();
      return;
    }
    if (_dragging) {
      // 拖拽期间完全锁定本地滑块值，不被外部 playback.seeked / 位置事件抢走。
      return;
    }
    final pending = _pendingSeek;
    if (pending != null) {
      final trackChanged = widget.durationMs != oldWidget.durationMs;
      final settled =
          (widget.positionMs - pending).abs() <= _seekSettleToleranceMs;
      if (trackChanged || settled) {
        _clearPendingSeek();
      }
    }
  }

  @override
  void dispose() {
    _pendingTimer?.cancel();
    super.dispose();
  }

  void _clearPendingSeek() {
    _pendingTimer?.cancel();
    _pendingTimer = null;
    _pendingSeek = null;
  }

  void _commitSeek(double value) {
    final target = value.round();
    _pendingTimer?.cancel();
    setState(() {
      _dragging = false;
      _drag = null;
      _pendingSeek = target.toDouble();
    });
    _pendingTimer = Timer(_seekSettleTimeout, () {
      if (!mounted) return;
      setState(() => _pendingSeek = null);
    });
    widget.onSeek(target);
  }

  @override
  Widget build(BuildContext context) {
    final duration = widget.durationMs <= 0 ? 1 : widget.durationMs;
    final enabled = widget.durationMs > 0;
    final shown = (_drag ?? _pendingSeek ?? widget.positionMs.toDouble()).clamp(
      0,
      duration.toDouble(),
    );
    final labelStyle = TextStyle(
      color: context.zero.muted,
      fontSize: 12,
      fontFeatures: const [FontFeature.tabularFigures()],
    );
    final slider = MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerSeek,
        label: '播放进度',
        child: Slider(
          padding: widget.stacked
              ? const EdgeInsets.symmetric(horizontal: 2, vertical: 12)
              : null,
          value: shown.toDouble(),
          max: duration.toDouble(),
          label: formatClock(shown.round()),
          semanticFormatterCallback: (value) =>
              '${formatClock(value.round())} / ${formatClock(widget.durationMs)}',
          onChangeStart: enabled
              ? (value) {
                  _clearPendingSeek();
                  setState(() {
                    _dragging = true;
                    _drag = value;
                  });
                }
              : null,
          onChanged: enabled
              ? (value) {
                  if (_dragging) {
                    setState(() => _drag = value);
                    return;
                  }
                  // Accessibility actions (increase/decrease/setProgress) call
                  // onChanged directly without onChangeStart/onChangeEnd.
                  _commitSeek(value);
                }
              : null,
          onChangeEnd: enabled ? _commitSeek : null,
        ),
      ),
    );
    final elapsed = ExcludeSemantics(
      child: Text(formatClock(shown.round()), style: labelStyle),
    );
    final total = ExcludeSemantics(
      child: Text(formatClock(widget.durationMs), style: labelStyle),
    );
    if (widget.stacked) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          slider,
          Row(
            children: [
              elapsed,
              Expanded(
                child: widget.status == null
                    ? const SizedBox.shrink()
                    : Padding(
                        padding: const EdgeInsets.symmetric(horizontal: 10),
                        child: Center(child: widget.status),
                      ),
              ),
              total,
            ],
          ),
        ],
      );
    }
    return Row(
      children: [
        elapsed,
        Expanded(child: slider),
        total,
      ],
    );
  }
}
