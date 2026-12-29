import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import 'navigation.dart';
import 'session.dart';
import 'song_selection.dart';
import 'track_tags_sheet.dart';

part 'tag_filter_widgets.dart';

/// Opens the standalone semantic search & AI tag filter route.
Future<void> openTagFilterPage(
  BuildContext context, {
  String playlistId = '',
  String title = 'AI 标签筛选',
  List<String> initialTags = const <String>[],
  String initialQuery = '',
}) {
  return openFeature(
    context,
    title,
    TagFilterBody(
      playlistId: playlistId,
      initialTags: initialTags,
      initialQuery: initialQuery,
    ),
  );
}

/// Multi-condition semantic search and tag/energy/instrumental filter body.
class TagFilterBody extends ConsumerStatefulWidget {
  const TagFilterBody({
    this.playlistId = '',
    this.initialTags = const <String>[],
    this.initialQuery = '',
    super.key,
  });

  final String playlistId;
  final List<String> initialTags;
  final String initialQuery;

  @override
  ConsumerState<TagFilterBody> createState() => _TagFilterBodyState();
}

class _TagFilterBodyState extends ConsumerState<TagFilterBody> {
  static const _pageLimit = 50;
  static const _debounceDelay = Duration(milliseconds: 260);
  static const _energyOrder = ['low', 'medium', 'high'];

  late final TextEditingController _controller = TextEditingController(
    text: widget.initialQuery,
  );
  Timer? _debounce;

  late String _query = widget.initialQuery.trim();
  bool _searchAllLibrary = false;
  late final List<String> _selectedTags = _dedupeTags(widget.initialTags);
  bool _matchAnyTag = false;
  bool? _instrumental;
  String _energy = '';
  bool _filtersExpanded = true;

  List<SemanticSearchHit> _hits = const <SemanticSearchHit>[];
  int _total = 0;
  bool _loading = false;
  bool _loadingMore = false;
  bool _searched = false;
  String _error = '';
  int _generation = 0;

  static List<String> _dedupeTags(List<String> raw) {
    final result = <String>[];
    for (final tag in raw) {
      final trimmed = tag.trim();
      if (trimmed.isNotEmpty && !result.contains(trimmed)) {
        result.add(trimmed);
      }
    }
    return result;
  }

  String get _effectivePlaylistId =>
      _searchAllLibrary ? '' : widget.playlistId;

  bool get _hasActiveFilters =>
      _selectedTags.isNotEmpty || _instrumental != null || _energy.isNotEmpty;

  bool get _hasSearchCriteria => _query.isNotEmpty || _hasActiveFilters;

  @override
  void initState() {
    super.initState();
    if (_hasSearchCriteria) {
      unawaited(_runSearch());
    }
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _controller.dispose();
    super.dispose();
  }

  void _onQueryChanged(String value) {
    setState(() {});
    _debounce?.cancel();
    _debounce = Timer(_debounceDelay, () {
      if (!mounted) return;
      final next = value.trim();
      if (next == _query) return;
      _query = next;
      _triggerSearchOrReset();
    });
  }

  void _onQuerySubmitted(String value) {
    _debounce?.cancel();
    _query = value.trim();
    _triggerSearchOrReset();
  }

  void _clearQuery() {
    _debounce?.cancel();
    _controller.clear();
    _query = '';
    _triggerSearchOrReset();
  }

  void _toggleTag(String tag) {
    _debounce?.cancel();
    _query = _controller.text.trim();
    setState(() {
      if (_selectedTags.contains(tag)) {
        _selectedTags.remove(tag);
      } else {
        _selectedTags.add(tag);
      }
    });
    _triggerSearchOrReset();
  }

  void _toggleInstrumental(bool target) {
    _debounce?.cancel();
    _query = _controller.text.trim();
    setState(() {
      _instrumental = _instrumental == target ? null : target;
    });
    _triggerSearchOrReset();
  }

  void _toggleEnergy(String level) {
    _debounce?.cancel();
    _query = _controller.text.trim();
    setState(() {
      _energy = _energy == level ? '' : level;
    });
    _triggerSearchOrReset();
  }

