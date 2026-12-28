import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import '../app/icons.dart';
import '../app/semantics_ids.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../platform/storage.dart';
import '../shared/song_tile.dart';
import 'accounts_page.dart';
import 'content_pages.dart';
import 'folder_scan.dart';
import 'navigation.dart';
import 'session.dart';
import 'song_actions.dart';
import 'song_selection.dart';

/// Whether [p] is a read-only imported browse/daily/collection/watch-later
/// remote playlist that cannot accept newly added tracks.
bool isReadOnlyRemotePlaylist(Playlist p) =>
    p.kind == PlaylistKind.valueRemote &&
    (p.remoteId == 'daily' ||
        p.remoteId.startsWith('browse:') ||
        p.remoteId.startsWith('season:') ||
        p.remoteId.startsWith('series:') ||
        p.remoteId == 'watchlater');

Future<BatchResult?> addSongs(
  BuildContext context,
  CoreApi api,
  List<Song> songs, {
  String playlistId = '',
}) async {
  final list = await api.playlists();
  if (!context.mounted) return null;
  final showBilibiliCloud = songs.any(
    (s) => s.source == SourceID.valueBilibili,
  );
  final showNeteaseCloud = songs.any(
    (s) => s.source == SourceID.valueNetease && !isNetEaseProgram(s),
  );
  final targetPlaylists = list.playlists.where(
    (p) => p.kind.value != 'folder' && !isReadOnlyRemotePlaylist(p),
  );
  final choice = await showModalBottomSheet<String>(
    context: context,
    showDragHandle: true,
    builder: (context) => SafeArea(
      child: ListView(
        shrinkWrap: true,
        children: [
          const ListTile(title: Text('加入歌单')),
          if (showBilibiliCloud)
            ListTile(
              title: const Text('哔哩哔哩收藏夹'),
              subtitle: const Text('只能添加同一平台的内容，电台节目不能加入歌曲歌单。'),
              onTap: () => Navigator.pop(context, 'cloud-source:bilibili'),
            ),
          if (showNeteaseCloud)
            ListTile(
              title: const Text('网易云歌单'),
              subtitle: const Text('只能添加同一平台的内容，电台节目不能加入歌曲歌单。'),
              onTap: () => Navigator.pop(context, 'cloud-source:netease'),
            ),
          for (final p in targetPlaylists)
            ListTile(
              title: Text(p.title),
              subtitle: Text(
                p.syncExcluded
                    ? '仅本机'
                    : p.kind.value == 'remote'
                    ? '保存到平台歌单'
                    : '本地歌单',
              ),
              onTap: () => Navigator.pop(context, p.id),
            ),
        ],
      ),
    ),
  );
  if (choice == null || !context.mounted) return null;
  String target = choice;
  if (choice.startsWith('cloud-source:')) {
    final source = choice.substring('cloud-source:'.length);
    final remote = await api.remotePlaylists(source, write: true);
    if (!context.mounted) return null;
    final selected = await showModalBottomSheet<RemotePlaylist>(
      context: context,
      showDragHandle: true,
      builder: (context) => SafeArea(
        child: remote.isEmpty
            ? const Padding(
                padding: EdgeInsets.all(24),
                child: Text('暂无可添加的歌单，请确认已登录该平台并创建歌单。'),
              )
            : ListView(
                shrinkWrap: true,
                children: [
                  for (final p in remote)
                    ListTile(
                      title: Text(p.title),
                      onTap: () => Navigator.pop(context, p),
                    ),
                ],
              ),
      ),
    );
    if (selected == null) return null;
    target = 'cloud:$source:${selected.remoteId}';
  }
  final result = await api.batch(
    'add',
    target: target,
    songs: songs,
    playlistId: playlistId,
  );
  if (context.mounted) showBatchResult(context, result);
  return result;
}

void showBatchResult(BuildContext context, BatchResult result) {
  ScaffoldMessenger.of(context).showSnackBar(
    SnackBar(
      content: Text(
        '完成 ${result.succeeded.length} 项，跳过 ${result.skipped.length} 项，失败 ${result.failed.length} 项${result.failed.isEmpty ? '' : '：${result.failed.first.error}'}',
      ),
    ),
  );
}

/// One playlist action shared by the row long-press menu and the overflow menu,
/// so the two entry points cannot drift apart.
class PlaylistAction {
  const PlaylistAction({
    required this.id,
    required this.label,
    required this.icon,
  });

