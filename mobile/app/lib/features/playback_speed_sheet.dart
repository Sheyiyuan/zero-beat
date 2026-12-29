import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import 'session.dart';

const double kMinPlaybackSpeed = 0.5;
const double kMaxPlaybackSpeed = 2.0;
const int kPlaybackSpeedDivisions = 30;
const List<double> kPlaybackSpeedPresets = <double>[
  0.5,
  0.75,
  1.0,
  1.25,
  1.5,
  1.75,
  2.0,
];

/// Formats a playback speed multiplier cleanly (e.g. `1.0` -> `1.0x`,
/// `1.25` -> `1.25x`, `1.5` -> `1.5x`).
String formatPlaybackSpeed(double speed) {
  final safe = speed.isFinite ? speed : 1.0;
  final fixed = safe.toStringAsFixed(2);
  if (fixed.endsWith('0')) {
    return '${fixed.substring(0, fixed.length - 1)}x';
  }
  return '${fixed}x';
}

bool isCustomPlaybackSpeed(double speed) => (speed - 1.0).abs() > 0.01;

double _normalizeSpeed(double value) {
  final clamped = value.clamp(kMinPlaybackSpeed, kMaxPlaybackSpeed);
  return (clamped * 100).round() / 100.0;
}

PlayerView _playerViewWithSpeed(PlayerView view, double speed) {
  return PlayerView(
    playbackId: view.playbackId,
    playWhenReady: view.playWhenReady,
    notice: view.notice,
    noticeLevel: view.noticeLevel,
    snapshot: view.snapshot,
    fmSource: view.fmSource,
    speed: speed,
  );
}

/// Compact pill button for the Now Playing header that displays the current
/// playback speed and opens [PlaybackSpeedSheet] without shifting layout width.
class PlaybackSpeedPill extends ConsumerWidget {
  const PlaybackSpeedPill({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final speed = ref.watch(playerProvider.select((view) => view.speed));
    final active = isCustomPlaybackSpeed(speed);
    final label = formatPlaybackSpeed(speed);
    final fg = active ? context.zero.accent : context.zero.muted;
    final bg = active ? context.zero.accentSoft : context.zero.surfaceMuted;
    final borderColor = active
        ? context.zero.accent.withValues(alpha: 0.35)
        : context.zero.line.withValues(alpha: 0.65);

    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerSpeed,
        button: true,
        label: '播放倍速 $label',
        child: Tooltip(
          message: '播放倍速',
          child: InkWell(
            key: const Key('now-playing-speed-pill'),
            borderRadius: BorderRadius.circular(10),
            onTap: () => showPlaybackSpeedSheet(context, ref),
            child: SizedBox(
              width: 52,
              height: 44,
              child: Center(
                child: DecoratedBox(
                  decoration: BoxDecoration(
                    color: bg,
                    borderRadius: BorderRadius.circular(8),
                    border: Border.all(color: borderColor, width: 1),
                  ),
                  child: SizedBox(
                    width: 48,
                    height: 26,
                    child: Center(
                      child: Text(
                        label,
                        maxLines: 1,
                        softWrap: false,
                        style: TextStyle(
                          fontSize: 11.5,
                          fontWeight: FontWeight.w600,
                          color: fg,
                          fontFeatures: const [FontFeature.tabularFigures()],
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

Future<void> showPlaybackSpeedSheet(BuildContext context, WidgetRef ref) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    isScrollControlled: true,
    backgroundColor: context.zero.surface,
    builder: (_) => const PlaybackSpeedSheet(),
  );
}

class PlaybackSpeedSheet extends ConsumerStatefulWidget {
  const PlaybackSpeedSheet({super.key});

  @override
  ConsumerState<PlaybackSpeedSheet> createState() => _PlaybackSpeedSheetState();
}

class _PlaybackSpeedSheetState extends ConsumerState<PlaybackSpeedSheet> {
  double? _draftSpeed;
  int _requestSeq = 0;

  Future<void> _commitSpeed(double rawSpeed) async {
    final target = _normalizeSpeed(rawSpeed);
    final seq = ++_requestSeq;
    setState(() => _draftSpeed = target);
    try {
      final applied = await ref.read(coreApiProvider).setPlaybackSpeed(target);
      if (!mounted || seq != _requestSeq) return;
      final normalized = _normalizeSpeed(applied);
      final current = ref.read(playerProvider);
      ref
          .read(playerProvider.notifier)
          .show(_playerViewWithSpeed(current, normalized));
      setState(() => _draftSpeed = null);
    } catch (error) {
      if (!mounted || seq != _requestSeq) return;
      setState(() => _draftSpeed = null);
      final messenger = ScaffoldMessenger.maybeOf(context);
      if (messenger != null) {
        messenger
          ..hideCurrentSnackBar()
          ..showSnackBar(
            SnackBar(content: Text('倍速设置失败：${errorText(error)}')),
          );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final currentSpeed = ref.watch(playerProvider.select((view) => view.speed));
    final displaySpeed = _normalizeSpeed(_draftSpeed ?? currentSpeed);
    final active = isCustomPlaybackSpeed(displaySpeed);

    return SafeArea(
      top: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(20, 0, 20, 20),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            SizedBox(
              height: 40,
              child: Row(
                children: [
                  Text(
                    '播放倍速',
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                  const Spacer(),
                  if (active)
                    TextButton(
                      key: const Key('speed-reset-button'),
                      style: TextButton.styleFrom(
                        visualDensity: VisualDensity.compact,
                      ),
                      onPressed: () => unawaited(_commitSpeed(1.0)),
                      child: const Text('重置 1.0x'),
                    ),
                ],
              ),
            ),
            const SizedBox(height: 8),
            Center(
              child: Text(
                formatPlaybackSpeed(displaySpeed),
                key: const Key('speed-readout'),
                style: TextStyle(
                  fontSize: 34,
                  fontWeight: FontWeight.w700,
                  color: active ? context.zero.accent : context.zero.text,
                  fontFeatures: const [FontFeature.tabularFigures()],
                ),
              ),
            ),
            const SizedBox(height: 8),
            Slider(
              key: const Key('speed-slider'),
              value: displaySpeed,
              min: kMinPlaybackSpeed,
              max: kMaxPlaybackSpeed,
              divisions: kPlaybackSpeedDivisions,
              label: formatPlaybackSpeed(displaySpeed),
              onChanged: (value) {
                setState(() => _draftSpeed = _normalizeSpeed(value));
              },
              onChangeEnd: (value) => unawaited(_commitSpeed(value)),
            ),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 12),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    '0.5x',
                    style: TextStyle(fontSize: 12, color: context.zero.muted),
                  ),
                  Text(
                    '1.0x',
                    style: TextStyle(fontSize: 12, color: context.zero.muted),
                  ),
                  Text(
                    '2.0x',
                    style: TextStyle(fontSize: 12, color: context.zero.muted),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 16),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              alignment: WrapAlignment.center,
              children: [
                for (final preset in kPlaybackSpeedPresets)
                  ChoiceChip(
                    key: ValueKey('speed-preset-${formatPlaybackSpeed(preset)}'),
                    label: Text(
                      formatPlaybackSpeed(preset),
                      style: const TextStyle(
                        fontFeatures: [FontFeature.tabularFigures()],
                      ),
                    ),
                    selected: (displaySpeed - preset).abs() < 0.01,
                    onSelected: (_) => unawaited(_commitSpeed(preset)),
                  ),
              ],
            ),
          ],
        ),
      ),
    );
  }
}
