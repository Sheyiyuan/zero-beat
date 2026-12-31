import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:test/test.dart';
import 'package:zero_beat_rpc/client.dart';
import 'package:zero_beat_rpc/engine_host.dart';
import 'package:zero_beat_rpc/src/outbox.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

void main() {
  final root = Directory.current.path.endsWith('zero_beat_rpc')
      ? Directory.current.parent.parent
      : Directory.current;

  Map<String, Object?> load(String name) {
    final file = File('${root.path}/testdata/rpc/$name');
    final decoded = jsonDecode(file.readAsStringSync());
    return (decoded as Map).map(
      (key, value) => MapEntry(key.toString(), value),
    );
  }

  test('bad token and version errors decode', () {
    final errors = load('errors.json');
    final unauthorized = RpcMessage.parseLine(
      jsonEncode(errors['unauthorized']),
    );
    expect(unauthorized.error?.code, RpcCode.unauthorized);
    expect(unauthorized.error?.message, '鉴权失败');
    expect(unauthorized.error?.data, isEmpty);

    final version = RpcMessage.parseLine(jsonEncode(errors['version']));
    expect(version.error?.code, RpcCode.version);
    expect(version.error?.message, '需要升级客户端');
    expect(version.error?.data['api'], 1);
  });

  test('frame limits match the RPC contract', () {
    expect(rpcHelloFrameBytes, 16 * 1024);
    expect(rpcMaxFrameBytes, 8 * 1024 * 1024);
    expect(timeoutFor(RpcMethod.pause), const Duration(seconds: 3));
    expect(timeoutFor(RpcMethod.search), const Duration(seconds: 20));
    expect(timeoutFor(RpcMethod.openLink), const Duration(seconds: 20));
  });

  test('only the plugins. namespace gets the slow plugin timeout', () {
    expect(timeoutFor('plugins.install'), const Duration(seconds: 20));
    expect(timeoutFor('plugins.reload'), const Duration(seconds: 20));
    expect(timeoutFor('pluginsExtra.reload'), const Duration(seconds: 3));
  });

  test(
    'hello response larger than the pre-auth request cap is accepted',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final payload = _helloResult(queueLength: 120);
      expect(
        utf8.encode(jsonEncode(payload)).length,
        greaterThan(rpcHelloFrameBytes),
      );

      final peer = await harness.handshake(helloResult: payload);
      expect(peer.client.connected, isTrue);
      expect(peer.client.helloResult!.player.snapshot.queue, hasLength(120));
    },
  );

  test('position frames coalesce and reliable overflow is visible', () {
    final box = FrameOutbox(limit: 2);
    expect(
      box.add(OutboundFrame('p1\n', position: true, playbackId: 'pb', seq: 1)),
      isTrue,
    );
    expect(
      box.add(OutboundFrame('p2\n', position: true, playbackId: 'pb', seq: 2)),
      isTrue,
    );
    expect(box.items.single.payload, 'p2\n');
    expect(
      box.add(OutboundFrame('end\n', terminal: true, playbackId: 'pb')),
      isTrue,
    );
    expect(
      box.add(OutboundFrame('p3\n', position: true, playbackId: 'pb', seq: 3)),
      isTrue,
    );
    expect(box.items.map((item) => item.payload), ['p2\n', 'end\n']);
    expect(box.add(OutboundFrame('state\n', playbackId: 'pb')), isFalse);
    expect(box.overflowed, isTrue);
  });

  test(
    'version mismatch is fatal and a bad token does not stay connected',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final errors = load('errors.json');

      await harness.expectHelloError(errors['version'], RpcCode.version);
      await harness.expectHelloError(
        errors['unauthorized'],
        RpcCode.unauthorized,
      );
    },
  );

  test(
    'pause timeout cancels the odd request',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final opened = await harness.handshake();
      final pending = opened.client.pause();
      final pause = jsonDecode(await opened.reader.next()) as Map;
      expect(pause['id'], 3);
      expect(pause['method'], RpcMethod.pause);
      await expectLater(
        pending,
        throwsA(
          isA<RpcException>().having(
            (error) => error.code,
            'code',
            RpcCode.cancelled,
          ),
        ),
      );
      final cancel = jsonDecode(await opened.reader.next()) as Map;
      expect(cancel['id'], 5);
      expect(cancel['method'], RpcMethod.cancel);
      expect((cancel['params'] as Map)['rpc_id'], 3);
    },
    timeout: const Timeout(Duration(seconds: 8)),
  );

  test('stop sends an acknowledged transport command', () async {
    final harness = await PeerHarness.start();
    addTearDown(harness.close);
    final opened = await harness.handshake();
    final stopped = opened.client.stop();
    final request = jsonDecode(await opened.reader.next()) as Map;
    expect(request['method'], RpcMethod.stop);
    opened.socket.write(
      '${jsonEncode({'jsonrpc': '2.0', 'id': request['id'], 'result': <String, Object?>{}})}\n',
    );
    await stopped;
    expect(opened.client.connected, isTrue);
  });

  test(
    'outbound overflow closes the socket instead of dropping a reliable frame',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final opened = await harness.handshake(queueLimit: 2);
      opened.client.holdWrites = Completer<void>();
      opened.client.sendEngineState(
        playbackId: 'pb',
        seq: 1,
        state: 'playing',
        positionMs: 0,
        durationMs: 1,
      );
      opened.client.sendEngineState(
        playbackId: 'pb',
        seq: 2,
        state: 'playing',
        positionMs: 10,
        durationMs: 1,
      );
      opened.client.sendEngineState(
        playbackId: 'pb',
        seq: 3,
        state: 'paused',
        positionMs: 20,
        durationMs: 1,
      );
      expect(opened.client.connected, isFalse);
      await expectLater(opened.client.play(), throwsA(isA<RpcException>()));
    },
  );

  test(
    'socket drop stops playback and the next hello does not replay commands',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final first = await harness.handshake();
      final seen = first.client.states.firstWhere(
        (view) => view.playbackId == 'pb_01',
      );
      first.sendPlayerState('pb_01');
      await seen;
      await first.socket.close();
      for (var i = 0; i < 50 && first.client.connected; i++) {
        await Future<void>.delayed(const Duration(milliseconds: 20));
      }
      expect(first.client.connected, isFalse);
      expect(harness.host.stops, ['pb_01']);
      await expectLater(
        first.client.play(songId: 'bilibili:BV1demo:1'),
        throwsA(
          isA<RpcException>().having(
            (error) => error.code,
            'code',
            RpcCode.closed,
          ),
        ),
      );

      final second = await harness.handshake();
      expect(second.hello['method'], RpcMethod.hello);
      expect(second.hello['id'], 1);
      expect(second.client.connected, isTrue);
    },
  );
  test(
    'native ownership rolls back invalid start output, but never stops another core',
    () async {
      var stops = 0;
      Future<void> stop() async {
        stops++;
      }

      await expectLater(
        NativeCore.start(
          platform: 'linux',
          startNative: (_) async => jsonEncode({'ok': true, 'api': 999}),
          stopNative: stop,
        ),
        throwsA(isA<RpcException>()),
      );
      expect(stops, 1);
      await expectLater(
        NativeCore.start(
          platform: 'linux',
          startNative: (_) async =>
              jsonEncode({'ok': false, 'code': 'already_running'}),
          stopNative: stop,
        ),
        throwsA(isA<RpcException>()),
      );
      expect(stops, 1);
    },
  );

  test(
    'connection drop emits false and retains the authenticated hello result',
    () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final peer = await harness.handshake();
      expect(peer.client.helloResult!.coreVersion, '0.8.0');
      final dropped = peer.client.connections.firstWhere(
        (connected) => !connected,
      );
      peer.socket.destroy();
      expect(await dropped, isFalse);
      await peer.client.close();
      expect(peer.client.helloResult, isNotNull);
    },
  );

  group('RpcClient onLog diagnostics', () {
    test('emits callTimeout with method, code, elapsedMs and message', () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final events = <RpcLogEvent>[];
      final peer = await harness.handshake(onLog: events.add);
      addTearDown(peer.client.close);

      final pending = peer.client.pause();
      await peer.reader.next();
      await expectLater(
        pending,
        throwsA(
          isA<RpcException>().having(
            (e) => e.code,
            'code',
            RpcCode.cancelled,
          ),
        ),
      );

      final timeouts = events
          .where((e) => e.kind == RpcLogKind.callTimeout)
          .toList();
      expect(timeouts, hasLength(1));
      expect(timeouts.single.method, RpcMethod.pause);
      expect(timeouts.single.code, RpcCode.cancelled);
      expect(timeouts.single.elapsedMs, greaterThanOrEqualTo(2500));
      expect(timeouts.single.message, '客户端等待超时 (3s)');
    }, timeout: const Timeout(Duration(seconds: 8)));

    test('emits callError when the peer returns an RPC error', () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);
      final events = <RpcLogEvent>[];
      final peer = await harness.handshake(onLog: events.add);
      addTearDown(peer.client.close);

      final pending = peer.client.playlists();
      final req = jsonDecode(await peer.reader.next()) as Map;
      peer.socket.write(
        '${jsonEncode({
          'jsonrpc': '2.0',
          'id': req['id'],
          'error': {'code': RpcCode.unavailable, 'message': '网络异常'},
        })}\n',
      );
      await expectLater(
        pending,
        throwsA(
          isA<RpcException>().having(
            (e) => e.code,
            'code',
            RpcCode.unavailable,
          ),
        ),
      );

      final errors = events
          .where((e) => e.kind == RpcLogKind.callError)
          .toList();
      expect(errors, hasLength(1));
      expect(errors.single.method, RpcMethod.playlists);
      expect(errors.single.code, RpcCode.unavailable);
      expect(errors.single.message, '网络异常');
      expect(errors.single.elapsedMs, greaterThanOrEqualTo(0));
    });

    test('emits callSlow when a call succeeds above slowThreshold', () async {
      final server = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
      addTearDown(server.close);
      final accepted = server.first;
      final socket = await Socket.connect(
        InternetAddress.loopbackIPv4,
        server.port,
      );
      final peerSocket = await accepted;
      final reader = LineReader(peerSocket);
      addTearDown(() async {
        await reader.cancel();
        await peerSocket.close();
      });

      final events = <RpcLogEvent>[];
      final client = RpcClient(
        socket: socket,
        host: FakeHost(),
        onLog: events.add,
        slowThreshold: const Duration(milliseconds: 60),
      );
      addTearDown(client.close);

      final pending = client.stop();
      final req = jsonDecode(await reader.next()) as Map;
      await Future<void>.delayed(const Duration(milliseconds: 90));
      peerSocket.write(
        '${jsonEncode({'jsonrpc': '2.0', 'id': req['id'], 'result': <String, Object?>{}})}\n',
      );
      await pending;

      final slows = events
          .where((e) => e.kind == RpcLogKind.callSlow)
          .toList();
      expect(slows, hasLength(1));
      expect(slows.single.method, RpcMethod.stop);
      expect(slows.single.elapsedMs, greaterThanOrEqualTo(60));
    });

    test('emits socketDrop once on EOF/parse error and never on close()', () async {
      final harness = await PeerHarness.start();
      addTearDown(harness.close);

      // EOF triggers socketDrop once.
      final eofEvents = <RpcLogEvent>[];
      final eofPeer = await harness.handshake(onLog: eofEvents.add);
      final dropped = eofPeer.client.connections.firstWhere((c) => !c);
      await eofPeer.socket.close();
      await dropped;
      await eofPeer.client.close();
      final eofDrops = eofEvents
          .where((e) => e.kind == RpcLogKind.socketDrop)
          .toList();
      expect(eofDrops, hasLength(1));
      expect(eofDrops.single.method, isEmpty);
      expect(eofDrops.single.message, isNotEmpty);

      // Parse error triggers socketDrop once.
      final parseEvents = <RpcLogEvent>[];
      final parsePeer = await harness.handshake(onLog: parseEvents.add);
      final parseDropped = parsePeer.client.connections.firstWhere((c) => !c);
      parsePeer.socket.write('not valid json\n');
      await parseDropped;
      await parsePeer.socket.close();
      final parseDrops = parseEvents
          .where((e) => e.kind == RpcLogKind.socketDrop)
          .toList();
      expect(parseDrops, hasLength(1));
      expect(parseDrops.single.message, contains('解析'));

      // Deliberate close() does not emit socketDrop.
      final closeEvents = <RpcLogEvent>[];
      final closePeer = await harness.handshake(onLog: closeEvents.add);
      await closePeer.client.close();
      await closePeer.socket.close();
      expect(
        closeEvents.where((e) => e.kind == RpcLogKind.socketDrop),
        isEmpty,
      );
    });
  });
}

