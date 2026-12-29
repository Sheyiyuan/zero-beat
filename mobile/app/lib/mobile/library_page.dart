import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/history_page.dart';
import '../features/library_actions.dart';
import '../features/navigation.dart';
import '../features/playlist_manage_body.dart';
import '../features/session.dart';
import '../features/tag_filter_page.dart';
import '../features/track_tags_sheet.dart';
import '../shared/library_pane.dart';

/// A real nested route preserves the playlist list and its scroll offset.
class MobileLibraryPage extends ConsumerWidget {
  const MobileLibraryPage({super.key});

  void _openPlaylist(
    BuildContext context,
    WidgetRef ref,
    Playlist playlist, {
    bool initialManage = false,
  }) {
    final library = ref.read(libraryProvider);
    if (library.selectedPlaylistId != playlist.id || !library.loaded) {
      ref.read(libraryProvider.notifier).selectPlaylist(playlist.id);
    }
    final selectionMode = ValueNotifier<bool>(false);
    final manageMode = ValueNotifier<bool>(initialManage);
    void openManage() {
      selectionMode.value = false;
      manageMode.value = true;
    }

    openFeature(
      context,
      playlist.title,
      _PlaylistDetailBody(
        playlist: playlist,
        selectionMode: selectionMode,
        manageMode: manageMode,
      ),
      actions: [
        ValueListenableBuilder<bool>(
          valueListenable: manageMode,
          builder: (context, managing, _) {
            if (managing) return const SizedBox.shrink();
            return Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                IconButton(
                  tooltip: '搜本歌单',
                  icon: const Icon(AppIcons.search),
                  onPressed: () => openFeature(
                    context,
                    '搜索「${playlist.title}」',
                    LocalSearchBody(playlistId: playlist.id),
                  ),
                ),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.libraryManage,
                    child: IconButton(
                      key: const Key('playlist-manage-toggle'),
                      tooltip: '管理（含隐藏与分 P）',
                      icon: const Icon(AppIcons.tune),
                      onPressed: openManage,
                    ),
                  ),
                ),
                ValueListenableBuilder<bool>(
                  valueListenable: selectionMode,
                  builder: (context, selecting, _) => MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.librarySelectMode,
                      child: selecting
                          ? TextButton(
                              onPressed: () => selectionMode.value = false,
                              child: const Text('完成'),
                            )
                          : IconButton(
                              tooltip: '多选',
                              icon: const Icon(AppIcons.select),
                              onPressed: () => selectionMode.value = true,
                            ),
                    ),
                  ),
                ),
                _PlaylistOverflowAction(
                  playlist: playlist,
                  onOpenManage: openManage,
                ),
              ],
            );
          },
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final library = ref.watch(libraryProvider);
    if (library.playlists.isEmpty) {
      if (library.loading) return const Center(child: Text('正在读取曲库'));
      if (library.error.isNotEmpty) {
        return Center(
          child: TextButton(
            onPressed: ref.read(libraryProvider.notifier).retry,
            child: Text('${library.error}\n重试'),
          ),
        );
      }
      final topInset = MediaQuery.paddingOf(context).top;
      final bottomInset = FloatingBottomInset.of(context);
      return Column(
        children: [
          Padding(
            padding: EdgeInsets.fromLTRB(20, topInset + 12, 8, 4),
            child: Row(
              children: [
                Expanded(
                  child: PageHeader(title: '曲库', subtitle: '本地音乐与导入的平台歌单。'),
                ),
                LibraryTools(),
              ],
            ),
          ),
          Expanded(
            child: RefreshIndicator(
              key: const Key('mobile-library-refresh-empty'),
              onRefresh: () => refreshLibraryNow(context, ref),
              child: ListView(
                physics: const AlwaysScrollableScrollPhysics(),
                padding: EdgeInsets.fromLTRB(28, 40, 28, 40 + bottomInset),
                children: [
                  Column(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        AppIcons.library,
                        size: 48,
                        color: context.zero.muted.withValues(alpha: 0.55),
                      ),
                      const SizedBox(height: 16),
                      Text(
                        '这里还没有歌单',
                        key: const Key('empty-library'),
                        style: TextStyle(
                          fontSize: 18,
                          fontWeight: FontWeight.w600,
                          color: context.zero.text,
                        ),
                      ),
                      const SizedBox(height: 8),
                      Text(
                        '导入网易云或哔哩哔哩歌单，或扫描本机音频文件夹，马上开始听歌。',
                        textAlign: TextAlign.center,
                        style: TextStyle(
                          color: context.zero.muted,
                          height: 1.45,
                        ),
                      ),
                      const SizedBox(height: 24),
                      SizedBox(
                        width: double.infinity,
                        child: FilledButton.icon(
                          onPressed: () => openImportPlaylists(context, ref),
                          icon: const Icon(AppIcons.download, size: 18),
                          label: const Text('导入平台歌单'),
                        ),
                      ),
                      const SizedBox(height: 10),
                      SizedBox(
                        width: double.infinity,
                        child: FilledButton.tonalIcon(
                          onPressed: () => addLocalFolderAction(context, ref),
                          icon: const Icon(AppIcons.folderOpen, size: 18),
                          label: const Text('添加本地文件夹'),
                        ),
                      ),
                      const SizedBox(height: 8),
                      TextButton(
                        onPressed: () => showCreatePlaylistDialog(context, ref),
                        child: const Text('新建歌单'),
                      ),
                    ],
                  ),
                ],
              ),
            ),
          ),
        ],
      );
    }
    final topInset = MediaQuery.paddingOf(context).top;
    final bottomInset = FloatingBottomInset.of(context);
    return Column(
      children: [
        Padding(
          padding: EdgeInsets.fromLTRB(20, topInset + 12, 8, 4),
          child: Row(
            children: [
              const Expanded(
                child: PageHeader(title: '曲库', subtitle: '本地音乐与导入的平台歌单。'),
              ),
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.libraryLocalSearch,
                  child: IconButton(
                    tooltip: '搜索本地曲库',
                    icon: const Icon(AppIcons.localSearch),
                    onPressed: () =>
                        openFeature(context, '本地曲库搜索', const LocalSearchBody()),
                  ),
                ),
              ),
              const LibraryTools(),
            ],
          ),
        ),
        if (library.refreshing)
          const LinearProgressIndicator(
            key: Key('mobile-library-refresh-progress'),
            minHeight: 2,
          ),
        if (library.warning.isNotEmpty)
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 4, 20, 4),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Text(
                library.warning,
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(color: context.zero.warning, fontSize: 12),
              ),
            ),
          ),
        Expanded(
          child: RefreshIndicator(
            key: const Key('mobile-library-refresh'),
            onRefresh: () => refreshLibraryNow(context, ref),
            child: ListView.builder(
              key: const PageStorageKey('mobile-playlists'),
              physics: const AlwaysScrollableScrollPhysics(),
              padding: EdgeInsets.fromLTRB(0, 0, 0, 16 + bottomInset),
              itemCount: library.playlists.length + 1,
              itemBuilder: (context, index) {
                if (index == 0) {
                  return const _LibraryQuickEntries();
                }
                final playlistIndex = index - 1;
                final playlist = library.playlists[playlistIndex];
                final last = playlistIndex == library.playlists.length - 1;
                return Column(
                  children: [
                    if (playlistIndex > 0)
                      const Divider(height: 1, indent: 80, endIndent: 20),
                    PlaylistRow(
                      key: ValueKey('playlist-item-${playlist.id}'),
                      playlist: playlist,
                      iconSize: 44,
                      contentPadding: const EdgeInsets.fromLTRB(20, 0, 8, 0),
                      subtitle: Text(
                        playlistMeta(playlist),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                      ),
                      onOpenManage: () => _openPlaylist(
                        context,
                        ref,
                        playlist,
                        initialManage: true,
                      ),
                      trailing: IconButton(
                        tooltip: '更多操作',
                        icon: Icon(
                          AppIcons.more,
                          size: 20,
                          color: context.zero.muted,
                        ),
                        onPressed: () => showPlaylistMenu(
                          context,
                          ref,
                          playlist,
                          onOpenManage: () => _openPlaylist(
                            context,
                            ref,
                            playlist,
                            initialManage: true,
                          ),
                        ),
                      ),
                      onTap: () => _openPlaylist(context, ref, playlist),
                    ),
                    if (last) const SizedBox(height: 8),
                  ],
                );
              },
            ),
          ),
        ),
      ],
    );
  }
}

