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
import '../features/tag_filter_page.dart';
import 'brand_mark.dart';
import 'cover_art.dart';
import 'playback.dart';
import 'sources.dart';

part 'search_box_chips.dart';
part 'search_box_results.dart';

class _LocalSearchState {
  const _LocalSearchState({
    this.active = false,
    this.query = '',
    this.hits = const <SemanticSearchHit>[],
    this.loading = false,
    this.submitted = false,
    this.error = '',
  });

  final bool active;
  final String query;
  final List<SemanticSearchHit> hits;
  final bool loading;
  final bool submitted;
  final String error;

  List<Song> get results => [for (final hit in hits) hit.song];

  _LocalSearchState copyWith({
    bool? active,
    String? query,
    List<SemanticSearchHit>? hits,
    bool? loading,
    bool? submitted,
    String? error,
  }) => _LocalSearchState(
    active: active ?? this.active,
    query: query ?? this.query,
    hits: hits ?? this.hits,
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
      hits: const <SemanticSearchHit>[],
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
        hits: const <SemanticSearchHit>[],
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
      final api = ref.read(coreApiProvider);
      List<SemanticSearchHit> hits;
      if (api is CoreFeatureTransport) {
        try {
          hits = (await api.searchSemantic(query: trimmed, limit: 50)).items;
        } on UnsupportedError {
          hits = _wrapPlainSongs(await api.localSearch(trimmed));
        } on RpcException catch (error) {
          if (error.code == RpcCode.methodNotFound) {
            hits = _wrapPlainSongs(await api.localSearch(trimmed));
          } else {
            rethrow;
          }
        }
      } else {
        hits = _wrapPlainSongs(await api.localSearch(trimmed));
      }
      if (gen != _generation) return;
      state = state.copyWith(
        hits: hits,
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

  static List<SemanticSearchHit> _wrapPlainSongs(List<Song> songs) => [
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

bool looksLikeSourceLink(String text, List<SourceInfo> sources) {
  final input = text.trim().toLowerCase();
  if (input.startsWith('https://') || input.startsWith('http://')) return true;
  final host = Uri.tryParse('https://$input')?.host ?? '';
  for (final source in sources) {
    if (input.startsWith('${source.id.value.toLowerCase()}:')) return true;
    for (final raw in source.urlHints) {
      final hint = raw.trim().toLowerCase();
      if (hint.isEmpty) continue;
      if (host == hint ||
          host.endsWith('.$hint') ||
          (hint.contains(RegExp('[:/]')) && input.startsWith(hint))) {
        return true;
      }
    }
  }
  return false;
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
    if (looksLikeSourceLink(text, ref.read(sourceListProvider))) {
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
    final sources = ref.watch(sourceListProvider);
    final showKindChips =
        !localActive && sources.supportsTypedSearch(search.source);
    final isLinkDraft = looksLikeSourceLink(_keyword.text, sources);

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
                    if (localActive) ...[
                      const SizedBox(height: 6),
                      Align(
                        alignment: Alignment.centerLeft,
                        child: ActionChip(
                          key: const Key('search-local-tag-filter'),
                          visualDensity: VisualDensity.compact,
                          materialTapTargetSize:
                              MaterialTapTargetSize.shrinkWrap,
                          avatar: Icon(
                            AppIcons.tags,
                            size: 14,
                            color: context.zero.accent,
                          ),
                          label: const Text('按标签筛选'),
                          onPressed: () => openTagFilterPage(
                            context,
                            initialQuery: _keyword.text.trim(),
                          ),
                        ),
                      ),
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
