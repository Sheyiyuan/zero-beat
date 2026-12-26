import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/providers.dart';
import '../core/developer_log.dart';
import '../shared/playback.dart';

/// Songs kept in memory for the open playlist. Further pages replace the
/// far side of this window instead of growing without a bound.
const libraryWindowSongs = 400;

String libraryWindowLabel(LibraryState library) {
  if (library.songs.isEmpty) return '0 / ${library.total} 首';
  final start = library.windowStart + 1;
  final end = library.windowStart + library.songs.length;
  if (start == 1 && end == library.total) return '${library.total} 首';
  return '$start–$end / ${library.total} 首';
}

class LibraryState {
  const LibraryState({
    this.playlists = const <Playlist>[],
    this.songs = const <Song>[],
    this.windowStart = 0,
    this.selectedPlaylistId,
    this.selectedSongId,
    this.warning = '',
    this.error = '',
    this.loading = false,
    this.refreshing = false,
    this.loaded = false,
    this.total = 0,
    this.loadingMore = false,
    this.moreError = '',
  });

  final List<Playlist> playlists;
  final List<Song> songs;

  /// Index of [songs].first in the full playlist.
  final int windowStart;
  final String? selectedPlaylistId;
  final String? selectedSongId;
  final String warning;
  final String error;
  final bool loading;
  final bool refreshing;
  final bool loaded;
  final int total;
  final bool loadingMore;
  final String moreError;
  bool get hasMore => windowStart + songs.length < total;

  bool get hasEarlier => windowStart > 0;

  bool get isEmpty => loaded && error.isEmpty && songs.isEmpty;

  Song? get selectedSong {
    for (final song in songs) {
      if (song.id == selectedSongId) return song;
    }
    return null;
  }

  LibraryState copy({
    List<Playlist>? playlists,
    List<Song>? songs,
    int? windowStart,
    bool keepWindow = true,
    String? selectedPlaylistId,
    bool keepPlaylist = true,
    String? selectedSongId,
    bool keepSong = true,
    String? warning,
    String? error,
    bool? loading,
    bool? refreshing,
    bool? loaded,
    int? total,
    bool? loadingMore,
    String? moreError,
  }) {
    return LibraryState(
      playlists: playlists ?? this.playlists,
      songs: songs ?? this.songs,
      windowStart: keepWindow
          ? (windowStart ?? this.windowStart)
          : (windowStart ?? 0),
      selectedPlaylistId: keepPlaylist
          ? (selectedPlaylistId ?? this.selectedPlaylistId)
          : selectedPlaylistId,
      selectedSongId: keepSong
          ? (selectedSongId ?? this.selectedSongId)
          : selectedSongId,
      warning: warning ?? this.warning,
      error: error ?? this.error,
      loading: loading ?? this.loading,
      refreshing: refreshing ?? this.refreshing,
      loaded: loaded ?? this.loaded,
      total: total ?? this.total,
      loadingMore: loadingMore ?? this.loadingMore,
      moreError: moreError ?? this.moreError,
    );
  }
}

class LibraryController extends Notifier<LibraryState> {
  int _generation = 0;
  bool _alive = true;
  Future<void>? _refreshInFlight;
  final Set<String> _autoHydratedRemoteIds = <String>{};
  bool _hydratingRemote = false;

  @override
  LibraryState build() {
    final api = ref.watch(coreApiProvider);
    _alive = true;
    _autoHydratedRemoteIds.clear();
    _hydratingRemote = false;
    final generation = ++_generation;
    ref.onDispose(() {
      _alive = false;
      _generation++;
    });
    Future<void>(() {
      if (_valid(generation)) _reload(api);
    });
    final changes = api.changes.listen((event) {
      if (event == "library.changed" || event == "all.changed") refresh();
    });
    ref.onDispose(changes.cancel);
    return const LibraryState(loading: true);
  }

  bool _valid(int generation) => _alive && generation == _generation;

  Future<void> reload() => _reload(ref.read(coreApiProvider));

  /// Refreshes playlists and the selected playlist without dropping the rows
  /// that are already on screen. Concurrent calls share one request so a pull
  /// gesture and a lifecycle resume cannot race each other.
  Future<void> refresh() async {
    final running = _refreshInFlight;
    if (running != null) {
      await running;
      return;
    }
    final future = reload();
    _refreshInFlight = future;
    try {
      await future;
    } finally {
      if (identical(_refreshInFlight, future)) _refreshInFlight = null;
    }
  }