class FakeHost implements EngineHost {
  final stops = <String>[];

  @override
  List<String> get capabilities => const ['clip'];

  @override
  Future<void> load(EngineLoad request) async {}

  @override
  Future<void> pause(String playbackId) async {}

  @override
  Future<void> resume(String playbackId) async {}

  @override
  Future<void> stop(String playbackId) async {
    stops.add(playbackId);
  }

  @override
  Future<void> seek(String playbackId, int positionMs) async {}

  @override
  Future<void> volume(String playbackId, double volume) async {}

  @override
  Future<void> compensation(String playbackId, double compDb) async {}

  @override
  Future<void> autoGain(String playbackId, bool enabled) async {}

  @override
  Future<void> speed(String playbackId, double speed) async {}

  @override
  EngineReport reportState() => EngineReport(
    playbackId: null,
    seq: 0,
    state: 'idle',
    positionMs: 0,
    durationMs: 0,
  );
}

class OpenedPeer {
  OpenedPeer(this.client, this.socket, this.reader, this.hello);

  final RpcClient client;
  final Socket socket;
  final LineReader reader;
  final Map<String, Object?> hello;

  void sendPlayerState(String playbackId) {
    socket.write(
      '${jsonEncode({
        'jsonrpc': '2.0',
        'method': 'player.state',
        'params': {'playback_id': playbackId, 'play_when_ready': true, 'notice': '', 'notice_level': '', 'snapshot': _snapshot()},
      })}\n',
    );
  }
}

