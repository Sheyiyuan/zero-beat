part of 'search_box.dart';

class SearchBody extends ConsumerStatefulWidget {
  const SearchBody({super.key});

  @override
  ConsumerState<SearchBody> createState() => _SearchBodyState();
}

class _SearchBodyState extends ConsumerState<SearchBody> {
  (String, String)? _accumulatedKey;
  int _accumulatedPage = 0;
  final List<Candidate> _accumulated = <Candidate>[];

  void _syncAccumulated(SearchState search) {
    final key = (search.keyword, search.source);
    if (!search.submitted || search.isTyped) {
      _accumulatedKey = null;
      _accumulatedPage = 0;
      _accumulated.clear();
      return;
    }
    if (_accumulatedKey != key) {
      _accumulatedKey = key;
      _accumulatedPage = 0;
      _accumulated.clear();
    }
    if (!search.loading && search.error.isEmpty) {
      if (search.page <= 1) {
        _accumulated
          ..clear()
          ..addAll(search.results);
        _accumulatedPage = search.page;
      } else if (search.page > _accumulatedPage) {
        final seen = {for (final item in _accumulated) item.track.id};
        for (final item in search.results) {
          if (seen.add(item.track.id)) {
            _accumulated.add(item);
          }
        }
        _accumulatedPage = search.page;
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final local = ref.watch(_localSearchProvider);
    if (local.active) {
      return _buildLocalBody(context, local);
    }

    final search = ref.watch(searchProvider);
    if (search.isTyped) {
      return _buildTypedBody(context, search);
    }

    _syncAccumulated(search);
    if (!search.submitted && !search.loading) return const SizedBox.shrink();

    final displayResults = _accumulated.isNotEmpty
        ? _accumulated
        : search.results;
    final hasMore = search.page < search.pages;

    return SongSelectionScope(
      target: (search.keyword, search.source),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (search.loading && displayResults.isEmpty)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 12),
              child: Row(
                children: [
                  SizedBox(
                    width: 16,
                    height: 16,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  SizedBox(width: 10),
                  Text('正在搜索…'),
                ],
              ),
            ),
          if (search.error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      search.error,
                      key: const Key('search-error'),
                      style: TextStyle(color: context.zero.danger),
                    ),
                  ),
                  TextButton(
                    key: const Key('search-retry'),
                    onPressed: ref.read(searchProvider.notifier).retry,
                    child: const Text('重试'),
                  ),
                ],
              ),
            ),
          if (search.warning.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Text(
                search.warning,
                key: const Key('search-warning'),
                style: TextStyle(color: context.zero.warning),
              ),
            ),
          if (displayResults.isEmpty &&
              !search.loading &&
              search.error.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 28),
              child: Center(
                child: Text(
                  '未找到匹配歌曲',
                  key: const Key('search-empty'),
                  style: TextStyle(color: context.zero.muted),
                ),
              ),
            ),
          if (displayResults.isNotEmpty) const SongSelectionBar(),
          for (var index = 0; index < displayResults.length; index++)
            _ResultRow(
              candidate: displayResults[index],
              selected: index == search.selectedIndex,
              index: index,
              queue: [
                for (final item in displayResults) songFromTrack(item.track),
              ],
            ),
          if (displayResults.isNotEmpty && hasMore)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 12),
              child: Center(
                child: search.loading
                    ? const SizedBox(
                        width: 20,
                        height: 20,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : TextButton(
                        key: const Key('search-next'),
                        onPressed: () =>
                            ref.read(searchProvider.notifier).loadMore(),
                        child: const Text('加载更多'),
                      ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildTypedBody(BuildContext context, SearchState search) {
    if (!search.submitted && !search.loading) return const SizedBox.shrink();
    final entries = search.typedEntries;
    final isRadio = search.kind == SearchKind.valueRadio;
    final programSongs = <Song>[
      if (!isRadio)
        for (final entry in entries)
          if (entry.track != null) songFromTrack(entry.track!),
    ];
    final emptyText = isRadio ? '未找到匹配播客' : '未找到匹配声音';

    return SongSelectionScope(
      target: (search.keyword, search.source, search.kind),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (search.loading && entries.isEmpty)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 12),
              child: Row(
                children: [
                  SizedBox(
                    width: 16,
                    height: 16,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  SizedBox(width: 10),
                  Text('正在搜索…'),
                ],
              ),
            ),
          if (search.error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      search.error,
                      key: const Key('search-error'),
                      style: TextStyle(color: context.zero.danger),
                    ),
                  ),
                  TextButton(
                    key: const Key('search-retry'),
                    onPressed: ref.read(searchProvider.notifier).retry,
                    child: const Text('重试'),
                  ),
                ],
              ),
            ),
          if (search.warning.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Text(
                search.warning,
                key: const Key('search-warning'),
                style: TextStyle(color: context.zero.warning),
              ),
            ),
          if (entries.isEmpty && !search.loading && search.error.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 28),
              child: Center(
                child: Text(
                  emptyText,
                  key: const Key('search-empty'),
                  style: TextStyle(color: context.zero.muted),
                ),
              ),
            ),
          if (isRadio)
            for (final entry in entries)
              if (entry.ref != null)
                ListTile(
                  leading: entry.cover.isNotEmpty
                      ? CoverArt(
                          source: entry.ref?.source,
                          cover: entry.cover,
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
                            AppIcons.podcast,
                            size: 22,
                            color: context.zero.muted,
                          ),
                        ),
                  title: Text(
                    entry.title,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  subtitle: entry.subtitle.isEmpty
                      ? null
                      : Text(
                          entry.subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                  trailing: const Icon(AppIcons.chevronRight, size: 18),
                  onTap: () => openFeature(
                    context,
                    entry.title,
                    BrowseBody(ref: entry.ref!),
                  ),
                )
              else
                const SizedBox.shrink()
          else ...[
            if (programSongs.isNotEmpty) const SongSelectionBar(),
            for (final entry in entries)
              if (entry.track != null)
                FeatureSong(
                  song: songFromTrack(entry.track!),
                  partCount: entry.track!.partCount,
                  queue: programSongs,
                ),
          ],
          if (entries.isNotEmpty && search.typedHasMore)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 12),
              child: Center(
                child: search.loading
                    ? const SizedBox(
                        width: 20,
                        height: 20,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : TextButton(
                        key: const Key('search-next'),
                        onPressed: () =>
                            ref.read(searchProvider.notifier).loadMore(),
                        child: const Text('加载更多'),
                      ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildLocalBody(BuildContext context, _LocalSearchState local) {
    if (!local.submitted && !local.loading) return const SizedBox.shrink();
    return SongSelectionScope(
      target: ('local', local.query),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (local.loading)
            const Padding(
              padding: EdgeInsets.symmetric(vertical: 12),
              child: Row(
                children: [
                  SizedBox(
                    width: 16,
                    height: 16,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  SizedBox(width: 10),
                  Text('正在搜索本机曲库…'),
                ],
              ),
            ),
          if (local.error.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      local.error,
                      key: const Key('search-error'),
                      style: TextStyle(color: context.zero.danger),
                    ),
                  ),
                  TextButton(
                    key: const Key('search-retry'),
                    onPressed: () =>
                        ref.read(_localSearchProvider.notifier).submit(local.query),
                    child: const Text('重试'),
                  ),
                ],
              ),
            ),
          if (!local.loading && local.error.isEmpty && local.hits.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 28),
              child: Center(
                child: Text(
                  '未找到匹配歌曲',
                  key: const Key('search-empty'),
                  style: TextStyle(color: context.zero.muted),
                ),
              ),
            ),
          if (local.hits.isNotEmpty) const SongSelectionBar(),
          for (final hit in local.hits) ...[
            SelectableSong(
              song: hit.song,
              partCount: hit.song.partCount,
              queue: local.results,
            ),
            SemanticHitMeta(
              hit: hit,
              query: local.query,
              onTapTag: (tag) => openTagFilterPage(context, initialTags: [tag]),
            ),
          ],
        ],
      ),
    );
  }
}

class _ResultRow extends ConsumerWidget {
  const _ResultRow({
    required this.candidate,
    required this.selected,
    required this.index,
    required this.queue,
  });

  final Candidate candidate;
  final bool selected;
  final int index;
  final List<Song> queue;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final song = songFromTrack(candidate.track);
    return SelectableSong(
      song: song,
      partCount: candidate.track.partCount,
      selected: selected,
      onSelect: () => ref.read(searchProvider.notifier).select(index),
      queue: queue,
    );
  }
}
