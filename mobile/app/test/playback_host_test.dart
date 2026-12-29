import 'dart:async';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/engine_contract.dart';
import 'package:zero_beat_gui/engine/engine_player.dart';
import 'package:zero_beat_gui/engine/playback_host.dart';
import 'package:zero_beat_rpc/engine_host.dart';

void main() {
  test(
    'a stale player callback does not emit ended for the replacement',
    () async {
      final players = <_FakePlayer>[];
      final host = PlaybackHost(
        createPlayer: () {
          final player = _FakePlayer();
          players.add(player);
          return player;
        },
        enablePositionClock: false,
      );
      addTearDown(host.close);

      await host.load(_load('old'));
      await flush();
      await host.load(_load('new'));
      await flush();

      expect(players, hasLength(2));
      expect(players.first.disposed, isTrue);
      expect(players.last.disposed, isFalse);

      players.first.fireCompleted();

      expect(host.terminalEvents, isEmpty);
      expect(
        host.events.where((event) => event.kind == HostEventKind.ended),
        isEmpty,
      );
      expect(host.reportState().playbackId, isNot('old'));
    },
  );

  test('clip end emits ended once and an intentional stop does not', () async {
    final players = <_FakePlayer>[];
    final host = PlaybackHost(
      createPlayer: () {
        final player = _FakePlayer();
        players.add(player);
        return player;
      },
      enablePositionClock: false,
    );
    addTearDown(host.close);

    await host.load(_load('clip', clipEndMs: 1000));
    await flush();
    final player = players.single;
    player.listener!.onPosition(
      const Duration(milliseconds: 1000),
      const Duration(milliseconds: 4000),
    );
    player.listener!.onPosition(
      const Duration(milliseconds: 1200),
      const Duration(milliseconds: 4000),
    );
    player.fireCompleted();
    expect(
      host.terminalEvents.where((report) => report.state == 'ended'),
      hasLength(1),
    );
    expect(host.terminalEvents.single.playbackId, 'clip');

    await host.load(_load('stop'));
    await flush();
    await host.stop('stop');
    players.last.fireCompleted();
    expect(
      host.terminalEvents.where((report) => report.playbackId == 'stop'),
      isEmpty,
    );
  });

  test('playWhenReady false opens paused and stays paused', () async {
    final players = <_FakePlayer>[];
    final host = PlaybackHost(
      createPlayer: () {
        final player = _FakePlayer();
        players.add(player);
        return player;
      },
      enablePositionClock: false,
    );
    addTearDown(host.close);

    await host.load(_load('paused', playWhenReady: false, startAtMs: 1500));
    await flush();
    final player = players.single;
    expect(player.openedPlay, isFalse);
    expect(player.start, const Duration(milliseconds: 1500));
    expect(player.headers['Referer'], 'https://example.test');
    expect(host.reportState().state, 'paused');

    player.listener!.onPlaying(true);
    expect(player.pauseCalls, greaterThan(0));
    expect(host.reportState().state, 'paused');
  });

  test(
    'a missing loudnorm filter is not reported as a playback error',
    () async {
      final host = PlaybackHost(
        createPlayer: () => _FakePlayer(filterOk: false),
        enablePositionClock: false,
      );
      addTearDown(host.close);

      await host.prepare();
      expect(host.capabilities, ['clip']);
      expect(host.loudnormNotice, isEmpty);
    },
  );
  test('linear user volume maps linearly to player volume percent', () async {
    final player = _FakePlayer();
    final host = PlaybackHost(
      createPlayer: () => player,
      enablePositionClock: false,
    );
    addTearDown(host.close);
    await host.load(_load('vol', volume: 0.05));
    await flush();
    expect(player.lastVolume, closeTo(5.0, 0.1));
    await host.volume('vol', 0.5);
    await flush();
    expect(player.lastVolume, closeTo(50.0, 0.1));
  });

  test(
    'resuming a paused load updates intention, including buffering callbacks',
    () async {
      final player = _FakePlayer();
      final host = PlaybackHost(
        createPlayer: () => player,
        enablePositionClock: false,
      );
      addTearDown(host.close);
      await host.load(_load('paused', playWhenReady: false));
      await flush();
      final pauses = player.pauseCalls;
      await host.resume('paused');
      player.listener!.onPlaying(true);
      player.listener!.onBuffering(false);
      expect(player.pauseCalls, pauses);
      expect(host.reportState().state, 'playing');
      await host.pause('paused');
      player.listener!.onBuffering(true);
      player.listener!.onBuffering(false);
      expect(host.reportState().state, 'paused');
      await host.seek('paused', 1500);
      expect(host.reportState().state, 'paused');
    },
  );

  test(
    'slow open acknowledges promptly and pause is applied before any sound',
    () async {
      final gate = Completer<void>();
      final player = _FakePlayer(openGate: gate);
      final host = PlaybackHost(
        createPlayer: () => player,
        enablePositionClock: false,
      );
      addTearDown(host.close);
      await host.load(_load('slow')).timeout(const Duration(milliseconds: 100));
      await flush();
      expect(player.openedPlay, isFalse);
      await host.pause('slow').timeout(const Duration(milliseconds: 100));
      gate.complete();
      await flush();
      expect(player.playCalls, 0);
      expect(host.reportState().state, 'paused');
    },
  );

  test(
    'stop and replacement bypass slow open and stale callbacks stay isolated',
    () async {
      final gate = Completer<void>();
      final players = <_FakePlayer>[];
      final host = PlaybackHost(
        createPlayer: () {
          expect(players.where((p) => !p.disposed), isEmpty);
          final p = _FakePlayer(openGate: players.isEmpty ? gate : null);
          players.add(p);
          return p;
        },
        enablePositionClock: false,
      );
      addTearDown(host.close);
      await host.load(_load('old'));
      await flush();
      final oldListener = players.first.listener!;
      await host.stop('old').timeout(const Duration(milliseconds: 100));
      await host.load(_load('new'));
      await flush();
      expect(players, hasLength(2));
      gate.complete();
      await flush();
      oldListener.onPlaying(true);
      oldListener.onCompleted();
      oldListener.onError('late failure');
      expect(players.first.playCalls, 0);
      expect(host.reportState().playbackId, 'new');
      expect(host.terminalEvents, isEmpty);
    },
  );

  for (final filterError in [
    "Option af: volume doesn't exist.",
    "Option af-set: volume doesn't exist.",
  ]) {
    test(
      'a missing volume filter ($filterError) does not fail playback',
      () async {
        final player = _FakePlayer(filterOk: false, filterError: filterError);
        final host = PlaybackHost(
          createPlayer: () => player,
          enablePositionClock: false,
        );
        addTearDown(host.close);

        await host.load(_load('comp', volume: 1, compDb: 8));
        await flush();

        expect(host.reportState().state, 'playing');
        expect(host.terminalEvents, isEmpty);
        expect(player.lastVolume, closeTo(100, 0.1));
        expect(host.playbackNotice, '音量补偿超过播放器上限，已放到最大音量');

        await host.load(_load('quieter', volume: 1, compDb: -6));
        await flush();
        expect(host.reportState().state, 'playing');
        expect(host.terminalEvents, isEmpty);
        expect(player.lastVolume, closeTo(50.12, 0.1));
        expect(host.playbackNotice, isEmpty);

        player.listener!.onError('Failed to open https://example.test/quieter');
        expect(host.reportState().state, 'failed');
        expect(host.reportState().error, contains('Failed to open'));
      },
    );
  }

  test('native compensation avoids mpv filters, never emits overflow notice, and resets cleanly to 0 dB', () async {
    final player = _FakePlayer(filterOk: false, nativeCompOk: true);
    final host = PlaybackHost(
      createPlayer: () => player,
      enablePositionClock: false,
    );
    addTearDown(host.close);

    await host.load(_load('native-boost', volume: 1.0, compDb: 12.0));
    await flush();

    expect(host.reportState().state, 'playing');
    expect(player.filterCalls, isEmpty);
    expect(player.lastCompDb, 12.0);
    expect(player.lastVolume, closeTo(100.0, 0.01));
    expect(host.playbackNotice, isEmpty);

    await host.compensation('native-boost', -6.0);
    await host.volume('native-boost', 0.8);
    expect(player.lastCompDb, -6.0);
    expect(player.lastVolume, closeTo(80.0, 0.01));
    expect(host.playbackNotice, isEmpty);

    await host.compensation('native-boost', 0.0);
    expect(player.lastCompDb, 0.0);
    expect(player.compDbCalls.last, 0.0);
    expect(player.filterCalls, isEmpty);
    expect(host.playbackNotice, isEmpty);
  });

  test('focus denial pauses without reporting a source failure', () async {
    final player = _FakePlayer();
    var denied = 0;
    final host = PlaybackHost(
      createPlayer: () => player,
      enablePositionClock: false,
    );
    host.acquireFocus = () async => false;
    host.onFocusDenied = () => denied++;
    addTearDown(host.close);
    await host.load(_load('focus'));
    await flush();
    expect(player.playCalls, 0);
    expect(denied, 1);
    expect(host.reportState().state, 'paused');
    expect(host.terminalEvents, isEmpty);
    expect(host.focusNotice, isNotEmpty);
  });

  test('pause while focus is pending prevents a late play', () async {
    final focus = Completer<bool>();
    final player = _FakePlayer();
    final host = PlaybackHost(
      createPlayer: () => player,
      enablePositionClock: false,
    )..acquireFocus = () => focus.future;
    addTearDown(host.close);
    await host.load(_load('focus'));
    await flush();
    await host.pause('focus');
    focus.complete(true);
    await flush();
    expect(player.playCalls, 0);
    expect(host.reportState().state, 'paused');
  });

  test(
    'playback speed initializes from EngineLoad, updates live without reload, and clamps [0.5, 2.0]',
    () async {
      final players = <_FakePlayer>[];
      final host = PlaybackHost(
        createPlayer: () {
          final p = _FakePlayer();
          players.add(p);
          return p;
        },
        enablePositionClock: false,
      );
      addTearDown(host.close);

      await host.load(_load('spd', speed: 1.5));
      await flush();
      expect(players, hasLength(1));
      final player = players.single;
      expect(player.openCalls, 1);
      expect(player.lastSpeed, closeTo(1.5, 1e-6));

      await host.speed('spd', 1.75);
      expect(players, hasLength(1));
      expect(player.openCalls, 1);
      expect(player.disposed, isFalse);
      expect(player.lastSpeed, closeTo(1.75, 1e-6));

      await host.speed('spd', 0.25);
      expect(player.lastSpeed, closeTo(0.5, 1e-6));

      await host.speed('spd', 3.5);
      expect(player.lastSpeed, closeTo(2.0, 1e-6));

      await host.speed('spd', double.nan);
      expect(player.lastSpeed, closeTo(1.0, 1e-6));

      // Stale playbackId must be ignored.
      await host.speed('stale', 0.75);
      expect(player.lastSpeed, closeTo(1.0, 1e-6));
    },
  );

  test(
    'speed updated while open is in flight applies without reloading once open completes',
    () async {
      final gate = Completer<void>();
      final player = _FakePlayer(openGate: gate);
      final host = PlaybackHost(
        createPlayer: () => player,
        enablePositionClock: false,
      );
      addTearDown(host.close);

      await host.load(_load('inflight', speed: 1.0));
      await flush();
      expect(player.lastSpeed, closeTo(1.0, 1e-6));

      await host.speed('inflight', 1.25);
      gate.complete();
      await flush();
      expect(player.openCalls, 1);
      expect(player.lastSpeed, closeTo(1.25, 1e-6));
    },
  );
}

