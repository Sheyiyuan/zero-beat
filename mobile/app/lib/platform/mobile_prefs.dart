import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path_provider/path_provider.dart';

/// Fallback highlight style for lyrics that do not carry word-level (YRC)
/// timestamps. Songs with word-level timings always render smooth word-by-word
/// progress sweeps unless [plain] is explicitly chosen.
enum LyricFallbackStyle {
  /// Default: smooth whole-line color/brightness transition (no guessed sweep).
  smoothFade('smooth_fade', '整行渐变'),

  /// Linear left-to-right progress sweep estimated from line duration.
  lineSweep('line_sweep', '逐行扫色'),

  /// Minimal static highlight with no per-frame sweep animation.
  plain('plain', '简洁高亮');

  const LyricFallbackStyle(this.wireValue, this.label);

  final String wireValue;
  final String label;

  static LyricFallbackStyle parse(String? raw) {
    for (final value in values) {
      if (value.wireValue == raw) return value;
    }
    return LyricFallbackStyle.smoothFade;
  }
}

/// Mobile-only local preferences that do not belong in the cross-device core
/// config (for example Android MediaSession lockscreen lyrics, lyric highlight
/// animation preference, and floating desktop lyrics overlay).
@immutable
class MobilePrefs {
  const MobilePrefs({
    this.lockscreenLyrics = true,
    this.lyricFallbackStyle = LyricFallbackStyle.smoothFade,
    this.desktopLyricsEnabled = false,
    this.desktopLyricsShowTranslation = false,
    this.desktopLyricsLocked = false,
  });

  final bool lockscreenLyrics;
  final LyricFallbackStyle lyricFallbackStyle;
  final bool desktopLyricsEnabled;
  final bool desktopLyricsShowTranslation;
  final bool desktopLyricsLocked;

  MobilePrefs copyWith({
    bool? lockscreenLyrics,
    LyricFallbackStyle? lyricFallbackStyle,
    bool? desktopLyricsEnabled,
    bool? desktopLyricsShowTranslation,
    bool? desktopLyricsLocked,
  }) => MobilePrefs(
    lockscreenLyrics: lockscreenLyrics ?? this.lockscreenLyrics,
    lyricFallbackStyle: lyricFallbackStyle ?? this.lyricFallbackStyle,
    desktopLyricsEnabled: desktopLyricsEnabled ?? this.desktopLyricsEnabled,
    desktopLyricsShowTranslation:
        desktopLyricsShowTranslation ?? this.desktopLyricsShowTranslation,
    desktopLyricsLocked: desktopLyricsLocked ?? this.desktopLyricsLocked,
  );

  static Future<File> _file() async => File(
    '${(await getApplicationSupportDirectory()).path}/mobile_prefs.json',
  );

  static Future<MobilePrefs> load() async {
    try {
      final text = await (await _file()).readAsString().timeout(
        const Duration(milliseconds: 300),
      );
      final json = jsonDecode(text) as Map<String, dynamic>;
      return MobilePrefs(
        lockscreenLyrics: json['lockscreen_lyrics'] as bool? ?? true,
        lyricFallbackStyle: LyricFallbackStyle.parse(
          json['lyric_fallback_style'] as String?,
        ),
        desktopLyricsEnabled: json['desktop_lyrics_enabled'] as bool? ?? false,
        desktopLyricsShowTranslation:
            json['desktop_lyrics_translation'] as bool? ?? false,
        desktopLyricsLocked: json['desktop_lyrics_locked'] as bool? ?? false,
      );
    } catch (_) {
      return const MobilePrefs();
    }
  }

  Future<void> save() async {
    try {
      final file = await _file();
      await file.parent.create(recursive: true);
      await file.writeAsString(
        jsonEncode({
          'lockscreen_lyrics': lockscreenLyrics,
          'lyric_fallback_style': lyricFallbackStyle.wireValue,
          'desktop_lyrics_enabled': desktopLyricsEnabled,
          'desktop_lyrics_translation': desktopLyricsShowTranslation,
          'desktop_lyrics_locked': desktopLyricsLocked,
        }),
      );
    } catch (_) {}
  }

