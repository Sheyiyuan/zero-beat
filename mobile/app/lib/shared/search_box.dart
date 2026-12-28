import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/content_pages.dart';
import '../features/navigation.dart';
import '../features/session.dart';
import '../features/song_selection.dart';
import 'brand_mark.dart';
import 'cover_art.dart';
import 'playback.dart';

class _LocalSearchState {
  const _LocalSearchState({
    this.active = false,
    this.query = '',
    this.results = const <Song>[],
    this.loading = false,
    this.submitted = false,
    this.error = '',
  });

  final bool active;
  final String query;
  final List<Song> results;
  final bool loading;
  final bool submitted;
  final String error;

  _LocalSearchState copyWith({
    bool? active,
    String? query,
    List<Song>? results,
    bool? loading,
    bool? submitted,
    String? error,
  }) => _LocalSearchState(
    active: active ?? this.active,
    query: query ?? this.query,
    results: results ?? this.results,
    loading: loading ?? this.loading,
    submitted: submitted ?? this.submitted,
    error: error ?? this.error,
  );
}

class _LocalSearchController extends Notifier<_LocalSearchState> {
  int _generation = 0;

  @override
  _LocalSearchState build() {
    ref.watch(coreApiProvider);
    ref.onDispose(() => _generation++);
    return const _LocalSearchState();
  }

  void setActive(bool active, {String? keyword}) {
    if (state.active == active) return;
    state = state.copyWith(active: active);
    final q = (keyword ?? '').trim();
    if (active && q.isNotEmpty) {
      submit(q);
    }
  }

  void clear() {
    _generation++;
    state = state.copyWith(
      query: '',
      results: const <Song>[],
      loading: false,
      submitted: false,
      error: '',
    );
  }

  Future<void> submit(String keyword) async {
    final trimmed = keyword.trim();
    if (trimmed.isEmpty) {
      state = state.copyWith(
        query: '',
        results: const <Song>[],
        loading: false,
        submitted: true,
        error: '请输入歌曲名、歌手或关键词',
      );
      return;
    }
    final gen = ++_generation;
    state = state.copyWith(
      query: trimmed,
      loading: true,
      submitted: true,
      error: '',
    );
    try {
      final songs = await ref.read(coreApiProvider).localSearch(trimmed);
      if (gen != _generation) return;
      state = state.copyWith(
        results: songs,
        loading: false,
        submitted: true,
        error: '',
      );
    } catch (error) {
      if (gen != _generation) return;
      state = state.copyWith(
        loading: false,
        submitted: true,
        error: errorText(error),
      );
    }
  }
}

final _localSearchProvider =
    NotifierProvider<_LocalSearchController, _LocalSearchState>(
      _LocalSearchController.new,
    );

class _DraftKeywordController extends Notifier<String> {
  @override
  String build() => '';

  void set(String value) => state = value;
}

final _draftKeywordProvider = NotifierProvider<_DraftKeywordController, String>(
  _DraftKeywordController.new,
);

bool _looksLikeLink(String text) {
  final trimmed = text.trim();
  if (trimmed.isEmpty) return false;
  return RegExp(
    r'^(https?://|b23\.tv/|www\.bilibili\.com/|m\.bilibili\.com/|space\.bilibili\.com/|bilibili\.com/|music\.163\.com/|y\.music\.163\.com/|BV[0-9A-Za-z]{10}\b|netease:|bilibili:)',
    caseSensitive: false,
  ).hasMatch(trimmed);
}

/// Whether the search pane is currently showing or loading active search
/// results (online or local), used by DiscoverPage to keep sections uncluttered.
final searchResultsActiveProvider = Provider<bool>((ref) {
  final local = ref.watch(_localSearchProvider);
  if (local.active && (local.submitted || local.loading)) return true;
  final search = ref.watch(searchProvider);
  return search.submitted || search.loading;
});

/// Triggers loading the next page of online search results if available.
void loadMoreSearchResultsIfNeeded(WidgetRef ref) {
  final local = ref.read(_localSearchProvider);
  if (local.active) return;
  final search = ref.read(searchProvider);
  if (search.submitted &&
      !search.loading &&
      search.error.isEmpty &&
      search.hasMore) {
    ref.read(searchProvider.notifier).loadMore();
  }
}

