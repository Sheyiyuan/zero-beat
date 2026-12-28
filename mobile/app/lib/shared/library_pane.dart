import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/library_actions.dart';
import '../features/navigation.dart';
import '../features/playlist_selection.dart';
import '../features/session.dart';
import '../features/song_actions.dart';
import '../features/video_parts_sheet.dart';
import 'playback.dart';
import 'song_tile.dart';

class LibraryPane extends ConsumerStatefulWidget {
  const LibraryPane({
    super.key,
    this.tapToPlay = false,
    this.showPlaylistHeader = true,
    this.selectionMode,
  });

  final bool tapToPlay;
  final bool showPlaylistHeader;
  final ValueNotifier<bool>? selectionMode;

  @override
  ConsumerState<LibraryPane> createState() => _LibraryPaneState();
}

class _LibraryPaneState extends ConsumerState<LibraryPane>
    with PlaylistSelection {
  @override
  void initState() {
    super.initState();
    widget.selectionMode?.addListener(_onExternalSelectionMode);
  }

  @override
  void didUpdateWidget(LibraryPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.selectionMode != widget.selectionMode) {
      oldWidget.selectionMode?.removeListener(_onExternalSelectionMode);
      widget.selectionMode?.addListener(_onExternalSelectionMode);
    }
  }

  @override
  void dispose() {
    widget.selectionMode?.removeListener(_onExternalSelectionMode);
    super.dispose();
  }

  void _onExternalSelectionMode() {
    final external = widget.selectionMode;
    if (external == null || !mounted || busy) return;
    if (external.value != selecting) {
      toggleSelecting();
    }
  }

  void _syncExternalSelectionMode() {
    final external = widget.selectionMode;
    if (external != null && external.value != selecting) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && external.value != selecting) {
          external.value = selecting;
        }
      });
    }
  }

  void _setSelecting(bool enabled) {
    if (busy || selecting == enabled) return;
    toggleSelecting();
    final external = widget.selectionMode;
    if (external != null && external.value != selecting) {
      external.value = selecting;
    }
  }

  Future<void> _confirmAndRemoveSong(Song song) async {
    final confirmed = await confirmAction(
      context,
      '从歌单移除「${songDisplayTitle(song)}」',
      '只从当前歌单移除，不会删除音频文件。',
    );
    if (!confirmed || !mounted) return;
    await removeSong(song);
  }

  @override
  Widget build(BuildContext context) {
    final library = ref.watch(libraryProvider);
    syncSelectionTarget(library);
    _syncExternalSelectionMode();
    if (library.loading && !library.loaded) {
      return const Center(child: Text('正在读取曲库'));
    }
    if (library.error.isNotEmpty && library.songs.isEmpty) {
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              library.error,
              key: const Key('library-error'),
              style: TextStyle(color: context.zero.danger),
            ),
            TextButton(
              onPressed: () => ref.read(libraryProvider.notifier).retry(),
              child: const Text('重试'),
            ),
          ],
        ),
      );
    }
    if (library.isEmpty) return const EmptyLibrary();
    final current = ref.watch(playerProvider).snapshot.current?.id;
    final playlist = library.playlists
        .where((item) => item.id == library.selectedPlaylistId)
        .firstOrNull;
    final songs = visibleSongs(library);

    return PopScope(
      canPop: !selecting,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && selecting) {
          _setSelecting(false);
        }
      },
      child: LayoutBuilder(
        builder: (context, constraints) {
          final showHeader =
              widget.showPlaylistHeader &&
              playlist != null &&
              constraints.maxHeight >= 180;
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (showHeader) PlaylistDetailHeader(playlist: playlist),
              if (library.hasEarlier)
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 0, 16, 4),
                  child: Row(
                    children: [
                      Text(
                        libraryWindowLabel(library),
                        style: TextStyle(
                          color: context.zero.muted,
                          fontSize: 12,
                        ),
                      ),
                      const Spacer(),
                      TextButton(
                        key: const Key('library-load-earlier'),
                        style: TextButton.styleFrom(
                          visualDensity: VisualDensity.compact,
                        ),
                        onPressed: library.loadingMore
                            ? null
                            : () => ref
                                  .read(libraryProvider.notifier)
                                  .loadEarlier(),
                        child: Text(library.loadingMore ? '正在加载' : '加载更早曲目'),
                      ),
                    ],
                  ),
                ),
              if (selecting)
                Container(
                  color: context.zero.surfaceMuted.withValues(alpha: 0.7),
                  padding: const EdgeInsets.fromLTRB(20, 4, 12, 4),
                  child: Row(
                    children: [
                      Expanded(
                        child: Text(
                          all
                              ? '已选全部 ${library.total} 首'
                              : '已选 ${selected.length} 首',
                          style: TextStyle(
                            color: context.zero.text,
                            fontSize: 13,
                            fontWeight: FontWeight.w600,
                          ),
                        ),
                      ),
                      TextButton(
                        style: TextButton.styleFrom(
                          visualDensity: VisualDensity.compact,
                          padding: const EdgeInsets.symmetric(horizontal: 8),
                        ),
                        onPressed: busy ? null : () => selectLoaded(library),
                        child: Text(
                          library.songs.length == library.total
                              ? '全选'
                              : '全选已加载',
                        ),
                      ),
                      if (library.songs.length < library.total)
                        TextButton(
                          style: TextButton.styleFrom(
                            visualDensity: VisualDensity.compact,
                            padding: const EdgeInsets.symmetric(horizontal: 8),
                          ),
                          onPressed: busy ? null : selectAll,
                          child: Text('全部 ${library.total} 首'),
                        ),
                      if (widget.selectionMode == null)
                        MergeSemantics(
                          child: Semantics(
                            identifier: SemanticsIds.librarySelectMode,
                            child: TextButton(
                              style: TextButton.styleFrom(
                                visualDensity: VisualDensity.compact,
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 8,
                                ),
                              ),
                              onPressed: busy ? null : () => _setSelecting(false),
                              child: const Text('取消'),
                            ),
                          ),
                        ),
                    ],
                  ),
                ),
              if (busy || library.refreshing)
                LinearProgressIndicator(
                  key: library.refreshing
                      ? const Key('library-refresh-progress')
                      : null,
                  minHeight: 2,
                ),
              if (library.warning.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 6, 20, 6),
                  child: Text(
                    library.warning,
                    style: TextStyle(color: context.zero.warning, fontSize: 12),
                  ),
                ),
              Expanded(
                child: RefreshIndicator(
                  key: const Key('library-pane-refresh'),
                  onRefresh: () => refreshPlaylistNow(context, ref),
                  child: NotificationListener<ScrollNotification>(
                    onNotification: (notification) {
                      if (notification.metrics.extentAfter < 300 &&
                          library.hasMore &&
                          !library.loadingMore &&
                          library.moreError.isEmpty) {
                        ref.read(libraryProvider.notifier).loadMore();
                      }
                      return false;
                    },
                    child: ListView.builder(
                      key: PageStorageKey(library.selectedPlaylistId),
                      physics: const AlwaysScrollableScrollPhysics(),
                      padding: EdgeInsets.only(
                        bottom: 16 + FloatingBottomInset.of(context),
                      ),
                      itemCount: songs.length + (library.hasMore ? 1 : 0),
                      itemBuilder: (context, index) {
                        if (index == songs.length) {
                          return Padding(
                            padding: const EdgeInsets.all(16),
                            child: Column(
                              children: [
                                if (library.moreError.isNotEmpty)
                                  Padding(
                                    padding: const EdgeInsets.only(bottom: 6),
                                    child: Text(
                                      library.moreError,
                                      style: TextStyle(
                                        color: context.zero.danger,
                                        fontSize: 12,
                                      ),
                                    ),
                                  ),
                                TextButton(
                                  key: const Key('library-load-more'),
                                  onPressed: library.loadingMore
                                      ? null
                                      : ref
                                            .read(libraryProvider.notifier)
                                            .loadMore,
                                  child: Text(
                                    library.loadingMore
                                        ? '正在加载…'
                                        : library.moreError.isEmpty
                                        ? '加载更多'
                                        : '重试加载',
                                  ),
                                ),
                              ],
                            ),
                          );
                        }
                        final song = songs[index];
                        final last =
                            index == songs.length - 1 && !library.hasMore;
                        Future<void> openSongMenu() => showSongMenu(
                          context,
                          ref,
                          song,
                          playlistId: library.selectedPlaylistId,
                          extra: const [
                            SongAction(
                              id: 'select',
                              label: '多选此曲',
                              icon: AppIcons.select,
                            ),
                            SongAction(
                              id: 'remove',
                              label: '从当前歌单移除',
                              icon: AppIcons.removeFromList,
                            ),
                          ],
                          onExtra: (action) async {
                            if (action == 'select') {
                              toggleSong(song);
                              _syncExternalSelectionMode();
                            } else if (action == 'remove') {
                              await _confirmAndRemoveSong(song);
                            }
                          },
                        );
                        return Column(
                          children: [
                            Dismissible(
                              key: ValueKey('song-dismiss-${song.id}'),
                              direction: selecting
                                  ? DismissDirection.none
                                  : DismissDirection.endToStart,
                              confirmDismiss: (_) => confirmAction(
                                context,
                                '从歌单移除「${songDisplayTitle(song)}」',
                                '只从当前歌单移除，不会删除音频文件。',
                              ),
                              onDismissed: (_) => removeSong(song),
                              background: Container(
                                color: context.zero.danger,
                                alignment: Alignment.centerRight,
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 24,
                                ),
                                child: const Row(
                                  mainAxisSize: MainAxisSize.min,
                                  children: [
                                    Icon(
                                      AppIcons.removeFromList,
                                      color: Colors.white,
                                    ),
                                    SizedBox(width: 8),
                                    Text(
                                      '移除',
                                      style: TextStyle(color: Colors.white),
                                    ),
                                  ],
                                ),
                              ),
                              child: Row(
                                children: [
                                  if (selecting)
                                    Padding(
                                      padding: const EdgeInsets.only(left: 8),
                                      child: Checkbox(
                                        value: all || selected.contains(song.id),
                                        onChanged: busy
                                            ? null
                                            : (_) => toggleSong(song),
                                      ),
                                    ),
                                  Expanded(
                                    child: SongTile(
                                      song: song,
                                      onPartsTap: song.partCount > 1
                                          ? () => showVideoPartsSheet(
                                              context,
                                              ref,
                                              song: song,
                                            )
                                          : null,
                                      doubleTapToPlay: !widget.tapToPlay,
                                      current: current == song.id,
                                      selected: selecting
                                          ? all || selected.contains(song.id)
                                          : song.id == library.selectedSongId,
                                      onLongPress: selecting
                                          ? () => toggleSong(song)
                                          : openSongMenu,
                                      customSemanticsActions: {
                                        const CustomSemanticsAction(
                                          label: '更多操作',
                                        ): openSongMenu,
                                        const CustomSemanticsAction(
                                          label: '从歌单移除',
                                        ): () => _confirmAndRemoveSong(song),
                                      },
                                      onTap: () {
                                        if (selecting) {
                                          toggleSong(song);
                                        } else if (widget.tapToPlay) {
                                          playFromPlaylist(song);
                                        } else {
                                          ref
                                              .read(libraryProvider.notifier)
                                              .selectSong(song.id);
                                        }
                                      },
                                      onPlay: widget.tapToPlay
                                          ? null
                                          : () => playFromPlaylist(song),
                                      trailing: selecting
                                          ? null
                                          : SongActions(
                                              song: song,
                                              playlistId:
                                                  library.selectedPlaylistId,
                                              extra: const [
                                                SongAction(
                                                  id: 'remove',
                                                  label: '从当前歌单移除',
                                                  icon: AppIcons.removeFromList,
                                                ),
                                              ],
                                              onExtra: (action) async {
                                                if (action == 'remove') {
                                                  await _confirmAndRemoveSong(
                                                    song,
                                                  );
                                                }
                                              },
                                            ),
                                    ),
                                  ),
                                ],
                              ),
                            ),
                            if (!last)
                              const Divider(
                                height: 1,
                                indent: 76,
                                endIndent: 20,
                              ),
                          ],
                        );
                      },
                    ),
                  ),
                ),
              ),
              if (selecting)
                _BatchActionBar(
                  enabled: !busy && hasSelection,
                  onAction: runBatch,
                ),
            ],
          );
        },
      ),
    );
  }
}