  final String id;
  final String label;
  final IconData icon;
}

/// Platform playlists show their source; every other kind is a local mirror or
/// local playlist, so it uses the local badge instead of a misleading platform.
SourceID playlistSource(Playlist playlist) =>
    playlist.kind.value == 'remote' ? playlist.source : SourceID.valueLocal;

String playlistMeta(Playlist playlist) {
  final kind = switch (playlist.kind.value) {
    'remote' => '平台',
    'mixin' => '混合',
    'folder' => '文件夹',
    _ => '本地',
  };
  final frozen = playlist.frozen ? ' · 已停止同步' : '';
  return '$kind · ${playlist.count} 首$frozen';
}

List<PlaylistAction> playlistActionsFor(Playlist playlist) => [
  const PlaylistAction(id: 'play', label: '播放歌单', icon: AppIcons.play),
  if (playlist.kind.value == 'folder')
    const PlaylistAction(
      id: 'replace',
      label: '更换文件夹或重新授权',
      icon: AppIcons.folderOpen,
    ),
  PlaylistAction(
    id: 'refresh',
    label: playlist.kind.value == 'folder' ? '重新扫描' : '刷新歌单',
    icon: AppIcons.refresh,
  ),
  if (playlist.kind.value != 'remote')
    const PlaylistAction(id: 'rename', label: '重命名', icon: AppIcons.edit),
  if (playlist.kind.value == 'mixin')
    const PlaylistAction(id: 'refs', label: '选择来源歌单', icon: AppIcons.sources),
  if (playlist.kind.value == 'remote')
    const PlaylistAction(id: 'unlock', label: '转为本地歌单', icon: AppIcons.unlock),
  const PlaylistAction(id: 'delete', label: '移除歌单', icon: AppIcons.delete),
];

Future<bool> confirmDeletePlaylist(BuildContext context, Playlist playlist) =>
    confirmAction(
      context,
      '移除「${playlist.title}」',
      playlist.kind.value == 'remote'
          ? '只移除零拍中的歌单，音频文件和平台上的原歌单保留。'
          : '只移除歌单，音频文件保留。',
    );

/// Plays a playlist from the beginning, the same way the TUI does: the whole
/// playlist is queued, and shuffle mode also randomizes which song starts.
Future<void> playPlaylist(
  BuildContext context,
  WidgetRef ref,
  Playlist playlist, {
  List<Song>? songs,
}) async {
  final library = ref.read(libraryProvider);
  final viewing = library.selectedPlaylistId == playlist.id;
  if (viewing && library.loaded && library.total == 0) {
    ScaffoldMessenger.of(
      context,
    ).showSnackBar(const SnackBar(content: Text('歌单里还没有曲目')));
    return;
  }
  final loaded = songs ?? (viewing ? library.songs : const <Song>[]);
  await perform(
    context,
    () =>
        ref.read(transportProvider).playPlaylistFromStart(playlist.id, loaded),
  );
}

/// Refreshes the full library home view: reloads the playlist list, syncs every
/// non-frozen cloud and mixin playlist from its remote source so unloaded or
/// updated cloud playlists appear without opening each one, then reloads counts.
Future<void> refreshLibraryNow(BuildContext context, WidgetRef ref) {
  return perform(context, () async {
    final notifier = ref.read(libraryProvider.notifier);
    await notifier.refresh();
    final api = ref.read(coreApiProvider);
    if (api is! CoreFeatureTransport) return;

    final playlists = ref.read(libraryProvider).playlists;
    final remotes = [
      for (final p in playlists)
        if (p.kind.value == 'remote' && !p.frozen) p,
    ];
    final mixins = [
      for (final p in playlists)
        if (p.kind.value == 'mixin') p,
    ];
    if (remotes.isEmpty && mixins.isEmpty) return;

    final failed = <String>[];
    if (remotes.isNotEmpty) {
      await Future.wait([
        for (final p in remotes)
          api.editPlaylist('refresh', p.id).catchError((Object _) {
            failed.add(p.title);
          }),
      ]);
    }
    if (mixins.isNotEmpty) {
      await Future.wait([
        for (final p in mixins)
          api.editPlaylist('refresh', p.id).catchError((Object _) {
            failed.add(p.title);
          }),
      ]);
    }
    await notifier.refresh();
    if (failed.isNotEmpty && context.mounted) {
      final preview = failed.take(2).join('、');
      final suffix = failed.length > 2 ? ' 等 ${failed.length} 个歌单' : '';
      ScaffoldMessenger.of(context)
        ..hideCurrentSnackBar()
        ..showSnackBar(
          SnackBar(content: Text('部分云端歌单刷新失败：$preview$suffix')),
        );
    }
  }, source: '刷新曲库');
}

