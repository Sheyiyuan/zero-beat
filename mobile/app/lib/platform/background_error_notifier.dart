import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../shared/playback.dart';

typedef BackgroundErrorShowCallback = void Function(String title, String message);
typedef BackgroundErrorCancelCallback = void Function();

/// Coordinates restrained, silent background playback error notifications.
///
/// Only posts when the app is in the background and playback actually stops
/// with an error notice. Auto-cancels when returning to foreground or resuming.
class BackgroundErrorNotifier {
  BackgroundErrorNotifier({
    BackgroundErrorShowCallback? onShow,
    BackgroundErrorCancelCallback? onCancel,
    DateTime Function()? now,
    Duration throttleWindow = defaultThrottleWindow,
  }) : _onShow = onShow ?? _defaultShow,
       _onCancel = onCancel ?? _defaultCancel,
       _now = now ?? DateTime.now,
       _throttleWindow = throttleWindow;

  static const MethodChannel _channel = MethodChannel('zero_beat/app');
  static const defaultThrottleWindow = Duration(seconds: 60);
  static const defaultTitle = '播放已中断';

  static final BackgroundErrorNotifier instance = BackgroundErrorNotifier();

  final BackgroundErrorShowCallback _onShow;
  final BackgroundErrorCancelCallback _onCancel;
  final DateTime Function() _now;
  final Duration _throttleWindow;

  bool _inForeground = true;
  bool _hasActiveNotification = false;
  String _lastNormalizedMessage = '';
  DateTime? _lastShownAt;

  bool get inForeground => _inForeground;
  bool get hasActiveNotification => _hasActiveNotification;

  /// Updates foreground state. Immediately cancels any active error
  /// notification when the user returns to the app.
  void setForeground(bool inForeground) {
    _inForeground = inForeground;
    if (inForeground) {
      cancel();
    }
  }

  /// Processes a playback state snapshot and posts or cancels the silent
  /// background notification according to restraint and throttle rules.
  void onPlayerView(PlayerView view) {
    final state = view.snapshot.state;
    if (state == PlaybackStatus.valuePlaying) {
      cancel();
      _lastNormalizedMessage = '';
      _lastShownAt = null;
      return;
    }
    if (_inForeground) return;
    if (state == PlaybackStatus.valueBuffering) return;
    if (view.noticeLevel != 'error') return;

    final message = view.notice.trim();
    if (message.isEmpty) return;

    final normalized = normalizeErrorMessage(message);
    final currentTime = _now();
    if (normalized == _lastNormalizedMessage &&
        _lastShownAt != null &&
        currentTime.difference(_lastShownAt!) < _throttleWindow) {
      return;
    }

    _lastNormalizedMessage = normalized;
    _lastShownAt = currentTime;
    _hasActiveNotification = true;

    final current = view.snapshot.current;
    final title = current != null
        ? '播放中断 · ${songDisplayTitle(current)}'
        : defaultTitle;
    _onShow(title, message);
  }

  /// Cancels the active background error notification, if one was posted.
  void cancel() {
    if (!_hasActiveNotification) return;
    _hasActiveNotification = false;
    _onCancel();
  }

  /// Collapses surrounding and repeated whitespace for deduplication.
  static String normalizeErrorMessage(String raw) =>
      raw.trim().replaceAll(RegExp(r'\s+'), ' ');

  static bool get _isAndroid =>
      !kIsWeb && defaultTargetPlatform == TargetPlatform.android;

  static void _defaultShow(String title, String message) {
    if (!_isAndroid) return;
    unawaited(
      _invokeSafe('showPlaybackErrorNotification', <String, Object?>{
        'title': title,
        'message': message,
      }),
    );
  }

  static void _defaultCancel() {
    if (!_isAndroid) return;
    unawaited(_invokeSafe('cancelPlaybackErrorNotification'));
  }

  static Future<void> _invokeSafe(
    String method, [
    Map<String, Object?>? arguments,
  ]) async {
    try {
      await _channel.invokeMethod<void>(method, arguments);
    } on MissingPluginException {
      // Safe no-op in tests or environments without the Android host handler.
    } on PlatformException {
      // Best-effort notification; never interrupt playback state updates.
    }
  }
}
