import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../platform/floating_lyrics.dart';
import '../platform/mobile_prefs.dart';
import '../shared/refreshable.dart';
import 'lyrics_page.dart';
import 'navigation.dart';
import 'session.dart';

GUISettings defaultGUISettings() => GUISettings(
  theme: 'system',
  palette: 'zero-red',
  accent: '',
  closeAction: 'quit',
  shortcuts: {},
  window: '',
  haptics: true,
);

class GUISettingsController extends Notifier<GUISettings> {
  Future<void> _writes = Future.value();
  bool _alive = true;
  @override
  GUISettings build() {
    final api = ref.watch(coreApiProvider);
    _alive = true;
    ref.onDispose(() => _alive = false);
    if (api is CoreFeatureTransport) {
      _writes = Future<void>(() async {
        try {
          final value = await api.guiSettings();
          if (!_alive) return;
          state = value;
        } catch (_) {}
      });
    }
    return defaultGUISettings();
  }

  Future<void> update({
    String? theme,
    String? palette,
    String? accent,
    String? closeAction,
    Map<String, String>? shortcuts,
    String? window,
    bool? haptics,
  }) {
    // Serialize read-modify-write so concurrent writes cannot clobber each other.
    final completer = Completer<void>();
    _writes = _writes.catchError((Object _) {}).then((_) async {
      if (!_alive) {
        completer.complete();
        return;
      }
      final previous = state;
      final next = GUISettings(
        theme: theme ?? previous.theme,
        palette: palette ?? previous.palette,
        accent: accent ?? previous.accent,
        closeAction: closeAction ?? previous.closeAction,
        shortcuts: shortcuts ?? previous.shortcuts,
        window: window ?? previous.window,
        haptics: haptics ?? previous.haptics,
      );
      try {
        await ref.read(coreApiProvider).saveGUISettings(next);
        if (_alive) {
          state = next;
        }
        completer.complete();
      } catch (e, st) {
        completer.completeError(e, st);
      }
    });
    return completer.future;
  }
}

final guiSettingsProvider =
    NotifierProvider<GUISettingsController, GUISettings>(
      GUISettingsController.new,
    );

const _themeOptions = [
  (value: 'system', label: '跟随系统'),
  (value: 'light', label: '浅色'),
  (value: 'dark', label: '深色'),
];

const _paletteOptions = [
  (value: 'zero-red', label: '佐洛红'),
  (value: 'hanpai-blue', label: '半拍蓝'),
];

const _qualityOptions = [
  (value: 'auto', label: '自动', code: 0.0),
  (value: 'high', label: '高音质', code: 1.0),
  (value: 'lossless', label: '无损', code: 2.0),
];

const _lyricStyleOptions = [
  (value: LyricFallbackStyle.smoothFade, label: '整行渐变'),
  (value: LyricFallbackStyle.lineSweep, label: '逐行扫色'),
  (value: LyricFallbackStyle.plain, label: '简洁高亮'),
];

const _lyricStyleDescriptions = <LyricFallbackStyle, String>{
  LyricFallbackStyle.smoothFade: '无逐字轴时默认，柔和整行变色',
  LyricFallbackStyle.lineSweep: '无逐字轴时按句估算进度从左到右扫色',
  LyricFallbackStyle.plain: '仅切行高亮，关闭逐字与扫色动效',
};

const _accentPresets = [
  (hex: '', label: '跟随配色', color: null),
  (hex: '#B02A52', label: '佐洛红', color: Color(0xFFB02A52)),
  (hex: '#245C9E', label: '半拍蓝', color: Color(0xFF245C9E)),
  (hex: '#1F7A5A', label: '松柏绿', color: Color(0xFF1F7A5A)),
  (hex: '#B45309', label: '琥珀橙', color: Color(0xFFB45309)),
  (hex: '#6D28D9', label: '鸢尾紫', color: Color(0xFF6D28D9)),
  (hex: '#0E7490', label: '深海青', color: Color(0xFF0E7490)),
  (hex: '#475569', label: '石墨灰', color: Color(0xFF475569)),
];