/// Reloads the open playlist from its source. A plain library reload only
/// rereads the local mirror, so a song just added to a cloud or folder
/// playlist stays invisible until that mirror is considered stale.
Future<void> refreshPlaylistNow(BuildContext context, WidgetRef ref) {
  return perform(context, () async {
    final library = ref.read(libraryProvider);
    final id = library.selectedPlaylistId;
    final playlist = library.playlists
        .where((item) => item.id == id)
        .firstOrNull;
    final kind = playlist?.kind.value;
    final api = ref.read(coreApiProvider);
    if (id != null &&
        api is CoreFeatureTransport &&
        (kind == 'remote' || kind == 'mixin' || kind == 'folder')) {
      await api.editPlaylist('refresh', id);
    }
    await ref.read(libraryProvider.notifier).refresh();
  }, source: '刷新歌单');
}

Future<void> runPlaylistAction(
  BuildContext context,
  WidgetRef ref,
  Playlist playlist,
  String action,
) async {
  final api = ref.read(coreApiProvider);
  switch (action) {
    case 'play':
      await playPlaylist(context, ref, playlist);
      return;
    case 'replace':
      if (!Platform.isAndroid) {
        throw const FormatException('当前平台暂不支持本地文件夹授权');
      }
      await scanAndroidFolder(
        context,
        api,
        playlist: playlist,
        replace: true,
      );
    case 'refresh':
      if (playlist.kind.value == 'folder') {
        if (!Platform.isAndroid) {
          throw const FormatException('当前平台暂不支持重新扫描本地文件夹');
        }
        await scanAndroidFolder(context, api, playlist: playlist);
      } else {
        await api.editPlaylist('refresh', playlist.id);
      }
    case 'rename':
      final title = await askText(context, '重命名歌单', initial: playlist.title);
      if (title == null || title.isEmpty) return;
      await api.editPlaylist('rename', playlist.id, title: title);
    case 'unlock':
      if (!await confirmAction(
        context,
        '转为本地歌单',
        '保留现有歌曲，转为本地歌单后不再跟随平台更新。平台上的原歌单不受影响。',
      )) {
        return;
      }
      await api.editPlaylist('unlock', playlist.id);
    case 'refs':
      await openFeature(context, '选择来源歌单', MixinEditor(playlist: playlist));
    case 'delete':
      if (!await confirmDeletePlaylist(context, playlist)) return;
      await api.editPlaylist('delete', playlist.id);
      if (Platform.isAndroid && playlist.rootPath.startsWith('content://')) {
        await AndroidStorage.releaseUnused(api, playlist.rootPath);
      }
  }
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

Future<void> showPlaylistMenu(
  BuildContext context,
  WidgetRef ref,
  Playlist playlist,
) async {
  final actions = playlistActionsFor(playlist);
  final action = await showModalBottomSheet<String>(
    context: context,
    // Use the page's own navigator so a back gesture pops the menu with the
    // route instead of leaving a root-level sheet on screen.
    useRootNavigator: false,
    showDragHandle: true,
    isScrollControlled: true,
    constraints: BoxConstraints(
      maxHeight: MediaQuery.sizeOf(context).height * 0.8,
    ),
    backgroundColor: context.zero.surface,
    builder: (sheetContext) => SafeArea(
      top: false,
      child: ListView(
        shrinkWrap: true,
        children: [
          ListTile(
            leading: PlaylistSourceIcon(playlist: playlist, size: 24),
            title: Text(
              playlist.title,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                color: context.zero.text,
                fontWeight: FontWeight.w700,
              ),
            ),
            subtitle: Text(playlistMeta(playlist)),
          ),
          const Divider(height: 1),
          for (final item in actions)
            ListTile(
              key: ValueKey('playlist-menu-${item.id}'),
              leading: Icon(item.icon),
              title: Text(item.label),
              onTap: () => Navigator.pop(sheetContext, item.id),
            ),
        ],
      ),
    ),
  );
  final selected = action;
  if (selected == null || !context.mounted) return;
  await perform(
    context,
    () => runPlaylistAction(context, ref, playlist, selected),
  );
}

