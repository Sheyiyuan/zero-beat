import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/cover_art.dart';
import '../shared/playback.dart';
import '../shared/zero_toast.dart';
import '../shared/song_tile.dart';
import 'navigation.dart';
import 'session.dart';

/// In-playlist management tree view showing visible & locally hidden tracks
/// alongside expandable multi-part video directories.
class PlaylistManageBody extends ConsumerStatefulWidget {
  const PlaylistManageBody({
    required this.playlist,
    this.onDone,
    super.key,
  });

  final Playlist playlist;
  final VoidCallback? onDone;

  @override
  ConsumerState<PlaylistManageBody> createState() => _PlaylistManageBodyState();
}

class _PlaylistManageBodyState extends ConsumerState<PlaylistManageBody> {
  PlaylistManageView? _view;
  Object? _error;
  bool _loading = true;
  bool _mutating = false;
  int _generation = 0;

  final Set<String> _expandedGroups = <String>{};
  final Set<String> _loadingParts = <String>{};
  final Map<String, VideoPartsResult> _fetchedParts =
      <String, VideoPartsResult>{};

  @override
  void initState() {
    super.initState();
    _loadView();
  }

  @override
  void didUpdateWidget(covariant PlaylistManageBody oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.playlist.id != widget.playlist.id) {
      _expandedGroups.clear();
      _loadingParts.clear();
      _fetchedParts.clear();
      _view = null;
      _loadView();
    }
  }

  String _groupKey(ManagedEntry entry) {
    final ext = entry.song.remoteId.trim();
    if (ext.isNotEmpty) return '${entry.song.source.value}:$ext';
    return entry.song.id;
  }

  Future<void> _loadView({bool silent = false}) async {
    final generation = ++_generation;
    if (!silent) {
      setState(() {
        _loading = true;
        _error = null;
      });
    }
    try {
      final api = ref.read(coreApiProvider);
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError('当前核心暂不支持歌单管理视图');
      }
      final view = await api.playlistManage(widget.playlist.id);
      if (!mounted || generation != _generation) return;
      setState(() {
        _view = view;
        _error = null;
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

  Future<void> _toggleGroupExpand(ManagedEntry entry) async {
    final key = _groupKey(entry);
    if (_expandedGroups.contains(key)) {
      setState(() => _expandedGroups.remove(key));
      return;
    }
    setState(() => _expandedGroups.add(key));
    if (entry.partsLoaded || _loadingParts.contains(key)) return;
    setState(() => _loadingParts.add(key));
    try {
      final api = ref.read(coreApiProvider);
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError('当前核心暂不支持加载分 P');
      }
      final result = await api.videoParts(
        entry.song.source.value,
        entry.song.remoteId,
      );
      if (!mounted) return;
      _fetchedParts[key] = result;
      await _loadView(silent: true);
    } catch (error) {
      if (!mounted) return;
      showZeroToast(
        context,
        '加载分 P 失败：${errorText(error)}',
        tone: ZeroToastTone.error,
      );
    } finally {
      if (mounted) setState(() => _loadingParts.remove(key));
    }
  }

  Future<void> _runMutation(
    Future<void> Function(CoreApi api) operation, {
    required String source,
    required String unsupportedMessage,
  }) async {
    if (_mutating) return;
    setState(() => _mutating = true);
    await perform(context, () async {
      final api = ref.read(coreApiProvider);
      if (api is! CoreFeatureTransport) {
        throw UnsupportedError(unsupportedMessage);
      }
      await operation(api);
      await _loadView(silent: true);
      unawaited(ref.read(libraryProvider.notifier).refresh());
    }, source: source);
    if (mounted) setState(() => _mutating = false);
  }

  Future<void> _setHidden(Song song, bool hidden) => _runMutation(
    (api) =>
        api.setPlaylistSongHidden(widget.playlist.id, song: song, hidden: hidden),
    source: hidden ? '隐藏曲目' : '解锁曲目',
    unsupportedMessage: '当前核心暂不支持隐藏或解锁曲目',
  );

  Future<void> _setGroupMode(ManagedEntry entry, String mode) => _runMutation(
    (api) => api.setVideoPartsMode(
      widget.playlist.id,
      entry.song.source.value,
      entry.song.remoteId,
      mode,
    ),
    source: '批量调整分 P',
    unsupportedMessage: '当前核心暂不支持批量调整分 P',
  );

  Future<void> _playSong(Song song) {
    return perform(
      context,
      () => ref.read(transportProvider).playSong(song),
      source: '播放曲目',
    );
  }

  List<ManagedPartItem> _partsFor(ManagedEntry entry) {
    if (entry.parts.isNotEmpty) return entry.parts;
    final fallback = _fetchedParts[_groupKey(entry)];
    if (fallback == null || fallback.parts.isEmpty) return const [];
    final total = fallback.totalParts > 0
        ? fallback.totalParts
        : fallback.parts.length;
    return [
      for (final info in fallback.parts)
        ManagedPartItem(
          song: songFromVideoPart(
            info,
            totalParts: total,
            fallbackArtist: entry.song.artist,
            fallbackCover: entry.song.cover,
          ),
          partTitle: info.partTitle,
          page: info.page,
          hidden: info.page == entry.song.page ? entry.hidden : true,
          unlocked: info.page == entry.song.page && !entry.hidden,
        ),
    ];
  }

  Widget _buildBanner(BuildContext context) {
    final view = _view;
    final summary = view == null
        ? '管理视图'
        : '管理视图 · 可见 ${view.totalVisible} / 隐藏 ${view.totalHidden}';
    return Container(
      key: const Key('playlist-manage-banner'),
      color: context.zero.surfaceMuted.withValues(alpha: 0.72),
      padding: const EdgeInsets.fromLTRB(16, 6, 12, 6),
      child: Row(
        children: [
          Icon(AppIcons.tune, size: 16, color: context.zero.accent),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              summary,
              key: const Key('playlist-manage-summary'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                color: context.zero.text,
                fontSize: 13,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
          IconButton(
            key: const Key('playlist-manage-refresh'),
            tooltip: '刷新管理视图',
            visualDensity: VisualDensity.compact,
            onPressed: _loading || _mutating ? null : () => _loadView(),
            icon: const Icon(AppIcons.refresh, size: 18),
          ),
          if (widget.onDone != null)
            TextButton(
              key: const Key('playlist-manage-done'),
              style: TextButton.styleFrom(
                visualDensity: VisualDensity.compact,
                padding: const EdgeInsets.symmetric(horizontal: 10),
              ),
              onPressed: _mutating ? null : widget.onDone,
              child: const Text('完成'),
            ),
        ],
      ),
    );
  }

  Widget _buildSingleEntry(BuildContext context, ManagedEntry entry) {
    final song = entry.song;
    final hidden = entry.hidden;
    final subtitleParts = <String>[
      if (song.artist.trim().isNotEmpty) song.artist.trim(),
      if (song.durationMs > 0) formatClock(song.durationMs),
    ];
    return InkWell(
      key: ValueKey('manage-entry-${song.id}'),
      onTap: () => _playSong(song),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 8, 10, 8),
        child: Row(
          children: [
            Opacity(
              opacity: hidden ? 0.48 : 1.0,
              child: CoverArt(
                source: song.source,
                cover: song.cover,
                size: 42,
                radius: 8,
              ),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    songDisplayTitle(song),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 14.5,
                      fontWeight: FontWeight.w500,
                      color: hidden
                          ? context.zero.muted.withValues(alpha: 0.78)
                          : context.zero.text,
                    ),
                  ),
                  const SizedBox(height: 4),
                  Row(
                    children: [
                      PlatformSourceIcon(source: song.source, size: 15),
                      if (hidden) ...[
                        const SizedBox(width: 6),
                        _StatusBadge(
                          key: ValueKey('manage-hidden-badge-${song.id}'),
                          label: '已隐藏',
                          muted: true,
                        ),
                      ],
                      if (entry.inherited) ...[
                        const SizedBox(width: 6),
                        const _StatusBadge(label: '继承', muted: true),
                      ],
                      if (subtitleParts.isNotEmpty) ...[
                        const SizedBox(width: 6),
                        Expanded(
                          child: Text(
                            subtitleParts.join(' · '),
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 12,
                              color: hidden
                                  ? context.zero.muted.withValues(alpha: 0.6)
                                  : context.zero.muted,
                            ),
                          ),
                        ),
                      ],
                    ],
                  ),
                ],
              ),
            ),
            const SizedBox(width: 6),
            _VisibilityToggleButton(
              key: ValueKey('manage-toggle-${song.id}'),
              hidden: hidden,
              busy: _mutating,
              onPressed: () => _setHidden(song, !hidden),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildMultiPartEntry(BuildContext context, ManagedEntry entry) {
    final key = _groupKey(entry);
    final expanded = _expandedGroups.contains(key);
    final loadingParts = _loadingParts.contains(key);
    final parts = _partsFor(entry);
    final groupTitle = entry.groupTitle.trim().isNotEmpty
        ? entry.groupTitle.trim()
        : songDisplayTitle(entry.song);
    final totalParts = entry.partCount > 0
        ? entry.partCount
        : (parts.isNotEmpty ? parts.length : entry.song.partCount);
    final allHidden = entry.visibleCount == 0;
    final titleColor = allHidden
        ? context.zero.muted.withValues(alpha: 0.78)
        : context.zero.text;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        InkWell(
          key: ValueKey('manage-group-$key'),
          onTap: () => _toggleGroupExpand(entry),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 8, 10),
            child: Row(
              children: [
                Icon(
                  expanded ? AppIcons.expand : AppIcons.chevronRight,
                  size: 18,
                  color: context.zero.muted,
                ),
                const SizedBox(width: 6),
                Icon(
                  expanded ? AppIcons.folderOpen : AppIcons.folder,
                  size: 19,
                  color: allHidden
                      ? context.zero.muted.withValues(alpha: 0.65)
                      : context.zero.accent,
                ),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        '$groupTitle/',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 14.5,
                          fontWeight: FontWeight.w600,
                          color: titleColor,
                        ),
                      ),
                      const SizedBox(height: 4),
                      Row(
                        children: [
                          PlatformSourceIcon(
                            source: entry.song.source,
                            size: 15,
                          ),
                          const SizedBox(width: 6),
                          _StatusBadge(
                            key: ValueKey('manage-group-count-$key'),
                            label: '${totalParts}P · ${entry.visibleCount}/$totalParts',
                            muted: allHidden,
                          ),
                          if (allHidden) ...[
                            const SizedBox(width: 6),
                            const _StatusBadge(label: '已全部隐藏', muted: true),
                          ],
                          if (entry.inherited) ...[
                            const SizedBox(width: 6),
                            const _StatusBadge(label: '继承', muted: true),
                          ],
                        ],
                      ),
                    ],
                  ),
                ),
                PopupMenuButton<String>(
                  key: ValueKey('manage-group-mode-$key'),
                  tooltip: '批量调整分 P 可见性',
                  enabled: !_mutating,
                  icon: Icon(AppIcons.more, color: context.zero.muted),
                  onSelected: (mode) => _setGroupMode(entry, mode),
                  itemBuilder: (_) => const [
                    PopupMenuItem(value: 'all', child: Text('全部解锁')),
                    PopupMenuItem(value: 'first_only', child: Text('仅留 P1')),
                    PopupMenuItem(value: 'none', child: Text('全部隐藏')),
                  ],
                ),
              ],
            ),
          ),
        ),
        if (expanded)
          if (loadingParts)
            Padding(
              padding: const EdgeInsets.fromLTRB(44, 8, 16, 10),
              child: Row(
                children: [
                  const SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  ),
                  const SizedBox(width: 10),
                  Text(
                    '正在加载分 P 列表…',
                    style: TextStyle(fontSize: 12.5, color: context.zero.muted),
                  ),
                ],
              ),
            )
          else if (parts.isEmpty)
            Padding(
              padding: const EdgeInsets.fromLTRB(44, 6, 16, 10),
              child: Row(
                children: [
                  Text(
                    '暂无分 P 数据',
                    style: TextStyle(fontSize: 12.5, color: context.zero.muted),
                  ),
                  const SizedBox(width: 8),
                  TextButton(
                    style: TextButton.styleFrom(
                      visualDensity: VisualDensity.compact,
                    ),
                    onPressed: () {
                      setState(() => _expandedGroups.remove(key));
                      _toggleGroupExpand(entry);
                    },
                    child: const Text('重试加载'),
                  ),
                ],
              ),
            )
          else
            for (final part in parts) _buildPartSubRow(context, part),
      ],
    );
  }

  Widget _buildPartSubRow(BuildContext context, ManagedPartItem part) {
    final hidden = part.hidden;
    final cleanPartTitle = part.partTitle.trim();
    final label = cleanPartTitle.isEmpty || cleanPartTitle == 'P${part.page}'
        ? 'P${part.page}'
        : 'P${part.page} $cleanPartTitle';
    final textColor = hidden
        ? context.zero.muted.withValues(alpha: 0.72)
        : context.zero.text;

    return InkWell(
      key: ValueKey('manage-part-${part.song.id}'),
      onTap: () => _playSong(part.song),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(34, 6, 10, 6),
        child: Container(
          decoration: BoxDecoration(
            border: Border(
              left: BorderSide(
                color: context.zero.line.withValues(alpha: 0.9),
                width: 1.5,
              ),
            ),
          ),
          padding: const EdgeInsets.only(left: 12),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13.5,
                        fontWeight: hidden ? FontWeight.w400 : FontWeight.w500,
                        color: textColor,
                      ),
                    ),
                    if (hidden || part.song.durationMs > 0) ...[
                      const SizedBox(height: 2),
                      Row(
                        children: [
                          if (hidden) ...[
                            _StatusBadge(
                              key: ValueKey('manage-hidden-badge-${part.song.id}'),
                              label: '已隐藏',
                              muted: true,
                            ),
                            if (part.song.durationMs > 0) const SizedBox(width: 6),
                          ],
                          if (part.song.durationMs > 0)
                            Text(
                              formatClock(part.song.durationMs),
                              style: TextStyle(
                                fontSize: 11.5,
                                color: context.zero.muted.withValues(
                                  alpha: hidden ? 0.6 : 1.0,
                                ),
                              ),
                            ),
                        ],
                      ),
                    ],
                  ],
                ),
              ),
              IconButton(
                key: ValueKey('manage-part-play-${part.song.id}'),
                tooltip: '播放 P${part.page}',
                visualDensity: VisualDensity.compact,
                icon: Icon(
                  AppIcons.play,
                  size: 16,
                  color: hidden ? context.zero.muted : context.zero.accent,
                ),
                onPressed: () => _playSong(part.song),
              ),
              _VisibilityToggleButton(
                key: ValueKey('manage-toggle-${part.song.id}'),
                hidden: hidden,
                busy: _mutating,
                onPressed: () => _setHidden(part.song, !hidden),
              ),
            ],
          ),
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final view = _view;
    final entries = view?.entries ?? const <ManagedEntry>[];

    return Column(
      key: const Key('playlist-manage-view'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _buildBanner(context),
        if (_loading || _mutating) const LinearProgressIndicator(minHeight: 2),
        Expanded(
          child: _error != null && view == null
              ? Center(
                  child: Padding(
                    padding: const EdgeInsets.all(24),
                    child: Column(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(
                          '加载管理视图失败：${errorText(_error!)}',
                          textAlign: TextAlign.center,
                          style: TextStyle(color: context.zero.danger),
                        ),
                        const SizedBox(height: 8),
                        TextButton(
                          onPressed: _loading ? null : () => _loadView(),
                          child: const Text('重试'),
                        ),
                      ],
                    ),
                  ),
                )
              : _loading && view == null
              ? const Center(child: Text('正在读取管理视图…'))
              : entries.isEmpty
              ? Center(
                  child: Text(
                    '当前歌单暂无曲目',
                    style: TextStyle(color: context.zero.muted),
                  ),
                )
              : ListView.separated(
                  padding: EdgeInsets.only(
                    bottom: 16 + FloatingBottomInset.of(context),
                  ),
                  itemCount: entries.length,
                  separatorBuilder: (_, _) =>
                      const Divider(height: 1, indent: 16, endIndent: 16),
                  itemBuilder: (context, index) {
                    final entry = entries[index];
                    return entry.isMultiPart
                        ? _buildMultiPartEntry(context, entry)
                        : _buildSingleEntry(context, entry);
                  },
                ),
        ),
      ],
    );
  }
}

