import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_gui/app/providers.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/features/settings_page.dart';
import 'package:zero_beat_gui/platform/floating_lyrics.dart';
import 'package:zero_beat_gui/platform/mobile_prefs.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import 'support/fake_core.dart';
import 'support/pump_app.dart';

class _SettingsFeatureApi extends FakeCoreApi implements CoreFeatureTransport {
  _SettingsFeatureApi();

  final _changes = StreamController<String>.broadcast();
  GUISettings gui = defaultGUISettings();

  @override
  Stream<String> get changes => _changes.stream;

  @override
  Future<Map<String, Object?>> featureCall(
    String method,
    Map<String, Object?> params,
  ) async {
    switch (method) {
      case 'settings.gui.get':
        return gui.toJson();
      case 'settings.gui.set':
        gui = GUISettings.fromJson(
          Map<String, Object?>.from(params['settings'] as Map),
        );
        return {};
      case 'settings.get':
        return Preferences(
          volume: 0.8,
          compDb: 0,
          autoGain: false,
          quality: Quality.valueAuto,
          mode: PlaybackMode.valueOrdered,
          playingPlaylist: '',
          localFirst: false,
          mouse: false,
        ).toJson();
      default:
        return {};
    }
  }

  @override
  Future<void> closeControllers() async {
    await _changes.close();
    await super.closeControllers();
  }
}