class PeerHarness {
  PeerHarness._(this.server) {
    server.listen((socket) {
      if (_waiters.isNotEmpty) {
        _waiters.removeAt(0).complete(socket);
      } else {
        _pending.add(socket);
      }
    });
  }

  final ServerSocket server;
  final FakeHost host = FakeHost();
  final List<Socket> _pending = [];
  final List<Completer<Socket>> _waiters = [];

  static Future<PeerHarness> start() async {
    final server = await ServerSocket.bind(InternetAddress.loopbackIPv4, 0);
    return PeerHarness._(server);
  }

  Future<String> Function(String configJson) get _start =>
      (config) async => jsonEncode({
        'ok': true,
        'port': server.port,
        'token': '00112233445566778899aabbccddeeff',
        'api': 1,
        'repo': 3,
        'version': rpcClientVersion,
      });

  Future<Socket> _accept() {
    if (_pending.isNotEmpty) return Future<Socket>.value(_pending.removeAt(0));
    final waiter = Completer<Socket>();
    _waiters.add(waiter);
    return waiter.future;
  }

  Future<OpenedPeer> handshake({
    int queueLimit = 64,
    Map<String, Object?>? helloResult,
    void Function(RpcLogEvent event)? onLog,
  }) async {
    final opening = openCore(
      host: host,
      platform: 'linux',
      dataDir: '/tmp/zero-beat',
      lock: false,
      startNative: _start,
      stopNative: () async {},
      queueLimit: queueLimit,
      onLog: onLog,
    );
    final socket = await _accept();
    final reader = LineReader(socket);
    final hello = (jsonDecode(await reader.next()) as Map).map(
      (key, value) => MapEntry(key.toString(), value),
    );
    expect(hello['method'], RpcMethod.hello);
    final helloId = hello['id'];
    if (helloId is! int || !helloId.isOdd) {
      fail('hello id must be an odd integer, got $helloId');
    }
    socket.write('${jsonEncode(helloResult ?? _helloResult())}\n');
    final client = await opening as RpcClient;
    return OpenedPeer(client, socket, reader, hello);
  }

