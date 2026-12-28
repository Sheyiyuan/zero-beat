import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import 'navigation.dart';
import 'session.dart';

/// Opens a reusable modal bottom sheet listing all parts of a multi-part video
/// so the user can jump directly to any part, play all parts, or enqueue all.
Future<void> showVideoPartsSheet(
  BuildContext context,
  WidgetRef ref, {
  required Song song,
}) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: false,
    showDragHandle: true,
    isScrollControlled: true,
    backgroundColor: context.zero.surface,
    constraints: BoxConstraints(
      maxHeight: MediaQuery.sizeOf(context).height * 0.78,
    ),
    builder: (_) => VideoPartsSheet(song: song),
  );
}

class VideoPartsSheet extends ConsumerStatefulWidget {
  const VideoPartsSheet({required this.song, super.key});

  final Song song;

  @override
  ConsumerState<VideoPartsSheet> createState() => _VideoPartsSheetState();
}

class _VideoPartsSheetState extends ConsumerState<VideoPartsSheet> {
  VideoPartsResult? _result;
  Object? _error;
  bool _loading = true;
  bool _busy = false;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load({bool forceRefresh = false}) async {
    final generation = ++_generation;
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final api = ref.read(coreApiProvider);
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError('当前核心暂不支持分 P 切换');
      }
      final result = await api.videoParts(
        widget.song.source.value,
        widget.song.remoteId,
        forceRefresh: forceRefresh,
      );
      if (!mounted || generation != _generation) return;
      setState(() {
        _result = result;
        _loading = false;
      });
    } catch (error) {
      if (!mounted || generation != _generation) return;
      setState(() {
        _error = error;
        _loading = false;
      });
    }
  }

  List<Song> _songsFor(VideoPartsResult result) {
    final total = result.totalParts > 0
        ? result.totalParts
        : result.parts.length;
    return [
      for (final part in result.parts)
        songFromVideoPart(
          part,
          totalParts: total,
          fallbackArtist: widget.song.artist,
          fallbackCover: widget.song.cover,
        ),
    ];
  }

  Future<void> _playPart(Song partSong) async {
    if (_busy) return;
    setState(() => _busy = true);
    var played = false;
    await perform(context, () async {
      await ref.read(transportProvider).playSong(partSong);
      played = true;
    }, source: '切换分 P');
    if (!mounted) return;
    setState(() => _busy = false);
    if (played) Navigator.of(context).maybePop();
  }

  Future<void> _playAll(VideoPartsResult result) async {
    final songs = _songsFor(result);
    if (songs.isEmpty || _busy) return;
    setState(() => _busy = true);
    var played = false;
    await perform(context, () async {
      await ref.read(transportProvider).playSong(songs.first, context: songs);
      played = true;
    }, source: '播放全部分 P');
    if (!mounted) return;
    setState(() => _busy = false);
    if (played) Navigator.of(context).maybePop();
  }

  Future<void> _enqueueAll(VideoPartsResult result) async {
    final songs = _songsFor(result);
    if (songs.isEmpty || _busy) return;
    setState(() => _busy = true);
    await perform(
      context,
      () async {
        final api = ref.read(coreApiProvider);
        if (api is CoreFeatureTransport) {
          await api.batch('enqueue', songs: songs);
        } else {
          for (final song in songs) {
            await api.enqueue(song);
          }
        }
      },
      success: '已将 ${songs.length} 个分 P 加入播放队列',
      source: '分 P 加入队列',
    );
    if (mounted) setState(() => _busy = false);
  }

  Future<void> _enqueueSingle(Song partSong) async {
    await perform(
      context,
      () => ref.read(transportProvider).enqueue(partSong),
      success: '已加入播放队列',
      source: '分 P 加入队列',
    );
  }

  @override
  Widget build(BuildContext context) {
    final playing = ref.watch(
      playerProvider.select((view) => view.snapshot.current),
    );
    final playingSameVideo =
        playing != null &&
        playing.source == widget.song.source &&
        playing.remoteId == widget.song.remoteId;
    final currentPage = playingSameVideo
        ? (playing.page > 0 ? playing.page : 1)
        : (widget.song.page > 0 ? widget.song.page : 1);

    final result = _result;
    final headerTitle =
        result != null && result.title.trim().isNotEmpty
        ? result.title.trim()
        : widget.song.album.trim().isNotEmpty
        ? widget.song.album.trim()
        : songDisplayTitle(widget.song);
    final totalParts = result != null
        ? (result.totalParts > 0 ? result.totalParts : result.parts.length)
        : widget.song.partCount;

    return SafeArea(
      top: false,
      child: Column(
        key: const Key('video-parts-sheet'),
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(20, 0, 12, 8),
            child: Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        headerTitle,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: FontWeight.w700,
                          color: context.zero.text,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        totalParts > 0
                            ? '共 $totalParts 个分 P${playingSameVideo ? ' · 当前 P$currentPage' : ''}'
                            : '分 P 列表',
                        style: TextStyle(
                          fontSize: 12,
                          color: context.zero.muted,
                        ),
                      ),
                    ],
                  ),
                ),
                IconButton(
                  key: const Key('video-parts-refresh'),
                  tooltip: '刷新分 P',
                  onPressed: _loading ? null : () => _load(forceRefresh: true),
                  icon: const Icon(AppIcons.refresh, size: 19),
                ),
              ],
            ),
          ),
          if (result != null && result.parts.isNotEmpty)
            Padding(
              padding: const EdgeInsets.fromLTRB(20, 0, 20, 10),
              child: Row(
                children: [
                  Expanded(
                    child: FilledButton.icon(
                      key: const Key('video-parts-play-all'),
                      style: FilledButton.styleFrom(minimumSize: const Size(0, 40)),
                      onPressed: _busy ? null : () => _playAll(result),
                      icon: const Icon(AppIcons.play, size: 16),
                      label: const Text('播放全部'),
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: FilledButton.tonalIcon(
                      key: const Key('video-parts-enqueue-all'),
                      style: FilledButton.styleFrom(minimumSize: const Size(0, 40)),
                      onPressed: _busy ? null : () => _enqueueAll(result),
                      icon: const Icon(AppIcons.queue, size: 16),
                      label: const Text('全部加入队列'),
                    ),
                  ),
                ],
              ),
            ),
          if (_loading || _busy) const LinearProgressIndicator(minHeight: 2),
          const Divider(height: 1),
          if (_error != null)
            Padding(
              padding: const EdgeInsets.all(24),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    '加载分 P 失败：${errorText(_error!)}',
                    textAlign: TextAlign.center,
                    style: TextStyle(color: context.zero.danger),
                  ),
                  const SizedBox(height: 8),
                  TextButton(
                    key: const Key('video-parts-retry'),
                    onPressed: _loading ? null : () => _load(),
                    child: const Text('重试'),
                  ),
                ],
              ),
            )
          else if (result == null && _loading)
            const Padding(
              padding: EdgeInsets.all(32),
              child: Center(child: Text('正在读取分 P 列表…')),
            )
          else if (result == null || result.parts.isEmpty)
            Padding(
              padding: const EdgeInsets.all(32),
              child: Center(
                child: Text(
                  '暂无分 P 信息',
                  style: TextStyle(color: context.zero.muted),
                ),
              ),
            )
          else
            Flexible(
              child: ListView.separated(
                shrinkWrap: true,
                padding: const EdgeInsets.symmetric(vertical: 4),
                itemCount: result.parts.length,
                separatorBuilder: (_, _) =>
                    const Divider(height: 1, indent: 64, endIndent: 20),
                itemBuilder: (context, index) {
                  final part = result.parts[index];
                  final partSong = songFromVideoPart(
                    part,
                    totalParts: totalParts,
                    fallbackArtist: widget.song.artist,
                    fallbackCover: widget.song.cover,
                  );
                  final isCurrent = part.page == currentPage;
                  final partLabel = part.partTitle.trim().isNotEmpty
                      ? part.partTitle.trim()
                      : 'P${part.page}';
                  return ListTile(
                    key: ValueKey('video-part-item-${part.page}'),
                    selected: isCurrent,
                    selectedTileColor: context.zero.accentSoft.withValues(
                      alpha: 0.45,
                    ),
                    contentPadding: const EdgeInsets.fromLTRB(20, 2, 8, 2),
                    leading: Container(
                      width: 36,
                      height: 28,
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: isCurrent
                            ? context.zero.accent
                            : context.zero.surfaceMuted,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        'P${part.page}',
                        style: TextStyle(
                          fontSize: 12,
                          fontWeight: FontWeight.w700,
                          color: isCurrent
                              ? Colors.white
                              : context.zero.text,
                        ),
                      ),
                    ),
                    title: Text(
                      partLabel,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 14,
                        fontWeight: isCurrent
                            ? FontWeight.w600
                            : FontWeight.w500,
                        color: isCurrent
                            ? context.zero.accent
                            : context.zero.text,
                      ),
                    ),
                    subtitle: part.durationMs > 0
                        ? Text(
                            formatClock(part.durationMs),
                            style: TextStyle(fontSize: 12, color: context.zero.muted),
                          )
                        : null,
                    trailing: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (isCurrent && playingSameVideo)
                          Padding(
                            padding: const EdgeInsets.only(right: 4),
                            child: Icon(
                              AppIcons.waveform,
                              key: ValueKey('video-part-current-${part.page}'),
                              size: 16,
                              color: context.zero.accent,
                            ),
                          ),
                        IconButton(
                          key: ValueKey('video-part-enqueue-${part.page}'),
                          tooltip: '加入队列',
                          icon: const Icon(AppIcons.queue, size: 18),
                          onPressed: _busy ? null : () => _enqueueSingle(partSong),
                        ),
                      ],
                    ),
                    onTap: _busy ? null : () => _playPart(partSong),
                  );
                },
              ),
            ),
        ],
      ),
    );
  }
}
