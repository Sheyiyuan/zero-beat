import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../engine/playback_host.dart';
import '../features/content_pages.dart';
import '../features/library_actions.dart';
import '../features/lyrics_page.dart';
import '../features/navigation.dart';
import '../features/playback_clip.dart';
import '../features/session.dart';
import '../features/song_actions.dart';
import '../platform/system_volume.dart';
import 'cover_art.dart';
import 'playback.dart';
import 'progress_ring.dart';
import 'queue_panel.dart';
import 'seek_bar.dart';
import 'song_tile.dart';
import 'swipe_to_skip.dart';
import 'track_swipe_card.dart';

enum PlayerStage { cover, lyrics, queue }

class _CompactNotice extends ConsumerWidget {
  const _CompactNotice();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return _line(context, ref.watch(playerProvider));
  }

  Widget _line(BuildContext context, PlayerView view) {
    final buffering = view.snapshot.state == PlaybackStatus.valueBuffering;
    final notice = _inlineNotice(view);
    final text = buffering ? '缓冲中' : notice;
    if (text.isEmpty) return const SizedBox.shrink();
    return Text(
      text,
      key: buffering ? Key('buffering-label') : Key('player-notice'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: TextStyle(color: context.zero.warning, fontSize: 12),
    );
  }
}

class PlayPauseButton extends ConsumerWidget {
  const PlayPauseButton({
    this.size = 48,
    this.iconSize,
    this.filled = false,
    super.key,
  });

  /// Outer tap target. The compact bar uses a smaller control to match the
  /// lighter mini-player treatment; the detail page uses a larger filled disc.
  final double size;
  final double? iconSize;
  final bool filled;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final playing = isPlaying(ref.watch(playerProvider));
    final label = playing ? '暂停' : '播放';
    final icon = Icon(playing ? AppIcons.pause : AppIcons.play);
    final constraints = BoxConstraints.tightFor(width: size, height: size);
    final minSize = Size(size, size);
    void toggle() => ref.read(transportProvider).toggle();
    if (filled) {
      final scheme = Theme.of(context).colorScheme;
      return MergeSemantics(
        child: Semantics(
          identifier: SemanticsIds.playerPlayPause,
          child: IconButton.filled(
            key: const Key('play-pause'),
            tooltip: label,
            constraints: constraints,
            padding: EdgeInsets.zero,
            iconSize: iconSize ?? size * 0.4,
            style: IconButton.styleFrom(
              minimumSize: minSize,
              tapTargetSize: MaterialTapTargetSize.shrinkWrap,
              backgroundColor: scheme.primary,
              foregroundColor: scheme.onPrimary,
            ),
            onPressed: toggle,
            icon: Icon(
              playing ? AppIcons.pause : AppIcons.play,
              color: scheme.onPrimary,
            ),
          ),
        ),
      );
    }
    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerPlayPause,
        child: IconButton(
          key: const Key('play-pause'),
          tooltip: label,
          constraints: constraints,
          padding: EdgeInsets.zero,
          iconSize: iconSize ?? size * 0.55,
          style: IconButton.styleFrom(
            minimumSize: minSize,
            tapTargetSize: MaterialTapTargetSize.shrinkWrap,
          ),
          onPressed: toggle,
          icon: icon,
        ),
      ),
    );
  }
}

/// Play/pause control wrapped in a progress ring.
///
/// Used by the bottom [PlayerBar] to show position/duration at a glance. The
/// ring is painted behind the button inside the same square, so it does not
/// shift layout or squeeze the neighbouring restart/queue controls.
class ProgressRingPlayButton extends ConsumerWidget {
  const ProgressRingPlayButton({
    this.size = 44,
    this.strokeWidth = 2.2,
    this.iconSize,
    super.key,
  });

  final double size;
  final double strokeWidth;
  final double? iconSize;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final clock = ref.watch(playbackClockProvider);
    final duration = clock.durationMs;
    final progress = duration > 0 ? clock.positionMs / duration : null;
    return SizedBox.square(
      dimension: size,
      child: Stack(
        alignment: Alignment.center,
        children: [
          PlayProgressRing(
            key: const Key('play-progress-ring'),
            progress: progress,
            size: size,
            strokeWidth: strokeWidth,
          ),
          PlayPauseButton(size: size, iconSize: iconSize),
        ],
      ),
    );
  }
}

/// Restarts the current track from the beginning.
class RestartButton extends ConsumerWidget {
  const RestartButton({
    this.iconSize,
    this.color,
    this.constraints,
    this.padding,
    super.key,
  });

  final double? iconSize;
  final Color? color;
  final BoxConstraints? constraints;
  final EdgeInsetsGeometry? padding;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final style = constraints == null
        ? null
        : IconButton.styleFrom(
            minimumSize: Size(constraints!.minWidth, constraints!.minHeight),
            tapTargetSize: MaterialTapTargetSize.shrinkWrap,
          );
    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerRestart,
        child: IconButton(
          tooltip: '从头播放',
          iconSize: iconSize,
          constraints: constraints,
          padding: padding,
          style: style,
          onPressed: () => ref.read(transportProvider).seek(0),
          icon: Icon(AppIcons.restart, color: color),
        ),
      ),
    );
  }
}

/// Core playback text that still belongs on the player. Failures and the
/// host's own warnings (compensation, loudnorm, focus) use a toast instead.
String _inlineNotice(PlayerView view) {
  if (view.noticeLevel == 'error') return '';
  return view.notice;
}

/// Shows a playback failure or host warning once, off the player surfaces.
class PlaybackErrorToast extends ConsumerStatefulWidget {
  const PlaybackErrorToast({required this.child, super.key});

  final Widget child;

  @override
  ConsumerState<PlaybackErrorToast> createState() => _PlaybackErrorToastState();
}

class _PlaybackErrorToastState extends ConsumerState<PlaybackErrorToast> {
  PlaybackHost? _host;
  String _lastHostNotice = '';

  @override
  void dispose() {
    _host?.removeListener(_onHostNotice);
    super.dispose();
  }

  void _attach(PlaybackHost? host) {
    if (identical(_host, host)) return;
    _host?.removeListener(_onHostNotice);
    _host = host;
    _lastHostNotice = host?.playbackNotice ?? '';
    host?.addListener(_onHostNotice);
  }