  Future<void> expectHelloError(Object? errorFrame, int code) async {
    final opening = openCore(
      host: host,
      platform: 'linux',
      lock: false,
      startNative: _start,
      stopNative: () async {},
    );
    final socket = await _accept();
    final reader = LineReader(socket);
    final hello = jsonDecode(await reader.next()) as Map;
    expect(hello['method'], RpcMethod.hello);
    socket.write('${jsonEncode(errorFrame)}\n');
    await expectLater(
      opening,
      throwsA(isA<RpcException>().having((error) => error.code, 'code', code)),
    );
    try {
      await socket.close();
    } catch (_) {}
  }

  Future<void> close() => server.close();
}

Map<String, Object?> _helloResult({int queueLength = 0}) => {
  'jsonrpc': '2.0',
  'id': 1,
  'result': {
    'api': 1,
    'repo': 3,
    'core_version': '0.8.0',
    'gui_version': '0.1.0-dev',
    'data_dir': '/tmp/zero-beat',
    'capabilities': ['library', 'search', 'link', 'player', 'clip'],
    'account': {
      'bilibili': {'logged_in': false, 'name': ''},
      'netease': {'logged_in': false, 'name': ''},
    },
    'player': {
      'playback_id': null,
      'play_when_ready': false,
      'notice': '',
      'notice_level': '',
      'snapshot': _snapshot(queueLength: queueLength),
    },
  },
};

