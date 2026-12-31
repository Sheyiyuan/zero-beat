part of 'lyrics_page.dart';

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
      showZeroToast(
        context,
        '时间格式无效，请输入如 1:23.5 或 83.5',
        tone: ZeroToastTone.warning,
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
          final hasClip = a > 0.05 || (parsedEnd != null && parsedEnd > 0);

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
                            '${sourceShortLabel(context, widget.song.source)}'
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
