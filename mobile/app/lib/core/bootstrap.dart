import 'dart:io';
import 'dart:async';
import 'package:audio_session/audio_session.dart';

import 'package:flutter/foundation.dart';
import 'package:path_provider/path_provider.dart';
import 'package:zero_beat_rpc/client.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../engine/media3_engine_player.dart';
import '../engine/playback_host.dart';
import '../platform/android_audio.dart';
import 'android_core_volume.dart';
import 'developer_log.dart';
import 'interruption_policy.dart';
import 'audio_focus.dart';
import 'native_start.dart';

class StartedCore {
  StartedCore({
    required this.api,
    required this.host,
    required this.policy,
    required this.platform,
    this.capabilities = const ['clip', 'loudnorm'],
  });

  final CoreApi api;
  final PlaybackHost host;
  final InterruptionPolicy policy;
  final String platform;
  final List<String> capabilities;
}

/// Process-wide core startup. A second activity reuses the same future.
class CoreRuntime {
  CoreRuntime._();

  static final instance = CoreRuntime._();

  Future<StartedCore>? _pending;
  Future<void>? _closing;
  NativeCore? _native;
  StartedCore? _started;
  ZeroAudioHandler? _audio;
  AudioFocusCoordinator? _focus;

  Future<StartedCore> reconnect() {
    if (_closing != null) return _closing!.then((_) => ensureStarted());
    final running = _pending;
    if (running != null) return running;
    late final Future<StartedCore> run;
    run = _reconnect().whenComplete(() {
      if (identical(_pending, run)) _pending = null;
    });
    return _pending = run;
  }

  Future<StartedCore> _reconnect() async {
    DeveloperLog.instance.info('连接', '正在重新连接核心');
    try {
      final previous = _started;
      final native = _native;
      if (previous == null || native == null) {
        final started = await _start();
        DeveloperLog.instance.info('连接', '重新连接核心成功');
        return started;
      }
      final host = previous.host;
      await previous.api.close();
      await host.reset();
      final api = await native.connect(host: host, onLog: _logRpcEvent);
      host.onEvent = (event) => _forwardEngine(api, event);
      host.onFocusDenied = () {
        unawaited(api.pause().catchError((Object _) {}));
      };
      try {
        await api.playerState();
        await _audio?.rebind(api);
        if (_closing != null) throw StateError('核心正在关闭');
      } catch (_) {
        await api.close();
        rethrow;
      }
      DeveloperLog.instance.info('连接', '重新连接核心成功');
      return _started = StartedCore(
        api: api,
        host: host,
        policy: previous.policy,
        platform: previous.platform,
        capabilities: List<String>.unmodifiable(host.capabilities),
      );
    } catch (error) {
      DeveloperLog.instance.error('连接', '重新连接核心失败：$error');
      rethrow;
    }
  }

  Future<void> close() {
    if (_closing != null) return _closing!;
    // Publish the closing barrier before any await. New startup waits for it;
    // the current startup/reconnect unwinds its own partially owned resources.
    final done = Completer<void>();
    _closing = done.future;
    unawaited(_close().then(done.complete, onError: done.completeError));
    return done.future.whenComplete(() {
      if (identical(_closing, done.future)) _closing = null;
    });
  }

  Future<void> _close() async {
    try {
      await _pending;
    } catch (_) {}
    final started = _started;
    _started = null;
    final native = _native;
    _native = null;
    _pending = null;
    await _releaseAll([
      () async {
        await _audio?.shutdown();
      },
      () async {
        await started?.api.close();
      },
      () async {
        await started?.host.close();
      },
      () async {
        await _focus?.close();
      },
      () async {
        await native?.close();
      },
    ]);
  }

  Future<StartedCore> ensureStarted() {
    if (_closing != null) return _closing!.then((_) => ensureStarted());
    if (_pending != null) return _pending!;
    if (_started != null) {
      if (_started!.api.connected) return Future.value(_started);
      return reconnect();
    }
    late final Future<StartedCore> run;
    run = _start().whenComplete(() {
      if (identical(_pending, run)) _pending = null;
    });
    return _pending = run;
  }