class _BatchActionBar extends StatelessWidget {
  const _BatchActionBar({required this.enabled, required this.onAction});

  final bool enabled;
  final ValueChanged<String> onAction;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: context.zero.surface,
      elevation: 2,
      child: DecoratedBox(
        decoration: BoxDecoration(
          border: Border(top: BorderSide(color: context.zero.line, width: 0.8)),
        ),
        child: SafeArea(
          top: false,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 6),
            child: Row(
              children: [
                _BatchActionButton(
                  icon: AppIcons.play,
                  label: '播放',
                  enabled: enabled,
                  onTap: () => onAction('play'),
                ),
                _BatchActionButton(
                  icon: AppIcons.addToPlaylist,
                  label: '加入歌单',
                  enabled: enabled,
                  onTap: () => onAction('add'),
                ),
                _BatchActionButton(
                  icon: AppIcons.download,
                  label: '下载',
                  enabled: enabled,
                  onTap: () => onAction('download'),
                ),
                _BatchActionButton(
                  icon: AppIcons.removeFromList,
                  label: '移除',
                  enabled: enabled,
                  danger: true,
                  onTap: () => onAction('remove'),
                ),
                PopupMenuButton<String>(
                  tooltip: '更多批量操作',
                  enabled: enabled,
                  icon: Icon(
                    AppIcons.more,
                    color: enabled
                        ? context.zero.text
                        : context.zero.muted.withValues(alpha: 0.4),
                  ),
                  onSelected: onAction,
                  itemBuilder: (_) => const [
                    PopupMenuItem(value: 'next', child: Text('下一首播放')),
                    PopupMenuItem(value: 'enqueue', child: Text('加入队列')),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _BatchActionButton extends StatelessWidget {
  const _BatchActionButton({
    required this.icon,
    required this.label,
    required this.enabled,
    required this.onTap,
    this.danger = false,
  });

  final IconData icon;
  final String label;
  final bool enabled;
  final VoidCallback onTap;
  final bool danger;

  @override
  Widget build(BuildContext context) {
    final color = !enabled
        ? context.zero.muted.withValues(alpha: 0.4)
        : danger
        ? context.zero.danger
        : context.zero.text;
    return Expanded(
      child: InkWell(
        borderRadius: BorderRadius.circular(12),
        onTap: enabled ? onTap : null,
        child: Padding(
          padding: const EdgeInsets.symmetric(vertical: 6),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(icon, size: 20, color: color),
              const SizedBox(height: 3),
              Text(
                label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(fontSize: 11, color: color),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
