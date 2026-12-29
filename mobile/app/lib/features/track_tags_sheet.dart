import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import 'tag_filter_page.dart';

const _emptyTagFacets = TagFacetsResult(
  tags: <TagFacet>[],
  energies: <EnergyFacet>[],
  instrumentalCount: 0,
  vocalCount: 0,
  taggedCount: 0,
  totalCount: 0,
);

TrackTagsInfo _emptyTrackTags(String songId) => TrackTagsInfo(
  songId: songId,
  found: false,
  tags: const <String>[],
  summary: '',
  instrumental: null,
  energy: '',
  updatedAt: '',
);

class _LibraryVersionController extends Notifier<int> {
  @override
  int build() {
    final api = ref.watch(coreApiProvider);
    final subscription = api.changes.listen((event) {
      if (event == 'library.changed' || event == 'all.changed') {
        state = state + 1;
      }
    });
    ref.onDispose(subscription.cancel);
    return 0;
  }
}

/// Increments whenever the core broadcasts `library.changed` or `all.changed`
/// so derived library queries (tag facets, track tags) refresh automatically.
final libraryVersionProvider = NotifierProvider<_LibraryVersionController, int>(
  _LibraryVersionController.new,
);

/// Aggregated semantic tag, energy, and vocal/instrumental facets for the whole
/// library (`playlistId == ''`) or a specific playlist.
final tagFacetsProvider = FutureProvider.autoDispose
    .family<TagFacetsResult, String>((ref, playlistId) async {
      ref.watch(libraryVersionProvider);
      final api = ref.watch(coreApiProvider);
      if (api is! CoreFeatureTransport) return _emptyTagFacets;
      try {
        return await api.listTagFacets(playlistId: playlistId);
      } on UnsupportedError {
        return _emptyTagFacets;
      } on RpcException catch (error) {
        if (error.code == RpcCode.methodNotFound) return _emptyTagFacets;
        rethrow;
      }
    });

/// Structured semantic tags and summary for a single song.
final trackTagsProvider = FutureProvider.autoDispose
    .family<TrackTagsInfo, String>((ref, songId) async {
      ref.watch(libraryVersionProvider);
      final api = ref.watch(coreApiProvider);
      if (songId.isEmpty || api is! CoreFeatureTransport) {
        return _emptyTrackTags(songId);
      }
      try {
        return await api.getTrackTags(songId: songId);
      } on UnsupportedError {
        return _emptyTrackTags(songId);
      } on RpcException catch (error) {
        if (error.code == RpcCode.methodNotFound) {
          return _emptyTrackTags(songId);
        }
        rethrow;
      }
    });

/// Full Chinese label for a semantic energy bucket (`low` / `medium` / `high`).
String trackEnergyLabel(String energy) => switch (energy.trim().toLowerCase()) {
  'low' => '低能量',
  'medium' => '中能量',
  'high' => '高能量',
  '' => '',
  _ => energy.trim(),
};

/// Short Chinese label for compact energy chips (`低` / `中` / `高`).
String trackEnergyShortLabel(String energy) =>
    switch (energy.trim().toLowerCase()) {
      'low' => '低',
      'medium' => '中',
      'high' => '高',
      '' => '',
      _ => energy.trim(),
    };

/// Formats an ISO-8601 `updated_at` timestamp into `YYYY-MM-DD HH:mm`.
String formatTrackTagsTime(String raw) {
  final trimmed = raw.trim();
  if (trimmed.isEmpty) return '';
  final parsed = DateTime.tryParse(trimmed)?.toLocal();
  if (parsed == null) return trimmed;
  String two(int n) => n.toString().padLeft(2, '0');
  return '${parsed.year}-${two(parsed.month)}-${two(parsed.day)} '
      '${two(parsed.hour)}:${two(parsed.minute)}';
}

/// Whether [info] carries any user-visible AI semantic metadata.
bool hasTrackTagsContent(TrackTagsInfo info) =>
    info.tags.isNotEmpty ||
    info.summary.trim().isNotEmpty ||
    info.instrumental != null ||
    info.energy.trim().isNotEmpty;