class _StatusBadge extends StatelessWidget {
  const _StatusBadge({required this.label, this.muted = false, super.key});

  final String label;
  final bool muted;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: muted ? context.zero.surfaceMuted : context.zero.accentSoft,
        borderRadius: BorderRadius.circular(5),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 10.5,
            fontWeight: FontWeight.w600,
            color: muted ? context.zero.muted : context.zero.accent,
            height: 1.3,
          ),
        ),
      ),
    );
  }
}

class _VisibilityToggleButton extends StatelessWidget {
  const _VisibilityToggleButton({
    required this.hidden,
    required this.busy,
    required this.onPressed,
    super.key,
  });

  final bool hidden;
  final bool busy;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    if (hidden) {
      return FilledButton.tonal(
        style: FilledButton.styleFrom(
          visualDensity: VisualDensity.compact,
          minimumSize: const Size(56, 32),
          padding: const EdgeInsets.symmetric(horizontal: 10),
        ),
        onPressed: busy ? null : onPressed,
        child: const Text('解锁', style: TextStyle(fontSize: 12)),
      );
    }
    return OutlinedButton(
      style: OutlinedButton.styleFrom(
        visualDensity: VisualDensity.compact,
        minimumSize: const Size(56, 32),
        padding: const EdgeInsets.symmetric(horizontal: 10),
        side: BorderSide(color: context.zero.line),
      ),
      onPressed: busy ? null : onPressed,
      child: Text(
        '隐藏',
        style: TextStyle(fontSize: 12, color: context.zero.muted),
      ),
    );
  }
}