class SearchBox extends ConsumerStatefulWidget {
  const SearchBox({this.semanticIdentifier, super.key});

  final String? semanticIdentifier;

  @override
  ConsumerState<SearchBox> createState() => _SearchBoxState();
}

class _SearchBoxState extends ConsumerState<SearchBox> {
  bool _expanded = false;
  bool _showLink = false;
  FocusNode? _focusNode;
  late final TextEditingController _keyword = TextEditingController();
  late final TextEditingController _link = TextEditingController();

  @override
  void initState() {
    super.initState();
    final initial = ref.read(_draftKeywordProvider);
    if (initial.isNotEmpty) {
      _keyword.text = initial;
    } else {
      final existing = ref.read(searchProvider).keyword;
      if (existing.isNotEmpty) _keyword.text = existing;
    }
    _attachFocus(ref.read(searchFocusProvider));
  }

  void _attachFocus(FocusNode node) {
    if (identical(_focusNode, node)) return;
    _focusNode?.removeListener(_onFocusChanged);
    _focusNode = node;
    node.addListener(_onFocusChanged);
    if (node.hasFocus) _expanded = true;
  }

  void _onFocusChanged() {
    if (_focusNode?.hasFocus == true && !_expanded && mounted) {
      setState(() => _expanded = true);
    }
  }

  @override
  void dispose() {
    _focusNode?.removeListener(_onFocusChanged);
    _keyword.dispose();
    _link.dispose();
    super.dispose();
  }

  Future<void> _openLink(String value) => openSearchLink(context, ref, value);

  Future<void> _submit([String? raw]) async {
    final text = (raw ?? _keyword.text).trim();
    if (_looksLikeLink(text)) {
      await _openLink(text);
      return;
    }
    final localActive = ref.read(_localSearchProvider).active;
    if (localActive) {
      await ref.read(_localSearchProvider.notifier).submit(text);
      return;
    }
    final notifier = ref.read(searchProvider.notifier);
    if (text != ref.read(searchProvider).keyword) {
      notifier.setKeyword(text);
    }
    await notifier.submit();
  }

  void _clear() {
    _keyword.clear();
    ref.read(_draftKeywordProvider.notifier).set('');
    ref.read(searchProvider.notifier).clearResults();
    ref.read(_localSearchProvider.notifier).clear();
    setState(() {});
  }

  void _collapse() {
    _clear();
    _link.clear();
    _focusNode?.unfocus();
    setState(() {
      _expanded = false;
      _showLink = false;
    });
  }

