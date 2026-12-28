part of 'lyrics_page.dart';

String _formatOffsetSeconds(int ms) {
  final seconds = ms / 1000.0;
  final prefix = seconds > 0.001 ? '+' : '';
  return '$prefix${seconds.toStringAsFixed(1)}s';
}

class _LyricsDegradedBanner extends StatelessWidget {
  const _LyricsDegradedBanner();

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(20, 8, 20, 4),
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        decoration: BoxDecoration(
          color: context.zero.warning.withValues(alpha: 0.12),
          borderRadius: BorderRadius.circular(12),
        ),
        child: Text(
          '所选歌词暂不可用，已自动查找其他歌词；原来的选择已保留。',
          style: TextStyle(color: context.zero.warning, fontSize: 12),
        ),
      ),
    );
  }
}

class _LyricsEmptyState extends StatelessWidget {
  const _LyricsEmptyState({
    required this.lyricsDisabled,
    required this.onRestoreAuto,
    required this.onOpenBinding,
  });

  final bool lyricsDisabled;
  final VoidCallback onRestoreAuto;
  final VoidCallback onOpenBinding;

  @override
  Widget build(BuildContext context) {
    return Center(
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              lyricsDisabled ? '已关闭此歌曲歌词' : '暂无同步歌词，可尝试更换来源。',
              style: TextStyle(color: context.zero.muted, fontSize: 15),
            ),
            const SizedBox(height: 16),
            if (lyricsDisabled)
              Wrap(
                spacing: 12,
                runSpacing: 8,
                alignment: WrapAlignment.center,
                children: [
                  MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.lyricsRestoreAuto,
                      child: FilledButton.tonal(
                        onPressed: onRestoreAuto,
                        child: const Text('恢复自动查找'),
                      ),
                    ),
                  ),
                  MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.lyricsBind,
                      child: OutlinedButton(
                        onPressed: onOpenBinding,
                        child: const Text('切换歌词来源'),
                      ),
                    ),
                  ),
                ],
              )
            else
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.lyricsBind,
                  child: FilledButton.tonal(
                    onPressed: onOpenBinding,
                    child: const Text('更换歌词来源'),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _LyricsFloatingControls extends StatelessWidget {
  const _LyricsFloatingControls({
    required this.hasLines,
    required this.following,
    required this.hasTranslation,
    required this.showTranslation,
    required this.onReturnToCurrent,
    required this.onToggleTranslation,
    required this.onOpenTuneSheet,
  });

  final bool hasLines;
  final bool following;
  final bool hasTranslation;
  final bool showTranslation;
  final VoidCallback onReturnToCurrent;
  final VoidCallback onToggleTranslation;
  final VoidCallback onOpenTuneSheet;

  @override
  Widget build(BuildContext context) {
    final tuneButton = MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.lyricsTune,
        child: Tooltip(
          message: '歌词校时与来源',
          child: _LyricPillButton(
            onPressed: onOpenTuneSheet,
            child: const Icon(AppIcons.tune, size: 17),
          ),
        ),
      ),
    );

    if (!hasLines) {
      return Positioned(
        right: 20,
        bottom: 16,
        child: SafeArea(top: false, child: tuneButton),
      );
    }

    return Positioned(
      left: 20,
      right: 20,
      bottom: 16,
      child: SafeArea(
        top: false,
        child: Row(
          children: [
            if (!following)
              _LyricPillButton(
                onPressed: onReturnToCurrent,
                child: const Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(AppIcons.restart, size: 15),
                    SizedBox(width: 6),
                    Text('回到当前行'),
                  ],
                ),
              ),
            const Spacer(),
            if (hasTranslation) ...[
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.lyricsTranslate,
                  toggled: showTranslation,
                  child: Tooltip(
                    message: showTranslation ? '隐藏译文' : '显示译文',
                    child: _LyricPillButton(
                      active: showTranslation,
                      onPressed: onToggleTranslation,
                      child: const Text(
                        '译',
                        style: TextStyle(
                          fontSize: 14,
                          fontWeight: FontWeight.w700,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 8),
            ],
            tuneButton,
          ],
        ),
      ),
    );
  }
}

class _LyricsSelectionBar extends StatelessWidget {
  const _LyricsSelectionBar({
    required this.selectedCount,
    required this.allSelected,
    required this.onToggleSelectAll,
    required this.onCancel,
    required this.onCopy,
  });