  void _onHostNotice() {
    final notice = _host?.playbackNotice ?? '';
    if (notice.isEmpty) {
      _lastHostNotice = '';
      return;
    }
    if (notice == _lastHostNotice) return;
    _lastHostNotice = notice;
    _show(notice);
  }

  void _show(String text) {
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    messenger
      ..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(text)));
  }

  @override
  Widget build(BuildContext context) {
    ref.listen(playerProvider, (previous, next) {
      if (next.noticeLevel != 'error' || next.notice.isEmpty) return;
      if (previous?.notice == next.notice && previous?.noticeLevel == 'error') {
        return;
      }
      _show(next.notice);
    });
    _attach(ref.watch(playbackHostProvider));
    return widget.child;
  }
}

class PlayerNotices extends ConsumerWidget {
  const PlayerNotices({this.suppressNotice = '', super.key});

  /// Player notice text already dismissed on this surface. Playback failures
  /// are not shown here; they use a toast.
  final String suppressNotice;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final view = ref.watch(playerProvider);
    final buffering = view.snapshot.state == PlaybackStatus.valueBuffering;
    final raw = _inlineNotice(view);
    final notice = raw == suppressNotice ? '' : raw;
    if (!buffering && notice.isEmpty) {
      return const SizedBox.shrink();
    }
    final style = TextStyle(
      color: context.zero.warning,
      fontSize: 12,
      fontWeight: FontWeight.w500,
    );
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (buffering)
          Text(
            '缓冲中',
            key: const Key('buffering-label'),
            maxLines: 1,
            style: style,
          ),
        if (buffering && notice.isNotEmpty) Text(' · ', style: style),
        if (notice.isNotEmpty)
          Flexible(
            child: Text(
              notice,
              key: const Key('player-notice'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: style,
            ),
          ),
      ],
    );
  }
}

/// Volume row used by the full player.
///
/// Android routes the row to the real media stream (`STREAM_MUSIC`) through
/// [systemVolumeProvider]. Platforms without the channel (and widget tests
/// without a fake) fall back to core-backed volume.
class VolumeControl extends ConsumerWidget {
  const VolumeControl({
    this.expanded = false,
    this.onInteraction,
    super.key,
  });

  /// Stretch the slider to the available width instead of a fixed 112px.
  final bool expanded;

  /// Fired on mute toggles and slider edits so callers can reset auto-hide timers.
  final VoidCallback? onInteraction;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final system = ref.watch(systemVolumeProvider);
    if (system != null) {
      return _SystemVolumeControl(
        source: system,
        expanded: expanded,
        onInteraction: onInteraction,
      );
    }
    return _CoreVolumeControl(
      expanded: expanded,
      onInteraction: onInteraction,
    );
  }
}

Widget _volumeSlider({required bool expanded, required Widget slider}) =>
    expanded ? Expanded(child: slider) : SizedBox(width: 112, child: slider);

class _CoreVolumeControl extends ConsumerStatefulWidget {
  const _CoreVolumeControl({this.expanded = false, this.onInteraction});

  final bool expanded;
  final VoidCallback? onInteraction;

  @override
  ConsumerState<_CoreVolumeControl> createState() => _CoreVolumeControlState();
}

class _CoreVolumeControlState extends ConsumerState<_CoreVolumeControl> {
  bool _dragging = false;