  @override
  Widget build(BuildContext context) {
    final focusNode = ref.watch(searchFocusProvider);
    _attachFocus(focusNode);
    final search = ref.watch(searchProvider);
    final localActive = ref.watch(_localSearchProvider.select((s) => s.active));
    final showingResults = ref.watch(searchResultsActiveProvider);
    final showFilters =
        _expanded ||
        focusNode.hasFocus ||
        _keyword.text.isNotEmpty ||
        showingResults ||
        _showLink;
    final showKindChips =
        !localActive && (search.source.isEmpty || search.source == 'netease');
    final isLinkDraft = _looksLikeLink(_keyword.text);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Expanded(
              child: Semantics(
                identifier: widget.semanticIdentifier,
                container: widget.semanticIdentifier != null,
                child: TextField(
                  key: const Key('search-field'),
                  focusNode: focusNode,
                  controller: _keyword,
                  decoration: InputDecoration(
                    hintText: '搜索歌曲、歌手或粘贴链接',
                    prefixIcon: const Icon(AppIcons.search, size: 20),
                    suffixIcon: _keyword.text.isEmpty
                        ? null
                        : IconButton(
                            key: const Key('search-clear'),
                            tooltip: '清空',
                            onPressed: _clear,
                            icon: const Icon(AppIcons.close, size: 18),
                          ),
                  ),
                  textInputAction: TextInputAction.search,
                  onTap: () {
                    if (!_expanded) setState(() => _expanded = true);
                  },
                  onChanged: (value) {
                    ref.read(_draftKeywordProvider.notifier).set(value);
                    setState(() {
                      if (value.isNotEmpty) _expanded = true;
                    });
                  },
                  onSubmitted: _submit,
                ),
              ),
            ),
            if (showFilters) ...[
              const SizedBox(width: 6),
              TextButton(
                key: const Key('search-cancel'),
                style: TextButton.styleFrom(
                  padding: const EdgeInsets.symmetric(horizontal: 10),
                  minimumSize: const Size(44, 44),
                  tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                ),
                onPressed: _collapse,
                child: const Text('取消'),
              ),
            ],
          ],
        ),
        if (isLinkDraft)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Material(
              color: context.zero.accentSoft,
              borderRadius: BorderRadius.circular(12),
              clipBehavior: Clip.antiAlias,
              child: InkWell(
                onTap: () => _openLink(_keyword.text),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 14,
                    vertical: 10,
                  ),
                  child: Row(
                    children: [
                      Icon(AppIcons.link, size: 16, color: context.zero.accent),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          '识别到链接，点击直接打开',
                          style: TextStyle(
                            color: context.zero.accent,
                            fontSize: 13,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ),
                      Icon(
                        AppIcons.chevronRight,
                        size: 16,
                        color: context.zero.accent,
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        AnimatedSize(
          duration: const Duration(milliseconds: 180),
          curve: Curves.easeOutCubic,
          alignment: Alignment.topCenter,
          child: showFilters
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    const SizedBox(height: 10),
                    Row(
                      children: [
                        const Expanded(child: SearchSourceChips()),
                        IconButton(
                          key: const Key('link-toggle'),
                          tooltip: _showLink ? '收起链接' : '打开链接',
                          isSelected: _showLink,
                          onPressed: () =>
                              setState(() => _showLink = !_showLink),
                          icon: const Icon(AppIcons.link, size: 20),
                        ),
                      ],
                    ),
                    if (showKindChips) ...[
                      const SizedBox(height: 6),
                      const SearchKindChips(),
                    ],
                    if (_showLink) ...[
                      const SizedBox(height: 12),
                      Row(
                        children: [
                          Expanded(
                            child: TextField(
                              key: const Key('link-field'),
                              controller: _link,
                              decoration: const InputDecoration(
                                hintText: '粘贴歌曲、歌单或主页链接',
                                prefixIcon: Icon(AppIcons.link, size: 20),
                              ),
                              onSubmitted: _openLink,
                            ),
                          ),
                          const SizedBox(width: 8),
                          FilledButton(
                            onPressed: () => _openLink(_link.text),
                            child: const Text('打开'),
                          ),
                        ],
                      ),
                    ],
                  ],
                )
              : const SizedBox.shrink(),
        ),
        if (search.linkMessage.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(
              search.linkMessage,
              key: const Key('link-message'),
              style: TextStyle(color: context.zero.warning),
            ),
          ),
      ],
    );
  }
}

/// Opens a pasted song, playlist, or profile link. Browse links get their own
/// page; everything else resolves through the search state.
Future<void> openSearchLink(
  BuildContext context,
  WidgetRef ref,
  String value,
) async {
  final api = ref.read(coreApiProvider);
  await perform(context, () async {
    final link = await api.openLink(value.trim());
    if (!context.mounted) return;
    if (link.matched && link.kind == 'browse') {
      final target = link.browseRef ?? await api.parseBrowse(value);
      if (context.mounted) {
        await openFeature(
          context,
          browseKindLabel(target.kind),
          BrowseBody(ref: target),
        );
      }
    } else {
      await ref.read(searchProvider.notifier).openLink(value, resolved: link);
    }
  });
}

