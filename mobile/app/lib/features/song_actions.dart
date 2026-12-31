import 'dart:async';
import 'dart:io';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'cloud_playlist_actions.dart';
import 'content_pages.dart';
import 'library_actions.dart';
import 'lyrics_page.dart';
import 'navigation.dart';
import 'playback_speed_sheet.dart';
import 'session.dart';
import 'track_feedback.dart';
import 'track_tags_sheet.dart';

part 'song_open_source.dart';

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

List<SongAction> songActionsFor(
  Song song, {
  SourceInfo? source,
  TrackPolicy? policy,
  String? playlistId,
  bool cloudRemovable = false,
}) => [
  const SongAction(id: 'play', label: '播放', icon: AppIcons.play),
  if (song.source.value != 'local')
    const SongAction(id: 'download', label: '下载', icon: AppIcons.download),
  const SongAction(id: 'next', label: '下一首播放', icon: AppIcons.playNext),
  const SongAction(id: 'enqueue', label: '加入队列', icon: AppIcons.queue),
  if (supportsTrackLike(song, source, policy))
    const SongAction(id: 'like', label: '红心喜欢', icon: AppIcons.heart),
  const SongAction(id: 'save', label: '加入歌单', icon: AppIcons.addToPlaylist),
  const SongAction(id: 'alias', label: '修改歌名别名', icon: AppIcons.edit),
  const SongAction(id: 'tags', label: '标签与摘要', icon: AppIcons.tags),
  const SongAction(id: 'lyrics', label: '歌词与来源', icon: AppIcons.lyrics),
  if (source?.has('comments') == true)
    const SongAction(id: 'comments', label: '查看评论', icon: AppIcons.comments),
  if (source?.has('related') == true && policy?.supportsRelated == true)
    const SongAction(id: 'related', label: '相关推荐', icon: AppIcons.related),
  if (source != null && source.has('browse')) _authorsAction(source),
  if (canOpenInSource(song, policy)) _openSourceActionFor(song),
  if (playlistId != null && playlistId.isNotEmpty)
    const SongAction(id: 'hide', label: '本地隐藏（不回源）', icon: AppIcons.hide),
  if (playlistId != null && playlistId.isNotEmpty && cloudRemovable)
    const SongAction(
      id: 'cloud_remove',
      label: '从云端歌单移除（同步平台）',
      icon: AppIcons.delete,
    ),
];

SongAction _authorsAction(SourceInfo source) => SongAction(
  id: 'authors',
  label: source.supportsMultiPart ? '作者／分 P 与合集' : '作者／所属电台',
  icon: AppIcons.person,
);

