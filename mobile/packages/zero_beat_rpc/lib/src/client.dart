import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:zero_beat_core/zero_beat_core.dart';

import 'api.dart';
import 'features.dart';
import 'engine_host.dart';
import 'envelope.dart';
import 'ffi_loader.dart';
import 'log.dart';
import 'methods.dart';
import 'models.dart';
import 'outbox.dart';

export 'log.dart';

part 'native_core.dart';
part 'client_transport.dart';

const int _maxSafeInteger = 9007199254740991;

/// NDJSON JSON-RPC client. Odd request ids. Engine events are sent by the host
/// through [sendEnginePosition], [sendEngineState], [sendEngineEnded], and
/// [sendEngineFailed]. UI playback state comes only from [states] and [playerState].
class RpcClient implements CoreApi, CoreFeatureTransport {
  final _changes = StreamController<String>.broadcast();
  @override
  Stream<String> get changes => _changes.stream;
  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) => _call(method, params, (v) => v);
  RpcClient({
    required Socket socket,
    required this.host,
    int queueLimit = 64,
    this.holdWrites,
    this.onLog,
    this.slowThreshold = const Duration(milliseconds: 3000),
  }) : _socket = socket,
       _outbox = FrameOutbox(limit: queueLimit) {
    _subscription = _socket.listen(
      (data) => _onData(data),
      onError: (Object error) {
        unawaited(_drop(reason: 'socket 错误: $error'));
      },
      onDone: () {
        unawaited(_drop(reason: '对端关闭连接 (EOF)'));
      },
    );
    unawaited(_pump());
  }

  final EngineHost host;
  final Socket _socket;
  final FrameOutbox _outbox;
  final void Function(RpcLogEvent event)? onLog;
  final Duration slowThreshold;
  final Map<int, Completer<RpcMessage>> _pending = {};
  final StreamController<PlayerView> _states =
      StreamController<PlayerView>.broadcast();
  final StreamController<PlaybackClock> _positions =
      StreamController<PlaybackClock>.broadcast();
  final StreamController<String> _notices =
      StreamController<String>.broadcast();
  final List<int> _buffer = [];
  final _connections = StreamController<bool>.broadcast();
  HelloResult? _helloResult;
  Future<void>? _closing;

  @override
  HelloResult? get helloResult => _helloResult;

  @override
  Stream<bool> get connections => _connections.stream;

  late final StreamSubscription<List<int>> _subscription;

  /// Test hook. While this is incomplete the write pump does not drain.
  Completer<void>? holdWrites;

  bool _alive = true;
  bool _connected = false;
  bool _dropping = false;
  int _next = 1;
  String? _playbackId;
  Completer<void>? _wake;

  @override
  bool get connected => _connected;

  @override
  Stream<PlayerView> get states => _states.stream;

  @override
  Stream<PlaybackClock> get positions => _positions.stream;

  @override
  Stream<String> get notices => _notices.stream;

  @override
  Future<HelloResult> hello({
    required String token,
    required String platform,
    required List<String> engineCapabilities,
  }) async {
    final result = await _call(RpcMethod.hello, {
      'token': token,
      'api': rpcApiVersion,
      'repo': rpcRepoVersion,
      'client_version': rpcClientVersion,
      'platform': platform,
      'engine_capabilities': engineCapabilities,
    }, HelloResult.fromJson);
    if (result.api != rpcApiVersion) {
      await _drop();
      throw RpcException(RpcCode.version, '需要升级客户端', data: {'api': result.api});
    }
    _helloResult = result;
    _connected = true;
    _connections.add(true);
    _playbackId = result.player.playbackId;
    if (!_states.isClosed) _states.add(result.player);
    return result;
  }

  @override
  Future<void> cancel(int rpcId) => _void(RpcMethod.cancel, {'rpc_id': rpcId});

  @override
  Future<PlaylistList> playlists() =>
      _call(RpcMethod.playlists, const {}, PlaylistList.fromJson);

  @override
  Future<SongPage> songs({
    required String playlistId,
    required int offset,
    required int limit,
  }) => _call(RpcMethod.songs, {
    'playlist_id': playlistId,
    'offset': offset,
    'limit': limit,
  }, SongPage.fromJson);

  @override
  Future<SearchView> search({
    required String keyword,
    required int page,
    String source = '',
  }) => _call(RpcMethod.search, {
    'keyword': keyword,
    'page': page,
    'source': source,
  }, SearchView.fromJson);

  @override
  Future<LinkView> openLink(String text) =>
      _call(RpcMethod.openLink, {'text': text}, LinkView.fromJson);

  @override
  Future<Accepted> play({
    String songId = '',
    Song? song,
    List<Song>? queue,
    int queueIndex = -1,
    int startAtMs = 0,
  }) {
    final params = <String, Object?>{
      'song_id': songId,
      'queue_index': queueIndex,
      'start_at_ms': startAtMs,
    };
    if (song != null) params['song'] = song.toJson();
    if (queue != null && queue.isNotEmpty) {
      params['queue'] = [for (final item in queue) item.toJson()];
    }
    return _call(RpcMethod.play, params, Accepted.fromJson);
  }

  @override
  Future<Accepted> toggle() =>
      _call(RpcMethod.toggle, const {}, Accepted.fromJson);

  @override
  Future<void> pause() => _void(RpcMethod.pause);

  @override
  Future<void> stop() => _void(RpcMethod.stop);

  @override
  Future<void> resume() => _void(RpcMethod.resume);

  @override
  Future<Accepted> next() => _call(RpcMethod.next, const {}, Accepted.fromJson);

  @override
  Future<Accepted> previous() =>
      _call(RpcMethod.previous, const {}, Accepted.fromJson);

  @override
  Future<void> seek(int positionMs) =>
      _void(RpcMethod.seek, {'position_ms': positionMs});

  @override
  Future<void> setVolume(double volume) =>
      _void(RpcMethod.volume, {'volume': volume});

  @override
  Future<void> setMode(String mode) => _void(RpcMethod.mode, {'mode': mode});

  @override
  Future<int> enqueue(Song song) => _call(RpcMethod.enqueue, {
    'song': song.toJson(),
  }, (json) => (json['index'] as num?)?.toInt() ?? 0);

  @override
  Future<int> insertNext(Song song) => _call(RpcMethod.insertNext, {
    'song': song.toJson(),
  }, (json) => (json['index'] as num?)?.toInt() ?? 0);

  @override
  Future<void> removeQueueAt(int index) =>
      _void(RpcMethod.queueRemove, {'index': index});

  @override
  Future<void> moveQueue(int index, int delta) =>
      _void(RpcMethod.queueMove, {'index': index, 'delta': delta});

  @override
  Future<void> clearQueue() => _void(RpcMethod.queueClear);

  @override
  Future<PlayerView> playerState() =>
      _call(RpcMethod.playerState, const {}, PlayerView.fromJson);

  @override
  Future<void> quit() => _void(RpcMethod.quit);

  @override
  Future<void> close() => _drop();

  void sendEnginePosition({
    required String playbackId,
    required int seq,
    required int positionMs,
    required int durationMs,
  }) {
    _emit(
      RpcMethod.enginePosition,
      {
        'playback_id': playbackId,
        'seq': seq,
        'position_ms': positionMs,
        'duration_ms': durationMs,
      },
      position: true,
      playbackId: playbackId,
      seq: seq,
    );
  }

  void sendEngineState({
    required String playbackId,
    required int seq,
    required String state,
    required int positionMs,
    required int durationMs,
  }) {
    _emit(RpcMethod.engineState, {
      'playback_id': playbackId,
      'seq': seq,
      'state': state,
      'position_ms': positionMs,
      'duration_ms': durationMs,
    }, playbackId: playbackId);
  }

  void sendEngineEnded({
    required String playbackId,
    required int seq,
    required int positionMs,
    required int durationMs,
  }) {
    _emit(
      RpcMethod.engineEnded,
      {
        'playback_id': playbackId,
        'seq': seq,
        'position_ms': positionMs,
        'duration_ms': durationMs,
      },
      terminal: true,
      playbackId: playbackId,
    );
  }

  void sendEngineFailed({
    required String playbackId,
    required int seq,
    required String error,
    int positionMs = 0,
    int durationMs = 0,
  }) {
    _emit(
      RpcMethod.engineFailed,
      {
        'playback_id': playbackId,
        'seq': seq,
        'position_ms': positionMs,
        'duration_ms': durationMs,
        'error': error,
      },
      terminal: true,
      playbackId: playbackId,
    );
  }

  Future<T> _call<T>(
    String method,
    Map<String, Object?> params,
    T Function(Map<String, Object?> json) decode,
  ) async {
    if (!_alive) throw RpcException(RpcCode.closed, '连接已断开');
    final id = _allocateId();
    final completer = Completer<RpcMessage>();
    _pending[id] = completer;
    final watch = Stopwatch()..start();
    final timeout = timeoutFor(method);
    final timer = Timer(timeout, () {
      final pending = _pending.remove(id);
      if (pending == null || pending.isCompleted) return;
      _log(
        RpcLogEvent(
          kind: RpcLogKind.callTimeout,
          method: method,
          elapsedMs: watch.elapsedMilliseconds,
          code: RpcCode.cancelled,
          message: '客户端等待超时 (${timeout.inSeconds}s)',
        ),
      );
      pending.completeError(RpcException(RpcCode.cancelled, '已取消'));
      if (_alive) {
        _emit(RpcMethod.cancel, {'rpc_id': id}, id: _allocateId());
      }
    });
    if (!_emit(method, params, id: id)) {
      timer.cancel();
      _pending.remove(id);
      throw RpcException(RpcCode.closed, '连接已断开');
    }
    try {
      final message = await completer.future;
      final error = message.error;
      if (error != null) {
        _log(
          RpcLogEvent(
            kind: RpcLogKind.callError,
            method: method,
            elapsedMs: watch.elapsedMilliseconds,
            code: error.code,
            message: error.message,
          ),
        );
        if (error.code == RpcCode.version) await _drop();
        throw error;
      }
      final result = decode(objectOf(message.result, method));
      final elapsedMs = watch.elapsedMilliseconds;
      if (elapsedMs >= slowThreshold.inMilliseconds) {
        _log(
          RpcLogEvent(
            kind: RpcLogKind.callSlow,
            method: method,
            elapsedMs: elapsedMs,
            message: '响应较慢 (${elapsedMs}ms)',
          ),
        );
      }
      return result;
    } finally {
      timer.cancel();
    }
  }

  void _log(RpcLogEvent event) {
    final callback = onLog;
    if (callback == null) return;
    try {
      callback(event);
    } catch (_) {}
  }

  Future<void> _void(String method, [Map<String, Object?> params = const {}]) {
    return _call<bool>(method, params, (_) => true);
  }

  int _allocateId() {
    final id = _next;
    _next += 2;
    if (_next <= 0 || _next > _maxSafeInteger) _next = 1;
    return id;
  }

  bool _emit(
    String method,
    Map<String, Object?> params, {
    int? id,
    bool position = false,
    bool terminal = false,
    String playbackId = '',
    int seq = 0,
  }) {
    if (!_alive) return false;
    final body = <String, Object?>{
      'jsonrpc': '2.0',
      'method': method,
      'params': params,
    };
    if (id != null) body['id'] = id;
    return _enqueue(
      '${jsonEncode(body)}\n',
      position: position,
      terminal: terminal,
      playbackId: playbackId,
      seq: seq,
    );
  }

  void _reply(int id, Object? result, RpcException? error) {
    if (!_alive) return;
    final body = <String, Object?>{'jsonrpc': '2.0', 'id': id};
    if (error != null) {
      body['error'] = {
        'code': error.code,
        'message': error.message,
        'data': error.data,
      };
    } else {
      body['result'] = result ?? <String, Object?>{};
    }
    _enqueue('${jsonEncode(body)}\n');
  }

  bool _enqueue(
    String payload, {
    bool position = false,
    bool terminal = false,
    String playbackId = '',
    int seq = 0,
  }) {
    final ok = _outbox.add(
      OutboundFrame(
        payload,
        position: position,
        terminal: terminal,
        playbackId: playbackId,
        seq: seq,
      ),
    );
    if (!ok) {
      unawaited(_drop(reason: '发送队列溢出'));
      return false;
    }
    _wakePump();
    return true;
  }
}
