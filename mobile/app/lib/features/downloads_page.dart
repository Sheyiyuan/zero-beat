import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:share_plus/share_plus.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../platform/storage.dart';
import '../shared/playback.dart';
import '../shared/refreshable.dart';
import '../shared/song_tile.dart';
import 'navigation.dart';
import 'session.dart';
import 'tasks_page.dart';

String _formatBytes(BigInt bytes) {
  final value = bytes.toDouble();
  if (value < 1024) return '${bytes.toInt()} B';
  if (value < 1024 * 1024) return '${(value / 1024).toStringAsFixed(1)} KB';
  if (value < 1024 * 1024 * 1024) {
    return '${(value / (1024 * 1024)).toStringAsFixed(1)} MB';
  }
  return '${(value / (1024 * 1024 * 1024)).toStringAsFixed(2)} GB';
}

class _DownloadsSnapshot {
  const _DownloadsSnapshot({
    required this.tasks,
    required this.entries,
    required this.missingIds,
  });

  final List<DownloadTask> tasks;
  final List<DownloadEntry> entries;
  final Set<String> missingIds;
}

class DownloadsBody extends ConsumerStatefulWidget {
  const DownloadsBody({super.key});
  @override
  ConsumerState<DownloadsBody> createState() => _DownloadsBodyState();
}

class _DownloadsBodyState extends ConsumerState<DownloadsBody> {
  StreamSubscription<String>? events;
  int version = 0;
  @override
  void initState() {
    super.initState();
    events = ref.read(coreApiProvider).changes.listen((kind) {
      if (mounted && (kind == 'download.changed' || kind == 'all.changed')) {
        setState(() => version++);
      }
    });
  }

  @override
  void dispose() {
    events?.cancel();
    super.dispose();
  }

  Future<_DownloadsSnapshot> _load(CoreApi api) async {
    final tasks = await api.downloadTasks();
    final entries = await api.downloads();
    final missingIds = <String>{};
    for (final entry in entries) {
      final path = entry.download.path;
      if (path.isEmpty || !File(path).existsSync()) {
        missingIds.add(entry.download.songId);
      }
    }
    return _DownloadsSnapshot(
      tasks: tasks,
      entries: entries,
      missingIds: missingIds,
    );
  }

  Future<void> _fileAction(String action, DownloadEntry entry) async {
    final api = ref.read(coreApiProvider);
    await perform(context, () async {
      final d = entry.download;
      switch (action) {
        case 'play':
          if (entry.song != null) {
            await ref.read(transportProvider).playSong(entry.song!);
          }
        case 'retry':
          if (entry.song != null) {
            await api.downloadSelection(songs: [entry.song!], force: true);
          }
        case 'remove_record':
        case 'delete_file':
          if (await confirmAction(
            context,
            action == 'delete_file' ? '删除音频文件' : '移除下载记录',
            action == 'delete_file'
                ? '将删除「${entry.song != null ? songDisplayTitle(entry.song!) : d.songId}」的文件和下载记录。'
                : '文件会保留，播放时将不再优先使用这个下载文件。',
          )) {
            await api.downloadAction(action, songId: d.songId);
          }
        case 'share':
          await SharePlus.instance.share(
            ShareParams(
              files: [XFile(d.path)],
              title: entry.song != null ? songDisplayTitle(entry.song!) : null,
            ),
          );
        case 'export':
        case 'save_as':
          if (!Platform.isAndroid) {
            throw const FormatException('当前平台暂不支持导出到本地文件，请使用「分享」');
          }
          final exported = await AndroidStorage.exportDownload(
            d.path,
            saveAs: action == 'save_as',
          );
          if (exported && mounted) {
            ScaffoldMessenger.of(
              context,
            ).showSnackBar(const SnackBar(content: Text('音频文件已导出')));
          }
      }
    });
    if (mounted) setState(() => version++);
  }

  String _taskProgressText(DownloadTask task) {
    final label =
        const {
          'queued': '等待下载',
          'running': '下载中',
          'failed': '下载失败',
          'completed': '已完成',
        }[task.state] ??
        task.state;
    if (task.total > BigInt.zero) {
      return '$label · ${_formatBytes(task.done)} / ${_formatBytes(task.total)}';
    }
    if (task.done > BigInt.zero) {
      return '$label · ${_formatBytes(task.done)}';
    }
    return label;
  }

  String _entrySubtitle(DownloadEntry entry) {
    final song = entry.song;
    final d = entry.download;
    final durationMs = (song?.durationMs ?? 0) > 0
        ? song!.durationMs
        : d.durationMs;
    final parts = <String>[
      if (song != null && song.artist.trim().isNotEmpty) song.artist.trim(),
      if (durationMs > 0) formatClock(durationMs),
      if (song != null) sourceShortLabel(context, song.source),
      if (d.size > BigInt.zero) _formatBytes(d.size),
    ];
    return parts.isEmpty ? '已下载音频' : parts.join(' · ');
  }