  @override
  Widget build(BuildContext context) {
    final view = ref.watch(playerProvider);
    final snapshot = view.snapshot;
    final volume = snapshot.volume.clamp(0.0, 1.0).toDouble();
    final muted = snapshot.muted;
    final transport = ref.read(transportProvider);
    return Row(
      mainAxisSize: widget.expanded ? MainAxisSize.max : MainAxisSize.min,
      children: [
        MergeSemantics(
          child: Semantics(
            identifier: SemanticsIds.playerVolumeMute,
            child: IconButton(
              tooltip: muted ? '取消静音' : '静音',
              visualDensity: VisualDensity.compact,
              onPressed: () {
                widget.onInteraction?.call();
                perform(
                  context,
                  () => ref
                      .read(coreApiProvider)
                      .playbackSetting('mute', muted ? 0 : 1),
                );
              },
              icon: Icon(muted ? AppIcons.volumeOff : AppIcons.volume),
            ),
          ),
        ),
        _volumeSlider(
          expanded: widget.expanded,
          slider: MergeSemantics(
            child: Semantics(
              identifier: SemanticsIds.playerVolume,
              label: '媒体音量',
              child: Slider(
                key: const Key('volume-slider'),
                value: volume,
                semanticFormatterCallback: (value) => muted
                    ? '静音，${(value * 100).round()}%'
                    : '${(value * 100).round()}%',
                onChangeStart: (_) {
                  _dragging = true;
                  widget.onInteraction?.call();
                },
                onChanged: (value) {
                  widget.onInteraction?.call();
                  if (_dragging) {
                    ref
                        .read(playerProvider.notifier)
                        .show(playerViewWithVolume(view, value));
                    return;
                  }
                  // Accessibility actions call onChanged directly without
                  // onChangeStart/onChangeEnd; commit immediately.
                  unawaited(transport.setVolume(value));
                },
                onChangeEnd: (value) {
                  _dragging = false;
                  widget.onInteraction?.call();
                  unawaited(transport.setVolume(value));
                },
              ),
            ),
          ),
        ),
        ExcludeSemantics(
          child: SizedBox(
            width: 48,
            child: Text(
              muted ? '静音' : '${(volume * 100).round()}%',
              key: const Key('volume-label'),
              textAlign: TextAlign.right,
              style: TextStyle(
                color: muted ? context.zero.muted : context.zero.text,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

/// System media volume row. It deliberately never calls
/// `CoreApi.setVolume`/`playbackSetting('mute')`: Android applies the media
/// stream volume in the system mixer, and writing core volume here would both
/// double-attenuate playback and persist an unrelated preference.
class _SystemVolumeControl extends StatefulWidget {
  const _SystemVolumeControl({
    required this.source,
    this.expanded = false,
    this.onInteraction,
  });

  final SystemVolume source;
  final bool expanded;
  final VoidCallback? onInteraction;

  @override
  State<_SystemVolumeControl> createState() => _SystemVolumeControlState();
}

class _SystemVolumeControlState extends State<_SystemVolumeControl> {
  SystemVolumeState? _state;
  StreamSubscription<SystemVolumeState>? _subscription;
  int? _restoreVolume;
  int? _lastAudibleVolume;
  bool _unavailable = false;

  @override
  void initState() {
    super.initState();
    final initial = widget.source.current;
    if (initial != null) {
      _state = initial;
      if (initial.volume > 0) _lastAudibleVolume = initial.volume;
    }
    _subscription = widget.source.changes.listen(
      _apply,
      onError: (Object _) => _fallBack(),
    );
    _refresh();
  }

  @override
  void dispose() {
    _subscription?.cancel();
    _subscription = null;
    super.dispose();
  }

  void _fallBack() {
    if (!mounted || _unavailable) return;
    setState(() => _unavailable = true);
  }

  Future<void> _refresh() async {
    try {
      final state = await widget.source.read();
      if (mounted) _apply(state);
    } catch (_) {
      _fallBack();
    }
  }

  void _apply(SystemVolumeState state) {
    if (!mounted || _unavailable) return;
    if (state.volume > 0) _lastAudibleVolume = state.volume;
    setState(() => _state = state);
  }

  int _indexFor(double fraction, int max) {
    if (max <= 0) return 0;
    return (fraction.clamp(0.0, 1.0) * max).round().clamp(0, max);
  }

  Future<void> _write(int index) async {
    final current = _state;
    if (current == null) return;
    final target = current.max > 0
        ? index.clamp(0, current.max)
        : index.clamp(0, 100);
    // Move the thumb immediately; the event channel confirms the final value.
    setState(
      () => _state = SystemVolumeState(volume: target, max: current.max),
    );
    try {
      await widget.source.setVolume(target);
    } catch (_) {
      if (mounted) await _refresh();
    }
  }

  Future<void> _toggleMute() async {
    widget.onInteraction?.call();
    final state = _state;
    if (state == null) return;
    if (state.volume > 0) {
      _restoreVolume = state.volume;
      await _write(0);
      return;
    }
    final max = state.max;
    final target =
        _restoreVolume ??
        _lastAudibleVolume ??
        (max <= 0 ? 0 : (max / 2).ceil().clamp(1, max));
    await _write(target);
  }

  @override
  Widget build(BuildContext context) {
    if (_unavailable) {
      return _CoreVolumeControl(
        expanded: widget.expanded,
        onInteraction: widget.onInteraction,
      );
    }
    final state = _state;
    final muted = state != null && state.volume == 0;
    final percent = state == null ? '--%' : '${state.percent}%';
    return Row(
      mainAxisSize: widget.expanded ? MainAxisSize.max : MainAxisSize.min,
      children: [
        MergeSemantics(
          child: Semantics(
            identifier: SemanticsIds.playerVolumeMute,
            child: IconButton(
              key: const Key('volume-mute'),
              tooltip: muted ? '取消静音' : '静音',
              visualDensity: VisualDensity.compact,
              onPressed: state == null ? null : _toggleMute,
              icon: Icon(muted ? AppIcons.volumeOff : AppIcons.volume),
            ),
          ),
        ),
        _volumeSlider(
          expanded: widget.expanded,
          slider: MergeSemantics(
            child: Semantics(
              identifier: SemanticsIds.playerVolume,
              label: '媒体音量',
              child: Slider(
                key: const Key('volume-slider'),
                value: state?.fraction ?? 0,
                semanticFormatterCallback: (value) {
                  if (state == null) return '--%';
                  final level = _indexFor(value, state.max);
                  if (state.max > 0) {
                    final pct = ((level / state.max) * 100).round();
                    return '$pct% ($level/${state.max})';
                  }
                  return '${(value * 100).round()}%';
                },
                onChangeStart: state == null
                    ? null
                    : (_) => widget.onInteraction?.call(),
                onChanged: state == null
                    ? null
                    : (value) {
                        widget.onInteraction?.call();
                        final index = _indexFor(value, state.max);
                        setState(
                          () => _state = SystemVolumeState(
                            volume: index,
                            max: state.max,
                          ),
                        );
                        // The system slider follows the finger, not just the
                        // release. `_write` keeps the last value if a call fails.
                        unawaited(_write(index));
                      },
                onChangeEnd: state == null
                    ? null
                    : (value) {
                        widget.onInteraction?.call();
                        _write(_indexFor(value, state.max));
                      },
              ),
            ),
          ),
        ),
        ExcludeSemantics(
          child: SizedBox(
            width: 48,
            child: Text(
              muted ? '静音' : percent,
              key: const Key('volume-label'),
              textAlign: TextAlign.right,
              style: TextStyle(
                color: muted ? context.zero.muted : context.zero.text,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class PlayerBar extends ConsumerStatefulWidget {
  const PlayerBar({this.onOpen, this.onQueue, super.key});

  /// Total vertical footprint of the floating mini-player card including its
  /// outer top/bottom margins (64 card + 8 top + 10 bottom).
  static const double floatingHeight = 82;

  final VoidCallback? onOpen;
  final VoidCallback? onQueue;

  @override
  ConsumerState<PlayerBar> createState() => _PlayerBarState();
}

class _PlayerBarState extends ConsumerState<PlayerBar> {
  double _verticalDragDy = 0;

  void _onVerticalDragStart(DragStartDetails details) {
    _verticalDragDy = 0;
  }

  void _onVerticalDragUpdate(DragUpdateDetails details) {
    _verticalDragDy += details.delta.dy;
  }

  void _onVerticalDragEnd(DragEndDetails details) {
    final dy = _verticalDragDy;
    _verticalDragDy = 0;
    final velocity = details.primaryVelocity ?? 0;
    if (widget.onOpen != null && (dy <= -36 || velocity <= -300)) {
      widget.onOpen!();
    }
  }

  void _onVerticalDragCancel() {
    _verticalDragDy = 0;
  }

  @override
  Widget build(BuildContext context) {
    final view = ref.watch(playerProvider);
    final snapshot = view.snapshot;
    final hasTrack = snapshot.current != null || snapshot.queue.isNotEmpty;
    if (!hasTrack) {
      return const SizedBox.shrink();
    }
    final clip = ref.watch(displayedClipProvider);
    final transport = ref.read(transportProvider);
    final buffering = snapshot.state == PlaybackStatus.valueBuffering;
    final notice = _inlineNotice(view);
    final openStatus = buffering
        ? '缓冲中'
        : notice.isNotEmpty
        ? notice
        : clip != null
        ? formatClipRangeLabel(clip.startMs, clip.endMs)
        : null;
    String openLabel(Song? track) {
      if (track == null ||
          (track.customTitle.trim().isEmpty && track.title.isEmpty)) {
        return '未在播放';
      }
      final display = songDisplayTitle(track);
      if (track.artist.isEmpty) return display;
      return '$display，${track.artist}';
    }

    Widget titleFor(Song? track) {
      final trackTitle =
          track != null &&
              (track.customTitle.trim().isNotEmpty || track.title.isNotEmpty)
          ? songDisplayTitle(track)
          : '未在播放';
      final trackArtist = track?.artist ?? '';
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisAlignment: MainAxisAlignment.center,
        children: [
          Text(
            trackTitle,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              fontSize: 14,
              fontWeight: FontWeight.w600,
              color: context.zero.text,
            ),
          ),
          if (clip != null)
            LiveClipSubtitle(
              clipStartMs: clip.startMs,
              clipEndMs: clip.endMs,
              style: TextStyle(color: context.zero.accent, fontSize: 12),
            )
          else if (trackArtist.isNotEmpty)
            Text(
              trackArtist,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(color: context.zero.muted, fontSize: 12),
            ),
        ],
      );
    }

    return Semantics(
      identifier: SemanticsIds.playerMiniBar,
      container: true,
      explicitChildNodes: true,
      customSemanticsActions: {
        const CustomSemanticsAction(label: '上一首'): transport.previous,
        const CustomSemanticsAction(label: '下一首'): transport.next,
      },
      child: PlayerCard(
        child: SizedBox(
          height: 64,
          child: Row(
            children: [
              Expanded(
                child: GestureDetector(
                  behavior: HitTestBehavior.translucent,
                  onVerticalDragStart: _onVerticalDragStart,
                  onVerticalDragUpdate: _onVerticalDragUpdate,
                  onVerticalDragEnd: _onVerticalDragEnd,
                  onVerticalDragCancel: _onVerticalDragCancel,
                  child: SwipeToSkip(
                    key: const Key('player-bar-swipe'),
                    exposeSemanticsActions: false,
                    onNext: transport.next,
                    onPrevious: transport.previous,
                    travelExtent: 200,
                    builder: (context, frame) {
                      final magnitude = frame.magnitude;
                      // The old track drifts out with the finger and fades; the
                      // new one arrives from the side the swipe was heading
                      // towards.
                      final follow =
                          frame.progress * 56 -
                          frame.switchDirection * 56 * (1 - frame.entrance);
                      final opacity = ((1 - magnitude) * frame.entrance).clamp(
                        0.0,
                        1.0,
                      );
                      return Semantics(
                        identifier: SemanticsIds.playerOpen,
                        container: true,
                        button: true,
                        enabled: widget.onOpen != null,
                        label: openLabel(frame.current),
                        value: openStatus,
                        hint: widget.onOpen == null ? null : '打开正在播放',
                        onTap: widget.onOpen,
                        excludeSemantics: true,
                        child: InkWell(
                          key: const Key('open-player'),
                          excludeFromSemantics: true,
                          onTap: widget.onOpen,
                          child: ClipRect(
                            child: Transform.translate(
                              offset: Offset(follow, 0),
                              child: Opacity(
                                opacity: opacity,
                                child: Row(
                                  key: const Key('player-bar-track'),
                                  children: [
                                    const SizedBox(width: 10),
                                    CoverArt(
                                      cover: frame.current?.cover ?? '',
                                      size: 44,
                                    ),
                                    const SizedBox(width: 12),
                                    Expanded(
                                      child: Column(
                                        mainAxisAlignment:
                                            MainAxisAlignment.center,
                                        crossAxisAlignment:
                                            CrossAxisAlignment.start,
                                        children: [
                                          titleFor(frame.current),
                                          const _CompactNotice(),
                                        ],
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ),
                        ),
                      );
                    },
                  ),
                ),
              ),
              RestartButton(
                key: const Key('player-bar-restart'),
                iconSize: 18,
                color: context.zero.muted,
                constraints: const BoxConstraints.tightFor(
                  width: 40,
                  height: 44,
                ),
                padding: EdgeInsets.zero,
              ),
              const ProgressRingPlayButton(
                size: 44,
                strokeWidth: 2.2,
                iconSize: 22,
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerQueue,
                  child: IconButton(
                    key: const Key('queue-button'),
                    tooltip: '队列',
                    iconSize: 20,
                    padding: EdgeInsets.zero,
                    constraints: const BoxConstraints.tightFor(
                      width: 40,
                      height: 44,
                    ),
                    style: IconButton.styleFrom(
                      minimumSize: const Size(40, 44),
                      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                    ),
                    onPressed: widget.onQueue,
                    icon: const Icon(AppIcons.queue),
                  ),
                ),
              ),
              const SizedBox(width: 4),
            ],
          ),
        ),
      ),
    );
  }
}

/// Rounded surface for the docked now-playing bar.
class PlayerCard extends StatelessWidget {
  const PlayerCard({required this.child, super.key});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    final dark = Theme.of(context).brightness == Brightness.dark;
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 10),
      child: DecoratedBox(
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(22),
          boxShadow: dark
              ? [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.42),
                    blurRadius: 16,
                    offset: const Offset(0, 4),
                  ),
                ]
              : [
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.10),
                    blurRadius: 18,
                    offset: const Offset(0, 4),
                  ),
                  BoxShadow(
                    color: Colors.black.withValues(alpha: 0.04),
                    blurRadius: 2,
                  ),
                ],
        ),
        child: Material(
          color: context.zero.raised,
          elevation: 0,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(22),
            side: dark
                ? BorderSide(color: context.zero.line.withValues(alpha: 0.5))
                : BorderSide.none,
          ),
          clipBehavior: Clip.antiAlias,
          child: child,
        ),
      ),
    );
  }
}

String _shortClipRange(int startMs, int endMs) {
  final start = formatClock(startMs);
  if (endMs <= 0) return '$start–结尾';
  return '$start–${formatClock(endMs)}';
}

class NowPlayingBody extends ConsumerStatefulWidget {
  const NowPlayingBody({
    this.onClose,
    this.onDismissDragStart,
    this.onDismissDragUpdate,
    this.onDismissDragEnd,
    this.onDismissDragCancel,
    super.key,
  });

  final VoidCallback? onClose;
  final GestureDragStartCallback? onDismissDragStart;
  final GestureDragUpdateCallback? onDismissDragUpdate;
  final GestureDragEndCallback? onDismissDragEnd;
  final GestureDragCancelCallback? onDismissDragCancel;

  @override
  ConsumerState<NowPlayingBody> createState() => _NowPlayingBodyState();
}

class _NowPlayingBodyState extends ConsumerState<NowPlayingBody> {
  static const _volumeAutoHide = Duration(seconds: 3);

  PlayerStage _stage = PlayerStage.cover;
  bool _volumeOpen = false;
  int _volumeToggleSeq = 0;
  Timer? _volumeTimer;

  @override
  void initState() {
    super.initState();
    final systemVolume = ref.read(systemVolumeProvider);
    if (systemVolume != null) {
      unawaited(systemVolume.read().then((_) {}, onError: (_) {}));
    }
  }

  @override
  void dispose() {
    _volumeTimer?.cancel();
    super.dispose();
  }

  void _close() {
    if (widget.onClose != null) {
      widget.onClose!();
      return;
    }
    Navigator.of(context).maybePop();
  }

  void _setStage(PlayerStage next) {
    if (_stage == next && !_volumeOpen) return;
    _volumeToggleSeq++;
    _volumeTimer?.cancel();
    setState(() {
      _volumeOpen = false;
      _stage = next;
    });
  }

  void _toggleStage(PlayerStage target) {
    _setStage(_stage == target ? PlayerStage.cover : target);
  }

  Future<void> _toggleVolume() async {
    if (_volumeOpen) {
      _closeVolume();
      return;
    }
    final seq = ++_volumeToggleSeq;
    final systemVolume = ref.read(systemVolumeProvider);
    if (systemVolume != null) {
      // Read the live STREAM_MUSIC volume before mounting the slider overlay
      // so the first frame renders at the real level instead of flashing 0%.
      try {
        await systemVolume.read();
      } catch (_) {}
    }
    if (!mounted || seq != _volumeToggleSeq || _volumeOpen) return;
    setState(() => _volumeOpen = true);
    _resetVolumeTimer();
  }

  void _resetVolumeTimer() {
    _volumeTimer?.cancel();
    if (!_volumeOpen) return;
    _volumeTimer = Timer(_volumeAutoHide, _closeVolume);
  }

  void _closeVolume() {
    _volumeToggleSeq++;
    _volumeTimer?.cancel();
    _volumeTimer = null;
    if (!mounted || !_volumeOpen) return;
    setState(() => _volumeOpen = false);
  }

  Widget _wrapDismissDrag(Widget child) {
    if (widget.onDismissDragUpdate == null) return child;
    return GestureDetector(
      behavior: HitTestBehavior.translucent,
      onVerticalDragStart: widget.onDismissDragStart,
      onVerticalDragUpdate: widget.onDismissDragUpdate,
      onVerticalDragEnd: widget.onDismissDragEnd,
      onVerticalDragCancel: widget.onDismissDragCancel,
      child: child,
    );
  }

  String? _contextLabel(Song? song) {
    if (song == null) return null;
    final library = ref.watch(
      libraryProvider.select((state) {
        final id = state.selectedPlaylistId;
        if (id == null) return null;
        if (!state.songs.any((item) => item.id == song.id)) return null;
        for (final playlist in state.playlists) {
          if (playlist.id == id) return playlist.title;
        }
        return null;
      }),
    );
    return library ?? sourceLabel(song.source);
  }

  Widget _buildGrabber(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.only(top: 6, bottom: 2),
        child: Container(
          width: 36,
          height: 4,
          decoration: BoxDecoration(
            color: context.zero.muted.withValues(alpha: 0.35),
            borderRadius: BorderRadius.circular(2),
          ),
        ),
      ),
    );
  }

  Widget _buildCoverTopBar(BuildContext context, Song? song) {
    final contextLabel = _contextLabel(song);
    return SizedBox(
      height: 44,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 8),
        child: Row(
          children: [
            IconButton(
              key: const Key('now-playing-collapse'),
              tooltip: '收起',
              iconSize: 22,
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints.tightFor(width: 44, height: 44),
              style: IconButton.styleFrom(
                minimumSize: const Size(44, 44),
                tapTargetSize: MaterialTapTargetSize.shrinkWrap,
              ),
              onPressed: _close,
              icon: const Icon(AppIcons.expand),
            ),
            Expanded(
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Text(
                    '正在播放',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: contextLabel == null ? 14 : 11,
                      fontWeight: contextLabel == null
                          ? FontWeight.w600
                          : FontWeight.w500,
                      color: contextLabel == null
                          ? context.zero.text
                          : context.zero.muted,
                      height: 1.2,
                    ),
                  ),
                  if (contextLabel != null)
                    Text(
                      contextLabel,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: FontWeight.w600,
                        color: context.zero.text,
                        height: 1.25,
                      ),
                    ),
                ],
              ),
            ),
            if (song != null)
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerMore,
                  child: SizedBox(
                    width: 44,
                    height: 44,
                    child: SongActions(song: song, currentPlaying: true),
                  ),
                ),
              )
            else
              const SizedBox(width: 44, height: 44),
          ],
        ),
      ),
    );
  }

