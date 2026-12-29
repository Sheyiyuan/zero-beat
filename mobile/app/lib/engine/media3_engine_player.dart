import 'dart:async';

import 'package:flutter/services.dart';

import 'engine_player.dart';

/// [EnginePlayer] backed by Android native Media3 ExoPlayer via platform channels.
///
/// Native player allocation is deferred until [open] so capability probes
/// (such as [PlaybackHost.prepare] calling [trySetFilter]) never spin up or
/// tear down an ExoPlayer instance during cold start.
class Media3EnginePlayer implements EnginePlayer {
  Media3EnginePlayer({
    MethodChannel? methodChannel,
    EventChannel? eventChannel,
  }) : _methodChannel = methodChannel ?? defaultMethodChannel,
       _eventChannel = eventChannel ?? defaultEventChannel;

  static const MethodChannel defaultMethodChannel = MethodChannel(
    'zero_beat/media3_player',
  );
  static const EventChannel defaultEventChannel = EventChannel(
    'zero_beat/media3_events',
  );

  // Share a single broadcast stream per EventChannel so overlapping player
  // subscriptions never send a premature platform cancel to the native sink.
  static final Expando<Stream<dynamic>> _sharedEventStreams =
      Expando<Stream<dynamic>>();

  static EnginePlayer create() => Media3EnginePlayer();

  final MethodChannel _methodChannel;
  final EventChannel _eventChannel;

  int? _playerId;
  Future<int>? _creating;
  bool _disposed = false;
  double _volume = 1.0;
  bool _volumeSet = false;
  double _compDb = 0.0;
  bool _compDbSet = false;
  double _speed = 1.0;
  bool _speedSet = false;
  EnginePlayerListener? _listener;
  StreamSubscription<dynamic>? _eventSubscription;

  Stream<dynamic> _eventsStream() {
    var stream = _sharedEventStreams[_eventChannel];
    if (stream == null) {
      stream = _eventChannel.receiveBroadcastStream();
      _sharedEventStreams[_eventChannel] = stream;
    }
    return stream;
  }

  Future<int> _ensureCreated() {
    if (_disposed) {
      return Future<int>.error(StateError('播放器已释放'));
    }
    final existing = _playerId;
    if (existing != null) return Future<int>.value(existing);
    final inflight = _creating;
    if (inflight != null) return inflight;

    final future = _createNative();
    _creating = future;
    return future.whenComplete(() {
      if (identical(_creating, future)) _creating = null;
    });
  }

  Future<int> _createNative() async {
    final id = await _methodChannel.invokeMethod<int>('create');
    if (id == null) {
      throw StateError('无法创建 Media3 播放器实例');
    }
    if (_disposed) {
      try {
        await _methodChannel.invokeMethod<void>('dispose', {'playerId': id});
      } catch (_) {}
      throw StateError('播放器已释放');
    }
    _playerId = id;
    _attachEvents();
    if (_volumeSet) {
      await _methodChannel.invokeMethod<void>('setVolume', {
        'playerId': id,
        'volume': _volume,
      });
      if (_disposed) {
        throw StateError('播放器已释放');
      }
    }
    if (_compDbSet) {
      await _methodChannel.invokeMethod<void>('setCompensation', {
        'playerId': id,
        'compDb': _compDb,
      });
      if (_disposed) {
        throw StateError('播放器已释放');
      }
    }
    if (_speedSet) {
      await _methodChannel.invokeMethod<void>('setSpeed', {
        'playerId': id,
        'speed': _speed,
      });
      if (_disposed) {
        throw StateError('播放器已释放');
      }
    }
    return id;
  }

  void _attachEvents() {
    if (_disposed || _eventSubscription != null || _playerId == null) return;
    _eventSubscription = _eventsStream().listen(
      _handleEvent,
      onError: (Object error) {
        if (_disposed) return;
        final listener = _listener;
        if (listener != null) {
          listener.onError('$error');
        }
      },
    );
  }

