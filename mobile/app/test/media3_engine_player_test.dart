import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/engine/engine_player.dart';
import 'package:zero_beat_gui/engine/media3_engine_player.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  late MethodChannel methodChannel;
  late EventChannel eventChannel;
  late List<MethodCall> methodCalls;
  late int nextId;
  late int eventListenCount;
  late int eventCancelCount;

  Future<void> emitNativeEvent(Map<String, Object?> payload) async {
    final encoded = const StandardMethodCodec().encodeSuccessEnvelope(payload);
    await TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .handlePlatformMessage(eventChannel.name, encoded, (_) {});
  }

  setUp(() {
    nextId = 1;
    eventListenCount = 0;
    eventCancelCount = 0;
    methodCalls = <MethodCall>[];
    // Use unique channel names per test so shared broadcast stream state never
    // leaks across test cases.
    final suffix = DateTime.now().microsecondsSinceEpoch;
    methodChannel = MethodChannel('zero_beat/test_media3_player_$suffix');
    eventChannel = EventChannel('zero_beat/test_media3_events_$suffix');

    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(methodChannel, (call) async {
      methodCalls.add(call);
      if (call.method == 'create') {
        return nextId++;
      }
      return null;
    });
    messenger.setMockMethodCallHandler(MethodChannel(eventChannel.name), (
      call,
    ) async {
      if (call.method == 'listen') {
        eventListenCount++;
      } else if (call.method == 'cancel') {
        eventCancelCount++;
      }
      return null;
    });
  });

  tearDown(() {
    final messenger =
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
    messenger.setMockMethodCallHandler(methodChannel, null);
    messenger.setMockMethodCallHandler(MethodChannel(eventChannel.name), null);
  });

  test(
    'lazy creation avoids native calls on trySetFilter probe, compensation, and dispose',
    () async {
      final player = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );

      expect(await player.trySetFilter('loudnorm=I=-16'), isFalse);
      expect(await player.setCompensationDb(6.0), isTrue);
      await player.setVolume(65);
      await player.setSpeed(1.5);
      await player.dispose();
      expect(await player.setCompensationDb(0.0), isFalse);
      await player.setSpeed(1.0);

      expect(methodCalls, isEmpty);
      expect(eventListenCount, 0);
      expect(eventCancelCount, 0);
    },
  );

  test(
    'open lazily creates player, applies pre-open volume, passes content:// directly, and forwards controls',
    () async {
      final player = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );
      addTearDown(player.dispose);

      await player.setVolume(45);
      expect(await player.setCompensationDb(6.5), isTrue);
      await player.open(
        url: 'content://com.android.externalstorage.documents/document/track',
        headers: const {'Referer': 'https://example.test', 'User-Agent': 'ZB'},
        start: const Duration(milliseconds: 2500),
        end: const Duration(milliseconds: 9000),
        play: false,
      );
      await player.play();
      await player.seek(const Duration(milliseconds: 4200));
      await player.setVolume(120);
      expect(await player.setCompensationDb(18.0), isTrue);
      expect(await player.setCompensationDb(-28.0), isTrue);
      expect(await player.setCompensationDb(0.0), isTrue);
      await player.pause();
      await player.stop();
      await player.dispose();

      expect(
        methodCalls.map((c) => c.method).toList(),
        [
          'create',
          'setVolume',
          'setCompensation',
          'open',
          'play',
          'seek',
          'setVolume',
          'setCompensation',
          'setCompensation',
          'setCompensation',
          'pause',
          'stop',
          'dispose',
        ],
      );

      final preVolArgs = methodCalls[1].arguments as Map;
      expect(preVolArgs['playerId'], 1);
      expect(preVolArgs['volume'], closeTo(0.45, 1e-6));

      final preCompArgs = methodCalls[2].arguments as Map;
      expect(preCompArgs['playerId'], 1);
      expect(preCompArgs['compDb'], closeTo(6.5, 1e-6));

      final openArgs = methodCalls[3].arguments as Map;
      expect(openArgs['playerId'], 1);
      expect(
        openArgs['url'],
        'content://com.android.externalstorage.documents/document/track',
      );
      expect(openArgs['headers'], {
        'Referer': 'https://example.test',
        'User-Agent': 'ZB',
      });
      expect(openArgs['startMs'], 2500);
      expect(openArgs['play'], isFalse);

      final seekArgs = methodCalls[5].arguments as Map;
      expect(seekArgs['playerId'], 1);
      expect(seekArgs['positionMs'], 4200);

      final clampedVolArgs = methodCalls[6].arguments as Map;
      expect(clampedVolArgs['playerId'], 1);
      expect(clampedVolArgs['volume'], 1.0);

      final maxCompArgs = methodCalls[7].arguments as Map;
      expect(maxCompArgs['playerId'], 1);
      expect(maxCompArgs['compDb'], 12.0);

      final minCompArgs = methodCalls[8].arguments as Map;
      expect(minCompArgs['playerId'], 1);
      expect(minCompArgs['compDb'], -20.0);

      final resetCompArgs = methodCalls[9].arguments as Map;
      expect(resetCompArgs['playerId'], 1);
      expect(resetCompArgs['compDb'], 0.0);

      final disposeArgs = methodCalls[12].arguments as Map;
      expect(disposeArgs['playerId'], 1);
      expect(eventListenCount, 1);
      expect(eventCancelCount, 1);
    },
  );

  test(
    'event routing filters by playerId and isolates disposed players',
    () async {
      final first = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );
      final second = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );
      addTearDown(first.dispose);
      addTearDown(second.dispose);

      final firstLog = <String>[];
      final secondLog = <String>[];

      first.listen(
        EnginePlayerListener(
          onPosition: (pos, dur) =>
              firstLog.add('pos:${pos.inMilliseconds}/${dur.inMilliseconds}'),
          onPlaying: (p) => firstLog.add('playing:$p'),
          onBuffering: (b) => firstLog.add('buffering:$b'),
          onCompleted: () => firstLog.add('completed'),
          onError: (e) => firstLog.add('error:$e'),
        ),
      );
      second.listen(
        EnginePlayerListener(
          onPosition: (pos, dur) =>
              secondLog.add('pos:${pos.inMilliseconds}/${dur.inMilliseconds}'),
          onPlaying: (p) => secondLog.add('playing:$p'),
          onBuffering: (b) => secondLog.add('buffering:$b'),
          onCompleted: () => secondLog.add('completed'),
          onError: (e) => secondLog.add('error:$e'),
        ),
      );

      await first.open(url: 'https://example.test/1', headers: const {}, play: true);
      await second.open(url: 'https://example.test/2', headers: const {}, play: true);

      // Shared broadcast stream subscribes once across overlapping players.
      expect(eventListenCount, 1);
      expect(eventCancelCount, 0);

      await emitNativeEvent({
        'playerId': 1,
        'type': 'position',
        'positionMs': 1200,
        'durationMs': 5000,
      });
      await emitNativeEvent({
        'playerId': 2,
        'type': 'buffering',
        'buffering': true,
      });
      await emitNativeEvent({
        'playerId': 2,
        'type': 'playing',
        'playing': true,
      });
      await emitNativeEvent({
        'playerId': 1,
        'type': 'error',
        'message': 'ERROR_CODE_IO_BAD_HTTP_STATUS: HTTP 403 Forbidden',
      });

      expect(firstLog, [
        'pos:1200/5000',
        'error:ERROR_CODE_IO_BAD_HTTP_STATUS: HTTP 403 Forbidden',
      ]);
      expect(secondLog, ['buffering:true', 'playing:true']);

      // Disposing first must not cancel second's event stream and must ignore
      // late events targeted at player 1.
      await first.dispose();
      expect(eventCancelCount, 0);

      await emitNativeEvent({'playerId': 1, 'type': 'completed'});
      await emitNativeEvent({'playerId': 2, 'type': 'completed'});

      expect(firstLog, hasLength(2));
      expect(secondLog, ['buffering:true', 'playing:true', 'completed']);

      await second.dispose();
      expect(eventCancelCount, 1);
    },
  );

  test(
    'disposing while create is in flight immediately releases native player',
    () async {
      final createGate = Completer<int>();
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(methodChannel, (call) async {
        methodCalls.add(call);
        if (call.method == 'create') {
          return createGate.future;
        }
        return null;
      });

      final player = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );

      final openFuture = player.open(
        url: 'https://example.test/race',
        headers: const {},
        play: true,
      );
      await Future<void>.delayed(Duration.zero);
      await player.dispose();
      createGate.complete(42);

      await expectLater(openFuture, throwsStateError);
      expect(methodCalls.map((c) => c.method).toList(), ['create', 'dispose']);
      expect((methodCalls[1].arguments as Map)['playerId'], 42);
    },
  );

  test(
    'setSpeed caches pre-open speed, flushes on open, and clamps runtime updates to [0.5, 2.0]',
    () async {
      final player = Media3EnginePlayer(
        methodChannel: methodChannel,
        eventChannel: eventChannel,
      );
      addTearDown(player.dispose);

      await player.setSpeed(1.5);
      expect(methodCalls, isEmpty);

      await player.open(
        url: 'https://example.test/speed.mp3',
        headers: const {},
        play: true,
      );
      await player.setSpeed(0.2);
      await player.setSpeed(3.0);
      await player.setSpeed(double.nan);
      await player.setSpeed(1.25);
      await player.dispose();
      await player.setSpeed(1.75);

      expect(
        methodCalls.map((c) => c.method).toList(),
        [
          'create',
          'setSpeed',
          'open',
          'setSpeed',
          'setSpeed',
          'setSpeed',
          'setSpeed',
          'dispose',
        ],
      );

      expect((methodCalls[1].arguments as Map)['playerId'], 1);
      expect((methodCalls[1].arguments as Map)['speed'], closeTo(1.5, 1e-6));
      expect((methodCalls[3].arguments as Map)['speed'], closeTo(0.5, 1e-6));
      expect((methodCalls[4].arguments as Map)['speed'], closeTo(2.0, 1e-6));
      expect((methodCalls[5].arguments as Map)['speed'], closeTo(1.0, 1e-6));
      expect((methodCalls[6].arguments as Map)['speed'], closeTo(1.25, 1e-6));
    },
  );
}
