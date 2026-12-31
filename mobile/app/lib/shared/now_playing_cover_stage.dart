part of 'player_bar.dart';

String _shortClipRange(int startMs, int endMs) {
  final start = formatClock(startMs);
  if (endMs <= 0) return '$start–结尾';
  return '$start–${formatClock(endMs)}';
}

class _NowPlayingCoverStage extends ConsumerWidget {
  const _NowPlayingCoverStage({
    required this.view,
    required this.song,
    required this.clip,
    required this.transport,
    required this.grabber,
    required this.topBar,
    required this.onOpenLyrics,
  });

  final PlayerView view;
  final Song? song;
  final DisplayedClip? clip;
  final Transport transport;
  final Widget grabber;
  final Widget topBar;
  final VoidCallback onOpenLyrics;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final currentSong = song;
    final source = currentSong == null
        ? null
        : ref.watch(sourceListProvider).lookup(currentSong.source);
    final policy = currentSong == null || source == null
        ? null
        : ref.watch(trackPolicyProvider(trackKey(currentSong))).valueOrNull;
    final currentClip = clip;
    return Column(
      key: const ValueKey(PlayerStage.cover),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        grabber,
        topBar,
        Expanded(
          child: LayoutBuilder(
            builder: (context, constraints) {
              final showPreview =
                  currentSong != null && constraints.maxHeight >= 180;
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
                    semanticsLabel: currentSong == null
                        ? '未在播放'
                        : '${songDisplayTitle(currentSong)} 封面',
                    travelExtent: coverSize + 32,
                    builder: (context, frame) => GestureDetector(
                      behavior: HitTestBehavior.opaque,
                      onTap: currentSong == null ? null : onOpenLyrics,
                      child: TrackSwipeCard(
                        frame: frame,
                        size: coverSize,
                        gap: 32,
                        coverBuilder: (context, track, size) => CoverArt(
                          source: track?.source,
                          cover: track?.cover ?? '',
                          size: size,
                        ),
                      ),
                    ),
                  ),
                  if (showPreview) ...[
                    const SizedBox(height: 10),
                    SizedBox(
                      height: 22,
                      child: _LiveLyricPreview(
                        song: currentSong,
                        onTap: onOpenLyrics,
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
              key: ValueKey(currentSong?.id),
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: _NowPlayingTitle(
                        title:
                            currentSong != null &&
                                (currentSong.customTitle.trim().isNotEmpty ||
                                    currentSong.title.isNotEmpty)
                            ? songDisplayTitle(currentSong)
                            : '未在播放',
                      ),
                    ),
                    if (currentSong != null &&
                        supportsTrackLike(currentSong, source, policy))
                      TrackLikeButton(song: currentSong),
                    if (currentSong != null)
                      IconButton(
                        key: const Key('now-playing-add-playlist'),
                        tooltip: '加入歌单',
                        onPressed: () => perform(
                          context,
                          () => addSongs(
                            context,
                            ref.read(coreApiProvider),
                            [currentSong],
                          ),
                        ),
                        icon: const Icon(AppIcons.addToPlaylist),
                      ),
                  ],
                ),
                if (currentSong != null &&
                    currentSong.customTitle.trim().isNotEmpty &&
                    currentSong.title.trim().isNotEmpty) ...[
                  const SizedBox(height: 2),
                  Text(
                    '原名：${currentSong.title}',
                    key: const Key('now-playing-original-title'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(fontSize: 12, color: context.zero.muted),
                  ),
                ],
                if (currentSong != null) ...[
                  const SizedBox(height: 4),
                  Row(
                    children: [
                      if (currentSong.artist.isNotEmpty) ...[
                        Flexible(
                          child: InkWell(
                            borderRadius: BorderRadius.circular(6),
                            onTap: currentSong.source.value == 'local'
                                ? null
                                : () => openAuthors(
                                      context,
                                      ref.read(coreApiProvider),
                                      currentSong,
                                    ),
                            child: Padding(
                              padding: const EdgeInsets.symmetric(vertical: 2),
                              child: Text(
                                currentSong.artist,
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
                        source: currentSong.source,
                        label: sourceLabel(context, currentSong.source),
                        fontSize: 11,
                      ),
                      if (currentSong.partCount > 1) ...[
                        const SizedBox(width: 6),
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.playerParts,
                            button: true,
                            label:
                                '第 ${currentSong.page > 0 ? currentSong.page : 1} 集，共 ${currentSong.partCount} 个分 P，点击切换分 P',
                            child: InkWell(
                              key: const Key('now-playing-parts-pill'),
                              borderRadius: BorderRadius.circular(8),
                              onTap: () => showVideoPartsSheet(
                                context,
                                ref,
                                song: currentSong,
                              ),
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
                                      Text(
                                        'P${currentSong.page > 0 ? currentSong.page : 1}/${currentSong.partCount}',
                                        style: TextStyle(
                                          fontSize: 11,
                                          fontWeight: FontWeight.w600,
                                          color: context.zero.accent,
                                        ),
                                      ),
                                      const SizedBox(width: 2),
                                      Icon(
                                        AppIcons.expand,
                                        size: 12,
                                        color: context.zero.accent,
                                      ),
                                    ],
                                  ),
                                ),
                              ),
                            ),
                          ),
                        ),
                      ],
                      if (currentClip != null) ...[
                        const SizedBox(width: 6),
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.playerClip,
                            button: true,
                            label: formatClipRangeLabel(
                              currentClip.startMs,
                              currentClip.endMs,
                            ),
                            child: InkWell(
                              key: const Key('now-playing-clip-pill'),
                              borderRadius: BorderRadius.circular(8),
                              onTap: () =>
                                  showClipEditorSheet(context, currentSong),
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
                                          currentClip.startMs,
                                          currentClip.endMs,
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
                  _NowPlayingTagsStrip(song: currentSong),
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
                    if (view.fmSource.isNotEmpty &&
                        source?.supportsFmTrash == true &&
                        policy?.supportsFeedback == true)
                      FmTrashButton(song: currentSong)
                    else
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
}

class _NowPlayingTagsStrip extends ConsumerWidget {
  const _NowPlayingTagsStrip({required this.song});

  final Song song;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final info = ref.watch(trackTagsProvider(song.id)).valueOrNull;
    if (info == null) return const SizedBox.shrink();
    final summary = info.summary.trim();
    if (info.tags.isEmpty && summary.isEmpty) return const SizedBox.shrink();
    final preview = info.tags.isNotEmpty
        ? info.tags.take(3).join(' · ')
        : summary;
    return Padding(
      padding: const EdgeInsets.only(top: 6),
      child: MergeSemantics(
        child: Semantics(
          identifier: SemanticsIds.playerTags,
          button: true,
          label: '标签：$preview，点击查看完整标签与摘要',
          child: InkWell(
            key: const Key('now-playing-tags-strip'),
            borderRadius: BorderRadius.circular(8),
            onTap: () => showTrackTagsSheet(context, ref, song),
            child: Padding(
              padding: const EdgeInsets.symmetric(vertical: 2),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(AppIcons.tags, size: 12, color: context.zero.muted),
                  const SizedBox(width: 5),
                  Flexible(
                    child: Text(
                      preview,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12,
                        color: context.zero.muted,
                      ),
                    ),
                  ),
                  const SizedBox(width: 2),
                  Icon(
                    AppIcons.chevronRight,
                    size: 13,
                    color: context.zero.muted,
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
