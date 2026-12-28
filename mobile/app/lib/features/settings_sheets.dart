part of 'settings_page.dart';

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