  Future<void> retry() {
    final id = state.selectedPlaylistId;
    return id == null ? _reload(ref.read(coreApiProvider)) : selectPlaylist(id);
  }

  Future<void> selectPlaylist(String id) async {
    final generation = ++_generation;
    state = state.copy(
      selectedPlaylistId: id,
      keepSong: false,
      songs: [],
      windowStart: 0,
      keepWindow: false,
      total: 0,
      loading: true,
      refreshing: false,
      loaded: false,
      error: '',
      moreError: '',
      loadingMore: false,
    );
    await _loadSongs(ref.read(coreApiProvider), id, generation);
  }

  void selectSong(String id) => state = state.copy(selectedSongId: id);

  Future<void> _reload(CoreApi api) async {
    final generation = ++_generation;
    final keepContent = state.loaded;
    state = state.copy(loading: true, refreshing: keepContent, error: '');
    try {
      final lists = await api.playlists();
      if (!_valid(generation)) return;
      final playlists = lists.playlists;
      if (playlists.isEmpty) {
        state = LibraryState(warning: lists.warning, loaded: true);
        return;
      }
      final selected = playlists.any((p) => p.id == state.selectedPlaylistId)
          ? state.selectedPlaylistId!
          : playlists.first.id;
      final same = selected == state.selectedPlaylistId;
      state = state.copy(
        playlists: playlists,
        selectedPlaylistId: selected,
        keepPlaylist: false,
        keepSong: same,
        selectedSongId: null,
        songs: same ? state.songs : const <Song>[],
        windowStart: same ? state.windowStart : 0,
        keepWindow: false,
        total: same ? state.total : 0,
        warning: lists.warning,
        loading: true,
        refreshing: same && keepContent,
        loaded: same && state.loaded,
        moreError: '',
        loadingMore: false,
      );
      await _loadSongs(api, selected, generation);
      if (_valid(generation)) {
        unawaited(_hydrateUnloadedRemotePlaylists(api, playlists));
      }
    } catch (error) {
      if (_valid(generation)) {
        final message = errorText(error);
        DeveloperLog.instance.warning('曲库', '加载歌单列表失败：$message');
        if (state.refreshing && state.songs.isNotEmpty) {
          state = state.copy(
            loading: false,
            refreshing: false,
            loaded: true,
            warning: '刷新失败：$message',
          );
          return;
        }
        state = state.copy(
          loading: false,
          refreshing: false,
          loaded: true,
          error: message,
          songs: [],
          windowStart: 0,
          keepWindow: false,
        );
      }
    }
  }

  Future<void> loadMore() async {
    if (state.loadingMore ||
        !state.hasMore ||
        state.selectedPlaylistId == null) {
      return;
    }
    state = state.copy(loadingMore: true, moreError: '');
    await _loadSongs(
      ref.read(coreApiProvider),
      state.selectedPlaylistId!,
      _generation,
      append: true,
    );
  }

  Future<void> loadEarlier() async {
    if (state.loadingMore ||
        !state.hasEarlier ||
        state.selectedPlaylistId == null) {
      return;
    }
    final generation = _generation;
    final limit = state.windowStart < 200 ? state.windowStart : 200;
    final offset = state.windowStart - limit;
    state = state.copy(loadingMore: true, moreError: '');
    try {
      final page = await ref
          .read(coreApiProvider)
          .songs(
            playlistId: state.selectedPlaylistId!,
            offset: offset,
            limit: limit,
          );
      if (!_valid(generation)) return;
      final songs = [...page.songs, ...state.songs];
      final kept = songs.length > libraryWindowSongs
          ? songs.sublist(0, libraryWindowSongs)
          : songs;
      state = state.copy(
        songs: kept,
        windowStart: page.offset,
        keepWindow: false,
        total: page.total,
        loading: false,
        refreshing: false,
        loadingMore: false,
        loaded: true,
        error: '',
        moreError: '',
      );
    } catch (error) {
      if (!_valid(generation)) return;
      final message = errorText(error);
      DeveloperLog.instance.warning(
        '曲库',
        '加载前序歌曲失败 (playlist=${state.selectedPlaylistId}, offset=$offset)：$message',
      );
      state = state.copy(loadingMore: false, moreError: message);
    }
  }

