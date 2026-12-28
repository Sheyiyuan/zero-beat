part of 'player_bar.dart';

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