List<_SongActionGroup> _currentPlayingGroups(
  Song song,
  List<SongAction> extra, {
  required SourceInfo? source,
  required TrackPolicy? policy,
  bool liked = false,
  bool fmMode = false,
}) {
  final remote = song.source.value != 'local';
  final hasSourceTarget = canOpenInSource(song, policy);
  return [
    _SongActionGroup(
      title: '曲库',
      items: [
        if (supportsTrackLike(song, source, policy))
          SongAction(
            id: 'like',
            label: liked ? '取消红心' : '红心喜欢',
            icon: AppIcons.heart,
          ),
        if (fmMode &&
            source?.supportsFmTrash == true &&
            policy?.supportsFeedback == true)
          const SongAction(
            id: 'fm_trash',
            label: '不喜欢并跳过（私人漫游）',
            icon: AppIcons.dislike,
          ),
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
        const SongAction(id: 'speed', label: '播放倍速', icon: AppIcons.speed),
        const SongAction(id: 'alias', label: '修改歌名别名', icon: AppIcons.edit),
        const SongAction(id: 'tags', label: '标签与摘要', icon: AppIcons.tags),
        const SongAction(id: 'clip', label: '片段编辑', icon: AppIcons.clip),
        const SongAction(id: 'restart', label: '从头播放', icon: AppIcons.restart),
        if (source?.has('comments') == true ||
            (source?.has('related') == true && policy?.supportsRelated == true))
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
    if (source?.has('browse') == true || hasSourceTarget)
      _SongActionGroup(
        title: remote ? '探索' : '来源',
        items: [
          if (source != null && source.has('browse')) _authorsAction(source),
          if (hasSourceTarget) _openSourceActionFor(song),
        ],
      ),
    if (extra.isNotEmpty) _SongActionGroup(title: '更多', items: extra),
  ];
}

Future<void> runSongAction(
  BuildContext context,
  WidgetRef ref,
  Song song,
  String action, {
  String? playlistId,
}) async {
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
      if (context.mounted) showZeroToast(context, '已设为下一首播放');
    case 'enqueue':
      await api.enqueue(song);
      if (context.mounted) showZeroToast(context, '已加入播放队列');
    case 'save':
      await addSongs(context, api, [song]);
    case 'like':
      await toggleTrackLike(context, ref, song);
    case 'fm_trash':
      await trashFmTrackAction(context, ref, song: song, skip: true);
    case 'speed':
      if (context.mounted) {
        await showPlaybackSpeedSheet(context, ref);
      }
    case 'alias':
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError('当前核心未提供修改歌名别名功能');
      }
      if (!context.mounted) return;
      final nextTitle = await showDialog<String>(
        context: context,
        builder: (_) => _SongAliasDialog(song: song),
      );
      if (nextTitle == null || !context.mounted) return;
      await api.setCustomTitle(song.id, nextTitle);
      if (context.mounted) {
        ref.read(libraryProvider.notifier).reload();
        showZeroToast(context, nextTitle.isEmpty ? '已恢复原歌名' : '已更新歌名别名');
      }
    case 'tags':
      if (context.mounted) {
        await showTrackTagsSheet(context, ref, song);
      }
    case 'clip':
      if (context.mounted) {
        await showClipEditorSheet(context, song);
      }
    case 'restart':
      await ref.read(transportProvider).restart();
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
          '${songDisplayTitle(song)} · 歌词',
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
    case 'open-source':
      await _openInSource(ref, song);
    case 'hide':
      if (playlistId == null || playlistId.isEmpty) return;
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError('当前核心未提供隐藏歌曲功能');
      }
      await api.setPlaylistSongHidden(
        playlistId,
        song: song,
        hidden: true,
      );
      if (context.mounted) {
        ref.read(libraryProvider.notifier).refresh();
        showZeroToast(context, '已本地隐藏，可在歌单管理视图中恢复');
      }
    case 'cloud_remove':
      if (playlistId == null || playlistId.isEmpty) return;
      await removeSongFromCloudPlaylistFlow(
        context,
        ref,
        playlistId: playlistId,
        song: song,
      );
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
  String? playlistId,
  List<SongAction> extra = const <SongAction>[],
  FutureOr<void> Function(String action)? onExtra,
  bool currentPlaying = false,
}) async {
  // Local actions remain usable if the core cannot supply remote metadata.
  final (policy, sources) = await (
    ref
        .read(trackPolicyProvider(trackKey(song)).future)
        .catchError((Object _) => null),
    ref
        .read(sourcesProvider.future)
        .catchError((Object _) => const <SourceInfo>[]),
  ).wait;
  if (!context.mounted) return;
  final source = sources.lookup(song.source);
  if (source?.supportsFmTrash != true || policy?.supportsFeedback != true) {
    extra = extra.where((action) => action.id != 'fm_trash').toList();
  }
  final fmMode = currentPlaying && ref.read(playerProvider).fmSource.isNotEmpty;
  final liked = currentPlaying && isTrackLikedNow(ref, song);
  final groups = currentPlaying
      ? _currentPlayingGroups(
          song,
          extra,
          source: source,
          policy: policy,
          liked: liked,
          fmMode: fmMode,
        )
      : null;
  final playlist = playlistId == null || playlistId.isEmpty
      ? null
      : ref
            .read(libraryProvider)
            .playlists
            .where((item) => item.id == playlistId)
            .firstOrNull;
  final cloudRemovable =
      playlist != null &&
      canRemoveSongFromCloudPlaylist(playlist, song, source, policy);
  final actions = currentPlaying
      ? const <SongAction>[]
      : <SongAction>[
          ...songActionsFor(
            song,
            source: source,
            policy: policy,
            playlistId: playlistId,
            cloudRemovable: cloudRemovable,
          ),
          ...extra,
        ];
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
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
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
                      songDisplayTitle(song),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        color: context.zero.text,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                    if (song.customTitle.trim().isNotEmpty &&
                        song.title.trim().isNotEmpty) ...[
                      const SizedBox(height: 2),
                      Text(
                        '原名：${song.title}',
                        key: const Key('song-menu-original-title'),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 12,
                          color: context.zero.muted,
                        ),
                      ),
                    ],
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
                    minTileHeight: 48,
                    leading: Icon(item.icon),
                    title: Text(item.label),
                    onTap: () => Navigator.pop(sheetContext, item.id),
                  ),
              ]
            else
              for (final item in actions)
                ListTile(
                  key: ValueKey('song-menu-${item.id}'),
                  minTileHeight: 48,
                  leading: Icon(item.icon),
                  title: Text(item.label),
                  onTap: () => Navigator.pop(sheetContext, item.id),
                ),
          ],
        ),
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
  await perform(
    context,
    () => runSongAction(context, ref, song, selected, playlistId: playlistId),
  );
}

class _SongAliasDialog extends StatefulWidget {
  const _SongAliasDialog({required this.song});

  final Song song;

  @override
  State<_SongAliasDialog> createState() => _SongAliasDialogState();
}

class _SongAliasDialogState extends State<_SongAliasDialog> {
  late final TextEditingController _controller = TextEditingController(
    text: widget.song.customTitle,
  );

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final hasAlias = widget.song.customTitle.trim().isNotEmpty;
    return AlertDialog(
      title: const Text('修改歌名别名'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (widget.song.title.trim().isNotEmpty) ...[
            Text(
              '原名：${widget.song.title}',
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 12, color: context.zero.muted),
            ),
            const SizedBox(height: 10),
          ],
          TextField(
            key: const Key('song-alias-field'),
            controller: _controller,
            autofocus: true,
            decoration: const InputDecoration(hintText: '输入自定义歌名（留空恢复原名）'),
            onSubmitted: (v) => Navigator.pop(context, v.trim()),
          ),
        ],
      ),
      actions: [
        if (hasAlias)
          TextButton(
            key: const Key('song-alias-restore'),
            onPressed: () => Navigator.pop(context, ''),
            child: const Text('恢复原名'),
          ),
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          key: const Key('song-alias-save'),
          onPressed: () => Navigator.pop(context, _controller.text.trim()),
          child: const Text('保存'),
        ),
      ],
    );
  }
}

class SongActions extends ConsumerWidget {
  const SongActions({
    required this.song,
    this.playlistId,
    this.extra = const <SongAction>[],
    this.onExtra,
    this.currentPlaying = false,
    super.key,
  });

  final Song song;
  final String? playlistId;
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
      playlistId: playlistId,
      extra: extra,
      onExtra: onExtra,
      currentPlaying: currentPlaying,
    ),
  );
}