  Future<void> _loadSongs(
    CoreApi api,
    String id,
    int generation, {
    bool append = false,
  }) async {
    final offset = append ? state.windowStart + state.songs.length : 0;
    try {
      final page = await api.songs(playlistId: id, offset: offset, limit: 200);
      if (!_valid(generation)) return;
      if (append && page.songs.isEmpty && offset < page.total) {
        throw StateError('曲库内容已变化，请重试');
      }
      final songs = append ? [...state.songs, ...page.songs] : page.songs;
      var start = append ? state.windowStart : page.offset;
      final kept = songs.length > libraryWindowSongs
          ? songs.sublist(songs.length - libraryWindowSongs)
          : songs;
      if (songs.length > libraryWindowSongs) {
        start += songs.length - libraryWindowSongs;
      }
      final updatedPlaylists = _withPlaylistCount(state.playlists, id, page.total);
      state = state.copy(
        playlists: updatedPlaylists,
        songs: kept,
        windowStart: start,
        keepWindow: false,
        total: page.total,
        loading: false,
        refreshing: false,
        loadingMore: false,
        loaded: true,
        error: '',
        moreError: '',
      );
    } catch (error) {
      if (!_valid(generation)) return;
      final message = errorText(error);
      DeveloperLog.instance.warning(
        '曲库',
        '${append ? '加载更多歌曲失败' : '加载歌单歌曲失败'} (playlist=$id, offset=$offset)：$message',
      );
      if (append) {
        state = state.copy(loadingMore: false, moreError: message);
        return;
      }
      if (state.refreshing && state.songs.isNotEmpty) {
        state = state.copy(
          loading: false,
          refreshing: false,
          loaded: true,
          warning: '刷新失败：$message',
        );
        return;
      }
      state = state.copy(
        loading: false,
        refreshing: false,
        loaded: true,
        error: message,
        songs: [],
        windowStart: 0,
        keepWindow: false,
      );
    }
  }

  List<Playlist>? _withPlaylistCount(
    List<Playlist> playlists,
    String id,
    int count,
  ) {
    final index = playlists.indexWhere((p) => p.id == id);
    if (index < 0 || playlists[index].count == count) return null;
    final p = playlists[index];
    final next = List<Playlist>.of(playlists);
    next[index] = Playlist(
      id: p.id,
      source: p.source,
      title: p.title,
      kind: p.kind,
      remoteId: p.remoteId,
      count: count,
      frozen: p.frozen,
      syncExcluded: p.syncExcluded,
      rootPath: p.rootPath,
      scanStatus: p.scanStatus,
      hasScanError: p.hasScanError,
      scannedAt: p.scannedAt,
      createdAt: p.createdAt,
    );
    return next;
  }