class _PlaylistDetailBody extends ConsumerStatefulWidget {
  const _PlaylistDetailBody({
    required this.playlist,
    required this.selectionMode,
    required this.manageMode,
  });

  final Playlist playlist;
  final ValueNotifier<bool> selectionMode;
  final ValueNotifier<bool> manageMode;

  @override
  ConsumerState<_PlaylistDetailBody> createState() =>
      _PlaylistDetailBodyState();
}

class _PlaylistDetailBodyState extends ConsumerState<_PlaylistDetailBody> {
  @override
  void dispose() {
    widget.selectionMode.dispose();
    widget.manageMode.dispose();
    super.dispose();
  }

  void _openManage() {
    widget.selectionMode.value = false;
    widget.manageMode.value = true;
  }

  void _exitManage() {
    if (!widget.manageMode.value) return;
    widget.manageMode.value = false;
    ref.read(libraryProvider.notifier).refresh();
  }

  @override
  Widget build(BuildContext context) {
    final latest =
        ref
            .watch(libraryProvider)
            .playlists
            .where((item) => item.id == widget.playlist.id)
            .firstOrNull ??
        widget.playlist;
    return ValueListenableBuilder<bool>(
      valueListenable: widget.manageMode,
      builder: (context, managing, _) => PopScope(
        canPop: !managing,
        onPopInvokedWithResult: (didPop, _) {
          if (!didPop && managing) _exitManage();
        },
        child: managing
            ? PlaylistManageBody(playlist: latest, onDone: _exitManage)
            : Column(
                children: [
                  PlaylistDetailHeader(
                    playlist: latest,
                    showTitle: false,
                    onOpenManage: _openManage,
                  ),
                  Expanded(
                    child: LibraryPane(
                      tapToPlay: true,
                      showPlaylistHeader: false,
                      selectionMode: widget.selectionMode,
                    ),
                  ),
                ],
              ),
      ),
    );
  }
}

