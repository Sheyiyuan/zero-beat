import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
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

const _appChannel = MethodChannel('zero_beat/app');

/// Test seam for verifying external URL launches without a host Activity.
@visibleForTesting
Future<void> Function(String url)? externalUrlOpenerOverride;

/// Whether [song] is a NetEase Cloud Music podcast/radio program episode.
bool isNetEaseProgram(Song song) =>
    song.source == SourceID.valueNetease &&
    song.remoteId.startsWith('program:');

/// Builds the Bilibili video watch URL for [song], carrying multi-part page and
/// optional playback timestamp when opening the currently playing track.
String? bilibiliVideoUrl(Song song, {int positionSeconds = 0}) {
  if (song.source != SourceID.valueBilibili) return null;
  final bvid = song.remoteId.trim();
  if (bvid.isEmpty) return null;
  final query = <String, String>{};
  if (song.page > 1) {
    query['p'] = '${song.page}';
  }
  if (positionSeconds > 0) {
    query['t'] = '$positionSeconds';
  }
  return Uri.https(
    'www.bilibili.com',
    '/video/$bvid',
    query.isEmpty ? null : query,
  ).toString();
}

const _bilibiliAndroidPackages = <String>[
  'tv.danmaku.bili',
  'com.bilibili.app.in',
  'com.bilibili.app.blue',
  'tv.danmaku.bilibilihd',
];

/// Builds the Bilibili app deep-link URI for [song], used as a secondary
/// client-direct target when an installed Bilibili app is detected.
String? bilibiliAppUrl(Song song, {int positionSeconds = 0}) {
  if (song.source != SourceID.valueBilibili) return null;
  final bvid = song.remoteId.trim();
  if (bvid.isEmpty) return null;
  final query = <String, String>{};
  if (song.page > 1) {
    query['page'] = '${song.page}';
  }
  if (positionSeconds > 0) {
    query['start_progress'] = '${positionSeconds * 1000}';
  }
  return Uri(
    scheme: 'bilibili',
    host: 'video',
    path: '/$bvid',
    queryParameters: query.isEmpty ? null : query,
  ).toString();
}

Future<void> openExternalUrl(
  String url, {
  String? appUrl,
  List<String> preferredPackages = const [],
}) async {
  final override = externalUrlOpenerOverride;
  if (override != null) {
    await override(url);
    return;
  }
  await _appChannel.invokeMethod<void>('openExternalUrl', {
    'url': url,
    if (appUrl != null && appUrl.isNotEmpty) 'appUrl': appUrl,
    if (preferredPackages.isNotEmpty) 'preferredPackages': preferredPackages,
  });
}

List<SongAction> songActionsFor(Song song) => [
  const SongAction(id: 'play', label: '播放', icon: AppIcons.play),
  if (song.source.value != 'local')
    const SongAction(id: 'download', label: '下载', icon: AppIcons.download),
  const SongAction(id: 'next', label: '下一首播放', icon: AppIcons.playNext),
  const SongAction(id: 'enqueue', label: '加入队列', icon: AppIcons.queue),
  const SongAction(id: 'save', label: '加入歌单', icon: AppIcons.addToPlaylist),
  const SongAction(id: 'alias', label: '修改歌名别名', icon: AppIcons.edit),
  const SongAction(id: 'lyrics', label: '歌词与来源', icon: AppIcons.lyrics),
  if (song.source.value != 'local') ...[
    const SongAction(id: 'comments', label: '查看评论', icon: AppIcons.comments),
    if (!isNetEaseProgram(song))
      const SongAction(id: 'related', label: '相关推荐', icon: AppIcons.related),
    SongAction(
      id: 'authors',
      label: song.source == SourceID.valueBilibili
          ? 'UP 主／分 P 与合集'
          : '作者／所属电台',
      icon: AppIcons.person,
    ),
    if (bilibiliVideoUrl(song) != null)
      const SongAction(
        id: 'open-bilibili',
        label: '在 B 站打开视频',
        icon: AppIcons.externalLink,
      ),
  ],
];

List<_SongActionGroup> _currentPlayingGroups(
  Song song,
  List<SongAction> extra,
) {
  final remote = song.source.value != 'local';
  final hasBilibiliVideo = bilibiliVideoUrl(song) != null;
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
        const SongAction(id: 'alias', label: '修改歌名别名', icon: AppIcons.edit),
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
      _SongActionGroup(
        title: '探索',
        items: [
          SongAction(
            id: 'authors',
            label: song.source == SourceID.valueBilibili
                ? 'UP 主／分 P 与合集'
                : '作者／所属电台',
            icon: AppIcons.person,
          ),
          if (hasBilibiliVideo)
            const SongAction(
              id: 'open-bilibili',
              label: '在 B 站打开视频',
              icon: AppIcons.externalLink,
            ),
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
        ScaffoldMessenger.of(context)
          ..hideCurrentSnackBar()
          ..showSnackBar(
            SnackBar(
              content: Text(nextTitle.isEmpty ? '已恢复原歌名' : '已更新歌名别名'),
            ),
          );
      }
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
    case 'open-bilibili':
      final playerSnap = ref.read(playerProvider).snapshot;
      final isCurrent = playerSnap.current?.id == song.id;
      final posSeconds = isCurrent
          ? ref.read(playbackClockProvider).positionMs ~/ 1000
          : 0;
      final url = bilibiliVideoUrl(song, positionSeconds: posSeconds);
      if (url == null) return;
      if (isCurrent &&
          (playerSnap.state == PlaybackStatus.valuePlaying ||
              playerSnap.state == PlaybackStatus.valueBuffering)) {
        unawaited(ref.read(transportProvider).pause().catchError((Object _) {}));
      }
      await openExternalUrl(
        url,
        appUrl: bilibiliAppUrl(song, positionSeconds: posSeconds),
        preferredPackages: _bilibiliAndroidPackages,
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