  Future<StartedCore> _start() async {
    final platform = !kIsWeb && Platform.isIOS ? 'ios' : 'android';
    final android = !kIsWeb && Platform.isAndroid;
    final host = PlaybackHost(createPlayer: Media3EnginePlayer.create);
    RpcClient? api;
    try {
      await host.prepare();
      final dataDir = (await getApplicationSupportDirectory()).path;
      _native = await NativeCore.start(
        platform: platform,
        dataDir: dataDir,
        lock: false,
        startNative: startZeroOffUiIsolate,
        stopNative: stopZeroOffUiIsolate,
      );
      api = await _native!.connect(host: host, onLog: _logRpcEvent);
      final connected = api;
      host.onEvent = (event) => _forwardEngine(connected, event);
      host.onFocusDenied = () {
        unawaited(connected.pause().catchError((Object _) {}));
      };
      final policy = InterruptionPolicy();
      if (android) {
        // One startup-only write, not a rebuild listener. Android's
        // STREAM_MUSIC is the final volume stage, so the core/player volume
        // must be 1.0; otherwise the phone slider would still be scaled by the
        // old persisted 0.55 (or similar). The setting is local-only and sync's
        // snapshot excludes settings.
        await alignAndroidCoreVolume(api);
      }
      final session = await AudioSession.instance;
      final focus = _focus = AudioFocusCoordinator(
        (active) => session.setActive(active),
      );
      policy.onUserTransport = () {
        focus.interrupted = false;
      };
      host.acquireFocus = focus.acquire;
      host.releaseFocus = focus.release;
      host.abandonFocus = focus.close;
      if (android) {
        if (_audio == null) {
          _audio = await startAndroidAudio(
            api: api,
            policy: policy,
            focus: focus,
          );
        } else {
          _audio!.policy = policy;
          _audio!.focus = focus;
          await _audio!.bindSession(session);
          await _audio!.rebind(api);
        }
      }
      if (_closing != null) throw StateError('核心正在关闭');
      return _started = StartedCore(
        api: api,
        host: host,
        policy: policy,
        platform: platform,
        capabilities: List<String>.unmodifiable(host.capabilities),
      );
    } catch (_) {
      final native = _native;
      _native = null;
      try {
        await _releaseAll([
          () async {
            await _audio?.shutdown();
          },
          () async {
            await api?.close();
          },
          host.close,
          () async {
            await _focus?.close();
          },
          () async {
            await native?.close();
          },
        ]);
      } catch (_) {
        // Preserve the startup error; every owned resource has been attempted.
      }
      rethrow;
    }
  }
}

void _forwardEngine(RpcClient api, HostEvent event) {
  final id = event.report.playbackId;
  if (id == null || id.isEmpty) return;
  final report = event.report;
  switch (event.kind) {
    case HostEventKind.position:
      api.sendEnginePosition(
        playbackId: id,
        seq: report.seq,
        positionMs: report.positionMs,
        durationMs: report.durationMs,
      );
    case HostEventKind.state:
      api.sendEngineState(
        playbackId: id,
        seq: report.seq,
        state: report.state,
        positionMs: report.positionMs,
        durationMs: report.durationMs,
      );
    case HostEventKind.ended:
      api.sendEngineEnded(
        playbackId: id,
        seq: report.seq,
        positionMs: report.positionMs,
        durationMs: report.durationMs,
      );
    case HostEventKind.failed:
      DeveloperLog.instance.error(
        '引擎',
        '播放失败 (playbackId=$id)：${report.error}',
      );
      api.sendEngineFailed(
        playbackId: id,
        seq: report.seq,
        error: report.error,
        positionMs: report.positionMs,
        durationMs: report.durationMs,
      );
  }
}

void _logRpcEvent(RpcLogEvent event) {
  final log = DeveloperLog.instance;
  final code = event.code != null ? ' [${event.code}]' : '';
  switch (event.kind) {
    case RpcLogKind.callTimeout:
      log.error('RPC', '${event.method} 超时 (${event.elapsedMs}ms)：${event.message}');
    case RpcLogKind.callError:
      log.warning(
        'RPC',
        '${event.method} 失败 (${event.elapsedMs}ms)$code：${event.message}',
      );
    case RpcLogKind.callSlow:
      final detail = event.message.isEmpty ? '' : '：${event.message}';
      log.warning('RPC', '${event.method} 响应较慢 (${event.elapsedMs}ms)$detail');
    case RpcLogKind.socketDrop:
      log.error('RPC', '连接异常断开：${event.message}');
  }
}

Future<void> _releaseAll(List<Future<void> Function()> releases) async {
  Object? firstError;
  StackTrace? firstStack;
  for (final release in releases) {
    try {
      await release();
    } catch (error, stack) {
      firstError ??= error;
      firstStack ??= stack;
    }
  }
  if (firstError != null) Error.throwWithStackTrace(firstError, firstStack!);
}
