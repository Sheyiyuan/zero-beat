import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import 'content_pages.dart';
import 'library_actions.dart';
import 'lyrics_page.dart';
import 'navigation.dart';
import 'session.dart';

/// One entry shared by the trailing overflow button and the long-press sheet.
/// Keeping the action table in one place prevents the entry points from
/// drifting apart.
class SongAction {
  const SongAction({required this.id, required this.label, required this.icon});

  final String id;
  final String label;
  final IconData icon;
}

class _SongActionGroup {
  const _SongActionGroup({required this.title, required this.items});

  final String title;
  final List<SongAction> items;
}

List<SongAction> songActionsFor(Song song) => [
  const SongAction(id: 'play', label: '播放', icon: AppIcons.play),
  if (song.source.value != 'local')
    const SongAction(id: 'download', label: '下载', icon: AppIcons.download),
  const SongAction(id: 'next', label: '下一首播放', icon: AppIcons.playNext),
  const SongAction(id: 'enqueue', label: '加入队列', icon: AppIcons.queue),
  const SongAction(id: 'save', label: '加入歌单', icon: AppIcons.addToPlaylist),
  const SongAction(id: 'lyrics', label: '歌词与来源', icon: AppIcons.lyrics),
  if (song.source.value != 'local') ...[
    const SongAction(id: 'comments', label: '查看评论', icon: AppIcons.comments),
    const SongAction(id: 'related', label: '相关推荐', icon: AppIcons.related),
    const SongAction(id: 'authors', label: '作者／所属电台', icon: AppIcons.person),
  ],
];

List<_SongActionGroup> _currentPlayingGroups(
  Song song,
  List<SongAction> extra,
) {
  final remote = song.source.value != 'local';
  return [
    _SongActionGroup(
      title: '曲库',
      items: [
        const SongAction(
          id: 'save',
          label: '加入歌单',
          icon: AppIcons.addToPlaylist,
        ),
        if (remote)
          const SongAction(
            id: 'download',
            label: '下载',
            icon: AppIcons.download,
          ),
      ],
    ),
    _SongActionGroup(
      title: '播放工具',
      items: [
        const SongAction(id: 'clip', label: '片段编辑', icon: AppIcons.clip),
        const SongAction(id: 'restart', label: '从头播放', icon: AppIcons.restart),
        if (remote)
          const SongAction(
            id: 'content',
            label: '查看评论与相关',
            icon: AppIcons.comments,
          ),
        const SongAction(
          id: 'lyric-source',
          label: '更换歌词来源',
          icon: AppIcons.lyrics,
        ),
      ],
    ),
    if (remote)
      const _SongActionGroup(
        title: '探索',
        items: [
          SongAction(id: 'authors', label: '作者／所属电台', icon: AppIcons.person),
        ],
      ),
    if (extra.isNotEmpty) _SongActionGroup(title: '更多', items: extra),
  ];
}

Future<void> runSongAction(
  BuildContext context,
  WidgetRef ref,
  Song song,
  String action,
) async {
  final api = ref.read(coreApiProvider);
  switch (action) {
    case 'play':
      ref.read(interruptionPolicyProvider).noteUserTransport();
      await ref.read(transportProvider).playSong(song);
    case 'download':
      final result = await api.downloadSelection(songs: [song]);
      if (context.mounted) showBatchResult(context, result);
    case 'next':
      await api.insertNext(song);
      if (context.mounted) {
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(const SnackBar(content: Text('已设为下一首播放')));
      }
    case 'enqueue':
      await api.enqueue(song);
      if (context.mounted) {
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(const SnackBar(content: Text('已加入播放队列')));
      }
    case 'save':
      await addSongs(context, api, [song]);
    case 'clip':
      if (context.mounted) {
        await showClipEditorSheet(context, song);
      }
    case 'restart':
      ref.read(transportProvider).seek(0);
    case 'content':
      if (context.mounted) {
        await showContentSheet(context, song: song, initialTab: 0);
      }
    case 'lyric-source':
      if (context.mounted) {
        await openFeature(context, '歌词来源', LyricBindingBody(song: song));
      }
    case 'lyrics':
      if (context.mounted) {
        await openFeature(
          context,
          '${song.title} · 歌词',
          LyricsBody(song: song),
        );
      }
    case 'comments':
      if (context.mounted) {
        await showContentSheet(context, song: song, initialTab: 0);
      }
    case 'related':
      if (context.mounted) {
        await showContentSheet(context, song: song, initialTab: 1);
      }
    case 'authors':
      if (context.mounted) {
        await openAuthors(context, api, song, authorsOnly: false);
      }
  }
}

String? _extraId(Iterable<SongAction> extra, String id) {
  for (final item in extra) {
    if (item.id == id) return id;
  }
  return null;
}

Future<void> showSongMenu(
  BuildContext context,
  WidgetRef ref,
  Song song, {
  List<SongAction> extra = const <SongAction>[],
  FutureOr<void> Function(String action)? onExtra,
  bool currentPlaying = false,
}) async {
  final groups = currentPlaying ? _currentPlayingGroups(song, extra) : null;
  final actions = currentPlaying
      ? const <SongAction>[]
      : <SongAction>[...songActionsFor(song), ...extra];
  final action = await showModalBottomSheet<String>(
    context: context,
    // Stay on the route's own navigator. Attaching the sheet to the root
    // navigator leaves it floating above the page after a back gesture pops
    // the nested library route.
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
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 0, 20, 8),
            child: Semantics(
              header: true,
              container: true,
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    song.title,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      color: context.zero.text,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                  if (song.artist.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      song.artist,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13,
                        color: context.zero.muted,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
          if (groups != null)
            for (var i = 0; i < groups.length; i++) ...[
              if (i > 0) const Divider(indent: 20, endIndent: 20),
              Padding(
                padding: const EdgeInsets.fromLTRB(20, 10, 20, 2),
                child: Text(
                  groups[i].title,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: context.zero.muted,
                  ),
                ),
              ),
              for (final item in groups[i].items)
                ListTile(
                  key: ValueKey('song-menu-${item.id}'),
                  leading: Icon(item.icon),
                  title: Text(item.label),
                  onTap: () => Navigator.pop(sheetContext, item.id),
                ),
            ]
          else
            for (final item in actions)
              ListTile(
                key: ValueKey('song-menu-${item.id}'),
                leading: Icon(item.icon),
                title: Text(item.label),
                onTap: () => Navigator.pop(sheetContext, item.id),
              ),
        ],
      ),
    ),
  );
  final selected = action;
  final handler = onExtra;
  if (selected == null || !context.mounted) return;
  if (_extraId(extra, selected) != null && handler != null) {
    await handler(selected);
    return;
  }
  await perform(context, () => runSongAction(context, ref, song, selected));
}

class SongActions extends ConsumerWidget {
  const SongActions({
    required this.song,
    this.extra = const <SongAction>[],
    this.onExtra,
    this.currentPlaying = false,
    super.key,
  });

  final Song song;
  final List<SongAction> extra;
  final FutureOr<void> Function(String action)? onExtra;
  final bool currentPlaying;

  @override
  Widget build(BuildContext context, WidgetRef ref) => IconButton(
    tooltip: '歌曲操作',
    icon: const Icon(AppIcons.more),
    onPressed: () => showSongMenu(
      context,
      ref,
      song,
      extra: extra,
      onExtra: onExtra,
      currentPlaying: currentPlaying,
    ),
  );
}