/// Opens the song AI semantic tags & summary modal bottom sheet.
///
/// Tapping a tag chip inside the sheet closes the sheet and either invokes
/// [onSelectTag] or pushes [TagFilterBody] pre-filtered to that tag.
Future<void> showTrackTagsSheet(
  BuildContext context,
  WidgetRef ref,
  Song song, {
  ValueChanged<String>? onSelectTag,
}) async {
  final selectedTag = await showModalBottomSheet<String>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    isScrollControlled: true,
    constraints: BoxConstraints(
      maxHeight: MediaQuery.sizeOf(context).height * 0.78,
    ),
    backgroundColor: context.zero.surface,
    builder: (sheetContext) => TrackTagsSheet(
      song: song,
      onSelectTag: (tag) => Navigator.pop(sheetContext, tag),
    ),
  );
  if (selectedTag == null || selectedTag.isEmpty) return;
  if (onSelectTag != null) {
    onSelectTag(selectedTag);
    return;
  }
  if (!context.mounted) return;
  await openTagFilterPage(context, initialTags: [selectedTag]);
}

/// Bottom sheet body showing full AI semantic tags, summary, and track traits.
class TrackTagsSheet extends ConsumerWidget {
  const TrackTagsSheet({
    required this.song,
    this.onSelectTag,
    super.key,
  });

  final Song song;
  final ValueChanged<String>? onSelectTag;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final asyncTags = ref.watch(trackTagsProvider(song.id));
    return SafeArea(
      key: const Key('track-tags-sheet'),
      top: false,
      child: SingleChildScrollView(
        padding: const EdgeInsets.fromLTRB(20, 0, 20, 20),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _TrackTagsHeader(song: song),
            const SizedBox(height: 12),
            const Divider(height: 1),
            const SizedBox(height: 14),
            asyncTags.when(
              loading: () => Padding(
                padding: const EdgeInsets.symmetric(vertical: 28),
                child: Row(
                  mainAxisAlignment: MainAxisAlignment.center,
                  children: [
                    const SizedBox(
                      width: 16,
                      height: 16,
                      child: CircularProgressIndicator(strokeWidth: 2),
                    ),
                    const SizedBox(width: 10),
                    Text(
                      '正在读取 AI 标签…',
                      style: TextStyle(color: context.zero.muted, fontSize: 13),
                    ),
                  ],
                ),
              ),
              error: (error, _) => Padding(
                padding: const EdgeInsets.symmetric(vertical: 20),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      '读取 AI 标签失败：${errorText(error)}',
                      textAlign: TextAlign.center,
                      style: TextStyle(color: context.zero.danger, fontSize: 13),
                    ),
                    const SizedBox(height: 8),
                    TextButton(
                      key: const Key('track-tags-retry'),
                      onPressed: () =>
                          ref.invalidate(trackTagsProvider(song.id)),
                      child: const Text('重试'),
                    ),
                  ],
                ),
              ),
              data: (info) {
                if (!info.found || !hasTrackTagsContent(info)) {
                  return const _TrackTagsEmptyState();
                }
                return _TrackTagsBody(info: info, onSelectTag: onSelectTag);
              },
            ),
          ],
        ),
      ),
    );
  }
}

class _TrackTagsHeader extends StatelessWidget {
  const _TrackTagsHeader({required this.song});

  final Song song;

  @override
  Widget build(BuildContext context) {
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          width: 36,
          height: 36,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: context.zero.accentSoft,
            borderRadius: BorderRadius.circular(10),
          ),
          child: Icon(AppIcons.tags, size: 18, color: context.zero.accent),
        ),
        const SizedBox(width: 12),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                songDisplayTitle(song),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 16,
                  fontWeight: FontWeight.w700,
                  color: context.zero.text,
                ),
              ),
              if (song.artist.trim().isNotEmpty) ...[
                const SizedBox(height: 2),
                Text(
                  song.artist.trim(),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 13, color: context.zero.muted),
                ),
              ],
            ],
          ),
        ),
      ],
    );
  }
}