Map<String, Object?> _snapshot({int queueLength = 0}) => {
  'queue': [
    for (var i = 0; i < queueLength; i++)
      {
        'id': 'bilibili:BV${i.toString().padLeft(8, '0')}:1',
        'source': 'bilibili',
        'remote_id': 'BV${i.toString().padLeft(8, '0')}',
        'page': 1,
        'part_count': 0,
        'cid': '${1000 + i}',
        'title': '回归测试队列曲目 $i',
        'custom_title': '',
        'artist': 'zero-beat',
        'album': '',
        'duration_ms': 180000,
        'cover': 'https://example.invalid/cover.jpg',
        'added_at': null,
      },
  ],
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
  'sleep_until': null,
  'quality': 'auto',
};

class LineReader {
  LineReader(Socket socket) {
    _subscription = socket.listen(
      (data) {
        _buffer.addAll(data);
        _drain();
      },
      onDone: () {
        if (_waiters.isNotEmpty && _buffer.isEmpty) {
          _waiters.removeAt(0).completeError(StateError('socket closed'));
        }
      },
    );
  }

  final List<int> _buffer = [];
  final List<Completer<String>> _waiters = [];
  late final StreamSubscription<List<int>> _subscription;

  Future<String> next() {
    final waiter = Completer<String>();
    _waiters.add(waiter);
    _drain();
    return waiter.future;
  }

  void _drain() {
    while (_waiters.isNotEmpty) {
      final newline = _buffer.indexOf(10);
      if (newline < 0) return;
      final line = utf8.decode(_buffer.sublist(0, newline));
      _buffer.removeRange(0, newline + 1);
      _waiters.removeAt(0).complete(line);
    }
  }

  Future<void> cancel() => _subscription.cancel();
}
