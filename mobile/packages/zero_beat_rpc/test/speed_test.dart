import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:test/test.dart';
import 'package:zero_beat_rpc/client.dart';
import 'package:zero_beat_rpc/engine_host.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

class _RecordingHost implements EngineHost {
  final List<(String, double)> speeds = [];
  final List<EngineLoad> loads = [];

  @override
  List<String> get capabilities => const ['clip'];

  @override
  Future<void> load(EngineLoad request) async {
    loads.add(request);
  }

  @override
  Future<void> pause(String playbackId) async {}

  @override
  Future<void> resume(String playbackId) async {}

  @override
  Future<void> stop(String playbackId) async {}

  @override
  Future<void> seek(String playbackId, int positionMs) async {}

  @override
  Future<void> volume(String playbackId, double volume) async {}

  @override
  Future<void> compensation(String playbackId, double compDb) async {}

  @override
  Future<void> autoGain(String playbackId, bool enabled) async {}

  @override
  Future<void> speed(String playbackId, double speed) async {
    speeds.add((playbackId, speed));
  }

  @override
  EngineReport reportState() => EngineReport(
    playbackId: null,
    seq: 0,
    state: 'idle',
    positionMs: 0,
    durationMs: 0,
  );
}

class _SpeedFeatureApi implements CoreApi, CoreFeatureTransport {
  final List<(String, Map<String, Object?>)> calls = [];
  Map<String, Object?> Function(Map<String, Object?> params)? responder;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    calls.add((method, params));
    if (responder != null) return responder!(params);
    return {'speed': params['speed']};
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

class _LineReader {
  _LineReader(Socket socket) {
    _sub = socket.listen((data) {
      _buf.addAll(data);
      _drain();
    });
  }

  final List<int> _buf = [];
  final List<Completer<String>> _waiters = [];
  late final StreamSubscription<List<int>> _sub;

  Future<String> next() {
    final c = Completer<String>();
    _waiters.add(c);
    _drain();
    return c.future;
  }

  void _drain() {
    while (_waiters.isNotEmpty) {
      final nl = _buf.indexOf(10);
      if (nl < 0) return;
      final line = utf8.decode(_buf.sublist(0, nl));
      _buf.removeRange(0, nl + 1);
      _waiters.removeAt(0).complete(line);
    }
  }

  Future<void> cancel() => _sub.cancel();
}

Map<String, Object?> _emptySnapshotJson() => {
  'queue': const <Object>[],
  'index': 0,
  'current': null,
  'state': 'idle',
  'position_ms': 0,
  'duration_ms': 0,
  'mode': 'list_loop',
  'volume': 0.8,
  'comp_db': 0,
  'song_comp_db': 0,
  'auto_gain': false,
  'muted': false,
  'awaiting': false,
  'request_id': 0,
  'quality': 'auto',
};

void main() {
  test('PlayerView parses speed and defaults to 1.0', () {
    final custom = PlayerView.fromJson({
      'playback_id': 'pb-1',
      'play_when_ready': true,
      'notice': '',
      'notice_level': '',
      'speed': 1.5,
      'snapshot': _emptySnapshotJson(),
    });
    expect(custom.speed, 1.5);

    final intSpeed = PlayerView.fromJson({
      'playback_id': 'pb-2',
      'play_when_ready': true,
      'notice': '',
      'notice_level': '',
      'speed': 2,
      'snapshot': _emptySnapshotJson(),
    });
    expect(intSpeed.speed, 2.0);

    final missing = PlayerView.fromJson({
      'playback_id': null,
      'play_when_ready': false,
      'notice': '',
      'notice_level': '',
      'snapshot': _emptySnapshotJson(),
    });
    expect(missing.speed, 1.0);
  });

  test('EngineLoad parses speed and defaults to 1.0', () {
    final base = {
      'playback_id': 'pb-load',
      'url': 'https://example.test/track.mp3',
      'headers': <String, Object?>{},
      'codec': 'mp3',
      'duration_ms': 120000,
      'quality': 'auto',
      'clip_start_ms': 0,
      'clip_end_ms': 0,
      'start_at_ms': 0,
      'play_when_ready': true,
      'volume': 0.8,
      'comp_db': 0,
      'auto_gain': false,
    };

    final withSpeed = EngineLoad.fromJson({...base, 'speed': 1.25});
    expect(withSpeed.speed, 1.25);

    final withoutSpeed = EngineLoad.fromJson(base);
    expect(withoutSpeed.speed, 1.0);
  });

  test('RpcClient dispatches engine.speed and engine.load speed to EngineHost', () async {
    final server = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
    addTearDown(server.close);

    final accepted = server.first;
    final socket = await Socket.connect(InternetAddress.loopbackIPv4, server.port);
    final peer = await accepted;
    final reader = _LineReader(peer);
    addTearDown(() async {
      await reader.cancel();
      await peer.close();
    });

    final host = _RecordingHost();
    final client = RpcClient(socket: socket, host: host);
    addTearDown(client.close);

    // Dispatch engine.load with explicit speed.
    peer.write(
      '${jsonEncode({
        'jsonrpc': '2.0',
        'id': 2,
        'method': RpcMethod.engineLoad,
        'params': {
          'playback_id': 'pb-speed',
          'url': 'https://example.test/audio.mp3',
          'headers': <String, Object?>{},
          'codec': 'mp3',
          'duration_ms': 60000,
          'quality': 'auto',
          'clip_start_ms': 0,
          'clip_end_ms': 0,
          'start_at_ms': 0,
          'play_when_ready': true,
          'volume': 0.8,
          'comp_db': 0,
          'auto_gain': false,
          'speed': 1.75,
        },
      })}\n',
    );
    final loadReply = jsonDecode(await reader.next()) as Map;
    expect(loadReply['id'], 2);
    expect(loadReply['error'], isNull);
    expect(host.loads, hasLength(1));
    expect(host.loads.single.speed, 1.75);