  Widget _buildMiniHeader(BuildContext context, Song? song) {
    return SizedBox(
      height: 52,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12),
        child: Row(
          children: [
            Expanded(
              child: InkWell(
                key: const Key('now-playing-mini-header'),
                borderRadius: BorderRadius.circular(12),
                onTap: () => _setStage(PlayerStage.cover),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 4,
                    vertical: 6,
                  ),
                  child: Row(
                    children: [
                      CoverArt(cover: song?.cover ?? '', size: 36),
                      const SizedBox(width: 10),
                      Expanded(
                        child: Column(
                          mainAxisAlignment: MainAxisAlignment.center,
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Text(
                              song != null &&
                                      (song.customTitle.trim().isNotEmpty ||
                                          song.title.isNotEmpty)
                                  ? songDisplayTitle(song)
                                  : '未在播放',
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: 14,
                                fontWeight: FontWeight.w600,
                                color: context.zero.text,
                              ),
                            ),
                            if (song != null && song.artist.isNotEmpty)
                              Text(
                                song.artist,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: 12,
                                  color: context.zero.muted,
                                ),
                              ),
                          ],
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ),
            if (song != null)
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerMore,
                  child: SizedBox(
                    width: 44,
                    height: 44,
                    child: SongActions(song: song, currentPlaying: true),
                  ),
                ),
              )
            else
              const SizedBox(width: 44, height: 44),
          ],
        ),
      ),
    );
  }

  Widget _buildCoverStage(
    BuildContext context,
    PlayerView view,
    Song? song,
    DisplayedClip? clip,
    Transport transport,
  ) {
    return Column(
      key: const ValueKey(PlayerStage.cover),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _buildGrabber(context),
        _buildCoverTopBar(context, song),
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final showPreview = song != null && constraints.maxHeight >= 180;
              final previewReserve = showPreview ? 32.0 : 0.0;
              final availableW = math.max(0.0, constraints.maxWidth - 48);
              final availableH = math.max(
                0.0,
                constraints.maxHeight - previewReserve - 12,
              );
              final coverSize = math.min(
                math.min(availableW, availableH),
                360.0,
              );
              return Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  SwipeToSkip(
                    key: const Key('now-playing-swipe'),
                    onNext: transport.next,
                    onPrevious: transport.previous,
                    semanticsLabel: song == null
                        ? '未在播放'
                        : '${songDisplayTitle(song)} 封面',
                    travelExtent: coverSize + 32,
                    builder: (context, frame) => GestureDetector(
                      behavior: HitTestBehavior.opaque,
                      onTap: song == null
                          ? null
                          : () => _setStage(PlayerStage.lyrics),
                      child: TrackSwipeCard(
                        frame: frame,
                        size: coverSize,
                        gap: 32,
                        coverBuilder: (context, cover, size) =>
                            CoverArt(cover: cover, size: size),
                      ),
                    ),
                  ),
                  if (showPreview) ...[
                    const SizedBox(height: 10),
                    SizedBox(
                      height: 22,
                      child: _LiveLyricPreview(
                        song: song,
                        onTap: () => _setStage(PlayerStage.lyrics),
                      ),
                    ),
                  ],
                ],
              );
            },
          ),
        ),
        Padding(
          padding: const EdgeInsets.fromLTRB(24, 6, 16, 4),
          child: AnimatedSwitcher(
            duration: const Duration(milliseconds: 220),
            switchInCurve: Curves.easeOut,
            switchOutCurve: Curves.easeIn,
            layoutBuilder: (current, previous) => Stack(
              alignment: Alignment.topLeft,
              children: [...previous, ?current],
            ),
            child: Column(
              key: ValueKey(song?.id),
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: _NowPlayingTitle(
                        title:
                            song != null &&
                                (song.customTitle.trim().isNotEmpty ||
                                    song.title.isNotEmpty)
                            ? songDisplayTitle(song)
                            : '未在播放',
                      ),
                    ),
                    if (song != null)
                      IconButton(
                        key: const Key('now-playing-add-playlist'),
                        tooltip: '加入歌单',
                        onPressed: () => perform(
                          context,
                          () => addSongs(
                            context,
                            ref.read(coreApiProvider),
                            [song],
                          ),
                        ),
                        icon: const Icon(AppIcons.addToPlaylist),
                      ),
                  ],
                ),
                if (song != null &&
                    song.customTitle.trim().isNotEmpty &&
                    song.title.trim().isNotEmpty) ...[
                  const SizedBox(height: 2),
                  Text(
                    '原名：${song.title}',
                    key: const Key('now-playing-original-title'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(fontSize: 12, color: context.zero.muted),
                  ),
                ],
                if (song != null) ...[
                  const SizedBox(height: 4),
                  Row(
                    children: [
                      if (song.artist.isNotEmpty) ...[
                        Flexible(
                          child: InkWell(
                            borderRadius: BorderRadius.circular(6),
                            onTap: song.source.value == 'local'
                                ? null
                                : () => openAuthors(
                                      context,
                                      ref.read(coreApiProvider),
                                      song,
                                    ),
                            child: Padding(
                              padding: const EdgeInsets.symmetric(vertical: 2),
                              child: Text(
                                song.artist,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: 15,
                                  color: context.zero.muted,
                                ),
                              ),
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                      ],
                      SourcePill(
                        key: const Key('now-playing-source'),
                        source: song.source,
                        label: sourceLabel(song.source),
                        fontSize: 11,
                      ),
                      if (clip != null) ...[
                        const SizedBox(width: 6),
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.playerClip,
                            button: true,
                            label: formatClipRangeLabel(
                              clip.startMs,
                              clip.endMs,
                            ),
                            child: InkWell(
                              key: const Key('now-playing-clip-pill'),
                              borderRadius: BorderRadius.circular(8),
                              onTap: () => showClipEditorSheet(context, song),
                              child: DecoratedBox(
                                decoration: BoxDecoration(
                                  color: context.zero.accentSoft,
                                  borderRadius: BorderRadius.circular(8),
                                ),
                                child: Padding(
                                  padding: const EdgeInsets.symmetric(
                                    horizontal: 7,
                                    vertical: 3,
                                  ),
                                  child: Row(
                                    mainAxisSize: MainAxisSize.min,
                                    children: [
                                      Icon(
                                        AppIcons.clip,
                                        size: 12,
                                        color: context.zero.accent,
                                      ),
                                      const SizedBox(width: 4),
                                      Text(
                                        _shortClipRange(
                                          clip.startMs,
                                          clip.endMs,
                                        ),
                                        style: TextStyle(
                                          fontSize: 11,
                                          fontWeight: FontWeight.w600,
                                          color: context.zero.accent,
                                        ),
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                          ),
                        ),
                      ],
                    ],
                  ),
                ],
              ],
            ),
          ),
        ),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 24),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              LiveSeekBar(
                stacked: true,
                onSeek: transport.seek,
                status: const PlayerNotices(),
              ),
              const SizedBox(height: 4),
              SizedBox(
                height: 68,
                child: Row(
                  mainAxisAlignment: MainAxisAlignment.spaceBetween,
                  children: [
                    PlaybackModeButton(
                      mode: view.snapshot.mode.value,
                      compact: true,
                    ),
                    MergeSemantics(
                      child: Semantics(
                        identifier: SemanticsIds.playerPrev,
                        child: IconButton(
                          tooltip: '上一首',
                          iconSize: 28,
                          onPressed: transport.previous,
                          icon: const Icon(AppIcons.previous),
                        ),
                      ),
                    ),
                    const PlayPauseButton(size: 68, filled: true),
                    MergeSemantics(
                      child: Semantics(
                        identifier: SemanticsIds.playerNext,
                        child: IconButton(
                          tooltip: '下一首',
                          iconSize: 28,
                          onPressed: transport.next,
                          icon: const Icon(AppIcons.next),
                        ),
                      ),
                    ),
                    const RestartButton(key: Key('now-playing-restart')),
                  ],
                ),
              ),
              const SizedBox(height: 4),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildLyricsStage(
    BuildContext context,
    Song? song,
    Transport transport,
  ) {
    return Column(
      key: const ValueKey(PlayerStage.lyrics),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _wrapDismissDrag(
          Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              _buildGrabber(context),
              _buildMiniHeader(context, song),
            ],
          ),
        ),
        const Expanded(child: LyricsBody(embedded: true)),
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 20),
          child: LiveSeekBar(onSeek: transport.seek),
        ),
        SizedBox(
          height: 56,
          child: Row(
            mainAxisAlignment: MainAxisAlignment.spaceEvenly,
            children: [
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerPrev,
                  child: IconButton(
                    tooltip: '上一首',
                    iconSize: 24,
                    onPressed: transport.previous,
                    icon: const Icon(AppIcons.previous),
                  ),
                ),
              ),
              const PlayPauseButton(size: 52, filled: true),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.playerNext,
                  child: IconButton(
                    tooltip: '下一首',
                    iconSize: 24,
                    onPressed: transport.next,
                    icon: const Icon(AppIcons.next),
                  ),
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _buildQueueStage(BuildContext context, Song? song) {
    return Column(
      key: const ValueKey(PlayerStage.queue),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _wrapDismissDrag(
          Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              _buildGrabber(context),
              _buildMiniHeader(context, song),
            ],
          ),
        ),
        const Expanded(child: QueuePanel(embedded: true)),
      ],
    );
  }

  Widget _buildBottomAnchors(BuildContext context, Song? song, bool muted) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 0, 12, 4),
      child: SizedBox(
        height: 48,
        child: Row(
          children: [
            _BottomAnchor(
              identifier: SemanticsIds.playerLyrics,
              icon: AppIcons.lyrics,
              label: '歌词',
              active: _stage == PlayerStage.lyrics,
              onTap: () => _toggleStage(PlayerStage.lyrics),
            ),
            _BottomAnchor(
              identifier: SemanticsIds.playerContent,
              icon: AppIcons.comments,
              label: '评论·相关',
              active: false,
              onTap: song == null
                  ? null
                  : () {
                      _closeVolume();
                      showContentSheet(context, song: song);
                    },
            ),
            _BottomAnchor(
              identifier: SemanticsIds.playerVolumeToggle,
              icon: muted ? AppIcons.volumeOff : AppIcons.volume,
              label: '音量',
              active: _volumeOpen,
              onTap: _toggleVolume,
            ),
            _BottomAnchor(
              identifier: SemanticsIds.playerQueue,
              icon: AppIcons.queue,
              label: '队列',
              active: _stage == PlayerStage.queue,
              onTap: () => _toggleStage(PlayerStage.queue),
            ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final view = ref.watch(playerProvider);
    final song = view.snapshot.current;
    final clip = ref.watch(displayedClipProvider);
    final transport = ref.read(transportProvider);
    final muted = view.snapshot.muted;

    final stageBody = switch (_stage) {
      PlayerStage.cover => _wrapDismissDrag(
        _buildCoverStage(context, view, song, clip, transport),
      ),
      PlayerStage.lyrics => _buildLyricsStage(context, song, transport),
      PlayerStage.queue => _buildQueueStage(context, song),
    };

    return Center(
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 520),
        child: Stack(
          children: [
            Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Expanded(
                  child: AnimatedSwitcher(
                    duration: const Duration(milliseconds: 200),
                    switchInCurve: Curves.easeOut,
                    switchOutCurve: Curves.easeIn,
                    child: KeyedSubtree(
                      key: ValueKey(_stage),
                      child: stageBody,
                    ),
                  ),
                ),
                _buildBottomAnchors(context, song, muted),
              ],
            ),
            if (_volumeOpen) ...[
              Positioned(
                left: 0,
                right: 0,
                top: 0,
                bottom: 56,
                child: GestureDetector(
                  behavior: HitTestBehavior.translucent,
                  onTap: _closeVolume,
                ),
              ),
              Positioned(
                left: 16,
                right: 16,
                bottom: 58,
                child: Listener(
                  onPointerDown: (_) => _resetVolumeTimer(),
                  onPointerMove: (_) => _resetVolumeTimer(),
                  child: Material(
                    key: const Key('volume-overlay'),
                    color: context.zero.raised,
                    elevation: 4,
                    shadowColor: Colors.black.withValues(alpha: 0.2),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(24),
                      side: BorderSide(
                        color: context.zero.line.withValues(alpha: 0.6),
                      ),
                    ),
                    child: SizedBox(
                      height: 48,
                      child: Padding(
                        padding: const EdgeInsets.symmetric(horizontal: 8),
                        child: VolumeControl(
                          expanded: true,
                          onInteraction: _resetVolumeTimer,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

class _BottomAnchor extends StatelessWidget {
  const _BottomAnchor({
    required this.identifier,
    required this.icon,
    required this.label,
    required this.active,
    required this.onTap,
  });

  final String identifier;
  final IconData icon;
  final String label;
  final bool active;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final color = onTap == null
        ? context.zero.muted.withValues(alpha: 0.45)
        : active
        ? context.zero.accent
        : context.zero.muted;
    return Expanded(
      child: MergeSemantics(
        child: Semantics(
          identifier: identifier,
          button: true,
          selected: active,
          enabled: onTap != null,
          child: InkWell(
            borderRadius: BorderRadius.circular(14),
            onTap: onTap,
            child: SizedBox(
              height: 48,
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(icon, size: 19, color: color),
                  const SizedBox(height: 2),
                  Text(
                    label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 11,
                      fontWeight: active ? FontWeight.w700 : FontWeight.w500,
                      color: color,
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _LiveLyricPreview extends ConsumerStatefulWidget {
  const _LiveLyricPreview({required this.song, required this.onTap});

  final Song song;
  final VoidCallback onTap;

  @override
  ConsumerState<_LiveLyricPreview> createState() => _LiveLyricPreviewState();
}

class _LiveLyricPreviewState extends ConsumerState<_LiveLyricPreview> {
  LyricsResult? _lyrics;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(covariant _LiveLyricPreview oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.song.id != widget.song.id) {
      _lyrics = null;
      _load();
    }
  }

  Future<void> _load() async {
    final gen = ++_generation;
    final api = ref.read(coreApiProvider);
    try {
      final result = await api.lyrics(widget.song);
      if (!mounted || gen != _generation) return;
      setState(() => _lyrics = result);
    } catch (_) {
      if (!mounted || gen != _generation) return;
      setState(() => _lyrics = null);
    }
  }

  String _activeLine(int positionMs) {
    final result = _lyrics;
    if (result == null || result.lines.isEmpty) return '';
    final lines = result.lines;
    final offsetMs = result.offsetMs;
    var index = -1;
    for (var i = 0; i < lines.length; i++) {
      if (lines[i].startMs + offsetMs <= positionMs) {
        index = i;
      } else {
        break;
      }
    }
    if (index < 0) return '';
    return lines[index].text.trim();
  }

  @override
  Widget build(BuildContext context) {
    final text = ref.watch(
      playbackClockProvider.select((clock) => _activeLine(clock.positionMs)),
    );
    if (text.isEmpty) return const SizedBox.shrink();
    return GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: widget.onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 24),
        child: Center(
          child: AnimatedSwitcher(
            duration: const Duration(milliseconds: 220),
            child: Text(
              text,
              key: ValueKey(text),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              textAlign: TextAlign.center,
              style: TextStyle(fontSize: 13, color: context.zero.muted),
            ),
          ),
        ),
      ),
    );
  }
}

class _NowPlayingTitle extends StatefulWidget {
  const _NowPlayingTitle({required this.title});

  final String title;

  @override
  State<_NowPlayingTitle> createState() => _NowPlayingTitleState();
}

class _NowPlayingTitleState extends State<_NowPlayingTitle> {
  static const _collapsedLines = 2;
  static const _expandedMaxHeight = 104.0;

  final _titleScroll = ScrollController();
  bool _expanded = false;

  @override
  void dispose() {
    _titleScroll.dispose();
    super.dispose();
  }

  @override
  void didUpdateWidget(covariant _NowPlayingTitle oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.title != widget.title) _expanded = false;
  }

  TextStyle _style(BuildContext context) => TextStyle(
    fontSize: 22,
    height: 1.2,
    fontWeight: FontWeight.w700,
    color: context.zero.text,
  );

  bool _overflows(BuildContext context, TextStyle style, double maxWidth) {
    if (!maxWidth.isFinite) return false;
    final painter = TextPainter(
      text: TextSpan(text: widget.title, style: style),
      maxLines: _collapsedLines,
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
    )..layout(maxWidth: maxWidth);
    final exceeds = painter.didExceedMaxLines;
    painter.dispose();
    return exceeds;
  }

  void _toggle() => setState(() => _expanded = !_expanded);

  @override
  Widget build(BuildContext context) {
    final style = _style(context);
    return LayoutBuilder(
      builder: (context, constraints) {
        final canToggle = _overflows(context, style, constraints.maxWidth);
        final body = _expanded
            ? ConstrainedBox(
                key: const Key('now-playing-title-scroll'),
                constraints: const BoxConstraints(
                  maxHeight: _expandedMaxHeight,
                ),
                child: Scrollbar(
                  controller: _titleScroll,
                  child: SingleChildScrollView(
                    controller: _titleScroll,
                    primary: false,
                    child: Text(
                      widget.title,
                      key: const Key('now-playing-title'),
                      style: style,
                    ),
                  ),
                ),
              )
            : Text(
                widget.title,
                key: const Key('now-playing-title'),
                maxLines: _collapsedLines,
                overflow: TextOverflow.ellipsis,
                style: style,
              );
        if (!canToggle) return body;
        return Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: Tooltip(
                message: _expanded ? '点击收起标题' : '点击展开完整标题',
                child: InkWell(onTap: _toggle, child: body),
              ),
            ),
            IconButton(
              key: const Key('now-playing-title-toggle'),
              tooltip: _expanded ? '收起标题' : '展开完整标题',
              visualDensity: VisualDensity.compact,
              onPressed: _toggle,
              icon: Icon(_expanded ? AppIcons.collapse : AppIcons.expand),
            ),
          ],
        );
      },
    );
  }
}

class PlaybackModeButton extends ConsumerWidget {
  const PlaybackModeButton({
    required this.mode,
    this.compact = false,
    super.key,
  });
  final String mode;
  final bool compact;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final (icon, label, next) = switch (mode) {
      'list_loop' => (AppIcons.repeat, '列表循环', 'loop_one'),
      'loop_one' => (AppIcons.repeatOne, '单曲循环', 'shuffle'),
      'shuffle' => (AppIcons.shuffle, '随机播放', 'ordered'),
      _ => (AppIcons.ordered, '顺序播放', 'list_loop'),
    };
    void cycle() => ref.read(transportProvider).setPlaybackMode(next);
    if (compact) {
      return MergeSemantics(
        child: Semantics(
          identifier: SemanticsIds.playerMode,
          label: '播放模式',
          value: label,
          hint: '切换播放模式',
          child: IconButton(
            key: const Key('playback-mode'),
            tooltip: label,
            onPressed: cycle,
            icon: Icon(icon, color: context.zero.accent),
          ),
        ),
      );
    }
    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.playerMode,
        label: '播放模式',
        value: label,
        hint: '切换播放模式',
        child: Tooltip(
          message: label,
          child: TextButton.icon(
            key: const Key('playback-mode'),
            style: TextButton.styleFrom(
              visualDensity: VisualDensity.compact,
              padding: const EdgeInsets.symmetric(horizontal: 8),
              minimumSize: const Size(0, 48),
              tapTargetSize: MaterialTapTargetSize.shrinkWrap,
            ),
            onPressed: cycle,
            icon: Icon(icon, color: context.zero.accent),
            label: ExcludeSemantics(
              child: Text(
                label,
                key: const Key('playback-mode-label'),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