Color? _parseHexColor(String hex) {
  if (!RegExp(r'^#[0-9a-fA-F]{6}$').hasMatch(hex)) return null;
  return Color(0xFF000000 | int.parse(hex.substring(1), radix: 16));
}

String _formatDb(double value) {
  if (value.abs() < 0.05) return '0.0 dB';
  return '${value > 0 ? '+' : ''}${value.toStringAsFixed(1)} dB';
}

Future<T?> _showSelectSheet<T>(
  BuildContext context, {
  required String title,
  required T current,
  required List<({T value, String label})> options,
  Map<T, String>? descriptions,
}) {
  return showModalBottomSheet<T>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    builder: (sheetContext) => SafeArea(
      top: false,
      child: ListView(
        shrinkWrap: true,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 0, 20, 8),
            child: Text(
              title,
              style: Theme.of(sheetContext).textTheme.titleMedium,
            ),
          ),
          for (final item in options)
            ListTile(
              title: Text(item.label),
              subtitle: descriptions?[item.value] != null
                  ? Text(descriptions![item.value]!)
                  : null,
              trailing: item.value == current
                  ? Icon(
                      Icons.check_rounded,
                      color: sheetContext.zero.accent,
                    )
                  : null,
              onTap: () => Navigator.pop(sheetContext, item.value),
            ),
        ],
      ),
    ),
  );
}

Future<void> _showAccentSheet(
  BuildContext context,
  GUISettings gui,
  GUISettingsController controller,
) async {
  final choice = await showModalBottomSheet<String>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    isScrollControlled: true,
    builder: (sheetContext) => SafeArea(
      top: false,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              '自定义强调色',
              style: Theme.of(sheetContext).textTheme.titleMedium,
            ),
            const SizedBox(height: 16),
            Wrap(
              spacing: 12,
              runSpacing: 12,
              children: [
                for (final preset in _accentPresets)
                  _AccentSwatchChip(
                    label: preset.label,
                    color: preset.color ?? sheetContext.zero.accent,
                    selected:
                        gui.accent.toUpperCase() == preset.hex.toUpperCase(),
                    onTap: () => Navigator.pop(sheetContext, preset.hex),
                  ),
              ],
            ),
            const SizedBox(height: 16),
            const Divider(height: 1),
            const SizedBox(height: 8),
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: const Icon(AppIcons.palette),
              title: const Text('高级：输入十六进制颜色'),
              subtitle: Text(gui.accent.isEmpty ? '例如 #B02A52' : gui.accent),
              trailing: const Icon(AppIcons.chevronRight, size: 18),
              onTap: () => Navigator.pop(sheetContext, '__custom__'),
            ),
          ],
        ),
      ),
    ),
  );
  if (choice == null || !context.mounted) return;
  if (choice == '__custom__') {
    await perform(context, () async {
      final value = await askText(
        context,
        '自定义强调色',
        initial: gui.accent,
        hint: '如 #B02A52；留空恢复所选配色',
      );
      if (value == null) return;
      if (value.isNotEmpty && !RegExp(r'^#[0-9a-fA-F]{6}$').hasMatch(value)) {
        throw const FormatException('请输入 # 开头的六位颜色值，如 #B02A52');
      }
      await controller.update(accent: value);
    });
    return;
  }
  await perform(context, () => controller.update(accent: choice));
}