class _LibraryQuickEntries extends ConsumerWidget {
  const _LibraryQuickEntries();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final facets = ref.watch(tagFacetsProvider('')).valueOrNull;
    final taggedCount = facets?.taggedCount ?? 0;
    final tagsSubtitle = taggedCount > 0 ? '已标注 $taggedCount 首' : '标签、摘要与歌词';
    return Padding(
      padding: const EdgeInsets.fromLTRB(20, 4, 20, 10),
      child: Row(
        children: [
          Expanded(
            child: _LibraryQuickCard(
              cardKey: const Key('library-history-entry'),
              semanticId: SemanticsIds.libraryHistory,
              icon: AppIcons.history,
              title: '播放记录',
              subtitle: '最近播放与统计',
              onTap: () => openHistoryPage(context),
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: _LibraryQuickCard(
              cardKey: const Key('library-tags-entry'),
              semanticId: SemanticsIds.libraryTags,
              icon: AppIcons.tags,
              title: 'AI 标签筛选',
              subtitle: tagsSubtitle,
              onTap: () => openTagFilterPage(context),
            ),
          ),
        ],
      ),
    );
  }
}

class _LibraryQuickCard extends StatelessWidget {
  const _LibraryQuickCard({
    required this.cardKey,
    required this.semanticId,
    required this.icon,
    required this.title,
    required this.subtitle,
    required this.onTap,
  });

  final Key cardKey;
  final String semanticId;
  final IconData icon;
  final String title;
  final String subtitle;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return MergeSemantics(
      child: Semantics(
        identifier: semanticId,
        button: true,
        child: Material(
          color: context.zero.surface,
          borderRadius: BorderRadius.circular(16),
          clipBehavior: Clip.antiAlias,
          child: InkWell(
            key: cardKey,
            onTap: onTap,
            child: Padding(
              padding: const EdgeInsets.fromLTRB(12, 11, 10, 11),
              child: Row(
                children: [
                  Container(
                    width: 36,
                    height: 36,
                    alignment: Alignment.center,
                    decoration: BoxDecoration(
                      color: context.zero.accentSoft,
                      borderRadius: BorderRadius.circular(10),
                    ),
                    child: Icon(icon, size: 18, color: context.zero.accent),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          title,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 14,
                            fontWeight: FontWeight.w600,
                            color: context.zero.text,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 11.5,
                            color: context.zero.muted,
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _PlaylistOverflowAction extends ConsumerWidget {
  const _PlaylistOverflowAction({
    required this.playlist,
    this.onOpenManage,
  });

  final Playlist playlist;
  final VoidCallback? onOpenManage;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final latest =
        ref
            .watch(libraryProvider)
            .playlists
            .where((item) => item.id == playlist.id)
            .firstOrNull ??
        playlist;
    return IconButton(
      tooltip: '更多歌单操作',
      icon: const Icon(AppIcons.more),
      onPressed: () => showPlaylistMenu(
        context,
        ref,
        latest,
        onOpenManage: onOpenManage,
      ),
    );
  }
}
