import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../core/developer_log.dart';
import '../shared/brand_mark.dart';
import '../shared/cover_art.dart';
import '../shared/playback.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'navigation.dart';
import 'session.dart';
import 'song_actions.dart';
import 'song_selection.dart';
import 'track_feedback.dart';

part 'content_comments_pane.dart';
part 'content_comment_widgets.dart';
part 'content_browse_body.dart';

bool _openingAuthors = false;

Future<void> openAuthors(
  BuildContext context,
  CoreApi api,
  Song song, {
  bool authorsOnly = true,
}) async {
  if (_openingAuthors) return;
  _openingAuthors = true;
  final messenger = ScaffoldMessenger.maybeOf(context);
  showZeroToast(context, '正在读取作者信息…', duration: const Duration(seconds: 2));
  try {
    await perform(context, () async {
      final profiles = await api.profiles(
        songRef(song),
        authorsOnly: authorsOnly,
      );
      messenger?.hideCurrentSnackBar();
      if (!context.mounted) return;
      if (profiles.entries.isEmpty) {
        showZeroToast(
          context,
          authorsOnly ? '没有可用的作者主页' : '没有可用的作者、分 P 或合集信息',
        );
        return;
      }
      BrowseEntry? chosen;
      if (profiles.entries.length == 1) {
        chosen = profiles.entries.first;
      } else {
        chosen = await showModalBottomSheet<BrowseEntry>(
          context: context,
          useRootNavigator: false,
          showDragHandle: true,
          builder: (sheetContext) => SafeArea(
            top: false,
            child: ListView(
              shrinkWrap: true,
              children: [
                for (final e in profiles.entries)
                  ListTile(
                    leading: e.cover.isNotEmpty
                        ? CoverArt(
                            source: e.ref?.source ?? song.source,
                            cover: e.cover,
                            size: 40,
                            radius: 8,
                          )
                        : Icon(browseKindIcon(e.ref?.kind), size: 22),
                    title: Text(
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                    ),
                    subtitle: e.subtitle.isEmpty ? null : Text(e.subtitle),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () => Navigator.pop(sheetContext, e),
                  ),
              ],
            ),
          ),
        );
      }
      if (context.mounted && chosen?.ref != null) {
        final pageTitle = chosen!.title.trim().isNotEmpty
            ? chosen.title.trim()
            : browseKindLabel(chosen.ref!.kind);
        await openFeature(context, pageTitle, BrowseBody(ref: chosen.ref!));
      }
    });
  } finally {
    messenger?.hideCurrentSnackBar();
    _openingAuthors = false;
  }
}

Future<void> showContentSheet(
  BuildContext context, {
  Song? song,
  int initialTab = 0,
}) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: false,
    isScrollControlled: true,
    showDragHandle: false,
    backgroundColor: Colors.transparent,
    builder: (sheetContext) => _ContentSheet(
      song: song,
      initialTab: initialTab.clamp(0, 1),
    ),
  );
}

class _ContentSheet extends ConsumerStatefulWidget {
  const _ContentSheet({this.song, this.initialTab = 0});

  final Song? song;
  final int initialTab;

  @override
  ConsumerState<_ContentSheet> createState() => _ContentSheetState();
}

class _ContentSheetState extends ConsumerState<_ContentSheet> {
  late int _tab = widget.initialTab;

