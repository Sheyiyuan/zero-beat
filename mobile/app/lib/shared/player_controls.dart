part of 'player_bar.dart';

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
          onPressed: () => ref.read(transportProvider).restart(),
          icon: Icon(AppIcons.restart, color: color),
        ),
      ),
    );
  }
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
