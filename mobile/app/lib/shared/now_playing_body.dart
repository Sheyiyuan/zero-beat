part of 'player_bar.dart';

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

  String? _contextLabel(PlayerView view, Song? song) {
    if (view.fmSource.isNotEmpty) return '私人漫游 FM';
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
    return library ?? sourceLabel(context, song.source);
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

  Widget _buildCoverTopBar(BuildContext context, PlayerView view, Song? song) {
    final contextLabel = _contextLabel(view, song);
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
            const PlaybackSpeedPill(),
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
                      CoverArt(
                        source: song?.source,
                        cover: song?.cover ?? '',
                        size: 36,
                      ),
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
            const PlaybackSpeedPill(),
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
    final source = SourceScope.lookup(context, song?.source);
    final hasContent =
        source?.has('comments') == true || source?.has('related') == true;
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
              onTap: song == null || !hasContent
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
        _NowPlayingCoverStage(
          view: view,
          song: song,
          clip: clip,
          transport: transport,
          grabber: _buildGrabber(context),
          topBar: _buildCoverTopBar(context, view, song),
          onOpenLyrics: () => _setStage(PlayerStage.lyrics),
        ),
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
