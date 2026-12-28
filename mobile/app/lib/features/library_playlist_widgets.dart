part of 'library_actions.dart';

/// Header for the selected playlist inside the detail route: compact metadata
/// row paired with Play All and Shuffle Play actions.
class PlaylistDetailHeader extends ConsumerWidget {
  const PlaylistDetailHeader({
    required this.playlist,
    this.showTitle = true,
    this.onOpenManage,
    super.key,
  });

  final Playlist playlist;
  final bool showTitle;
  final VoidCallback? onOpenManage;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final library = ref.watch(libraryProvider);
    final current =
        library.playlists.where((item) => item.id == playlist.id).firstOrNull ??
        playlist;
    final canPlay = library.songs.isNotEmpty;
    Future<void> playAll() =>
        playPlaylist(context, ref, current, songs: library.songs);
    Future<void> playShuffled() async {
      await perform(context, () async {
        await ref
            .read(transportProvider)
            .setPlaybackMode(PlaybackMode.valueShuffle.value);
      });
      if (!context.mounted) return;
      await playPlaylist(context, ref, current, songs: library.songs);
    }

    final windowNote = (library.hasEarlier || library.hasMore)
        ? ' · ${libraryWindowLabel(library)}'
        : '';

    return Padding(
      padding: const EdgeInsets.fromLTRB(20, 6, 20, 10),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          GestureDetector(
            key: ValueKey('playlist-header-${current.id}'),
            behavior: HitTestBehavior.opaque,
            onLongPress: () => showPlaylistMenu(
              context,
              ref,
              current,
              onOpenManage: onOpenManage,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (showTitle) ...[
                  Text(
                    current.title,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      color: context.zero.text,
                      fontSize: 17,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                  const SizedBox(height: 4),
                ],
                Row(
                  children: [
                    PlaylistSourceIcon(
                      key: ValueKey('playlist-header-source-${current.id}'),
                      playlist: current,
                      size: 18,
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        '${playlistMeta(current)}$windowNote',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          color: context.zero.muted,
                          fontSize: 13,
                        ),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
          const SizedBox(height: 12),
          Row(
            children: [
              Expanded(
                child: MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.libraryPlayAll,
                    child: FilledButton.icon(
                      key: const Key('play-playlist'),
                      style: FilledButton.styleFrom(
                        minimumSize: const Size(0, 44),
                      ),
                      onPressed: canPlay ? playAll : null,
                      icon: const Icon(AppIcons.play, size: 17),
                      label: const Text('播放全部'),
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: FilledButton.tonalIcon(
                  key: const Key('shuffle-playlist'),
                  style: FilledButton.styleFrom(minimumSize: const Size(0, 44)),
                  onPressed: canPlay ? playShuffled : null,
                  icon: const Icon(AppIcons.shuffle, size: 17),
                  label: const Text('随机播放'),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

/// Playlist row for the library list. It owns the source badge, long-press
/// menu, and swipe-to-delete confirmation.
class PlaylistRow extends ConsumerStatefulWidget {
  const PlaylistRow({
    required this.playlist,
    required this.onTap,
    this.onOpenManage,
    this.selected = false,
    this.subtitle,
    this.trailing,
    this.contentPadding,
    this.iconSize = 20,
    super.key,
  });

  final Playlist playlist;
  final VoidCallback onTap;
  final VoidCallback? onOpenManage;
  final bool selected;
  final Widget? subtitle;
  final Widget? trailing;
  final EdgeInsetsGeometry? contentPadding;
  final double iconSize;

  @override
  ConsumerState<PlaylistRow> createState() => _PlaylistRowState();
}

class _PlaylistRowState extends ConsumerState<PlaylistRow> {
  bool _dismissed = false;

  Future<void> _delete() async {
    setState(() => _dismissed = true);
    var deleted = false;
    await perform(context, () async {
      final api = ref.read(coreApiProvider);
      await api.editPlaylist('delete', widget.playlist.id);
      if (Platform.isAndroid &&
          widget.playlist.rootPath.startsWith('content://')) {
        await AndroidStorage.releaseUnused(api, widget.playlist.rootPath);
      }
      deleted = true;
    });
    if (!mounted) return;
    if (deleted) {
      ref.read(libraryProvider.notifier).reload();
    } else {
      setState(() => _dismissed = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_dismissed) return const SizedBox.shrink();
    return Dismissible(
      key: ValueKey('playlist-dismiss-${widget.playlist.id}'),
      direction: DismissDirection.endToStart,
      confirmDismiss: (_) => confirmDeletePlaylist(context, widget.playlist),
      onDismissed: (_) => _delete(),
      background: Container(
        color: context.zero.danger,
        alignment: Alignment.centerRight,
        padding: const EdgeInsets.symmetric(horizontal: 24),
        child: const Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(AppIcons.delete, color: Colors.white),
            SizedBox(width: 8),
            Text('移除', style: TextStyle(color: Colors.white)),
          ],
        ),
      ),
      child: MergeSemantics(
        child: Semantics(
          identifier: SemanticsIds.playlistItem(widget.playlist.id),
          selected: widget.selected,
          customSemanticsActions: {
            const CustomSemanticsAction(label: '更多操作'): () => showPlaylistMenu(
              context,
              ref,
              widget.playlist,
              onOpenManage: widget.onOpenManage,
            ),
          },
          child: ListTile(
            key: ValueKey('playlist-row-${widget.playlist.id}'),
            selected: widget.selected,
            selectedTileColor: context.zero.accentSoft,
            contentPadding: widget.contentPadding,
            leading: PlaylistSourceIcon(
              key: ValueKey('playlist-row-source-${widget.playlist.id}'),
              playlist: widget.playlist,
              size: widget.iconSize,
            ),
            title: Text(
              widget.playlist.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
            subtitle: widget.subtitle,
            trailing: widget.trailing,
            onTap: widget.onTap,
            onLongPress: () => showPlaylistMenu(
              context,
              ref,
              widget.playlist,
              onOpenManage: widget.onOpenManage,
            ),
          ),
        ),
      ),
    );
  }
}

Future<void> showCreatePlaylistDialog(
  BuildContext context,
  WidgetRef ref,
) async {
  final controller = TextEditingController();
  var localOnly = false;
  final result = await showDialog<({String title, bool localOnly})>(
    context: context,
    builder: (dialogContext) => StatefulBuilder(
      builder: (dialogContext, setDialogState) => AlertDialog(
        title: const Text('新建歌单'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            TextField(
              controller: controller,
              autofocus: true,
              decoration: const InputDecoration(hintText: '输入歌单名称'),
              onSubmitted: (v) => Navigator.pop(
                dialogContext,
                (title: v.trim(), localOnly: localOnly),
              ),
            ),
            const SizedBox(height: 8),
            CheckboxListTile(
              contentPadding: EdgeInsets.zero,
              controlAffinity: ListTileControlAffinity.leading,
              value: localOnly,
              onChanged: (v) => setDialogState(() => localOnly = v ?? false),
              title: const Text('仅保存在本机'),
              subtitle: const Text('不参与曲库同步，仅当前设备可见'),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(dialogContext),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(
              dialogContext,
              (title: controller.text.trim(), localOnly: localOnly),
            ),
            child: const Text('创建'),
          ),
        ],
      ),
    ),
  );
  await Future<void>.delayed(const Duration(milliseconds: 250));
  controller.dispose();
  if (result == null || result.title.isEmpty || !context.mounted) return;
  await perform(context, () async {
    await ref
        .read(coreApiProvider)
        .createPlaylist(result.title, localOnly: result.localOnly);
  });
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

Future<void> addLocalFolderAction(BuildContext context, WidgetRef ref) async {
  await perform(context, () async {
    if (!Platform.isAndroid) {
      throw const FormatException('当前平台暂不支持添加本地文件夹');
    }
    await scanAndroidFolder(context, ref.read(coreApiProvider));
  });
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

Future<void> openImportPlaylists(BuildContext context, WidgetRef ref) async {
  await openFeature(context, '导入平台歌单', const ImportBody());
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

Future<void> showLibraryCreateSheet(BuildContext context, WidgetRef ref) async {
  final action = await showModalBottomSheet<String>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    backgroundColor: context.zero.surface,
    builder: (sheetContext) => SafeArea(
      top: false,
      child: ListView(
        shrinkWrap: true,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 0, 20, 8),
            child: Text(
              '添加到曲库',
              style: Theme.of(sheetContext).textTheme.titleMedium,
            ),
          ),
          ListTile(
            key: const ValueKey('library-add-create'),
            leading: const Icon(AppIcons.addToPlaylist),
            title: const Text('新建歌单'),
            subtitle: const Text('创建本地歌单，可选仅保存在本机'),
            onTap: () => Navigator.pop(sheetContext, 'create'),
          ),
          ListTile(
            key: const ValueKey('library-add-import'),
            leading: const Icon(AppIcons.download),
            title: const Text('导入平台歌单'),
            subtitle: const Text('从已登录的网易云或哔哩哔哩导入歌单'),
            onTap: () => Navigator.pop(sheetContext, 'import'),
          ),
          ListTile(
            key: const ValueKey('library-add-folder'),
            leading: const Icon(AppIcons.folderOpen),
            title: const Text('添加本地文件夹'),
            subtitle: const Text('扫描设备上的音频文件夹生成歌单'),
            onTap: () => Navigator.pop(sheetContext, 'folder'),
          ),
          ListTile(
            key: const ValueKey('library-add-mixin'),
            leading: const Icon(AppIcons.mixed),
            title: const Text('新建混合歌单'),
            subtitle: const Text('合并多个歌单的曲目并随源歌单更新'),
            onTap: () => Navigator.pop(sheetContext, 'mixin'),
          ),
        ],
      ),
    ),
  );
  if (action == null || !context.mounted) return;
  switch (action) {
    case 'create':
      await showCreatePlaylistDialog(context, ref);
    case 'import':
      await openImportPlaylists(context, ref);
    case 'folder':
      await addLocalFolderAction(context, ref);
    case 'mixin':
      await openFeature(context, '新建混合歌单', const MixinEditor());
      if (context.mounted) ref.read(libraryProvider.notifier).reload();
  }
}

class LibraryTools extends ConsumerWidget {
  const LibraryTools({this.playlist, super.key});
  final Playlist? playlist;

  @override
  Widget build(BuildContext context, WidgetRef ref) => MergeSemantics(
    child: Semantics(
      identifier: SemanticsIds.libraryTools,
      child: IconButton(
        tooltip: playlist == null ? '添加或导入歌单' : '更多歌单操作',
        icon: Icon(playlist == null ? AppIcons.add : AppIcons.more),
        onPressed: () {
          final p = playlist;
          if (p != null) {
            showPlaylistMenu(context, ref, p);
          } else {
            showLibraryCreateSheet(context, ref);
          }
        },
      ),
    ),
  );
}