/// Header for the selected playlist inside the detail route: compact metadata
/// row paired with Play All and Shuffle Play actions.
class PlaylistDetailHeader extends ConsumerWidget {
  const PlaylistDetailHeader({
    required this.playlist,
    this.showTitle = true,
    super.key,
  });

  final Playlist playlist;
  final bool showTitle;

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
            onLongPress: () => showPlaylistMenu(context, ref, current),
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
    this.selected = false,
    this.subtitle,
    this.trailing,
    this.contentPadding,
    this.iconSize = 20,
    super.key,
  });

  final Playlist playlist;
  final VoidCallback onTap;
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
            const CustomSemanticsAction(label: '更多操作'): () =>
                showPlaylistMenu(context, ref, widget.playlist),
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
            onLongPress: () => showPlaylistMenu(context, ref, widget.playlist),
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

class MixinEditor extends ConsumerStatefulWidget {
  const MixinEditor({this.playlist, super.key});
  final Playlist? playlist;
  @override
  ConsumerState<MixinEditor> createState() => _MixinEditorState();
}

class _MixinEditorState extends ConsumerState<MixinEditor> {
  final selected = <String>{};
  bool initialized = false;
  bool busy = false;
  @override
  Widget build(BuildContext context) => AsyncFeature<List<Playlist>>(
    load: () async {
      final api = ref.read(coreApiProvider);
      final all = (await api.playlists()).playlists;
      if (!initialized && widget.playlist != null) {
        selected.addAll(
          (await api.mixinRefs(widget.playlist!.id)).map((p) => p.id),
        );
      }
      initialized = true;
      return all.where((p) => p.kind.value != 'mixin').toList();
    },
    builder: (context, data, reload) => Column(
      children: [
        const Padding(
          padding: EdgeInsets.all(16),
          child: Text('选择要合并的歌单，歌曲会随所选歌单更新。包含文件夹或仅本机歌单时，混合歌单也只保留在本机。'),
        ),
        Expanded(
          child: ListView(
            children: [
              for (final p in data)
                CheckboxListTile(
                  title: Text(p.title),
                  subtitle: p.syncExcluded ? const Text('仅本机') : null,
                  value: selected.contains(p.id),
                  onChanged: busy
                      ? null
                      : (on) => setState(() {
                          if (on == true) {
                            selected.add(p.id);
                          } else {
                            selected.remove(p.id);
                          }
                        }),
                ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.all(16),
          child: FilledButton(
            onPressed: busy || selected.isEmpty
                ? null
                : () => perform(context, () async {
                    setState(() => busy = true);
                    try {
                      final api = ref.read(coreApiProvider);
                      if (widget.playlist != null) {
                        await api.editPlaylist(
                          'refs.set',
                          widget.playlist!.id,
                          refs: selected.toList(),
                        );
                      } else {
                        final title = await askText(context, '混合歌单名称');
                        if (title == null || title.isEmpty) return;
                        await api.createPlaylist(
                          title,
                          kind: 'mixin',
                          refs: selected.toList(),
                        );
                      }
                      if (context.mounted) Navigator.pop(context);
                    } finally {
                      if (mounted) setState(() => busy = false);
                    }
                  }, success: '已保存'),
            child: const Text('保存'),
          ),
        ),
      ],
    ),
  );
}

class ImportBody extends ConsumerStatefulWidget {
  const ImportBody({super.key});
  @override
  ConsumerState<ImportBody> createState() => _ImportBodyState();
}

class _ImportBodyState extends ConsumerState<ImportBody> {
  String source = 'netease';
  final importing = <String>{};
  @override
  Widget build(BuildContext context) => Column(
    children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
        child: SizedBox(
          width: double.infinity,
          child: SegmentedButton<String>(
            showSelectedIcon: false,
            segments: const [
              ButtonSegment<String>(value: 'netease', label: Text('网易云')),
              ButtonSegment<String>(value: 'bilibili', label: Text('哔哩哔哩')),
            ],
            selected: {source},
            onSelectionChanged: (v) {
              if (v.isNotEmpty) setState(() => source = v.first);
            },
          ),
        ),
      ),
      Expanded(
        child: AsyncFeature<List<RemotePlaylist>>(
          target: source,
          load: () => ref.read(coreApiProvider).remotePlaylists(source),
          builder: (context, data, reload) => data.isEmpty
              ? Center(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          '暂无可导入的歌单。请确认已登录该平台，且账号中有歌单或收藏夹。',
                          textAlign: TextAlign.center,
                          style: TextStyle(color: context.zero.muted),
                        ),
                        const SizedBox(height: 16),
                        FilledButton.tonal(
                          onPressed: () async {
                            await openFeature(
                              context,
                              '账号',
                              const AccountsBody(),
                            );
                            if (mounted) reload();
                          },
                          child: const Text('前往登录'),
                        ),
                      ],
                    ),
                  ),
                )
              : ListView(
                  children: [
                    for (final p in data)
                      ListTile(
                        title: Text(p.title),
                        subtitle: _RemotePlaylistSubtitle(playlist: p),
                        trailing: TextButton(
                          onPressed: importing.contains(p.id)
                              ? null
                              : () => perform(context, () async {
                                  setState(() => importing.add(p.id));
                                  try {
                                    await ref
                                        .read(coreApiProvider)
                                        .importPlaylist(p);
                                    ref.read(libraryProvider.notifier).reload();
                                  } finally {
                                    if (mounted) {
                                      setState(() => importing.remove(p.id));
                                    }
                                  }
                                }, success: '已导入'),
                          child: Text(importing.contains(p.id) ? '导入中' : '导入'),
                        ),
                      ),
                  ],
                ),
        ),
      ),
    ],
  );
}