  Future<void> _hydrateUnloadedRemotePlaylists(
    CoreApi api,
    List<Playlist> playlists,
  ) async {
    if (_hydratingRemote || api is! CoreFeatureTransport) return;
    final unloaded = [
      for (final p in playlists)
        if (p.kind.value == 'remote' &&
            !p.frozen &&
            p.count == 0 &&
            !_autoHydratedRemoteIds.contains(p.id))
          p,
    ];
    if (unloaded.isEmpty) return;
    _hydratingRemote = true;
    for (final p in unloaded) {
      _autoHydratedRemoteIds.add(p.id);
    }
    var refreshedAny = false;
    try {
      await Future.wait([
        for (final p in unloaded)
          api
              .editPlaylist('refresh', p.id)
              .then((_) {
                refreshedAny = true;
              })
              .catchError((Object error) {
                DeveloperLog.instance.warning(
                  '曲库',
                  '自动同步远端歌单失败 (${p.title}, id=${p.id})：${errorText(error)}',
                );
              }),
      ]);
    } finally {
      _hydratingRemote = false;
    }
    if (refreshedAny && _alive) {
      await refresh();
    }
  }
}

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

  void setSource(String value) {
    if (value == state.source) return;
    _generation++;
    final nextKind = (value == '' || value == 'netease')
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
        final typedSource = source.isEmpty ? 'netease' : source;
        final result = await api.searchTyped(
          trimmed,
          kind: kind,
          page: page,
          source: typedSource,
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

class HelloState {
  const HelloState({this.result, this.error = ''});

  final HelloResult? result;
  final String error;
}

class HelloController extends Notifier<HelloState> {
  @override
  HelloState build() {
    return HelloState(result: ref.watch(coreApiProvider).helloResult);
  }
}

class PlayerController extends Notifier<PlayerView> {
  @override
  PlayerView build() {
    final api = ref.watch(coreApiProvider);
    var active = true;
    var fromStream = false;
    ref.onDispose(() => active = false);
    final subscription = api.states.listen((view) {
      fromStream = true;
      state = view;
    });
    ref.onDispose(subscription.cancel);
    Future<void>(() async {
      try {
        final view = await api.playerState();
        if (!active || fromStream) return;
        state = view;
      } catch (_) {}
    });
    // The handshake already carries the persisted player snapshot. Starting
    // from it avoids a visible 80% volume flash on every launch.
    return api.helloResult?.player ?? playerView();
  }

  void show(PlayerView view) => state = view;
}

class NoticeController extends Notifier<String> {
  @override
  String build() {
    final subscription = ref
        .watch(coreApiProvider)
        .notices
        .listen((text) => state = text);
    ref.listen(playerProvider, (previous, next) {
      final prev = previous?.notice ?? '';
      if (prev.isNotEmpty && next.notice != prev && state == prev) {
        state = '';
      }
    });
    ref.onDispose(subscription.cancel);
    return '';
  }

  void clear() => state = '';
}

class ConnectionController extends Notifier<bool> {
  @override
  bool build() {
    final api = ref.watch(coreApiProvider);
    final subscription = api.connections.listen(
      (connected) => state = connected,
      onDone: () => state = false,
    );
    ref.onDispose(subscription.cancel);
    return api.connected;
  }
}

class Transport {
  Transport(this.ref);

  final Ref ref;
  Future<void>? _seekLoop;
  int? _queuedSeekMs;
  int _queuedSeekSeq = 0;

  CoreApi get _api => ref.read(coreApiProvider);

  void _touch() => ref.read(interruptionPolicyProvider).noteUserTransport();

  Future<void> toggle() {
    _touch();
    return _api.toggle();
  }

  Future<void> pause() {
    _touch();
    return _api.pause();
  }

  Future<void> resume() {
    _touch();
    return _api.resume();
  }

  Future<void> next() {
    _touch();
    return _api.next();
  }

  Future<void> previous() {
    _touch();
    return _api.previous();
  }

  Future<void> seek(int positionMs) {
    _touch();
    final target = positionMs < 0 ? 0 : positionMs;
    final seq = ref.read(playbackClockProvider.notifier).beginSeek(target);
    _queuedSeekMs = target;
    _queuedSeekSeq = seq;
    _seekLoop ??= _drainSeeks();
    return _seekLoop!;
  }

  Future<void> _drainSeeks() async {
    try {
      while (_queuedSeekMs != null) {
        final target = _queuedSeekMs!;
        final seq = _queuedSeekSeq;
        _queuedSeekMs = null;
        var ok = false;
        try {
          await _api.seek(target);
          ok = true;
        } catch (_) {
          if (_queuedSeekMs == null) rethrow;
        } finally {
          ref
              .read(playbackClockProvider.notifier)
              .completeSeek(seq, succeeded: ok);
        }
      }
    } finally {
      _seekLoop = null;
    }
  }

  Future<void> setVolume(double volume) async {
    final next = volume.clamp(0.0, 1.0);
    final current = ref.read(playerProvider);
    ref.read(playerProvider.notifier).show(playerViewWithVolume(current, next));
    await _api.setVolume(next);
  }

  Future<void> bumpVolume(double delta) {
    final current = ref.read(playerProvider).snapshot.volume;
    return setVolume(current + delta);
  }

  Future<void> setPlaybackMode(String mode) {
    _touch();
    return _api.setMode(mode);
  }

  Future<void> playPlaylistSong(
    Song song,
    String playlistId,
    List<Song> loaded,
  ) async {
    _touch();
    if (_api is CoreFeatureTransport) {
      await _api.batch('play', target: song.id, playlistId: playlistId);
    } else {
      await _api.play(song: song, queue: loaded);
    }
  }

  /// Plays the whole playlist from the start. Passing the playlist id as the
  /// batch target asks the core to shuffle the first song too when shuffle
  /// mode is on, matching the TUI's play-playlist action.
  Future<void> playPlaylistFromStart(
    String playlistId,
    List<Song> loaded,
  ) async {
    _touch();
    if (_api is CoreFeatureTransport) {
      await _api.batch('play', target: playlistId, playlistId: playlistId);
      return;
    }
    var queue = loaded;
    if (queue.isEmpty) {
      final page = await _api.songs(
        playlistId: playlistId,
        offset: 0,
        limit: 200,
      );
      queue = page.songs;
    }
    if (queue.isEmpty) {
      throw StateError('歌单里还没有曲目');
    }
    await _api.play(song: queue.first, queue: queue);
  }

  Future<void> playSong(Song song, {List<Song>? context}) {
    _touch();
    return _api.play(song: song, queue: context);
  }

  Future<void> playIndex(int index) {
    _touch();
    return _api.play(queueIndex: index);
  }

  Future<void> enqueue(Song song) => _api.enqueue(song);

  Future<void> insertNext(Song song) => _api.insertNext(song);
}

final libraryProvider = NotifierProvider<LibraryController, LibraryState>(
  LibraryController.new,
);
final searchProvider = NotifierProvider<SearchController, SearchState>(
  SearchController.new,
);
final helloProvider = NotifierProvider<HelloController, HelloState>(
  HelloController.new,
);
final playerProvider = NotifierProvider<PlayerController, PlayerView>(
  PlayerController.new,
);

class PlaybackClockController extends Notifier<PlaybackClock> {
  static const _seekSettleGrace = Duration(milliseconds: 450);
  static const _seekSettleToleranceMs = 1500;

  int _seekSeq = 0;
  int? _pendingSeekMs;
  bool _seekInFlight = false;
  Timer? _seekGraceTimer;

  @override
  PlaybackClock build() {
    ref.onDispose(() {
      _seekGraceTimer?.cancel();
      _seekGraceTimer = null;
    });
    final api = ref.watch(coreApiProvider);
    final positions = api.positions.listen((clock) {
      if (_shouldHoldExternalPosition(clock.positionMs)) {
        if (clock.durationMs != state.durationMs) {
          state = PlaybackClock(
            positionMs: state.positionMs,
            durationMs: clock.durationMs,
          );
        }
        return;
      }
      if (clock == state) return;
      state = clock;
    });
    ref.onDispose(positions.cancel);
    ref.listen(playerProvider, (previous, next) {
      final before = previous?.snapshot;
      final snap = next.snapshot;
      final trackChanged =
          before != null &&
          (before.current?.id != snap.current?.id ||
              previous?.playbackId != next.playbackId);
      if (trackChanged) {
        _clearPendingSeek();
      }
      final moved =
          before == null ||
          trackChanged ||
          before.state != snap.state ||
          before.positionMs != snap.positionMs ||
          before.durationMs != snap.durationMs;
      if (!moved) return;
      if (_shouldHoldExternalPosition(snap.positionMs)) {
        if (snap.durationMs != state.durationMs) {
          state = PlaybackClock(
            positionMs: state.positionMs,
            durationMs: snap.durationMs,
          );
        }
        return;
      }
      final clock = PlaybackClock(
        positionMs: snap.positionMs,
        durationMs: snap.durationMs,
      );
      if (clock == state) return;
      state = clock;
    });
    final snap = ref.read(playerProvider).snapshot;
    return PlaybackClock(
      positionMs: snap.positionMs,
      durationMs: snap.durationMs,
    );
  }

  /// Optimistically updates the clock on seek and holds stale incoming ticks
  /// until the latest seek settles so rapid paused/idle seeks never roll back.
  int beginSeek(int positionMs) {
    final seq = ++_seekSeq;
    _seekGraceTimer?.cancel();
    _seekGraceTimer = null;
    _pendingSeekMs = positionMs;
    _seekInFlight = true;
    final next = PlaybackClock(
      positionMs: positionMs,
      durationMs: state.durationMs,
    );
    if (next != state) {
      state = next;
    }
    return seq;
  }

  void completeSeek(int seq, {required bool succeeded}) {
    if (seq != _seekSeq) return;
    _seekInFlight = false;
    _seekGraceTimer?.cancel();
    if (!succeeded) {
      _clearPendingSeek();
      final snap = ref.read(playerProvider).snapshot;
      state = PlaybackClock(
        positionMs: snap.positionMs,
        durationMs: snap.durationMs,
      );
      return;
    }
    _seekGraceTimer = Timer(_seekSettleGrace, _clearPendingSeek);
  }

  bool _shouldHoldExternalPosition(int incomingMs) {
    final pending = _pendingSeekMs;
    if (pending == null) return false;
    if (_seekInFlight) return true;
    if ((incomingMs - pending).abs() <= _seekSettleToleranceMs) {
      _clearPendingSeek();
      return false;
    }
    return true;
  }

  void _clearPendingSeek() {
    _seekGraceTimer?.cancel();
    _seekGraceTimer = null;
    _pendingSeekMs = null;
    _seekInFlight = false;
  }
}

final playbackClockProvider =
    NotifierProvider<PlaybackClockController, PlaybackClock>(
      PlaybackClockController.new,
    );
final noticeProvider = NotifierProvider<NoticeController, String>(
  NoticeController.new,
);
final connectionProvider = NotifierProvider<ConnectionController, bool>(
  ConnectionController.new,
);
final transportProvider = Provider<Transport>((ref) => Transport(ref));