class _TrackTagsEmptyState extends StatelessWidget {
  const _TrackTagsEmptyState();

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 28, horizontal: 12),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Icon(
            AppIcons.tag,
            size: 32,
            color: context.zero.muted.withValues(alpha: 0.5),
          ),
          const SizedBox(height: 10),
          Text(
            '暂无 AI 语义标签',
            key: const Key('track-tags-empty'),
            style: TextStyle(
              fontSize: 15,
              fontWeight: FontWeight.w600,
              color: context.zero.text,
            ),
          ),
          const SizedBox(height: 6),
          Text(
            '在桌面端或 MCP 整理并同步标签后，这里会展示歌曲的语义标签与摘要。',
            textAlign: TextAlign.center,
            style: TextStyle(
              fontSize: 12.5,
              color: context.zero.muted,
              height: 1.45,
            ),
          ),
        ],
      ),
    );
  }
}

class _TrackTagsBody extends StatelessWidget {
  const _TrackTagsBody({
    required this.info,
    required this.onSelectTag,
  });

  final TrackTagsInfo info;
  final ValueChanged<String>? onSelectTag;

  @override
  Widget build(BuildContext context) {
    final energyText = trackEnergyLabel(info.energy);
    final updatedText = formatTrackTagsTime(info.updatedAt);
    final summary = info.summary.trim();
    final hasBadges =
        info.instrumental != null || energyText.isNotEmpty || updatedText.isNotEmpty;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (hasBadges) ...[
          Wrap(
            spacing: 8,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (info.instrumental != null)
                _TraitBadge(
                  key: const Key('track-tags-instrumental'),
                  label: info.instrumental! ? '纯音乐' : '人声',
                  highlighted: true,
                ),
              if (energyText.isNotEmpty)
                _TraitBadge(
                  key: const Key('track-tags-energy'),
                  label: energyText,
                ),
              if (updatedText.isNotEmpty)
                Text(
                  '更新于 $updatedText',
                  key: const Key('track-tags-updated-at'),
                  style: TextStyle(fontSize: 12, color: context.zero.muted),
                ),
            ],
          ),
          const SizedBox(height: 16),
        ],
        if (info.tags.isNotEmpty) ...[
          Row(
            children: [
              Text(
                '语义标签',
                style: TextStyle(
                  fontSize: 12.5,
                  fontWeight: FontWeight.w600,
                  color: context.zero.muted,
                ),
              ),
              const Spacer(),
              Text(
                '点击筛选同类歌曲',
                style: TextStyle(fontSize: 11.5, color: context.zero.muted),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              for (final tag in info.tags)
                ActionChip(
                  key: ValueKey('track-tag-chip-$tag'),
                  visualDensity: VisualDensity.compact,
                  backgroundColor: context.zero.surfaceMuted,
                  label: Text(
                    tag,
                    style: TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w500,
                      color: context.zero.text,
                    ),
                  ),
                  onPressed: () => onSelectTag?.call(tag),
                ),
            ],
          ),
          if (summary.isNotEmpty) const SizedBox(height: 18),
        ],
        if (summary.isNotEmpty) ...[
          Text(
            'AI 摘要',
            style: TextStyle(
              fontSize: 12.5,
              fontWeight: FontWeight.w600,
              color: context.zero.muted,
            ),
          ),
          const SizedBox(height: 8),
          Container(
            padding: const EdgeInsets.all(14),
            decoration: BoxDecoration(
              color: context.zero.canvas,
              borderRadius: BorderRadius.circular(14),
              border: Border.all(color: context.zero.line.withValues(alpha: 0.7)),
            ),
            child: SelectableText(
              summary,
              key: const Key('track-tags-summary'),
              style: TextStyle(
                fontSize: 14,
                height: 1.55,
                color: context.zero.text,
              ),
            ),
          ),
        ],
      ],
    );
  }
}

class _TraitBadge extends StatelessWidget {
  const _TraitBadge({
    required this.label,
    this.highlighted = false,
    super.key,
  });

  final String label;
  final bool highlighted;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: highlighted ? context.zero.accentSoft : context.zero.surfaceMuted,
        borderRadius: BorderRadius.circular(8),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 12,
            fontWeight: FontWeight.w600,
            color: highlighted ? context.zero.accent : context.zero.text,
          ),
        ),
      ),
    );
  }
}