/// Search source filter. Changing it reruns a submitted search.
class SearchSourceChips extends ConsumerWidget {
  const SearchSourceChips({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final onlineSource = ref.watch(searchProvider.select((s) => s.source));
    final localActive = ref.watch(_localSearchProvider.select((s) => s.active));
    final selected = localActive ? 'local' : onlineSource;

    void onSelected(String value) {
      final draft = ref.read(_draftKeywordProvider).trim();
      final fallbackKeyword = draft.isNotEmpty
          ? draft
          : ref.read(searchProvider).keyword.trim();
      if (value == 'local') {
        ref.read(searchProvider.notifier).setKind(SearchKind.valueTrack);
        ref
            .read(_localSearchProvider.notifier)
            .setActive(true, keyword: fallbackKeyword);
        return;
      }
      final wasLocal = ref.read(_localSearchProvider).active;
      ref.read(_localSearchProvider.notifier).setActive(false);
      final notifier = ref.read(searchProvider.notifier);
      if (wasLocal) {
        notifier.setSource(value);
        if (fallbackKeyword.isNotEmpty) {
          if (fallbackKeyword != ref.read(searchProvider).keyword) {
            notifier.setKeyword(fallbackKeyword);
          }
          notifier.submit();
        }
      } else {
        notifier.setSource(value);
      }
    }

    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      child: Row(
        spacing: 8,
        children: [
          for (final (label, value) in const [
            ('全部', ''),
            ('哔哩哔哩', 'bilibili'),
            ('网易云', 'netease'),
            ('本机曲库', 'local'),
          ])
            _SourceChip(
              label: label,
              value: value,
              selected: selected,
              onSelected: onSelected,
            ),
        ],
      ),
    );
  }
}

class _SourceChip extends StatelessWidget {
  const _SourceChip({
    required this.label,
    required this.value,
    required this.selected,
    required this.onSelected,
  });

  final String label;
  final String value;
  final String selected;
  final ValueChanged<String> onSelected;

  @override
  Widget build(BuildContext context) {
    return ConstrainedBox(
      constraints: const BoxConstraints(minHeight: 48),
      child: ChoiceChip(
        avatar: BrandMark.supports(value)
            ? BrandMark(source: value, size: 16)
            : value == 'local'
            ? Icon(AppIcons.local, size: 15, color: context.zero.muted)
            : null,
        labelPadding: const EdgeInsets.symmetric(horizontal: 4),
        padding: const EdgeInsets.symmetric(horizontal: 10),
        showCheckmark: false,
        label: Text(label),
        selected: selected == value,
        onSelected: (_) => onSelected(value),
      ),
    );
  }
}

/// Search content-type filter (songs / podcasts / episodes) for NetEase and
/// combined search.
class SearchKindChips extends ConsumerWidget {
  const SearchKindChips({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final selected = ref.watch(searchProvider.select((s) => s.kind));
    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      child: Row(
        spacing: 8,
        children: [
          for (final (label, kind) in const [
            ('歌曲', SearchKind.valueTrack),
            ('播客', SearchKind.valueRadio),
            ('声音', SearchKind.valueProgram),
          ])
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.discoverSearchKind(kind.value),
                child: ChoiceChip(
                  visualDensity: VisualDensity.compact,
                  materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                  labelPadding: const EdgeInsets.symmetric(horizontal: 6),
                  padding: const EdgeInsets.symmetric(horizontal: 8),
                  showCheckmark: false,
                  label: Text(label),
                  selected: selected == kind,
                  onSelected: (_) {
                    final notifier = ref.read(searchProvider.notifier);
                    final draft = ref.read(_draftKeywordProvider).trim();
                    final current = ref.read(searchProvider);
                    final keyword = draft.isNotEmpty
                        ? draft
                        : current.keyword.trim();
                    final alreadySubmitted = current.submitted;
                    notifier.setKind(kind);
                    if (!alreadySubmitted && keyword.isNotEmpty) {
                      if (keyword != ref.read(searchProvider).keyword) {
                        notifier.setKeyword(keyword);
                      }
                      notifier.submit();
                    }
                  },
                ),
              ),
            ),
        ],
      ),
    );
  }
}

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
                      ? CoverArt(cover: entry.cover, size: 48, radius: 10)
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
          if (!local.loading && local.error.isEmpty && local.results.isEmpty)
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
          if (local.results.isNotEmpty) const SongSelectionBar(),
          for (final song in local.results)
            SelectableSong(song: song, queue: local.results),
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