class _RemotePlaylistSubtitle extends StatelessWidget {
  const _RemotePlaylistSubtitle({required this.playlist});

  final RemotePlaylist playlist;

  @override
  Widget build(BuildContext context) {
    final countText = playlist.count > 0 || !playlist.readOnly
        ? '${playlist.count} 首'
        : '';
    if (!playlist.readOnly) {
      return Text(countText);
    }
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (countText.isNotEmpty) ...[
          Text(countText),
          const SizedBox(width: 6),
        ],
        DecoratedBox(
          key: ValueKey('remote-readonly-${playlist.id}'),
          decoration: BoxDecoration(
            color: context.zero.surfaceMuted,
            borderRadius: BorderRadius.circular(5),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
            child: Text(
              '只读',
              style: TextStyle(
                fontSize: 10.5,
                fontWeight: FontWeight.w600,
                color: context.zero.muted,
                height: 1.3,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class LocalSearchBody extends ConsumerStatefulWidget {
  const LocalSearchBody({this.playlistId = '', super.key});
  final String playlistId;
  @override
  ConsumerState<LocalSearchBody> createState() => _LocalSearchBodyState();
}

class _LocalSearchBodyState extends ConsumerState<LocalSearchBody> {
  final TextEditingController _controller = TextEditingController();
  String query = '';
  bool all = false;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Column(
    children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
        child: Semantics(
          identifier: SemanticsIds.librarySearch,
          container: true,
          child: TextField(
            controller: _controller,
            textInputAction: TextInputAction.search,
            decoration: InputDecoration(
              hintText: widget.playlistId.isEmpty ? '搜索本地曲库' : '搜索本歌单曲目',
              prefixIcon: const Icon(AppIcons.search, size: 20),
              suffixIcon: _controller.text.isEmpty
                  ? null
                  : IconButton(
                      tooltip: '清空',
                      onPressed: () {
                        _controller.clear();
                        setState(() => query = '');
                      },
                      icon: const Icon(AppIcons.close, size: 18),
                    ),
            ),
            onChanged: (_) => setState(() {}),
            onSubmitted: (v) => setState(() => query = v.trim()),
          ),
        ),
      ),
      if (widget.playlistId.isNotEmpty)
        SwitchListTile(
          title: const Text('搜索整个本地曲库'),
          value: all,
          onChanged: (v) => setState(() => all = v),
        ),
      Expanded(
        child: SongSelectionScope(
          target: (query, all, widget.playlistId),
          child: AsyncFeature<List<Song>>(
            target: '$query:$all',
            load: () => ref
                .read(coreApiProvider)
                .localSearch(query, playlistId: all ? '' : widget.playlistId),
            builder: (context, data, reload) => data.isEmpty
                ? Center(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Text(
                        query.isEmpty ? '暂无歌曲' : '未找到匹配歌曲',
                        style: TextStyle(color: context.zero.muted),
                      ),
                    ),
                  )
                : ListView(
                    padding: EdgeInsets.only(
                      bottom: 16 + FloatingBottomInset.of(context),
                    ),
                    children: [
                      const SongSelectionBar(),
                      for (final song in data) FeatureSong(song: song),
                    ],
                  ),
          ),
        ),
      ),
    ],
  );
}