EngineLoad _load(
  String id, {
  bool playWhenReady = true,
  int startAtMs = 0,
  int clipEndMs = 0,
  double volume = 0.8,
  double compDb = 0,
  double speed = 1.0,
}) {
  return EngineLoad(
    playbackId: id,
    stream: EngineStream(
      url: 'https://example.test/$id',
      headers: const {'Referer': 'https://example.test'},
      codec: 'mp3',
      durationMs: 4000,
      quality: 'auto',
      clipStartMs: 0,
      clipEndMs: clipEndMs,
    ),
    startAtMs: startAtMs,
    playWhenReady: playWhenReady,
    volume: volume,
    compDb: compDb,
    autoGain: false,
    speed: speed,
  );
}

class _FakePlayer implements EnginePlayer {
  _FakePlayer({
    this.filterOk = true,
    this.filterError = '',
    this.nativeCompOk = false,
    this.openGate,
  });
  final Completer<void>? openGate;
  int playCalls = 0;

  final bool filterOk;
  final String filterError;
  final bool nativeCompOk;
  EnginePlayerListener? listener;
  bool disposed = false;
  bool openedPlay = false;
  Duration? start;
  Duration? end;
  Map<String, String> headers = const {};
  int pauseCalls = 0;
  int openCalls = 0;
  double? lastVolume;
  double? lastSpeed;
  double? lastCompDb;
  final List<double> speedCalls = <double>[];
  final List<double> compDbCalls = <double>[];
  final List<String> filterCalls = <String>[];