  void _toggleMatchAnyTag() {
    _debounce?.cancel();
    _query = _controller.text.trim();
    setState(() => _matchAnyTag = !_matchAnyTag);
    _triggerSearchOrReset();
  }

  void _setSearchAllLibrary(bool value) {
    _debounce?.cancel();
    _query = _controller.text.trim();
    setState(() => _searchAllLibrary = value);
    _triggerSearchOrReset();
  }

  void _clearFilters({bool clearQueryToo = false}) {
    _debounce?.cancel();
    setState(() {
      _selectedTags.clear();
      _matchAnyTag = false;
      _instrumental = null;
      _energy = '';
      if (clearQueryToo) {
        _controller.clear();
        _query = '';
      } else {
        _query = _controller.text.trim();
      }
    });
    _triggerSearchOrReset();
  }

  void _triggerSearchOrReset() {
    if (!_hasSearchCriteria) {
      _generation++;
      setState(() {
        _hits = const <SemanticSearchHit>[];
        _total = 0;
        _loading = false;
        _loadingMore = false;
        _searched = false;
        _error = '';
      });
      return;
    }
    unawaited(_runSearch());
  }

  Future<void> _runSearch({bool append = false}) async {
    if (append && (_loading || _loadingMore || _hits.length >= _total)) return;
    final gen = ++_generation;
    final offset = append ? _hits.length : 0;
    setState(() {
      if (append) {
        _loadingMore = true;
      } else {
        _loading = true;
      }
      _error = '';
    });

    final api = ref.read(coreApiProvider);
    final query = _query;
    final tags = List<String>.unmodifiable(_selectedTags);
    final matchAny = tags.length >= 2 && _matchAnyTag;
    final instrumental = _instrumental;
    final energy = _energy;
    final playlistId = _effectivePlaylistId;

    try {
      SemanticSearchResult result;
      if (api is CoreFeatureTransport) {
        try {
          result = await api.searchSemantic(
            query: query,
            tags: tags,
            matchAnyTag: matchAny,
            instrumental: instrumental,
            energy: energy,
            playlistId: playlistId,
            limit: _pageLimit,
            offset: offset,
          );
        } on UnsupportedError {
          result = await _fallbackLocalSearch(api, query, playlistId);
        } on RpcException catch (error) {
          if (error.code == RpcCode.methodNotFound) {
            result = await _fallbackLocalSearch(api, query, playlistId);
          } else {
            rethrow;
          }
        }
      } else {
        result = await _fallbackLocalSearch(api, query, playlistId);
      }

      if (!mounted || gen != _generation) return;
      final merged = append
          ? <SemanticSearchHit>[..._hits, ...result.items]
          : result.items;
      setState(() {
        _hits = merged;
        _total = result.total > merged.length ? result.total : merged.length;
        _loading = false;
        _loadingMore = false;
        _searched = true;
        _error = '';
      });
    } catch (error) {
      if (!mounted || gen != _generation) return;
      setState(() {
        _loading = false;
        _loadingMore = false;
        _searched = true;
        _error = errorText(error);
      });
    }
  }

  Future<SemanticSearchResult> _fallbackLocalSearch(
    CoreApi api,
    String query,
    String playlistId,
  ) async {
    if (_hasActiveFilters) {
      throw UnsupportedError('当前核心不支持 AI 标签筛选');
    }
    final songs = await api.localSearch(query, playlistId: playlistId);
    final items = [
      for (final song in songs)
        SemanticSearchHit(
          song: song,
          tags: const <String>[],
          summary: '',
          instrumental: null,
          energy: '',
          hasLyrics: false,
          matchedFields: const <String>[],
          lyricSnippet: '',
        ),
    ];
    return SemanticSearchResult(
      items: items,
      offset: 0,
      limit: items.length,
      total: items.length,
    );
  }

