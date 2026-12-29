part of 'client.dart';

extension _RpcClientTransport on RpcClient {
  Future<void> _pump() async {
    while (_alive) {
      final hold = holdWrites;
      if (hold != null && !hold.isCompleted) {
        await hold.future;
        continue;
      }
      final frame = _outbox.pop();
      if (frame == null) {
        final wake = Completer<void>();
        _wake = wake;
        if (_outbox.items.isNotEmpty) continue;
        await wake.future;
        continue;
      }
      try {
        _socket.add(utf8.encode(frame.payload));
        await _socket.flush();
      } catch (error) {
        await _drop(reason: 'socket 写入失败: $error');
        return;
      }
    }
  }

  void _wakePump() {
    final wake = _wake;
    _wake = null;
    if (wake != null && !wake.isCompleted) wake.complete();
  }

  void _onData(List<int> data) {
    if (!_alive) return;
    // The 16 KiB hello cap applies to the server's pre-auth request read. The
    // hello response already contains the full player snapshot (which grows
    // with the restored queue), so inbound lines use the normal 8 MiB limit.
    const limit = rpcMaxFrameBytes;
    for (final byte in data) {
      if (byte == 10) {
        var text = utf8.decode(_buffer);
        _buffer.clear();
        if (text.endsWith('\r')) text = text.substring(0, text.length - 1);
        if (text.isNotEmpty) _onLine(text);
        if (!_alive) return;
        continue;
      }
      _buffer.add(byte);
      if (_buffer.length > limit) {
        unawaited(_drop(reason: '单帧大小超限'));
        return;
      }
    }
  }

  void _onLine(String line) {
    final RpcMessage message;
    try {
      message = RpcMessage.parseLine(line);
    } catch (_) {
      unawaited(_drop(reason: '响应帧解析失败'));
      return;
    }
    final method = message.method;
    if (method != null && method.startsWith('engine.') && message.id != null) {
      unawaited(_answer(message));
      return;
    }
    if (message.isResponse) {
      final pending = _pending.remove(message.id);
      if (pending != null && !pending.isCompleted) pending.complete(message);
      return;
    }
    if (method == RpcMethod.playerState) {
      try {
        final view = PlayerView.fromJson(objectOf(message.params, method!));
        _playbackId = view.playbackId;
        if (!_states.isClosed) _states.add(view);
      } catch (_) {}
      return;
    }
    if (method == RpcMethod.playerPosition) {
      try {
        final params = objectOf(message.params, method!);
        final clock = PlaybackClock(
          positionMs: (params['position_ms'] as num?)?.toInt() ?? 0,
          durationMs: (params['duration_ms'] as num?)?.toInt() ?? 0,
        );
        if (!_positions.isClosed) _positions.add(clock);
      } catch (_) {}
      return;
    }
    if (method != null && method.endsWith('.changed')) {
      if (!_changes.isClosed) _changes.add(method);
      return;
    }
    if (method == RpcMethod.notice) {
      try {
        final text =
            objectOf(message.params, method!)['text']?.toString() ?? '';
        if (text.isNotEmpty && !_notices.isClosed) _notices.add(text);
      } catch (_) {}
    }
  }

  Future<void> _answer(RpcMessage message) async {
    try {
      final result = await _dispatchEngine(
        message.method!,
        objectOf(message.params, message.method!),
      );
      _reply(message.id!, result, null);
    } on RpcException catch (error) {
      _reply(message.id!, null, error);
    } catch (_) {
      _reply(message.id!, null, RpcException(RpcCode.internal, '内部错误'));
    }
  }

  Future<Object?> _dispatchEngine(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case RpcMethod.engineLoad:
        final request = EngineLoad.fromJson(params);
        _playbackId = request.playbackId;
        await host.load(request);
        return {'accepted': true, 'playback_id': request.playbackId};
      case RpcMethod.enginePause:
        final id = params['playback_id']?.toString() ?? '';
        await host.pause(id);
        return <String, Object?>{};
      case RpcMethod.engineResume:
        final id = params['playback_id']?.toString() ?? '';
        await host.resume(id);
        return <String, Object?>{};
      case RpcMethod.engineStop:
        final id = params['playback_id']?.toString() ?? '';
        await host.stop(id);
        if (_playbackId == id) _playbackId = null;
        return <String, Object?>{};
      case RpcMethod.engineSeek:
        await host.seek(
          params['playback_id']?.toString() ?? '',
          (params['position_ms'] as num?)?.toInt() ?? 0,
        );
        return <String, Object?>{};
      case RpcMethod.engineVolume:
        await host.volume(
          params['playback_id']?.toString() ?? '',
          (params['volume'] as num?)?.toDouble() ?? 0,
        );
        return <String, Object?>{};
      case RpcMethod.engineComp:
        await host.compensation(
          params['playback_id']?.toString() ?? '',
          (params['comp_db'] as num?)?.toDouble() ?? 0,
        );
        return <String, Object?>{};
      case RpcMethod.engineAutoGain:
        await host.autoGain(
          params['playback_id']?.toString() ?? '',
          params['enabled'] == true,
        );
        return <String, Object?>{};
      case RpcMethod.engineSpeed:
        await host.speed(
          params['playback_id']?.toString() ?? '',
          (params['speed'] as num?)?.toDouble() ?? 1.0,
        );
        return <String, Object?>{};
      case RpcMethod.engineState:
        return host.reportState().toJson();
      default:
        throw RpcException(RpcCode.methodNotFound, '未知方法');
    }
  }

  Future<void> _drop({String? reason}) =>
      _closing ??= _dropOnce(reason: reason);

  Future<void> _dropOnce({String? reason}) async {
    if (_dropping) return;
    _dropping = true;
    _alive = false;
    _connected = false;
    if (reason != null && reason.isNotEmpty) {
      _log(RpcLogEvent(kind: RpcLogKind.socketDrop, message: reason));
    }
    _connections.add(false);
    _outbox.items.clear();
    final pending = Map<int, Completer<RpcMessage>>.of(_pending);
    _pending.clear();
    for (final completer in pending.values) {
      if (!completer.isCompleted) {
        completer.completeError(RpcException(RpcCode.closed, '连接已断开'));
      }
    }
    final hold = holdWrites;
    if (hold != null && !hold.isCompleted) hold.complete();
    _wakePump();
    final playbackId = _playbackId;
    _playbackId = null;
    try {
      await _subscription.cancel();
    } catch (_) {}
    try {
      await _socket.close();
    } catch (_) {}
    if (playbackId != null && playbackId.isNotEmpty) {
      try {
        await host.stop(playbackId);
      } catch (_) {}
    }
    if (!_changes.isClosed) await _changes.close();
    if (!_connections.isClosed) await _connections.close();
    if (!_states.isClosed) await _states.close();
    if (!_positions.isClosed) await _positions.close();
    if (!_notices.isClosed) await _notices.close();
  }
}
