import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/services.dart';

import 'mobile_prefs.dart';

/// Bridges Dart playback / preferences / app lifecycle to the Android native
/// [FloatingLyricsOverlay] (`zero_beat/floating_lyrics`).
///
/// On non-Android platforms (or in headless tests without a native handler),
/// every method degrades cleanly into a safe no-op.
class FloatingLyricsBridge {
  FloatingLyricsBridge._({MethodChannel? channel})
    : _channel = channel ?? const MethodChannel(channelName),
      _instanceSupportedOverride = null;

  /// Creates an isolated instance for unit tests.
  @visibleForTesting
  FloatingLyricsBridge.forTesting({
    MethodChannel? channel,
    bool? supported,
  }) : _channel = channel ?? const MethodChannel(channelName),
       _instanceSupportedOverride = supported;

  static const channelName = 'zero_beat/floating_lyrics';

  static final FloatingLyricsBridge instance = FloatingLyricsBridge._();

  /// Overrides [isSupported] globally for tests when needed.
  @visibleForTesting
  static bool? supportedOverride;

  final MethodChannel _channel;
  final bool? _instanceSupportedOverride;

  bool _attached = false;
  bool _appInForeground = true;
  bool _pendingPermissionCheck = false;
  bool _requestedNotificationPermission = false;
  bool _lastCanDrawOverlays = false;

  String _lastText = '';
  String _lastTranslation = '';
  bool _lastActive = false;
  bool _lastPlaying = false;

  Future<void> Function(bool enabled)? _onNativeEnabledChanged;
  Future<void> Function(bool showTranslation)? _onNativeTranslationChanged;
  Future<void> Function(bool locked)? _onNativeLockedChanged;

  bool get isSupported =>
      _instanceSupportedOverride ??
      supportedOverride ??
      (!kIsWeb && defaultTargetPlatform == TargetPlatform.android);

  bool get appInForeground => _appInForeground;
  bool get lastCanDrawOverlays => _lastCanDrawOverlays;

  /// Connects preference notifiers and listens for native overlay action
  /// callbacks (`lockedChanged`, `translationChanged`, `closed`).
  /// Safe to call multiple times.
  void attach() {
    if (_attached) return;
    _attached = true;
    desktopLyricsEnabledNotifier.addListener(_onPrefsChanged);
    desktopLyricsTranslationNotifier.addListener(_onPrefsChanged);
    desktopLyricsLockedNotifier.addListener(_onPrefsChanged);
    _channel.setMethodCallHandler(_handleNativeCall);
    unawaited(_pushConfigure());
    _maybeEnsureNotificationPermission();
  }

  void _maybeEnsureNotificationPermission() {
    if (_requestedNotificationPermission ||
        !_appInForeground ||
        !desktopLyricsEnabledNotifier.value) {
      return;
    }
    _requestedNotificationPermission = true;
    unawaited(ensureNotificationPermission());
  }

  /// Registers widget-tree / Riverpod callbacks so user actions on the native
  /// overlay strip immediately update [mobilePrefsProvider] state and persist.
  void setPrefsCallbacks({
    Future<void> Function(bool enabled)? onEnabledChanged,
    Future<void> Function(bool showTranslation)? onTranslationChanged,
    Future<void> Function(bool locked)? onLockedChanged,
  }) {
    _onNativeEnabledChanged = onEnabledChanged;
    _onNativeTranslationChanged = onTranslationChanged;
    _onNativeLockedChanged = onLockedChanged;
  }

  /// Clears callbacks previously set via [setPrefsCallbacks].
  void clearPrefsCallbacks() {
    _onNativeEnabledChanged = null;
    _onNativeTranslationChanged = null;
    _onNativeLockedChanged = null;
  }

  Future<bool> canDrawOverlays() async {
    if (!isSupported) {
      _lastCanDrawOverlays = false;
      return false;
    }
    try {
      final result = await _channel.invokeMethod<bool>('canDrawOverlays');
      _lastCanDrawOverlays = result ?? false;
      return _lastCanDrawOverlays;
    } on MissingPluginException {
      _lastCanDrawOverlays = false;
      return false;
    } on PlatformException {
      _lastCanDrawOverlays = false;
      return false;
    }
  }

  Future<void> resetPosition() async {
    if (!isSupported) return;
    try {
      await _channel.invokeMethod<void>('resetPosition');
    } on MissingPluginException {
      // Ignore in headless/non-Android environments.
    } on PlatformException {
      // Ignore transient platform failures.
    }
  }

  Future<bool> requestOverlayPermission() async {
    if (!isSupported) return false;
    _pendingPermissionCheck = true;
    try {
      final result = await _channel.invokeMethod<bool>(
        'requestOverlayPermission',
      );
      return result ?? false;
    } on MissingPluginException {
      return false;
    } on PlatformException {
      return false;
    }
  }

  /// Requests Android 13+ notification permission if not yet granted so the
  /// silent "floating lyrics locked" unlock notification can be posted.
  Future<bool> ensureNotificationPermission() async {
    if (!isSupported) return false;
    try {
      final result = await _channel.invokeMethod<bool>(
        'ensureNotificationPermission',
      );
      return result ?? false;
    } on MissingPluginException {
      return false;
    } on PlatformException {
      return false;
    }
  }