  @override
  Widget build(BuildContext context) {
    final api = ref.read(coreApiProvider);
    return RefreshableFeature<_DownloadsSnapshot>(
      target: version,
      retain: true,
      load: () => _load(api),
      builder: (context, data, reload) {
        final hasActiveTasks = data.tasks.any(
          (t) => t.state == 'running' || t.state == 'queued',
        );
        final missingSongs = [
          for (final entry in data.entries)
            if (entry.song != null &&
                data.missingIds.contains(entry.download.songId))
              entry.song!,
        ];
        return RefreshableListView(
          key: const Key('downloads-refresh'),
          onRefresh: reload,
          padding: const EdgeInsets.fromLTRB(20, 8, 20, 32),
          children: [
            InsetGroup(
              children: [
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.mineTasks,
                    child: ListTile(
                      leading: const Icon(AppIcons.select),
                      title: const Text('任务与操作结果'),
                      trailing: const Icon(AppIcons.chevronRight, size: 18),
                      onTap: () =>
                          openFeature(context, '任务与操作结果', const TasksBody()),
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 20),
            Row(
              children: [
                const Expanded(child: GroupLabel('下载任务 · 最多同时 2 首')),
                MergeSemantics(
                  child: Semantics(
                    identifier: SemanticsIds.downloadsClear,
                    child: TextButton(
                      onPressed: hasActiveTasks
                          ? () => perform(
                              context,
                              () => api.downloadAction('cancel_all'),
                              success: '已取消全部下载任务',
                            )
                          : null,
                      child: const Text('全部取消'),
                    ),
                  ),
                ),
              ],
            ),
            if (data.tasks.isEmpty)
              InsetGroup(
                dividerIndent: 16,
                children: [
                  Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 16,
                      vertical: 18,
                    ),
                    child: Text(
                      '当前没有进行中的下载任务',
                      style: TextStyle(color: context.zero.muted, fontSize: 13),
                    ),
                  ),
                ],
              )
            else
              InsetGroup(
                dividerIndent: 16,
                children: [
                  for (final task in data.tasks)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(16, 12, 12, 8),
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            songDisplayTitle(task.song),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                              fontSize: 15,
                              fontWeight: FontWeight.w500,
                            ),
                          ),
                          const SizedBox(height: 4),
                          Text(
                            _taskProgressText(task),
                            style: TextStyle(
                              fontSize: 12,
                              color: task.state == 'failed'
                                  ? context.zero.danger
                                  : context.zero.muted,
                            ),
                          ),
                          if (task.state == 'running') ...[
                            const SizedBox(height: 8),
                            LinearProgressIndicator(
                              value: task.total > BigInt.zero
                                  ? (task.done.toDouble() /
                                            task.total.toDouble())
                                        .clamp(0, 1)
                                  : null,
                            ),
                          ],
                          const SizedBox(height: 4),
                          Wrap(
                            spacing: 4,
                            children: [
                              if (task.state == 'failed')
                                TextButton(
                                  onPressed: () => perform(
                                    context,
                                    () => api.downloadAction(
                                      'retry',
                                      taskId: task.id,
                                    ),
                                  ),
                                  child: const Text('继续下载'),
                                ),
                              if (task.state == 'running' ||
                                  task.state == 'queued')
                                TextButton(
                                  onPressed: () => perform(
                                    context,
                                    () => api.downloadAction(
                                      'cancel',
                                      taskId: task.id,
                                    ),
                                  ),
                                  child: const Text('取消'),
                                ),
                              if (task.state == 'completed' ||
                                  task.state == 'failed')
                                TextButton(
                                  onPressed: () => perform(
                                    context,
                                    () => api.downloadAction(
                                      'remove_task',
                                      taskId: task.id,
                                    ),
                                  ),
                                  child: const Text('移除任务'),
                                ),
                            ],
                          ),
                        ],
                      ),
                    ),
                ],
              ),
            const SizedBox(height: 24),
            Row(
              children: [
                Expanded(child: GroupLabel('已下载（${data.entries.length}）')),
                TextButton(
                  onPressed: missingSongs.isEmpty
                      ? null
                      : () => perform(
                          context,
                          () => api.downloadSelection(songs: missingSongs),
                          success: '已加入下载队列',
                        ),
                  child: const Text('重新下载缺失文件'),
                ),
              ],
            ),
            if (data.entries.isEmpty)
              InsetGroup(
                dividerIndent: 16,
                children: [
                  Padding(
                    padding: const EdgeInsets.all(20),
                    child: Text(
                      '还没有下载歌曲。打开歌曲菜单或在歌单中多选后，选择「下载」。',
                      style: TextStyle(color: context.zero.muted, fontSize: 13),
                    ),
                  ),
                ],
              )
            else
              InsetGroup(
                dividerIndent: 56,
                children: [
                  for (final entry in data.entries)
                    _buildDownloadedTile(
                      context,
                      entry,
                      missing: data.missingIds.contains(entry.download.songId),
                    ),
                ],
              ),
          ],
        );
      },
    );
  }

  Widget _buildDownloadedTile(
    BuildContext context,
    DownloadEntry entry, {
    required bool missing,
  }) {
    return ListTile(
      leading: entry.song != null
          ? PlatformSourceIcon(source: entry.song!.source, size: 32)
          : const Icon(AppIcons.music),
      title: Text(
        entry.song != null ? songDisplayTitle(entry.song!) : entry.download.songId,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
      ),
      subtitle: Text(
        missing ? '文件缺失 · 可重新下载' : _entrySubtitle(entry),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: missing ? TextStyle(color: context.zero.warning) : null,
      ),
      onTap: entry.song != null && !missing
          ? () => _fileAction('play', entry)
          : null,
      trailing: PopupMenuButton<String>(
        tooltip: '下载文件操作',
        onSelected: (action) => _fileAction(action, entry),
        itemBuilder: (_) => [
          if (entry.song != null)
            const PopupMenuItem(value: 'play', child: Text('播放')),
          if (entry.song != null)
            const PopupMenuItem(value: 'retry', child: Text('重新下载')),
          if (!missing && Platform.isAndroid) ...[
            const PopupMenuItem(value: 'export', child: Text('导出到系统音乐')),
            const PopupMenuItem(value: 'save_as', child: Text('另存为')),
          ],
          if (!missing) const PopupMenuItem(value: 'share', child: Text('分享')),
          const PopupMenuItem(value: 'remove_record', child: Text('移除记录')),
          const PopupMenuItem(value: 'delete_file', child: Text('删除文件')),
        ],
      ),
    );
  }
}