  @override
  bool operator ==(Object other) =>
      other is MobilePrefs &&
      other.lockscreenLyrics == lockscreenLyrics &&
      other.lyricFallbackStyle == lyricFallbackStyle &&
      other.desktopLyricsEnabled == desktopLyricsEnabled &&
      other.desktopLyricsShowTranslation == desktopLyricsShowTranslation &&
      other.desktopLyricsLocked == desktopLyricsLocked;

  @override
  int get hashCode => Object.hash(
    lockscreenLyrics,
    lyricFallbackStyle,
    desktopLyricsEnabled,
    desktopLyricsShowTranslation,
    desktopLyricsLocked,
  );
}

/// Shared live toggles observed by [ZeroAudioHandler] / floating lyrics bridge
/// (which live outside the widget tree).
final ValueNotifier<bool> lockscreenLyricsEnabled = ValueNotifier<bool>(true);
final ValueNotifier<bool> desktopLyricsEnabledNotifier = ValueNotifier<bool>(
  false,
);
final ValueNotifier<bool> desktopLyricsTranslationNotifier =
    ValueNotifier<bool>(false);
final ValueNotifier<bool> desktopLyricsLockedNotifier = ValueNotifier<bool>(
  false,
);

void syncMobilePrefNotifiers(MobilePrefs prefs) {
  lockscreenLyricsEnabled.value = prefs.lockscreenLyrics;
  desktopLyricsEnabledNotifier.value = prefs.desktopLyricsEnabled;
  desktopLyricsTranslationNotifier.value = prefs.desktopLyricsShowTranslation;
  desktopLyricsLockedNotifier.value = prefs.desktopLyricsLocked;
}

class MobilePrefsController extends Notifier<MobilePrefs> {
  bool _alive = true;

  @override
  MobilePrefs build() {
    _alive = true;
    ref.onDispose(() => _alive = false);
    unawaited(_hydrate());
    return MobilePrefs(
      lockscreenLyrics: lockscreenLyricsEnabled.value,
      desktopLyricsEnabled: desktopLyricsEnabledNotifier.value,
      desktopLyricsShowTranslation: desktopLyricsTranslationNotifier.value,
      desktopLyricsLocked: desktopLyricsLockedNotifier.value,
    );
  }

  Future<void> _hydrate() async {
    final loaded = await MobilePrefs.load();
    if (!_alive) return;
    syncMobilePrefNotifiers(loaded);
    if (state != loaded) {
      state = loaded;
    }
  }

  Future<void> setLockscreenLyrics(bool enabled) async {
    final next = state.copyWith(lockscreenLyrics: enabled);
    syncMobilePrefNotifiers(next);
    state = next;
    await next.save();
  }

  Future<void> setLyricFallbackStyle(LyricFallbackStyle style) async {
    final next = state.copyWith(lyricFallbackStyle: style);
    state = next;
    await next.save();
  }

  Future<void> setDesktopLyricsEnabled(bool enabled) async {
    final next = state.copyWith(desktopLyricsEnabled: enabled);
    syncMobilePrefNotifiers(next);
    state = next;
    await next.save();
  }

  Future<void> setDesktopLyricsShowTranslation(bool enabled) async {
    final next = state.copyWith(desktopLyricsShowTranslation: enabled);
    syncMobilePrefNotifiers(next);
    state = next;
    await next.save();
  }

  Future<void> setDesktopLyricsLocked(bool locked) async {
    final next = state.copyWith(desktopLyricsLocked: locked);
    syncMobilePrefNotifiers(next);
    state = next;
    await next.save();
  }
}

final mobilePrefsProvider =
    NotifierProvider<MobilePrefsController, MobilePrefs>(
      MobilePrefsController.new,
    );