  void fireCompleted() => listener?.onCompleted();

  @override
  Future<void> open({
    required String url,
    required Map<String, String> headers,
    Duration? start,
    Duration? end,
    required bool play,
  }) async {
    openCalls += 1;
    this.headers = headers;
    this.start = start;
    this.end = end;
    openedPlay = play;
    await openGate?.future;
  }

  @override
  Future<void> play() async {
    playCalls++;
  }

  @override
  Future<void> pause() async {
    pauseCalls += 1;
  }

  @override
  Future<void> stop() async {}

  @override
  Future<void> seek(Duration position) async {}

  @override
  Future<void> setVolume(double percent) async {
    lastVolume = percent;
  }

  @override
  Future<void> setSpeed(double speed) async {
    lastSpeed = speed;
    speedCalls.add(speed);
  }

  @override
  Future<bool> setCompensationDb(double db) async {
    lastCompDb = db;
    compDbCalls.add(db);
    return nativeCompOk;
  }

  @override
  Future<bool> trySetFilter(String filter) async {
    filterCalls.add(filter);
    if (!filterOk && filterError.isNotEmpty) {
      listener?.onError(filterError);
    }
    return filterOk;
  }

  @override
  void listen(EnginePlayerListener listener) {
    this.listener = listener;
  }

  @override
  Future<void> dispose() async {
    disposed = true;
  }
}

Future<void> flush() => Future<void>.delayed(Duration.zero);
