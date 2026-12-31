import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../platform/storage.dart';
import '../shared/song_tile.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'accounts_page.dart';
import 'cloud_playlist_actions.dart';
import 'folder_scan.dart';
import 'navigation.dart';
import 'session.dart';
import 'tag_filter_page.dart';

part 'library_playlist_widgets.dart';
part 'library_feature_bodies.dart';

/// Whether [p] is a read-only imported browse/daily/collection/watch-later
/// remote playlist that cannot accept newly added tracks.
bool isReadOnlyRemotePlaylist(Playlist p, SourceInfo? source) {
  if (p.kind != PlaylistKind.valueRemote) return false;
  final id = p.remoteId.trim();
  return id.isEmpty ||
      id == 'daily' ||
      id.startsWith('browse:') ||
      source == null ||
      source.id != p.source ||
      source.nonWritableRemotePrefixes.any(
        (prefix) => prefix.isNotEmpty && id.startsWith(prefix),
      );
}

Future<BatchResult?> addSongs(
  BuildContext context,
  CoreApi api,
  List<Song> songs, {
  String playlistId = '',
}) async {
  final list = await api.playlists();
  if (!context.mounted) return null;
  final sources = await ProviderScope.containerOf(
    context,
    listen: false,
  ).read(sourcesProvider.future).catchError((Object _) => const <SourceInfo>[]);
  final refs = [
    for (final song in songs)
      if (song.remoteId.trim().isNotEmpty &&
          sources.lookup(song.source)?.has('playlist_write') == true)
        songRef(song),
  ];
  final policies = refs.isEmpty
      ? const <TrackPolicy>[]
      : await api
            .trackPolicies(refs)
            .catchError((Object _) => const <TrackPolicy>[]);
  if (!context.mounted) return null;
  final writable = {
    for (var i = 0; i < policies.length && i < refs.length; i++)
      if (policies[i].canWrite) refs[i].source,
  };
  final cloudSources = sources.where(
    (s) =>
        s.has('playlist_write') &&
        (writable.contains(s.id) || (songs.isEmpty && playlistId.isNotEmpty)),
  );
  final targetPlaylists = list.playlists.where(
    (p) =>
        p.kind != PlaylistKind.valueFolder &&
        (p.kind != PlaylistKind.valueRemote ||
            (cloudSources.any((s) => s.id == p.source) &&
                !isReadOnlyRemotePlaylist(p, sources.lookup(p.source)))),
  );
  final choice = await showModalBottomSheet<String>(
    context: context,
    showDragHandle: true,
    builder: (context) => SafeArea(
      child: ListView(
        shrinkWrap: true,
        children: [
          const ListTile(title: Text('加入歌单')),
          for (final source in cloudSources)
            ListTile(
              title: Text('${source.displayName}歌单'),
              subtitle: const Text('只能添加同一平台支持的曲目。'),
              onTap: () =>
                  Navigator.pop(context, 'cloud-source:${source.id.value}'),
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
    final remote = (await api.remotePlaylists(
      source,
      write: true,
    )).where((p) => !p.readOnly).toList();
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

List<PlaylistAction> playlistActionsFor(
  Playlist playlist, {
  SourceInfo? source,
  bool includeManage = false,
}) => [
  const PlaylistAction(id: 'play', label: '播放歌单', icon: AppIcons.play),
  if (includeManage)
    const PlaylistAction(
      id: 'manage',
      label: '管理（含隐藏与分 P）',
      icon: AppIcons.tune,
    ),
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
  if (isWritableRemotePlaylist(playlist, source))
    const PlaylistAction(
      id: 'cloud_rename',
      label: '重命名云端歌单（同步平台）',
      icon: AppIcons.edit,
    ),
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
    showZeroToast(context, '歌单里还没有曲目');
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
      showZeroToast(
        context,
        '部分云端歌单刷新失败：$preview$suffix',
        tone: ZeroToastTone.warning,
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
    case 'cloud_rename':
      await renameCloudPlaylistFlow(context, ref, playlist);
      return;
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
      if (playlist.kind == PlaylistKind.valueRemote) {
        final mode = await confirmDeleteRemotePlaylist(context, playlist);
        if (mode == null) return;
        await deletePlaylistWithMode(api, playlist, mode);
      } else {
        if (!await confirmDeletePlaylist(context, playlist)) return;
        await api.deletePlaylist(playlist.id);
        if (Platform.isAndroid && playlist.rootPath.startsWith('content://')) {
          await AndroidStorage.releaseUnused(api, playlist.rootPath);
        }
      }
  }
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

Future<void> showPlaylistMenu(
  BuildContext context,
  WidgetRef ref,
  Playlist playlist, {
  VoidCallback? onOpenManage,
}) async {
  final actions = playlistActionsFor(
    playlist,
    source: ref.read(sourceListProvider).lookup(playlist.source),
    includeManage: onOpenManage != null,
  );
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
  if (selected == 'manage') {
    onOpenManage?.call();
    return;
  }
  await perform(
    context,
    () => runPlaylistAction(context, ref, playlist, selected),
  );
}