  Future<void> _playAllHits(List<Song> queue) async {
    if (queue.isEmpty) return;
    await perform(
      context,
      () => ref.read(transportProvider).playSong(queue.first, context: queue),
      source: '标签筛选',
    );
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<int>(libraryVersionProvider, (prev, next) {
      if (prev != null && prev != next && _hasSearchCriteria) {
        unawaited(_runSearch());
      }
    });

    final facetsAsync = ref.watch(tagFacetsProvider(_effectivePlaylistId));
    final facets = facetsAsync.valueOrNull;
    final hasAnyFacetOptions = _hasFacetControls(facets);
    final bottomInset = FloatingBottomInset.of(context);
    final queue = [for (final hit in _hits) hit.song];
    final selectionTarget = (
      _query,
      _selectedTags.join(','),
      _matchAnyTag,
      _instrumental,
      _energy,
      _effectivePlaylistId,
    );

    return Column(
      key: const Key('tag-filter-body'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 10, 16, 6),
          child: Semantics(
            identifier: SemanticsIds.librarySearch,
            container: true,
            child: TextField(
              key: const Key('tag-filter-search-field'),
              controller: _controller,
              textInputAction: TextInputAction.search,
              decoration: InputDecoration(
                hintText: '搜索歌名、歌手、标签、AI 摘要或歌词',
                prefixIcon: const Icon(AppIcons.search, size: 20),
                suffixIcon: _controller.text.isEmpty
                    ? null
                    : IconButton(
                        key: const Key('tag-filter-search-clear'),
                        tooltip: '清空',
                        onPressed: _clearQuery,
                        icon: const Icon(AppIcons.close, size: 18),
                      ),
              ),
              onChanged: _onQueryChanged,
              onSubmitted: _onQuerySubmitted,
            ),
          ),
        ),
        if (widget.playlistId.isNotEmpty)
          SwitchListTile(
            key: const Key('tag-filter-all-library'),
            dense: true,
            visualDensity: VisualDensity.compact,
            contentPadding: const EdgeInsets.symmetric(horizontal: 20),
            title: const Text('搜索整个本地曲库'),
            value: _searchAllLibrary,
            onChanged: _setSearchAllLibrary,
          ),
        if (hasAnyFacetOptions || _hasActiveFilters)
          _buildFacetPanel(context, facets),
        SizedBox(
          height: 2,
          child: _loading ? const LinearProgressIndicator(minHeight: 2) : null,
        ),
        Expanded(
          child: SongSelectionScope(
            target: selectionTarget,
            child: _buildResultsArea(
              context,
              facets: facets,
              facetsLoaded: facetsAsync.hasValue,
              queue: queue,
              bottomInset: bottomInset,
            ),
          ),
        ),
      ],
    );
  }

  bool _hasFacetControls(TagFacetsResult? facets) {
    if (facets == null) return false;
    return facets.tags.isNotEmpty ||
        facets.instrumentalCount > 0 ||
        facets.vocalCount > 0 ||
        facets.energies.any((e) => e.count > 0);
  }

  Widget _buildFacetPanel(BuildContext context, TagFacetsResult? facets) {
    final energyCounts = <String, int>{
      for (final item in facets?.energies ?? const <EnergyFacet>[])
        item.energy.toLowerCase(): item.count,
    };
    final visibleEnergies = <String>[
      for (final level in _energyOrder)
        if ((energyCounts[level] ?? 0) > 0 || _energy == level) level,
    ];
    final showInstrumental =
        (facets?.instrumentalCount ?? 0) > 0 || _instrumental == true;
    final showVocal = (facets?.vocalCount ?? 0) > 0 || _instrumental == false;
    final hasQuickRow =
        showInstrumental ||
        showVocal ||
        visibleEnergies.isNotEmpty ||
        _selectedTags.length >= 2;

    final facetMap = <String, int>{
      for (final item in facets?.tags ?? const <TagFacet>[])
        item.tag: item.count,
    };
    final displayTags = <TagFacet>[
      for (final selected in _selectedTags)
        if (!facetMap.containsKey(selected)) TagFacet(tag: selected, count: 0),
      ...?facets?.tags,
    ];

    final activeCount =
        _selectedTags.length +
        (_instrumental != null ? 1 : 0) +
        (_energy.isNotEmpty ? 1 : 0);
    final headerSummary = activeCount > 0
        ? '已选 $activeCount 项筛选'
        : facets != null && facets.taggedCount > 0
        ? 'AI 标签 · 已标注 ${facets.taggedCount}/${facets.totalCount} 首'
        : 'AI 标签筛选';

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(18, 2, 10, 2),
          child: Row(
            children: [
              Expanded(
                child: Text(
                  headerSummary,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: activeCount > 0
                        ? context.zero.accent
                        : context.zero.muted,
                  ),
                ),
              ),
              if (_hasActiveFilters)
                TextButton(
                  key: const Key('tag-filter-clear'),
                  style: TextButton.styleFrom(
                    visualDensity: VisualDensity.compact,
                    padding: const EdgeInsets.symmetric(horizontal: 10),
                  ),
                  onPressed: _clearFilters,
                  child: const Text('清空筛选'),
                ),
              IconButton(
                key: const Key('tag-filter-toggle'),
                tooltip: _filtersExpanded ? '收起筛选' : '展开筛选',
                visualDensity: VisualDensity.compact,
                constraints: const BoxConstraints.tightFor(
                  width: 36,
                  height: 36,
                ),
                padding: EdgeInsets.zero,
                onPressed: () =>
                    setState(() => _filtersExpanded = !_filtersExpanded),
                icon: Icon(
                  _filtersExpanded ? AppIcons.collapse : AppIcons.expand,
                  size: 18,
                ),
              ),
            ],
          ),
        ),
        if (_filtersExpanded) ...[
          if (hasQuickRow)
            SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.fromLTRB(16, 2, 16, 6),
              child: Row(
                spacing: 6,
                children: [
                  if (_selectedTags.length >= 2)
                    ActionChip(
                      key: const Key('tag-filter-match-mode'),
                      visualDensity: VisualDensity.compact,
                      materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                      backgroundColor: context.zero.accentSoft,
                      label: Text(
                        _matchAnyTag ? '任一匹配' : '全部匹配',
                        style: TextStyle(
                          fontSize: 12,
                          fontWeight: FontWeight.w600,
                          color: context.zero.accent,
                        ),
                      ),
                      onPressed: _toggleMatchAnyTag,
                    ),
                  if (showInstrumental)
                    _CompactFilterChip(
                      key: const Key('tag-filter-instrumental-true'),
                      label: (facets?.instrumentalCount ?? 0) > 0
                          ? '纯音乐 (${facets!.instrumentalCount})'
                          : '纯音乐',
                      selected: _instrumental == true,
                      onSelected: (_) => _toggleInstrumental(true),
                    ),
                  if (showVocal)
                    _CompactFilterChip(
                      key: const Key('tag-filter-instrumental-false'),
                      label: (facets?.vocalCount ?? 0) > 0
                          ? '人声 (${facets!.vocalCount})'
                          : '人声',
                      selected: _instrumental == false,
                      onSelected: (_) => _toggleInstrumental(false),
                    ),
                  for (final level in visibleEnergies)
                    _CompactFilterChip(
                      key: ValueKey('tag-filter-energy-$level'),
                      label: (energyCounts[level] ?? 0) > 0
                          ? '能量:${trackEnergyShortLabel(level)} (${energyCounts[level]})'
                          : '能量:${trackEnergyShortLabel(level)}',
                      selected: _energy == level,
                      onSelected: (_) => _toggleEnergy(level),
                    ),
                ],
              ),
            ),
          if (displayTags.isNotEmpty)
            ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 112),
              child: SingleChildScrollView(
                padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
                child: Wrap(
                  spacing: 6,
                  runSpacing: 6,
                  children: [
                    for (final facet in displayTags)
                      _CompactFilterChip(
                        key: ValueKey('tag-facet-chip-${facet.tag}'),
                        label: facet.count > 0
                            ? '${facet.tag} (${facet.count})'
                            : facet.tag,
                        selected: _selectedTags.contains(facet.tag),
                        onSelected: (_) => _toggleTag(facet.tag),
                      ),
                  ],
                ),
              ),
            ),
        ],
        const Divider(height: 1),
      ],
    );
  }

  Widget _buildResultsArea(
    BuildContext context, {
    required TagFacetsResult? facets,
    required bool facetsLoaded,
    required List<Song> queue,
    required double bottomInset,
  }) {
    if (_error.isNotEmpty && _hits.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                _error,
                key: const Key('tag-filter-error'),
                textAlign: TextAlign.center,
                style: TextStyle(color: context.zero.danger),
              ),
              const SizedBox(height: 10),
              TextButton(
                key: const Key('tag-filter-retry'),
                onPressed: _loading ? null : () => _runSearch(),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }

    if (!_hasSearchCriteria) {
      final noTagsYet = facetsLoaded && (facets?.taggedCount ?? 0) == 0;
      return Center(
        child: Padding(
          padding: EdgeInsets.fromLTRB(28, 24, 28, 24 + bottomInset),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                noTagsYet ? AppIcons.search : AppIcons.tags,
                size: 36,
                color: context.zero.muted.withValues(alpha: 0.5),
              ),
              const SizedBox(height: 10),
              Text(
                noTagsYet ? '暂无 AI 语义标签' : '输入关键词或选择标签筛选',
                key: const Key('tag-filter-idle'),
                style: TextStyle(
                  fontSize: 15,
                  fontWeight: FontWeight.w600,
                  color: context.zero.text,
                ),
              ),
              const SizedBox(height: 6),
              Text(
                noTagsYet
                    ? '当前曲库暂未标注 AI 标签，仍可直接按歌名、歌手或歌词搜索。'
                    : '支持组合多个标签、能量等级、纯音乐/人声与歌词关键词。',
                textAlign: TextAlign.center,
                style: TextStyle(
                  fontSize: 12.5,
                  color: context.zero.muted,
                  height: 1.45,
                ),
              ),
            ],
          ),
        ),
      );
    }

    if (_searched && !_loading && _hits.isEmpty) {
      return Center(
        child: Padding(
          padding: EdgeInsets.fromLTRB(28, 24, 28, 24 + bottomInset),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                '没有匹配的歌曲',
                key: const Key('tag-filter-empty'),
                style: TextStyle(
                  fontSize: 15,
                  fontWeight: FontWeight.w600,
                  color: context.zero.text,
                ),
              ),
              const SizedBox(height: 6),
              Text(
                _selectedTags.length >= 2 && !_matchAnyTag
                    ? '可以切换为「任一匹配」，或放宽关键词与筛选条件。'
                    : '试试更换关键词或清空已选筛选条件。',
                textAlign: TextAlign.center,
                style: TextStyle(fontSize: 12.5, color: context.zero.muted),
              ),
              const SizedBox(height: 14),
              FilledButton.tonal(
                key: const Key('tag-filter-empty-reset'),
                onPressed: () => _clearFilters(clearQueryToo: true),
                child: const Text('重置筛选'),
              ),
            ],
          ),
        ),
      );
    }

    final hasMore = _hits.length < _total;
    final selectedSet = _selectedTags.toSet();
    return ListView.builder(
      padding: EdgeInsets.only(bottom: 16 + bottomInset),
      itemCount: _hits.length + 1 + (hasMore ? 1 : 0),
      itemBuilder: (context, index) {
        if (index == 0) {
          return Row(
            children: [
              const Expanded(child: SongSelectionBar()),
              if (queue.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.only(right: 12),
                  child: TextButton.icon(
                    key: const Key('tag-filter-play-all'),
                    style: TextButton.styleFrom(
                      visualDensity: VisualDensity.compact,
                      padding: const EdgeInsets.symmetric(horizontal: 10),
                    ),
                    onPressed: () => _playAllHits(queue),
                    icon: const Icon(AppIcons.play, size: 15),
                    label: Text('播放全部 ($_total)'),
                  ),
                ),
            ],
          );
        }
        final hitIndex = index - 1;
        if (hitIndex >= _hits.length) {
          return Padding(
            padding: const EdgeInsets.symmetric(vertical: 12),
            child: Center(
              child: _loadingMore
                  ? const SizedBox(
                      width: 20,
                      height: 20,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    )
                  : TextButton(
                      key: const Key('tag-filter-load-more'),
                      onPressed: () => _runSearch(append: true),
                      child: const Text('加载更多'),
                    ),
            ),
          );
        }
        final hit = _hits[hitIndex];
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (hitIndex > 0)
              const Divider(height: 1, indent: 76, endIndent: 20),
            SelectableSong(
              song: hit.song,
              partCount: hit.song.partCount,
              queue: queue,
            ),
            SemanticHitMeta(
              hit: hit,
              query: _query,
              selectedTags: selectedSet,
              onTapTag: _toggleTag,
            ),
          ],
        );
      },
    );
  }
}