  @override
  Widget build(BuildContext context) {
    final current = ref.watch(
      playerProvider.select((view) => view.snapshot.current),
    );
    final effectiveSong = widget.song ?? current;
    final source = effectiveSong == null
        ? null
        : ref.watch(sourceListProvider).lookup(effectiveSong.source);
    final comments = source?.has('comments') == true;
    final related = source?.has('related') == true;
    final tab = comments && related
        ? _tab
        : related
        ? 1
        : 0;
    final scheme = Theme.of(context).colorScheme;

    return DraggableScrollableSheet(
      initialChildSize: 0.72,
      minChildSize: 0.5,
      maxChildSize: 0.94,
      expand: false,
      builder: (context, scrollController) => Material(
        color: context.zero.surface,
        borderRadius: const BorderRadius.vertical(top: Radius.circular(24)),
        clipBehavior: Clip.antiAlias,
        child: SafeArea(
          top: false,
          child: Column(
            children: [
              const SizedBox(height: 10),
              Container(
                width: 36,
                height: 4,
                decoration: BoxDecoration(
                  color: scheme.outlineVariant,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 12, 8, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: SegmentedButton<int>(
                        showSelectedIcon: false,
                        segments: [
                          ButtonSegment<int>(
                            value: 0,
                            label: const Text('评论'),
                            enabled: comments,
                          ),
                          ButtonSegment<int>(
                            value: 1,
                            label: const Text('相关推荐'),
                            enabled: related,
                          ),
                        ],
                        selected: {tab},
                        onSelectionChanged: (next) {
                          if (next.isNotEmpty) {
                            setState(() => _tab = next.first);
                          }
                        },
                      ),
                    ),
                    const SizedBox(width: 4),
                    IconButton(
                      tooltip: '关闭',
                      onPressed: () => Navigator.pop(context),
                      icon: const Icon(AppIcons.close, size: 20),
                    ),
                  ],
                ),
              ),
              const Divider(height: 1),
              Expanded(
                child: effectiveSong == null
                    ? Center(
                        child: Text(
                          '暂无正在播放的歌曲',
                          style: TextStyle(color: context.zero.muted),
                        ),
                      )
                    : !comments && !related
                    ? const Center(child: Text('该来源暂无评论或相关推荐'))
                    : tab == 0
                    ? _CommentsPane(
                        key: ValueKey('sheet-comments-${effectiveSong.id}'),
                        song: effectiveSong,
                        scrollController: scrollController,
                      )
                    : _RelatedPane(
                        key: ValueKey('sheet-related-${effectiveSong.id}'),
                        song: effectiveSong,
                        scrollController: scrollController,
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class ContentBody extends StatelessWidget {
  const ContentBody({required this.song, this.related = false, super.key});

  final Song song;
  final bool related;

  @override
  Widget build(BuildContext context) {
    return related ? _RelatedPane(song: song) : _CommentsPane(song: song);
  }
}

/// Chinese fallback label for a [BrowseKind].
String browseKindLabel(BrowseKind? kind) {
  if (kind == null) return '浏览';
  return switch (kind.value) {
    'artist' => '歌手主页',
    'user' => '用户主页',
    'user-programs' => '声音节目',
    'radio' => '播客电台',
    'radios' => '播客与电台',
    'playlist' => '歌单',
    'daily' => '每日推荐',
    'radar' => '私人雷达',
    'toplist' => '排行榜',
    'fm' => '私人漫游',
    'radio-sub' => '订阅的播客',
    'radio-recommend' => '推荐播客',
    'radio-categories' => '播客分类',
    'radio-category' => '播客分类',
    'radio-programs' => '电台节目',
    'popular' => '热门视频',
    'ranking' => '排行榜',
    'region' => '分区热门',
    'regions' => '更多分区',
    'video-parts' => '视频分 P',
    'season' => '合集',
    'series' => '系列',
    'favorite' => '收藏夹',
    'collected' => '订阅的收藏夹与合集',
    'watch-later' => '稍后再看',
    'user-collections' => '合集与系列',
    _ => '浏览',
  };
}

/// Icon helper for a [BrowseKind] entry without a cover image.
IconData browseKindIcon(BrowseKind? kind) {
  if (kind == null) return AppIcons.discover;
  if (kind == BrowseKind.valueDaily) return AppIcons.discover;
  if (kind == BrowseKind.valueRadar) return AppIcons.related;
  if (kind == BrowseKind.valueToplist) return AppIcons.ordered;
  if (kind == BrowseKind.valueFm) return AppIcons.waveform;
  if (kind == BrowseKind.valueRadios ||
      kind == BrowseKind.valueRadio ||
      kind == BrowseKind.valueRadioSub ||
      kind == BrowseKind.valueRadioRecommend ||
      kind == BrowseKind.valueRadioCategories ||
      kind == BrowseKind.valueRadioCategory ||
      kind == BrowseKind.valueRadioPrograms) {
    return AppIcons.podcast;
  }
  if (kind == BrowseKind.valuePopular) return AppIcons.related;
  if (kind == BrowseKind.valueRanking) return AppIcons.ordered;
  if (kind == BrowseKind.valueRegion || kind == BrowseKind.valueRegions) {
    return AppIcons.library;
  }
  if (kind == BrowseKind.valueVideoParts) return AppIcons.ordered;
  if (kind == BrowseKind.valueSeason ||
      kind == BrowseKind.valueSeries ||
      kind == BrowseKind.valueUserCollections) {
    return AppIcons.library;
  }
  if (kind == BrowseKind.valueFavorite || kind == BrowseKind.valueCollected) {
    return AppIcons.folder;
  }
  if (kind == BrowseKind.valueWatchLater) return AppIcons.queue;
  if (kind == BrowseKind.valuePlaylist) return AppIcons.queue;
  if (kind == BrowseKind.valueArtist ||
      kind == BrowseKind.valueUser ||
      kind == BrowseKind.valueUserPrograms) {
    return AppIcons.person;
  }
  return AppIcons.discover;
}

bool _isBrowseImported(List<Playlist> playlists, BrowseRef target) {
  final browseRemoteId = switch (target.kind.value) {
    'daily' => 'daily',
    'playlist' => target.id,
    _ =>
      target.id.isEmpty
          ? 'browse:${target.kind.value}'
          : 'browse:${target.kind.value}:${target.id}',
  };
  final expectedRemoteIds = <String>{
    browseRemoteId,
    if (target.kind == BrowseKind.valueSeason && target.id.isNotEmpty)
      'season:${target.id}',
    if (target.kind == BrowseKind.valueSeries && target.id.isNotEmpty)
      'series:${target.id}',
    if (target.kind == BrowseKind.valueFavorite && target.id.isNotEmpty)
      target.id,
    if (target.kind == BrowseKind.valueWatchLater) 'watchlater',
  };
  return playlists.any(
    (p) => p.source == target.source && expectedRemoteIds.contains(p.remoteId),
  );
}

class _RelatedPane extends ConsumerWidget {
  const _RelatedPane({required this.song, this.scrollController, super.key});

  final Song song;
  final ScrollController? scrollController;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final policy = ref.watch(trackPolicyProvider(trackKey(song)));
    if (policy.isLoading) {
      return const Center(child: CircularProgressIndicator());
    }
    if (ref.watch(sourceListProvider).lookup(song.source)?.has('related') !=
            true ||
        policy.valueOrNull?.supportsRelated != true) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text(
            '该曲目暂无相关推荐',
            textAlign: TextAlign.center,
            style: TextStyle(color: context.zero.muted),
          ),
        ),
      );
    }
    final api = ref.watch(coreApiProvider);
    return SongSelectionScope(
      target: song.id,
      child: AsyncFeature<RelatedPage>(
        target: song.id,
        load: () => api.related(songRef(song)),
        builder: (context, data, reload) {
          final songs = [
            for (final candidate in data.candidates)
              songFromTrack(candidate.track),
          ];
          return songs.isEmpty
              ? const Center(child: Text('暂无相关推荐'))
              : ListView.builder(
                  controller: scrollController,
                  padding: const EdgeInsets.only(bottom: 16),
                  itemCount: songs.length + 1,
                  itemBuilder: (context, index) {
                    if (index == 0) return const SongSelectionBar();
                    final candidate = data.candidates[index - 1];
                    return FeatureSong(
                      song: songs[index - 1],
                      partCount: candidate.track.partCount,
                      queue: songs,
                    );
                  },
                );
        },
      ),
    );
  }
}

class PageControls extends StatelessWidget {
  const PageControls({
    required this.page,
    required this.hasNext,
    required this.onPage,
    super.key,
  });

  final int page;
  final bool hasNext;
  final ValueChanged<int> onPage;

  @override
  Widget build(BuildContext context) => SafeArea(
    top: false,
    child: Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        TextButton(
          onPressed: page > 1 ? () => onPage(page - 1) : null,
          child: const Text('上一页'),
        ),
        Text('第 $page 页'),
        TextButton(
          onPressed: hasNext ? () => onPage(page + 1) : null,
          child: const Text('下一页'),
        ),
      ],
    ),
  );
}

class FeatureSong extends StatelessWidget {
  const FeatureSong({
    required this.song,
    this.partCount = 0,
    this.queue,
    this.extra = const <SongAction>[],
    this.onExtra,
    super.key,
  });

  final Song song;
  final int partCount;
  final List<Song>? queue;
  final List<SongAction> extra;
  final FutureOr<void> Function(String action)? onExtra;

  @override
  Widget build(BuildContext context) => SelectableSong(
    song: song,
    partCount: partCount,
    queue: queue,
    extra: extra,
    onExtra: onExtra,
  );
}