    // Dispatch engine.speed.
    peer.write(
      '${jsonEncode({
        'jsonrpc': '2.0',
        'id': 4,
        'method': RpcMethod.engineSpeed,
        'params': {'playback_id': 'pb-speed', 'speed': 0.75},
      })}\n',
    );
    final speedReply = jsonDecode(await reader.next()) as Map;
    expect(speedReply['id'], 4);
    expect(speedReply['error'], isNull);
    expect(host.speeds, [('pb-speed', 0.75)]);

    // Dispatch engine.speed without speed field defaults to 1.0.
    peer.write(
      '${jsonEncode({
        'jsonrpc': '2.0',
        'id': 6,
        'method': RpcMethod.engineSpeed,
        'params': {'playback_id': 'pb-speed'},
      })}\n',
    );
    final defaultReply = jsonDecode(await reader.next()) as Map;
    expect(defaultReply['id'], 6);
    expect(defaultReply['error'], isNull);
    expect(host.speeds, [('pb-speed', 0.75), ('pb-speed', 1.0)]);

    // Verify RpcClient.setPlaybackSpeed over the wire.
    final pendingSpeed = client.setPlaybackSpeed(1.5);
    final req = jsonDecode(await reader.next()) as Map;
    expect(req['method'], RpcMethod.playerSpeed);
    expect((req['params'] as Map)['speed'], 1.5);
    peer.write(
      '${jsonEncode({
        'jsonrpc': '2.0',
        'id': req['id'],
        'result': {'speed': 1.5},
      })}\n',
    );
    expect(await pendingSpeed, 1.5);
  });

  test('setPlaybackSpeed sends player.speed and decodes clamped/fallback response', () async {
    final api = _SpeedFeatureApi();
    api.responder = (_) => {'speed': 2.0};
    expect(await api.setPlaybackSpeed(2.5), 2.0);
    expect(api.calls.last.$1, RpcMethod.playerSpeed);
    expect(api.calls.last.$2, {'speed': 2.5});

    api.responder = (_) => <String, Object?>{};
    expect(await api.setPlaybackSpeed(1.25), 1.25);

    expect(RpcMethod.playerSpeed, 'player.speed');
    expect(RpcMethod.engineSpeed, 'engine.speed');
    expect(timeoutFor(RpcMethod.playerSpeed), const Duration(seconds: 3));
  });
}