  /// Updates whether Zero Beat is currently in the foreground.
  ///
  /// When returning to foreground after opening the overlay permission screen
  /// (or while desktop lyrics are enabled), re-checks [canDrawOverlays].
  Future<void> setAppInForeground(bool inForeground) async {
    final changed = _appInForeground != inForeground;
    _appInForeground = inForeground;
    if (changed) {
      await _pushConfigure();
    }
    if (inForeground &&
        (_pendingPermissionCheck || desktopLyricsEnabledNotifier.value)) {
      _pendingPermissionCheck = false;
      await canDrawOverlays();
      _maybeEnsureNotificationPermission();
    }
  }

  /// Pushes the active lyric line (and optional translation) to the native
  /// floating overlay. Identical consecutive updates are deduplicated.
  Future<void> updateLine({
    required String text,
    required String translation,
    required bool active,
    bool? playing,
  }) async {
    final trimmedText = text.trim();
    final trimmedTranslation = translation.trim();
    final isPlaying = playing ?? active;
    if (_lastText == trimmedText &&
        _lastTranslation == trimmedTranslation &&
        _lastActive == active &&
        _lastPlaying == isPlaying) {
      return;
    }
    _lastText = trimmedText;
    _lastTranslation = trimmedTranslation;
    _lastActive = active;
    _lastPlaying = isPlaying;
    if (!isSupported) return;
    try {
      await _channel.invokeMethod<void>('updateLine', <String, Object?>{
        'text': trimmedText,
        'translation': trimmedTranslation,
        'active': active,
        'playing': isPlaying,
      });
    } on MissingPluginException {
      // Safe no-op in tests or non-Android runtimes.
    } on PlatformException {
      // Best-effort overlay sync; never interrupt playback.
    }
  }

  Future<void> _pushConfigure() async {
    if (!isSupported) return;
    try {
      await _channel.invokeMethod<void>('configure', <String, Object?>{
        'enabled': desktopLyricsEnabledNotifier.value,
        'showTranslation': desktopLyricsTranslationNotifier.value,
        'locked': desktopLyricsLockedNotifier.value,
        'appInForeground': _appInForeground,
      });
    } on MissingPluginException {
      // Safe no-op in tests or non-Android runtimes.
    } on PlatformException {
      // Best-effort overlay sync.
    }
  }

  void _onPrefsChanged() {
    unawaited(_pushConfigure());
  }

  Future<Object?> _handleNativeCall(MethodCall call) async {
    switch (call.method) {
      case 'lockedChanged':
        final args = call.arguments;
        final locked = args is Map ? (args['locked'] as bool? ?? true) : true;
        desktopLyricsLockedNotifier.value = locked;
        final handler = _onNativeLockedChanged;
        if (handler != null) {
          await handler(locked);
        } else {
          final loaded = await MobilePrefs.load();
          await loaded.copyWith(desktopLyricsLocked: locked).save();
        }
        return null;
      case 'translationChanged':
        final args = call.arguments;
        final show = args is Map
            ? (args['showTranslation'] as bool? ?? false)
            : false;
        desktopLyricsTranslationNotifier.value = show;
        final handler = _onNativeTranslationChanged;
        if (handler != null) {
          await handler(show);
        } else {
          final loaded = await MobilePrefs.load();
          await loaded.copyWith(desktopLyricsShowTranslation: show).save();
        }
        return null;
      case 'enabledChanged':
        final args = call.arguments;
        final enabled = args is Map ? (args['enabled'] as bool? ?? true) : true;
        desktopLyricsEnabledNotifier.value = enabled;
        final handler = _onNativeEnabledChanged;
        if (handler != null) {
          await handler(enabled);
        } else {
          final loaded = await MobilePrefs.load();
          await loaded.copyWith(desktopLyricsEnabled: enabled).save();
        }
        return null;
      case 'closed':
        desktopLyricsEnabledNotifier.value = false;
        final handler = _onNativeEnabledChanged;
        if (handler != null) {
          await handler(false);
        } else {
          final loaded = await MobilePrefs.load();
          await loaded.copyWith(desktopLyricsEnabled: false).save();
        }
        return null;
      default:
        return null;
    }
  }

  @visibleForTesting
  void resetForTesting() {
    if (_attached) {
      desktopLyricsEnabledNotifier.removeListener(_onPrefsChanged);
      desktopLyricsTranslationNotifier.removeListener(_onPrefsChanged);
      desktopLyricsLockedNotifier.removeListener(_onPrefsChanged);
      _channel.setMethodCallHandler(null);
      _attached = false;
    }
    _appInForeground = true;
    _pendingPermissionCheck = false;
    _requestedNotificationPermission = false;
    _lastCanDrawOverlays = false;
    _lastText = '';
    _lastTranslation = '';
    _lastActive = false;
    _lastPlaying = false;
    clearPrefsCallbacks();
  }
}
