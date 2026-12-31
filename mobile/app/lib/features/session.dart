import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/providers.dart';
import '../core/developer_log.dart';
import '../shared/playback.dart';
import '../shared/sources.dart';

part 'session_library.dart';
part 'session_search.dart';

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

  /// Restarts the current track via `player.restart` so core records a replay
  /// event, falling back to `seek(0)` on older cores or minimal transports.
  Future<void> restart() async {
    _touch();
    if (_api case final CoreFeatureTransport transport) {
      final seq = ref.read(playbackClockProvider.notifier).beginSeek(0);
      try {
        await transport.featureCall('player.restart', const {});
        ref
            .read(playbackClockProvider.notifier)
            .completeSeek(seq, succeeded: true);
        return;
      } on UnsupportedError {
        ref
            .read(playbackClockProvider.notifier)
            .completeSeek(seq, succeeded: false);
      } on RpcException catch (error) {
        ref
            .read(playbackClockProvider.notifier)
            .completeSeek(seq, succeeded: false);
        if (error.code != RpcCode.methodNotFound) rethrow;
      }
    }
    await seek(0);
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

  Future<void> playSongId(String songId) {
    _touch();
    return _api.play(songId: songId);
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
