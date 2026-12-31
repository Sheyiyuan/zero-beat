part of 'content_pages.dart';

class BrowseBody extends ConsumerStatefulWidget {
  const BrowseBody({required this.ref, super.key});

  final BrowseRef ref;

  @override
  ConsumerState<BrowseBody> createState() => _BrowseBodyState();
}

class _BrowseBodyState extends ConsumerState<BrowseBody> {
  final List<BrowseEntry> _entries = <BrowseEntry>[];
  String _title = '';
  String _description = '';
  String _cover = '';
  String _notice = '';
  bool _importable = false;
  bool _importing = false;
  bool _enqueuing = false;
  bool _startingFm = false;
  int _page = 0;
  bool _hasMore = true;
  bool _loading = false;
  Object? _error;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    _loadNext(reset: true);
  }

  @override
  void didUpdateWidget(BrowseBody oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.ref.source != widget.ref.source ||
        oldWidget.ref.kind != widget.ref.kind ||
        oldWidget.ref.id != widget.ref.id) {
      _loadNext(reset: true);
    }
  }

  Future<void> _loadNext({bool reset = false}) async {
    if (_loading && !reset) return;
    if (!reset && !_hasMore) return;
    final gen = reset ? ++_generation : _generation;
    final nextPage = reset ? 1 : _page + 1;
    final keepExisting = reset && (_entries.isNotEmpty || _title.isNotEmpty);
    setState(() {
      _loading = true;
      _error = null;
      if (reset && !keepExisting) {
        _entries.clear();
        _title = '';
        _description = '';
        _cover = '';
        _notice = '';
        _importable = false;
        _page = 0;
        _hasMore = true;
      }
    });
    try {
      final data = await ref.read(coreApiProvider).browse(widget.ref, nextPage);
      if (!mounted || gen != _generation) return;
      setState(() {
        if (reset) {
          _entries.clear();
          _title = data.title;
          _description = data.description;
          _cover = data.cover;
          _notice = data.notice;
          _importable = data.importable;
        } else {
          if (data.title.isNotEmpty) _title = data.title;
          if (data.description.isNotEmpty) _description = data.description;
          if (data.cover.isNotEmpty) _cover = data.cover;
          if (data.notice.isNotEmpty) _notice = data.notice;
          if (data.importable) _importable = true;
        }
        _page = data.page > 0 ? data.page : nextPage;
        _hasMore = data.hasMore;
        _entries.addAll(data.entries);
        _loading = false;
      });
    } catch (error) {
      if (!mounted || gen != _generation) return;
      DeveloperLog.instance.warning(
        '发现',
        '加载浏览页失败 (${widget.ref.source.value}/${widget.ref.kind.value}/${widget.ref.id}, page=$nextPage)：${errorText(error)}',
      );
      setState(() {
        _error = error;
        _loading = false;
      });
    }
  }

  Future<void> _importPage() async {
    if (_importing) return;
    setState(() => _importing = true);
    try {
      await perform(context, () async {
        final api = ref.read(coreApiProvider);
        final effectiveTitle = _title.trim().isNotEmpty
            ? _title.trim()
            : browseKindLabel(widget.ref.kind);
        await api.importBrowse(widget.ref, title: effectiveTitle);
        await ref.read(libraryProvider.notifier).refresh();
        if (mounted) {
          showZeroToast(context, '已将「$effectiveTitle」加入曲库');
        }
      });
    } finally {
      if (mounted) setState(() => _importing = false);
    }
  }

  Future<void> _enqueueAll(List<Song> songs) async {
    if (_enqueuing || songs.isEmpty) return;
    setState(() => _enqueuing = true);
    try {
      await perform(context, () async {
        final api = ref.read(coreApiProvider);
        if (api is CoreFeatureTransport) {
          final result = await api.batch('enqueue', songs: songs);
          if (mounted) {
            final message = result.failed.isEmpty
                ? '已将 ${result.succeeded.length} 首加入播放队列'
                : '已加入 ${result.succeeded.length} 首，失败 ${result.failed.length} 首：${result.failed.first.error}';
            showZeroToast(
              context,
              message,
              tone: result.failed.isEmpty
                  ? ZeroToastTone.info
                  : ZeroToastTone.warning,
            );
          }
        } else {
          for (final song in songs) {
            await api.enqueue(song);
          }
          if (mounted) {
            showZeroToast(context, '已将 ${songs.length} 首加入播放队列');
          }
        }
      });
    } finally {
      if (mounted) setState(() => _enqueuing = false);
    }
  }

  Future<void> _startFm() async {
    if (_startingFm) return;
    setState(() => _startingFm = true);
    try {
      await perform(context, () async {
        ref.read(interruptionPolicyProvider).noteUserTransport();
        await ref
            .read(coreApiProvider)
            .startFm(source: widget.ref.source.value);
        if (mounted) {
          showZeroToast(context, '已开启私人漫游');
        }
      });
    } finally {
      if (mounted) setState(() => _startingFm = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading && _entries.isEmpty && _title.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_error != null && _entries.isEmpty && _title.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text('加载失败：${errorText(_error!)}', textAlign: TextAlign.center),
              const SizedBox(height: 12),
              FilledButton(
                onPressed: () => _loadNext(reset: true),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }
    final allPageSongs = <Song>[
      for (final e in _entries)
        if (e.track != null) songFromTrack(e.track!),
    ];
    final hasTracks = allPageSongs.isNotEmpty;
    final source = ref.watch(sourceListProvider).lookup(widget.ref.source);
    final isFm =
        widget.ref.kind == BrowseKind.valueFm && source?.supportsFm == true;
    final playlists = ref.watch(libraryProvider.select((s) => s.playlists));
    final alreadyImported = _isBrowseImported(playlists, widget.ref);
    final showActions = isFm || hasTracks || _importable;
    final headerTitle = _title.trim().isNotEmpty
        ? _title.trim()
        : browseKindLabel(widget.ref.kind);

    return SongSelectionScope(
      target: (widget.ref.source, widget.ref.kind, widget.ref.id),
      child: NotificationListener<ScrollNotification>(
        onNotification: (n) {
          if (n.metrics.extentAfter < 240 &&
              !_loading &&
              _hasMore &&
              _error == null) {
            _loadNext();
          }
          return false;
        },
        child: RefreshIndicator(
          onRefresh: () => _loadNext(reset: true),
          child: ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            padding: EdgeInsets.only(
              bottom: 20 + FloatingBottomInset.of(context),
            ),
            children: [
              if (_notice.isNotEmpty) _NoticeBanner(text: _notice),
              if (headerTitle.isNotEmpty ||
                  _description.isNotEmpty ||
                  _cover.isNotEmpty ||
                  showActions)
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 16, 20, 12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (_cover.isNotEmpty ||
                          headerTitle.isNotEmpty ||
                          _description.isNotEmpty)
                        Row(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            if (_cover.isNotEmpty) ...[
                              CoverArt(
                                source: widget.ref.source,
                                cover: _cover,
                                size: 72,
                                radius: 14,
                              ),
                              const SizedBox(width: 14),
                            ],
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  if (headerTitle.isNotEmpty)
                                    Text(
                                      headerTitle,
                                      style: Theme.of(
                                        context,
                                      ).textTheme.headlineSmall,
                                    ),
                                  if (_description.isNotEmpty)
                                    Padding(
                                      padding: EdgeInsets.only(
                                        top: headerTitle.isNotEmpty ? 8 : 0,
                                      ),
                                      child: Text(
                                        _description,
                                        style: TextStyle(
                                          color: context.zero.muted,
                                        ),
                                      ),
                                    ),
                                ],
                              ),
                            ),
                          ],
                        ),
                      if (showActions) ...[
                        const SizedBox(height: 14),
                        Wrap(
                          spacing: 10,
                          runSpacing: 8,
                          children: [
                            if (isFm) ...[
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browseStartFm,
                                  child: FilledButton.icon(
                                    onPressed: _startingFm ? null : _startFm,
                                    icon: const Icon(
                                      AppIcons.waveform,
                                      size: 17,
                                    ),
                                    label: const Text('开启私人漫游'),
                                  ),
                                ),
                              ),
                              FilledButton.tonalIcon(
                                onPressed: _loading
                                    ? null
                                    : () => _loadNext(reset: true),
                                icon: const Icon(AppIcons.refresh, size: 17),
                                label: const Text('换一批'),
                              ),
                            ] else if (hasTracks) ...[
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browsePlayAll,
                                  child: FilledButton.icon(
                                    onPressed: () => perform(
                                      context,
                                      () => ref
                                          .read(transportProvider)
                                          .playSong(
                                            allPageSongs.first,
                                            context: allPageSongs,
                                          ),
                                    ),
                                    icon: const Icon(AppIcons.play, size: 17),
                                    label: const Text('播放全部'),
                                  ),
                                ),
                              ),
                              FilledButton.tonalIcon(
                                key: const Key('browse-enqueue-all'),
                                onPressed: _enqueuing
                                    ? null
                                    : () => _enqueueAll(allPageSongs),
                                icon: const Icon(AppIcons.queue, size: 17),
                                label: const Text('全部入队'),
                              ),
                            ],
                            if (_importable)
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browseImport,
                                  child: alreadyImported
                                      ? OutlinedButton.icon(
                                          onPressed: null,
                                          icon: const Icon(
                                            AppIcons.library,
                                            size: 17,
                                          ),
                                          label: const Text('已在曲库'),
                                        )
                                      : FilledButton.tonalIcon(
                                          onPressed: _importing
                                              ? null
                                              : _importPage,
                                          icon: const Icon(
                                            AppIcons.addToPlaylist,
                                            size: 17,
                                          ),
                                          label: const Text('加入曲库'),
                                        ),
                                ),
                              ),
                          ],
                        ),
                      ],
                    ],
                  ),
                ),
              if (hasTracks) const SongSelectionBar(),
              for (final e in _entries)
                if (e.track != null)
                  Builder(
                    builder: (context) {
                      final song = songFromTrack(e.track!);
                      return FeatureSong(
                        song: song,
                        partCount: e.track!.partCount,
                        queue: allPageSongs,
                        extra: isFm && source?.supportsFmTrash == true
                            ? const [
                                SongAction(
                                  id: 'fm_trash',
                                  label: '不喜欢（移出私人漫游）',
                                  icon: AppIcons.dislike,
                                ),
                              ]
                            : const <SongAction>[],
                        onExtra: isFm
                            ? (action) async {
                                if (action != 'fm_trash') return;
                                final isCurrent =
                                    ref
                                        .read(playerProvider)
                                        .snapshot
                                        .current
                                        ?.id ==
                                    song.id;
                                final ok = await trashFmTrackAction(
                                  context,
                                  ref,
                                  song: song,
                                  skip: isCurrent,
                                );
                                if (ok && mounted) {
                                  setState(() {
                                    _entries.removeWhere(
                                      (item) =>
                                          item.track != null &&
                                          item.track!.id == song.id,
                                    );
                                  });
                                }
                              }
                            : null,
                      );
                    },
                  )
                else if (e.ref != null)
                  ListTile(
                    leading: e.cover.isNotEmpty
                        ? CoverArt(
                            source: e.ref?.source,
                            cover: e.cover,
                            size: 48,
                            radius: 10,
                          )
                        : Container(
                            width: 48,
                            height: 48,
                            decoration: BoxDecoration(
                              color: context.zero.surfaceMuted,
                              borderRadius: BorderRadius.circular(10),
                            ),
                            child: Icon(
                              browseKindIcon(e.ref?.kind),
                              size: 22,
                              color: context.zero.muted,
                            ),
                          ),
                    title: Text(
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    subtitle: e.subtitle.isEmpty
                        ? null
                        : Text(
                            e.subtitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () => openFeature(
                      context,
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                      BrowseBody(ref: e.ref!),
                    ),
                  ),
              if (_entries.isEmpty && !_loading)
                const Padding(
                  padding: EdgeInsets.all(24),
                  child: Center(child: Text('暂无公开内容')),
                )
              else
                _ListLoadFooter(
                  loading: _loading,
                  hasMore: _hasMore,
                  error: _error,
                  onRetry: () => _loadNext(),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class BrowseRootsBody extends ConsumerWidget {
  const BrowseRootsBody({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) =>
      AsyncFeature<ProfileList>(
        load: () => ref.read(coreApiProvider).browseRoots(),
        builder: (context, data, reload) => RefreshIndicator(
          onRefresh: () async => reload(),
          child: ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            padding: EdgeInsets.only(
              bottom: 16 + FloatingBottomInset.of(context),
            ),
            children: [
              for (final e in data.entries)
                ListTile(
                  leading: e.cover.isNotEmpty
                      ? CoverArt(
                          source: e.ref?.source,
                          cover: e.cover,
                          size: 40,
                          radius: 10,
                        )
                      : Container(
                          width: 40,
                          height: 40,
                          decoration: BoxDecoration(
                            color: context.zero.surfaceMuted,
                            borderRadius: BorderRadius.circular(10),
                          ),
                          child: Center(
                            child:
                                e.ref != null &&
                                    e.ref!.kind == BrowseKind.valueRadios
                                ? Icon(
                                    AppIcons.podcast,
                                    size: 20,
                                    color: context.zero.accent,
                                  )
                                : Icon(
                                    browseKindIcon(e.ref?.kind),
                                    size: 20,
                                    color: context.zero.text,
                                  ),
                          ),
                        ),
                  title: Text(
                    e.title.trim().isNotEmpty
                        ? e.title
                        : browseKindLabel(e.ref?.kind),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  subtitle: e.subtitle.isEmpty
                      ? null
                      : Text(
                          e.subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (e.ref != null) ...[
                        BrandMark(
                          source: e.ref!.source.value,
                          size: 16,
                          excludeFromSemantics: true,
                        ),
                        const SizedBox(width: 6),
                      ],
                      const Icon(AppIcons.chevronRight, size: 18),
                    ],
                  ),
                  onTap: e.ref == null
                      ? null
                      : () => openFeature(
                          context,
                          e.title.trim().isNotEmpty
                              ? e.title
                              : browseKindLabel(e.ref?.kind),
                          BrowseBody(ref: e.ref!),
                        ),
                ),
            ],
          ),
        ),
      );
}