  void _handleEvent(dynamic raw) {
    if (_disposed) return;
    final listener = _listener;
    final id = _playerId;
    if (listener == null || id == null) return;
    if (raw is! Map) return;

    final eventPlayerId = (raw['playerId'] as num?)?.toInt();
    if (eventPlayerId != id) return;

    final type = raw['type'] as String?;
    switch (type) {
      case 'position':
        final positionMs = (raw['positionMs'] as num?)?.toInt() ?? 0;
        final durationMs = (raw['durationMs'] as num?)?.toInt() ?? 0;
        listener.onPosition(
          Duration(milliseconds: positionMs < 0 ? 0 : positionMs),
          Duration(milliseconds: durationMs < 0 ? 0 : durationMs),
        );
      case 'playing':
        final playing = raw['playing'] as bool?;
        if (playing != null) listener.onPlaying(playing);
      case 'buffering':
        final buffering = raw['buffering'] as bool?;
        if (buffering != null) listener.onBuffering(buffering);
      case 'completed':
        listener.onCompleted();
      case 'error':
        final message = (raw['message'] as String?)?.trim() ?? '';
        if (message.isNotEmpty) listener.onError(message);
    }
  }

  @override
  Future<void> open({
    required String url,
    required Map<String, String> headers,
    Duration? start,
    Duration? end,
    required bool play,
  }) async {
    final id = await _ensureCreated();
    if (_disposed) return;
    // Pass content://, http(s)://, file://, and local paths directly to Media3.
    // `end` is enforced by PlaybackHost on original-timeline positions.
    await _methodChannel.invokeMethod<void>('open', {
      'playerId': id,
      'url': url,
      'headers': Map<String, String>.from(headers),
      'startMs': start?.inMilliseconds,
      'play': play,
    });
  }

  @override
  Future<void> play() async {
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('play', {'playerId': id});
  }

  @override
  Future<void> pause() async {
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('pause', {'playerId': id});
  }

  @override
  Future<void> stop() async {
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('stop', {'playerId': id});
  }

  @override
  Future<void> seek(Duration position) async {
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('seek', {
      'playerId': id,
      'positionMs': position.inMilliseconds,
    });
  }

  @override
  Future<void> setVolume(double percent) async {
    final linear = (percent / 100.0).clamp(0.0, 1.0).toDouble();
    _volume = linear;
    _volumeSet = true;
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('setVolume', {
      'playerId': id,
      'volume': linear,
    });
  }

  @override
  Future<void> setSpeed(double speed) async {
    final clamped = speed.isNaN ? 1.0 : speed.clamp(0.5, 2.0).toDouble();
    _speed = clamped;
    _speedSet = true;
    final id = _playerId;
    if (_disposed || id == null) return;
    await _methodChannel.invokeMethod<void>('setSpeed', {
      'playerId': id,
      'speed': clamped,
    });
  }

  @override
  Future<bool> setCompensationDb(double db) async {
    final clamped = db.isNaN ? 0.0 : db.clamp(-20.0, 12.0).toDouble();
    _compDb = clamped;
    _compDbSet = true;
    final id = _playerId;
    if (_disposed) return false;
    if (id == null) return true;
    await _methodChannel.invokeMethod<void>('setCompensation', {
      'playerId': id,
      'compDb': clamped,
    });
    return true;
  }

  @override
  Future<bool> trySetFilter(String filter) => Future<bool>.value(false);

  @override
  void listen(EnginePlayerListener listener) {
    if (_disposed) return;
    _listener = listener;
    _attachEvents();
  }

  @override
  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    _listener = null;
    final sub = _eventSubscription;
    _eventSubscription = null;
    await sub?.cancel();

    final id = _playerId;
    _playerId = null;
    if (id != null) {
      await _methodChannel.invokeMethod<void>('dispose', {'playerId': id});
    }
  }
}