void main() {
  const channel = MethodChannel(FloatingLyricsBridge.channelName);

  void resetPrefsAndBridge() {
    FloatingLyricsBridge.supportedOverride = null;
    FloatingLyricsBridge.instance.resetForTesting();
    syncMobilePrefNotifiers(const MobilePrefs());
  }

  test(
    'bridge forwards foreground/background visibility, re-checks permission on resume, and handles native actions',
    () async {
      TestWidgetsFlutterBinding.ensureInitialized();
      resetPrefsAndBridge();
      addTearDown(resetPrefsAndBridge);

      var granted = false;
      var canDrawChecks = 0;
      var requestCalls = 0;
      final configures = <Map<String, Object?>>[];

      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            switch (call.method) {
              case 'canDrawOverlays':
                canDrawChecks++;
                return granted;
              case 'requestOverlayPermission':
                requestCalls++;
                return true;
              case 'configure':
                configures.add(Map<String, Object?>.from(call.arguments as Map));
                return null;
              default:
                return null;
            }
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(channel, null);
      });

      FloatingLyricsBridge.supportedOverride = true;
      final bridge = FloatingLyricsBridge.instance;
      var lockedFromNative = false;
      var translationFromNative = false;
      var closedFromNative = false;
      bridge.setPrefsCallbacks(
        onLockedChanged: (locked) async {
          lockedFromNative = locked;
          desktopLyricsLockedNotifier.value = locked;
        },
        onTranslationChanged: (show) async {
          translationFromNative = show;
          desktopLyricsTranslationNotifier.value = show;
        },
        onEnabledChanged: (enabled) async {
          if (!enabled) closedFromNative = true;
          desktopLyricsEnabledNotifier.value = enabled;
        },
      );
      bridge.attach();
      await Future<void>.delayed(Duration.zero);

      expect(await bridge.canDrawOverlays(), isFalse);
      expect(await bridge.requestOverlayPermission(), isTrue);
      expect(requestCalls, 1);

      // Moving to background forwards appInForeground=false.
      await bridge.setAppInForeground(false);
      expect(configures.last['appInForeground'], isFalse);

      // Returning to foreground after permission screen re-checks canDrawOverlays.
      granted = true;
      final beforeChecks = canDrawChecks;
      await bridge.setAppInForeground(true);
      expect(configures.last['appInForeground'], isTrue);
      expect(canDrawChecks, greaterThan(beforeChecks));
      expect(bridge.lastCanDrawOverlays, isTrue);

      // Simulate native action strip callbacks (lockedChanged, translationChanged, closed).
      const codec = StandardMethodCodec();
      final messenger =
          TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger;

      await messenger.handlePlatformMessage(
        FloatingLyricsBridge.channelName,
        codec.encodeMethodCall(
          const MethodCall('lockedChanged', {'locked': true}),
        ),
        (_) {},
      );
      expect(lockedFromNative, isTrue);
      expect(desktopLyricsLockedNotifier.value, isTrue);

      await messenger.handlePlatformMessage(
        FloatingLyricsBridge.channelName,
        codec.encodeMethodCall(
          const MethodCall('translationChanged', {'showTranslation': true}),
        ),
        (_) {},
      );
      expect(translationFromNative, isTrue);
      expect(desktopLyricsTranslationNotifier.value, isTrue);

      await messenger.handlePlatformMessage(
        FloatingLyricsBridge.channelName,
        codec.encodeMethodCall(const MethodCall('closed')),
        (_) {},
      );
      expect(closedFromNative, isTrue);
      expect(desktopLyricsEnabledNotifier.value, isFalse);

      await messenger.handlePlatformMessage(
        FloatingLyricsBridge.channelName,
        codec.encodeMethodCall(
          const MethodCall('enabledChanged', {'enabled': true}),
        ),
        (_) {},
      );
      expect(desktopLyricsEnabledNotifier.value, isTrue);
    },
  );

  testWidgets(
    'settings page gates desktop lyrics on overlay permission, exposes sub-controls, and switches lyric style',
    (tester) async {
      resetPrefsAndBridge();
      addTearDown(resetPrefsAndBridge);

      var overlayGranted = false;
      var permissionRequests = 0;
      final configures = <Map<String, Object?>>[];

      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, (call) async {
            switch (call.method) {
              case 'canDrawOverlays':
                return overlayGranted;
              case 'requestOverlayPermission':
                permissionRequests++;
                return true;
              case 'configure':
                configures.add(Map<String, Object?>.from(call.arguments as Map));
                return null;
              default:
                return null;
            }
          });
      addTearDown(() {
        TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
            .setMockMethodCallHandler(channel, null);
      });

      FloatingLyricsBridge.supportedOverride = true;
      FloatingLyricsBridge.instance.attach();

      final api = _SettingsFeatureApi();
      addTearDown(api.closeControllers);

      final container = ProviderContainer(
        overrides: [coreApiProvider.overrideWithValue(api)],
      );
      addTearDown(container.dispose);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: buildZeroTheme(),
            home: const Scaffold(body: SettingsBody()),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // 1. Lyric highlight style selector.
      final styleTile = find.byKey(const Key('lyric-style-tile'));
      await tester.scrollUntilVisible(styleTile, 200);
      expect(find.text('歌词高亮动效'), findsOneWidget);
      expect(find.text('整行渐变'), findsOneWidget);

      await tester.tap(styleTile);
      await tester.pumpAndSettle();
      expect(find.text('无逐字轴时按句估算进度从左到右扫色'), findsOneWidget);
      await tester.tap(find.text('逐行扫色'));
      await tester.pumpAndSettle();
      expect(
        container.read(mobilePrefsProvider).lyricFallbackStyle,
        LyricFallbackStyle.lineSweep,
      );
      expect(find.text('逐行扫色'), findsOneWidget);

      // 2. Desktop lyrics switch denied when overlay permission is missing.
      final desktopSwitch = find.byKey(const Key('desktop-lyrics-switch'));
      await tester.scrollUntilVisible(desktopSwitch, 200);
      expect(find.text('桌面悬浮歌词'), findsOneWidget);
      expect(find.text('锁定悬浮歌词位置'), findsNothing);

      await tester.tap(desktopSwitch);
      await tester.pumpAndSettle();
      expect(permissionRequests, 1);
      expect(
        container.read(mobilePrefsProvider).desktopLyricsEnabled,
        isFalse,
      );
      expect(find.text('请授予「显示在其他应用上层」权限后再次开启'), findsOneWidget);
      expect(find.text('锁定悬浮歌词位置'), findsNothing);

      // 3. Grant permission and toggle ON -> reveals translation & lock sub-controls.
      overlayGranted = true;
      await tester.tap(desktopSwitch);
      await tester.pumpAndSettle();
      expect(container.read(mobilePrefsProvider).desktopLyricsEnabled, isTrue);
      expect(configures.last['enabled'], isTrue);

      final translationSwitch = find.byKey(
        const Key('desktop-lyrics-translation-switch'),
      );
      final lockedSwitch = find.byKey(
        const Key('desktop-lyrics-locked-switch'),
      );
      await tester.scrollUntilVisible(lockedSwitch, 200);
      expect(find.text('悬浮歌词显示译文'), findsOneWidget);
      expect(find.text('锁定悬浮歌词位置'), findsOneWidget);
      expect(find.text('锁定后可穿透点击，可在通知栏或此处随时解锁'), findsOneWidget);

      await tester.tap(translationSwitch);
      await tester.pumpAndSettle();
      expect(
        container.read(mobilePrefsProvider).desktopLyricsShowTranslation,
        isTrue,
      );
      expect(configures.last['showTranslation'], isTrue);

      await tester.tap(lockedSwitch);
      await tester.pumpAndSettle();
      expect(container.read(mobilePrefsProvider).desktopLyricsLocked, isTrue);
      expect(configures.last['locked'], isTrue);
    },
  );

  testWidgets('ZeroBeatApp lifecycle forwards foreground/background state', (
    tester,
  ) async {
    resetPrefsAndBridge();
    addTearDown(resetPrefsAndBridge);

    final configures = <Map<String, Object?>>[];
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
        .setMockMethodCallHandler(channel, (call) async {
          if (call.method == 'configure') {
            configures.add(Map<String, Object?>.from(call.arguments as Map));
          } else if (call.method == 'canDrawOverlays') {
            return true;
          }
          return null;
        });
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
          .setMockMethodCallHandler(channel, null);
    });

    FloatingLyricsBridge.supportedOverride = true;
    final api = _SettingsFeatureApi();
    addTearDown(api.closeControllers);

    await pumpApp(tester, api: api);

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
    await tester.pump();
    expect(FloatingLyricsBridge.instance.appInForeground, isFalse);
    expect(configures.last['appInForeground'], isFalse);

    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
    tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
    await tester.pump();
    expect(FloatingLyricsBridge.instance.appInForeground, isTrue);
    expect(configures.last['appInForeground'], isTrue);
  });
}