Future<void> _showCompSliderSheet(
  BuildContext context, {
  required String title,
  required double initialValue,
  required Future<void> Function(double) onSave,
}) async {
  var current = initialValue.clamp(-12.0, 12.0);
  final confirmed = await showModalBottomSheet<double>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    builder: (sheetContext) => StatefulBuilder(
      builder: (sheetContext, setSheetState) => SafeArea(
        top: false,
        child: Padding(
          padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      title,
                      style: Theme.of(sheetContext).textTheme.titleMedium,
                    ),
                  ),
                  Text(
                    _formatDb(current),
                    style: TextStyle(
                      fontSize: 18,
                      fontWeight: FontWeight.w700,
                      color: sheetContext.zero.accent,
                      fontFeatures: const [FontFeature.tabularFigures()],
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 16),
              Slider(
                min: -12,
                max: 12,
                divisions: 48,
                value: current,
                label: _formatDb(current),
                onChanged: (v) => setSheetState(
                  () => current = (v * 2).roundToDouble() / 2.0,
                ),
              ),
              Row(
                mainAxisAlignment: MainAxisAlignment.spaceBetween,
                children: [
                  Text(
                    '-12 dB',
                    style: TextStyle(
                      color: sheetContext.zero.muted,
                      fontSize: 12,
                    ),
                  ),
                  Text(
                    '0 dB',
                    style: TextStyle(
                      color: sheetContext.zero.muted,
                      fontSize: 12,
                    ),
                  ),
                  Text(
                    '+12 dB',
                    style: TextStyle(
                      color: sheetContext.zero.muted,
                      fontSize: 12,
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 16),
              Row(
                children: [
                  OutlinedButton(
                    onPressed: current.abs() < 0.05
                        ? null
                        : () => setSheetState(() => current = 0),
                    child: const Text('归零'),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: FilledButton(
                      onPressed: () => Navigator.pop(sheetContext, current),
                      child: const Text('保存'),
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    ),
  );
  if (confirmed == null || !context.mounted) return;
  await perform(context, () => onSave(confirmed));
}

Future<void> _showSleepTimerSheet(
  BuildContext context, {
  required int remainingMinutes,
  required Future<void> Function(double minutes) onSave,
}) async {
  const presets = [0, 15, 30, 45, 60];
  final chosen = await showModalBottomSheet<int>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    builder: (sheetContext) => SafeArea(
      top: false,
      child: ListView(
        shrinkWrap: true,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 0, 20, 8),
            child: Text(
              '定时停止播放',
              style: Theme.of(sheetContext).textTheme.titleMedium,
            ),
          ),
          for (final minutes in presets)
            ListTile(
              title: Text(minutes == 0 ? '关闭定时' : '$minutes 分钟'),
              trailing:
                  (minutes == 0 && remainingMinutes == 0) ||
                      (minutes > 0 && remainingMinutes == minutes)
                  ? Icon(Icons.check_rounded, color: sheetContext.zero.accent)
                  : null,
              onTap: () => Navigator.pop(sheetContext, minutes),
            ),
          const Divider(height: 1),
          ListTile(
            leading: const Icon(AppIcons.edit),
            title: const Text('自定义分钟数'),
            trailing: const Icon(AppIcons.chevronRight, size: 18),
            onTap: () => Navigator.pop(sheetContext, -1),
          ),
        ],
      ),
    ),
  );
  if (chosen == null || !context.mounted) return;
  if (chosen == -1) {
    await perform(context, () async {
      final text = await askText(
        context,
        '定时停止播放（分钟）',
        initial: remainingMinutes > 0 ? remainingMinutes.toString() : '',
        hint: '输入 1–1440 的分钟数，0 为关闭',
      );
      if (text == null) return;
      final number = double.tryParse(text);
      if (number == null || !number.isFinite || number < 0 || number > 1440) {
        throw const FormatException('请输入 0–1440 之间的有效分钟数');
      }
      await onSave(number);
    });
    return;
  }
  await perform(context, () => onSave(chosen.toDouble()));
}

class SettingsBody extends ConsumerWidget {
  const SettingsBody({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final gui = ref.watch(guiSettingsProvider);
    final controller = ref.read(guiSettingsProvider.notifier);
    final mobilePrefs = ref.watch(mobilePrefsProvider);
    final mobilePrefsController = ref.read(mobilePrefsProvider.notifier);
    final snapshot = ref.watch(playerProvider).snapshot;
    final loudnormSupported = ref
        .watch(engineCapabilitiesProvider)
        .contains('loudnorm');
    final api = ref.read(coreApiProvider);

    final themeLabel =
        _themeOptions
            .where((o) => o.value == gui.theme)
            .firstOrNull
            ?.label ??
        '跟随系统';
    final paletteLabel =
        _paletteOptions
            .where((o) => o.value == gui.palette)
            .firstOrNull
            ?.label ??
        '佐洛红';
    final accentColor = _parseHexColor(gui.accent);
    final remainingSleep = snapshot.sleepUntil == null
        ? 0
        : (snapshot.sleepUntil!.difference(DateTime.now()).inSeconds / 60)
              .ceil()
              .clamp(0, 1440);

    return RefreshableFeature<Preferences>(
      load: api.preferences,
      builder: (context, p, reload) {
        final qualityLabel =
            _qualityOptions
                .where((o) => o.value == p.quality.value)
                .firstOrNull
                ?.label ??
            '自动';
        return RefreshableListView(
          onRefresh: reload,
          padding: const EdgeInsets.fromLTRB(20, 8, 20, 32),
          children: [
            const GroupLabel('外观'),
            InsetGroup(
              dividerIndent: 16,
              children: [
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsThemeMode,
                    child: ListTile(
                      title: const Text('主题'),
                      trailing: _TrailingValue(label: themeLabel),
                      onTap: () async {
                        final selected = await _showSelectSheet<String>(
                          context,
                          title: '选择主题',
                          current: gui.theme,
                          options: _themeOptions,
                        );
                        if (selected != null && context.mounted) {
                          await perform(
                            context,
                            () => controller.update(theme: selected),
                          );
                        }
                      },
                    ),
                  ),
                ),
                ListTile(
                  title: const Text('配色'),
                  trailing: _TrailingValue(label: paletteLabel),
                  onTap: () async {
                    final selected = await _showSelectSheet<String>(
                      context,
                      title: '选择配色',
                      current: gui.palette,
                      options: _paletteOptions,
                    );
                    if (selected != null && context.mounted) {
                      await perform(
                        context,
                        () => controller.update(palette: selected, accent: ''),
                      );
                    }
                  },
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsAccent,
                    child: ListTile(
                      title: const Text('自定义强调色'),
                      subtitle: Text(
                        gui.accent.isEmpty ? '使用所选配色' : gui.accent,
                      ),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Container(
                            width: 18,
                            height: 18,
                            decoration: BoxDecoration(
                              color: accentColor ?? context.zero.accent,
                              shape: BoxShape.circle,
                              border: Border.all(
                                color: context.zero.line,
                                width: 1,
                              ),
                            ),
                          ),
                          const SizedBox(width: 6),
                          const Icon(AppIcons.chevronRight, size: 18),
                        ],
                      ),
                      onTap: () => _showAccentSheet(context, gui, controller),
                    ),
                  ),
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsHaptics,
                    child: SwitchListTile(
                      key: const Key('haptics-switch'),
                      title: const Text('触摸振动'),
                      subtitle: const Text('操作时轻微振动'),
                      value: gui.haptics,
                      onChanged: (v) => perform(
                        context,
                        () => controller.update(haptics: v),
                      ),
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 24),
            const GroupLabel('播放'),
            InsetGroup(
              dividerIndent: 16,
              children: [
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsQuality,
                    child: ListTile(
                      title: const Text('音质'),
                      trailing: _TrailingValue(label: qualityLabel),
                      onTap: () async {
                        final selected = await _showSelectSheet<String>(
                          context,
                          title: '选择播放音质',
                          current: p.quality.value,
                          options: [
                            for (final o in _qualityOptions)
                              (value: o.value, label: o.label),
                          ],
                        );
                        if (selected != null && context.mounted) {
                          final code = _qualityOptions
                              .firstWhere((o) => o.value == selected)
                              .code;
                          await perform(context, () async {
                            await api.playbackSetting('quality', code);
                            reload();
                          });
                        }
                      },
                    ),
                  ),
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsLocalOnly,
                    child: SwitchListTile(
                      title: const Text('优先使用本地下载'),
                      value: p.localFirst,
                      onChanged: (v) => perform(context, () async {
                        await api.playbackSetting('local_first', v ? 1 : 0);
                        reload();
                      }),
                    ),
                  ),
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsLockscreenLyrics,
                    child: SwitchListTile(
                      key: const Key('lockscreen-lyrics-switch'),
                      title: const Text('通知栏与锁屏显示歌词'),
                      subtitle: const Text('播放时展示当前歌词，无歌词时回退显示歌手'),
                      value: mobilePrefs.lockscreenLyrics,
                      onChanged: (v) =>
                          mobilePrefsController.setLockscreenLyrics(v),
                    ),
                  ),
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.settingsLyricStyle,
                    child: ListTile(
                      key: const Key('lyric-style-tile'),
                      title: const Text('歌词高亮动效'),
                      trailing: _TrailingValue(
                        label: mobilePrefs.lyricFallbackStyle.label,
                      ),
                      onTap: () async {
                        final selected =
                            await _showSelectSheet<LyricFallbackStyle>(
                              context,
                              title: '选择歌词高亮动效',
                              current: mobilePrefs.lyricFallbackStyle,
                              options: _lyricStyleOptions,
                              descriptions: _lyricStyleDescriptions,
                            );
                        if (selected != null && context.mounted) {
                          await mobilePrefsController.setLyricFallbackStyle(
                            selected,
                          );
                        }
                      },
                    ),
                  ),
                ),
                if (FloatingLyricsBridge.instance.isSupported) ...[
                  MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.settingsDesktopLyrics,
                      child: SwitchListTile(
                        key: const Key('desktop-lyrics-switch'),
                        title: const Text('桌面悬浮歌词'),
                        subtitle: const Text('切到后台播放时显示，拖动调整位置，连击三次快速锁定'),
                        value: mobilePrefs.desktopLyricsEnabled,
                        onChanged: (v) async {
                          if (!v) {
                            await mobilePrefsController.setDesktopLyricsEnabled(
                              false,
                            );
                            return;
                          }
                          final granted = await FloatingLyricsBridge.instance
                              .canDrawOverlays();
                          if (!context.mounted) return;
                          if (!granted) {
                            ScaffoldMessenger.of(context)
                              ..hideCurrentSnackBar()
                              ..showSnackBar(
                                const SnackBar(
                                  content: Text(
                                    '请授予「显示在其他应用上层」权限后再次开启',
                                  ),
                                ),
                              );
                            await FloatingLyricsBridge.instance
                                .requestOverlayPermission();
                            return;
                          }
                          await mobilePrefsController.setDesktopLyricsEnabled(
                            true,
                          );
                          unawaited(
                            FloatingLyricsBridge.instance
                                .ensureNotificationPermission(),
                          );
                        },
                      ),
                    ),
                  ),
                  if (mobilePrefs.desktopLyricsEnabled) ...[
                    SwitchListTile(
                      key: const Key('desktop-lyrics-translation-switch'),
                      contentPadding: const EdgeInsets.only(
                        left: 32,
                        right: 16,
                      ),
                      dense: true,
                      title: const Text('悬浮歌词显示译文'),
                      value: mobilePrefs.desktopLyricsShowTranslation,
                      onChanged: (v) => mobilePrefsController
                          .setDesktopLyricsShowTranslation(v),
                    ),
                    SwitchListTile(
                      key: const Key('desktop-lyrics-locked-switch'),
                      contentPadding: const EdgeInsets.only(
                        left: 32,
                        right: 16,
                      ),
                      dense: true,
                      title: const Text('锁定悬浮歌词位置'),
                      subtitle: const Text('锁定后可穿透点击，可在通知栏或此处随时解锁'),
                      value: mobilePrefs.desktopLyricsLocked,
                      onChanged: (v) async {
                        await mobilePrefsController.setDesktopLyricsLocked(v);
                        if (v) {
                          unawaited(
                            FloatingLyricsBridge.instance
                                .ensureNotificationPermission(),
                          );
                        }
                      },
                    ),
                    ListTile(
                      key: const Key('desktop-lyrics-reset-pos'),
                      contentPadding: const EdgeInsets.only(
                        left: 32,
                        right: 16,
                      ),
                      dense: true,
                      title: const Text('重置悬浮歌词位置'),
                      subtitle: const Text('恢复到默认居中位置'),
                      trailing: const Icon(AppIcons.restart, size: 18),
                      onTap: () async {
                        await FloatingLyricsBridge.instance.resetPosition();
                        if (context.mounted) {
                          ScaffoldMessenger.of(context)
                            ..hideCurrentSnackBar()
                            ..showSnackBar(
                              const SnackBar(content: Text('已重置悬浮歌词位置')),
                            );
                        }
                      },
                    ),
                  ],
                ],
                if (loudnormSupported)
                  MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.settingsLoudness,
                      child: SwitchListTile(
                        title: const Text('自动响度均衡'),
                        value: p.autoGain,
                        onChanged: (v) => perform(context, () async {
                          await api.playbackSetting('auto_gain', v ? 1 : 0);
                          reload();
                        }),
                      ),
                    ),
                  ),
                ListTile(
                  title: const Text('所有歌曲音量补偿'),
                  trailing: _TrailingValue(label: _formatDb(p.compDb)),
                  onTap: () => _showCompSliderSheet(
                    context,
                    title: '所有歌曲音量补偿',
                    initialValue: p.compDb,
                    onSave: (v) async {
                      await api.playbackSetting('comp', v);
                      reload();
                    },
                  ),
                ),
                if (snapshot.current != null)
                  ListTile(
                    title: const Text('当前歌曲音量补偿'),
                    trailing: _TrailingValue(
                      label: _formatDb(snapshot.songCompDb),
                    ),
                    onTap: () => _showCompSliderSheet(
                      context,
                      title: '当前歌曲音量补偿',
                      initialValue: snapshot.songCompDb,
                      onSave: (v) => api.playbackSetting('song_comp', v),
                    ),
                  ),
                ListTile(
                  title: const Text('定时停止播放'),
                  trailing: _TrailingValue(
                    label: remainingSleep == 0
                        ? '未开启'
                        : '$remainingSleep 分钟',
                  ),
                  onTap: () => _showSleepTimerSheet(
                    context,
                    remainingMinutes: remainingSleep,
                    onSave: (v) => api.playbackSetting('sleep', v),
                  ),
                ),
                if (snapshot.current != null)
                  ListTile(
                    title: const Text('编辑当前歌曲片段'),
                    trailing: const Icon(AppIcons.clip, size: 18),
                    onTap: () => showClipEditorSheet(context, snapshot.current!),
                  ),
              ],
            ),
          ],
        );
      },
    );
  }
}

class _TrailingValue extends StatelessWidget {
  const _TrailingValue({required this.label});

  final String label;

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          label,
          style: TextStyle(color: context.zero.muted, fontSize: 14),
        ),
        const SizedBox(width: 4),
        Icon(
          AppIcons.chevronRight,
          size: 18,
          color: context.zero.muted.withValues(alpha: 0.7),
        ),
      ],
    );
  }
}

class _AccentSwatchChip extends StatelessWidget {
  const _AccentSwatchChip({
    required this.label,
    required this.color,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final Color color;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      borderRadius: BorderRadius.circular(14),
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
        decoration: BoxDecoration(
          color: selected
              ? context.zero.accentSoft
              : context.zero.surfaceMuted,
          borderRadius: BorderRadius.circular(14),
          border: selected
              ? Border.all(color: context.zero.accent, width: 1.5)
              : null,
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 18,
              height: 18,
              decoration: BoxDecoration(
                color: color,
                shape: BoxShape.circle,
              ),
              child: selected
                  ? const Icon(
                      Icons.check_rounded,
                      size: 13,
                      color: Colors.white,
                    )
                  : null,
            ),
            const SizedBox(width: 6),
            Text(
              label,
              style: TextStyle(
                fontSize: 13,
                fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
