part of 'session.dart';

class SearchState {
  const SearchState({
    this.keyword = '',
    this.source = '',
    this.kind = SearchKind.valueTrack,
    this.results = const <Candidate>[],
    this.typedEntries = const <BrowseEntry>[],
    this.typedHasMore = false,
    this.warning = '',
    this.error = '',
    this.linkMessage = '',
    this.loading = false,
    this.submitted = false,
    this.selectedIndex = 0,
    this.page = 1,
    this.pages = 0,
  });

  final String keyword;
  final String source;
  final SearchKind kind;
  final List<Candidate> results;
  final List<BrowseEntry> typedEntries;
  final bool typedHasMore;
  final String warning;
  final String error;
  final String linkMessage;
  final bool loading;
  final bool submitted;
  final int selectedIndex;
  final int page;
  final int pages;

  bool get isTyped => kind != SearchKind.valueTrack;

  bool get hasMore => isTyped ? typedHasMore : page < pages;

  bool get showingResults => submitted && error.isEmpty;

  Song? get selectedSong {
    if (results.isEmpty) return null;
    final index = selectedIndex.clamp(0, results.length - 1);
    return songFromTrack(results[index].track);
  }

  SearchState copy({
    String? keyword,
    String? source,
    SearchKind? kind,
    List<Candidate>? results,
    List<BrowseEntry>? typedEntries,
    bool? typedHasMore,
    String? warning,
    String? error,
    String? linkMessage,
    bool? loading,
    bool? submitted,
    int? selectedIndex,
    int? page,
    int? pages,
  }) {
    return SearchState(
      keyword: keyword ?? this.keyword,
      source: source ?? this.source,
      kind: kind ?? this.kind,
      results: results ?? this.results,
      typedEntries: typedEntries ?? this.typedEntries,
      typedHasMore: typedHasMore ?? this.typedHasMore,
      warning: warning ?? this.warning,
      error: error ?? this.error,
      linkMessage: linkMessage ?? this.linkMessage,
      loading: loading ?? this.loading,
      submitted: submitted ?? this.submitted,
      selectedIndex: selectedIndex ?? this.selectedIndex,
      page: page ?? this.page,
      pages: pages ?? this.pages,
    );
  }
}

class SearchController extends Notifier<SearchState> {
  int _generation = 0;

  @override
  SearchState build() {
    ref.watch(coreApiProvider);
    ref.onDispose(() => _generation++);
    ref.listen(sourcesProvider, (_, next) {
      if (state.source.isEmpty || next.isLoading || next.hasError) return;
      final sources = next.requireValue;
      final available = sources.any(
        (source) => source.id.value == state.source && source.has('search'),
      );
      // The derived sourceListProvider can still hold the previous capabilities.
      if (!available) _setSource('', sources);
    });
    return const SearchState();
  }

  void setKeyword(String value) {
    if (value == state.keyword) return;
    _generation++;
    state = state.copy(
      keyword: value,
      page: 1,
      pages: 0,
      results: const [],
      typedEntries: const [],
      typedHasMore: false,
      submitted: false,
      loading: false,
      error: '',
      warning: '',
    );
  }

  void setSource(String value) =>
      _setSource(value, ref.read(sourceListProvider));

  void _setSource(String value, List<SourceInfo> sources) {
    if (value == state.source) return;
    _generation++;
    final nextKind = sources.supportsTypedSearch(value)
        ? state.kind
        : SearchKind.valueTrack;
    state = state.copy(
      source: value,
      kind: nextKind,
      page: 1,
      pages: 0,
      results: const [],
      typedEntries: const [],
      typedHasMore: false,
      loading: false,
      error: '',
      warning: '',
    );
    if (state.submitted) _run(state.keyword);
  }

  void setKind(SearchKind kind) {
    if (kind == state.kind) return;
    _generation++;
    final shouldRun = state.keyword.trim().isNotEmpty && state.submitted;
    state = state.copy(
      kind: kind,
      page: 1,
      pages: 0,
      results: const [],
      typedEntries: const [],
      typedHasMore: false,
      loading: false,
      error: '',
      warning: '',
    );
    if (shouldRun) _run(state.keyword);
  }

  void select(int index) => state = state.copy(selectedIndex: index);

  void clearResults() {
    _generation++;
    state = state.copy(
      results: const [],
      typedEntries: const [],
      typedHasMore: false,
      page: 1,
      pages: 0,
      submitted: false,
      loading: false,
      error: '',
      warning: '',
    );
  }

  Future<void> submit() => _run(state.keyword);

  Future<void> retry() => _run(state.keyword, page: state.page);

  Future<void> loadMore() async {
    if (state.loading || !state.submitted || !state.hasMore) return;
    await _run(state.keyword, page: state.page + 1);
  }

  Future<void> goToPage(int page) async {
    if (state.loading || page < 1) return;
    if (state.isTyped) {
      if (page > state.page && !state.typedHasMore) return;
    } else if (page > state.pages) {
      return;
    }
    await _run(state.keyword, page: page);
  }

  Future<void> openLink(String text, {LinkView? resolved}) async {
    final trimmed = text.trim();
    if (trimmed.isEmpty) {
      state = state.copy(linkMessage: '请先粘贴链接');
      return;
    }
    final api = ref.read(coreApiProvider);
    try {
      final link = resolved ?? await api.openLink(trimmed);
      final song = link.song;
      if (link.matched && link.kind == 'track' && song != null) {
        ref.read(interruptionPolicyProvider).noteUserTransport();
        await api.play(song: song);
        state = state.copy(linkMessage: '');
        return;
      }
      final message = !link.matched
          ? '未找到可播放的歌曲'
          : link.kind == 'browse'
          ? '这是歌单或主页链接，请打开后选择歌曲。'
          : '此链接无法直接播放，请检查链接或搜索歌曲。';
      state = state.copy(linkMessage: message);
    } catch (error) {
      state = state.copy(linkMessage: errorText(error));
    }
  }

  Future<void> _run(String keyword, {int page = 1}) async {
    final trimmed = keyword.trim();
    if (trimmed.isEmpty) {
      state = state.copy(
        error: '请输入歌曲名、歌手或关键词',
        submitted: true,
        loading: false,
      );
      return;
    }
    final generation = ++_generation;
    final source = state.source;
    final kind = state.kind;
    state = state.copy(
      loading: true,
      submitted: true,
      error: '',
      keyword: trimmed,
      page: page,
    );
    try {
      final api = ref.read(coreApiProvider);
      if (kind != SearchKind.valueTrack) {
        if (api is! CoreFeatureTransport) {
          throw UnsupportedError('当前核心未提供分类搜索');
        }
        final result = await api.searchTyped(
          trimmed,
          kind: kind,
          page: page,
          source: source,
        );
        if (generation != _generation) return;
        final merged = page <= 1
            ? result.entries
            : <BrowseEntry>[...state.typedEntries, ...result.entries];
        state = state.copy(
          typedEntries: merged,
          typedHasMore: result.hasMore,
          warning: result.warning,
          error: '',
          loading: false,
          submitted: true,
          selectedIndex: 0,
        );
        return;
      }
      final view = await api.search(
        keyword: trimmed,
        page: page,
        source: source,
      );
      if (generation != _generation) return;
      state = state.copy(
        results: view.candidates,
        pages: view.pages,
        warning: view.hasWarning ? view.warning : '',
        error: '',
        loading: false,
        submitted: true,
        selectedIndex: 0,
      );
    } catch (error) {
      if (generation != _generation) return;
      state = state.copy(
        error: errorText(error),
        loading: false,
        submitted: true,
      );
    }
  }
}