  final int selectedCount;
  final bool allSelected;
  final VoidCallback onToggleSelectAll;
  final VoidCallback onCancel;
  final VoidCallback onCopy;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return Positioned(
      left: 16,
      right: 16,
      bottom: 12,
      child: SafeArea(
        top: false,
        child: Material(
          color: scheme.surfaceContainerHigh,
          elevation: 3,
          borderRadius: BorderRadius.circular(20),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(14, 10, 12, 10),
            child: Row(
              children: [
                Expanded(
                  child: Wrap(
                    spacing: 4,
                    crossAxisAlignment: WrapCrossAlignment.center,
                    children: [
                      Text(
                        '已选 $selectedCount 句',
                        style: TextStyle(
                          color: context.zero.text,
                          fontWeight: FontWeight.w600,
                          fontSize: 13,
                        ),
                      ),
                      TextButton(
                        style: TextButton.styleFrom(
                          visualDensity: VisualDensity.compact,
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                        ),
                        onPressed: onToggleSelectAll,
                        child: Text(allSelected ? '全不选' : '全选'),
                      ),
                      TextButton(
                        style: TextButton.styleFrom(
                          visualDensity: VisualDensity.compact,
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                        ),
                        onPressed: onCancel,
                        child: const Text('取消'),
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.lyricsCopy,
                    child: FilledButton.icon(
                      style: FilledButton.styleFrom(
                        minimumSize: const Size(0, 42),
                        padding: const EdgeInsets.symmetric(horizontal: 16),
                      ),
                      onPressed: selectedCount == 0 ? null : onCopy,
                      icon: const Icon(AppIcons.copy, size: 16),
                      label: const Text('复制歌词'),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _LyricsTuneSheet extends ConsumerWidget {
  const _LyricsTuneSheet({
    required this.source,
    required this.localOffsetMs,
    required this.lyricsDisabled,
    required this.onSetOffset,
    required this.onAction,
  });

  final String source;
  final int localOffsetMs;
  final bool lyricsDisabled;
  final ValueChanged<int> onSetOffset;
  final ValueChanged<String> onAction;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final fallbackStyle = ref.watch(
      mobilePrefsProvider.select((p) => p.lyricFallbackStyle),
    );
    return SafeArea(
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
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '歌词校时与来源',
                        style: Theme.of(context).textTheme.titleMedium,
                      ),
                      const SizedBox(height: 4),
                      Text(
                        '来源：${source.isEmpty ? '自动匹配' : source} · 偏移 ${_formatOffsetSeconds(localOffsetMs)}',
                        style: TextStyle(
                          color: context.zero.muted,
                          fontSize: 13,
                        ),
                      ),
                    ],
                  ),
                ),
                TextButton(
                  onPressed: localOffsetMs == 0 ? null : () => onSetOffset(0),
                  child: const Text('重置偏移'),
                ),
              ],
            ),
            const SizedBox(height: 16),
            Row(
              children: [
                for (final (label, delta) in const [
                  ('-0.5s', -500),
                  ('-0.1s', -100),
                  ('+0.1s', 100),
                  ('+0.5s', 500),
                ]) ...[
                  if (delta != -500) const SizedBox(width: 8),
                  Expanded(
                    child: OutlinedButton(
                      style: OutlinedButton.styleFrom(
                        padding: const EdgeInsets.symmetric(horizontal: 4),
                        minimumSize: const Size(0, 44),
                      ),
                      onPressed: () => onSetOffset(localOffsetMs + delta),
                      child: Text(label),
                    ),
                  ),
                ],
              ],
            ),
            const SizedBox(height: 16),
            const Divider(height: 1),
            const SizedBox(height: 12),
            Text('歌词高亮效果', style: Theme.of(context).textTheme.titleSmall),
            const SizedBox(height: 4),
            Text(
              '逐字歌词默认逐字推进；普通歌词可选择兜底高亮方式',
              style: TextStyle(color: context.zero.muted, fontSize: 12),
            ),
            const SizedBox(height: 10),
            SegmentedButton<LyricFallbackStyle>(
              showSelectedIcon: false,
              style: const ButtonStyle(visualDensity: VisualDensity.compact),
              segments: [
                for (final style in LyricFallbackStyle.values)
                  ButtonSegment<LyricFallbackStyle>(
                    value: style,
                    label: Text(style.label),
                  ),
              ],
              selected: {fallbackStyle},
              onSelectionChanged: (selection) {
                if (selection.isEmpty) return;
                unawaited(
                  ref
                      .read(mobilePrefsProvider.notifier)
                      .setLyricFallbackStyle(selection.first),
                );
              },
            ),
            const SizedBox(height: 16),
            const Divider(height: 1),
            const SizedBox(height: 8),
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.lyricsBind,
                child: ListTile(
                  contentPadding: EdgeInsets.zero,
                  leading: const Icon(AppIcons.lyrics),
                  title: const Text('更换歌词来源'),
                  subtitle: const Text('搜索在线歌词、导入 LRC 或指定本机歌曲歌词'),
                  trailing: const Icon(AppIcons.chevronRight, size: 18),
                  onTap: () => onAction('bind'),
                ),
              ),
            ),
            if (lyricsDisabled)
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.lyricsRestoreAuto,
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(AppIcons.restart),
                    title: const Text('恢复自动查找歌词'),
                    subtitle: const Text('取消关闭，按默认策略自动匹配歌词'),
                    onTap: () => onAction('restore'),
                  ),
                ),
              )
            else
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.lyricsDisable,
                  child: ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(AppIcons.lyricsOff),
                    title: const Text('关闭此曲歌词（设为无歌词）'),
                    subtitle: const Text('不再自动匹配歌词，可随时恢复'),
                    onTap: () => onAction('disable'),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _LyricPillButton extends StatelessWidget {
  const _LyricPillButton({
    required this.child,
    this.onPressed,
    this.active = false,
  });

  final Widget child;
  final VoidCallback? onPressed;
  final bool active;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final enabled = onPressed != null;
    final bg = active
        ? scheme.primaryContainer
        : scheme.surfaceContainerHigh.withValues(alpha: enabled ? 0.9 : 0.55);
    final fg = active
        ? scheme.onPrimaryContainer
        : scheme.onSurface.withValues(alpha: enabled ? 0.88 : 0.36);
    return Material(
      color: bg,
      shape: const StadiumBorder(),
      clipBehavior: ui.Clip.antiAlias,
      child: InkWell(
        onTap: onPressed,
        child: ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 40, minHeight: 38),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
            child: DefaultTextStyle.merge(
              style: TextStyle(
                color: fg,
                fontSize: 13,
                fontWeight: FontWeight.w600,
              ),
              child: IconTheme.merge(
                data: IconThemeData(color: fg),
                child: Center(widthFactor: 1, child: child),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
