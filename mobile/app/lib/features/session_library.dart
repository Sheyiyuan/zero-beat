part of 'session.dart';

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
