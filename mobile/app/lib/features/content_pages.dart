import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../core/developer_log.dart';
import '../shared/brand_mark.dart';
import '../shared/cover_art.dart';
import '../shared/playback.dart';
import 'navigation.dart';
import 'session.dart';
import 'song_actions.dart';
import 'song_selection.dart';

TrackRef songRef(Song song) => TrackRef(
  source: song.source,
  externalId: song.remoteId,
  page: song.page < 1 ? 1 : song.page,
  cid: song.cid,
);

bool _openingAuthors = false;

Future<void> openAuthors(
  BuildContext context,
  CoreApi api,
  Song song, {
  bool authorsOnly = true,
}) async {
  if (_openingAuthors) return;
  _openingAuthors = true;
  final messenger = ScaffoldMessenger.maybeOf(context);
  messenger?.showSnackBar(
    const SnackBar(
      content: Text('正在读取作者信息…'),
      duration: Duration(seconds: 2),
    ),
  );
  try {
    await perform(context, () async {
      final profiles = await api.profiles(
        songRef(song),
        authorsOnly: authorsOnly,
      );
      messenger?.hideCurrentSnackBar();
      if (!context.mounted) return;
      if (profiles.entries.isEmpty) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text(authorsOnly ? '没有可用的作者主页' : '没有可用的作者、分 P 或合集信息'),
          ),
        );
        return;
      }
      BrowseEntry? chosen;
      if (profiles.entries.length == 1) {
        chosen = profiles.entries.first;
      } else {
        chosen = await showModalBottomSheet<BrowseEntry>(
          context: context,
          useRootNavigator: false,
          showDragHandle: true,
          builder: (sheetContext) => SafeArea(
            top: false,
            child: ListView(
              shrinkWrap: true,
              children: [
                for (final e in profiles.entries)
                  ListTile(
                    leading: e.cover.isNotEmpty
                        ? CoverArt(cover: e.cover, size: 40, radius: 8)
                        : Icon(browseKindIcon(e.ref?.kind), size: 22),
                    title: Text(
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                    ),
                    subtitle: e.subtitle.isEmpty ? null : Text(e.subtitle),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () => Navigator.pop(sheetContext, e),
                  ),
              ],
            ),
          ),
        );
      }
      if (context.mounted && chosen?.ref != null) {
        final pageTitle = chosen!.title.trim().isNotEmpty
            ? chosen.title.trim()
            : browseKindLabel(chosen.ref!.kind);
        await openFeature(context, pageTitle, BrowseBody(ref: chosen.ref!));
      }
    });
  } finally {
    messenger?.hideCurrentSnackBar();
    _openingAuthors = false;
  }
}

Future<void> showContentSheet(
  BuildContext context, {
  Song? song,
  int initialTab = 0,
}) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: false,
    isScrollControlled: true,
    showDragHandle: false,
    backgroundColor: Colors.transparent,
    builder: (sheetContext) => _ContentSheet(
      song: song,
      initialTab: initialTab.clamp(0, 1),
    ),
  );
}

class _ContentSheet extends ConsumerStatefulWidget {
  const _ContentSheet({this.song, this.initialTab = 0});

  final Song? song;
  final int initialTab;

  @override
  ConsumerState<_ContentSheet> createState() => _ContentSheetState();
}

class _ContentSheetState extends ConsumerState<_ContentSheet> {
  late int _tab = widget.initialTab;

  @override
  Widget build(BuildContext context) {
    final current = ref.watch(
      playerProvider.select((view) => view.snapshot.current),
    );
    final effectiveSong = widget.song ?? current;
    final scheme = Theme.of(context).colorScheme;

    return DraggableScrollableSheet(
      initialChildSize: 0.72,
      minChildSize: 0.5,
      maxChildSize: 0.94,
      expand: false,
      builder: (context, scrollController) => Material(
        color: context.zero.surface,
        borderRadius: const BorderRadius.vertical(top: Radius.circular(24)),
        clipBehavior: Clip.antiAlias,
        child: SafeArea(
          top: false,
          child: Column(
            children: [
              const SizedBox(height: 10),
              Container(
                width: 36,
                height: 4,
                decoration: BoxDecoration(
                  color: scheme.outlineVariant,
                  borderRadius: BorderRadius.circular(2),
                ),
              ),
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 12, 8, 8),
                child: Row(
                  children: [
                    Expanded(
                      child: SegmentedButton<int>(
                        showSelectedIcon: false,
                        segments: const [
                          ButtonSegment<int>(value: 0, label: Text('评论')),
                          ButtonSegment<int>(value: 1, label: Text('相关推荐')),
                        ],
                        selected: {_tab},
                        onSelectionChanged: (next) {
                          if (next.isNotEmpty) {
                            setState(() => _tab = next.first);
                          }
                        },
                      ),
                    ),
                    const SizedBox(width: 4),
                    IconButton(
                      tooltip: '关闭',
                      onPressed: () => Navigator.pop(context),
                      icon: const Icon(AppIcons.close, size: 20),
                    ),
                  ],
                ),
              ),
              const Divider(height: 1),
              Expanded(
                child: effectiveSong == null
                    ? Center(
                        child: Text(
                          '暂无正在播放的歌曲',
                          style: TextStyle(color: context.zero.muted),
                        ),
                      )
                    : _tab == 0
                    ? _CommentsPane(
                        key: ValueKey('sheet-comments-${effectiveSong.id}'),
                        song: effectiveSong,
                        scrollController: scrollController,
                      )
                    : _RelatedPane(
                        key: ValueKey('sheet-related-${effectiveSong.id}'),
                        song: effectiveSong,
                        scrollController: scrollController,
                      ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class ContentBody extends StatelessWidget {
  const ContentBody({required this.song, this.related = false, super.key});

  final Song song;
  final bool related;

  @override
  Widget build(BuildContext context) {
    return related ? _RelatedPane(song: song) : _CommentsPane(song: song);
  }
}

/// Chinese fallback label for a [BrowseKind].
String browseKindLabel(BrowseKind? kind) {
  if (kind == null) return '浏览';
  return switch (kind.value) {
    'artist' => '歌手主页',
    'user' => '用户主页',
    'user-programs' => '声音节目',
    'radio' => '播客电台',
    'radios' => '播客与电台',
    'playlist' => '歌单',
    'daily' => '每日推荐',
    'radar' => '私人雷达',
    'toplist' => '排行榜',
    'fm' => '私人漫游',
    'radio-sub' => '订阅的播客',
    'radio-recommend' => '推荐播客',
    'radio-categories' => '播客分类',
    'radio-category' => '播客分类',
    'radio-programs' => '电台节目',
    'popular' => '热门视频',
    'ranking' => '排行榜',
    'region' => '分区热门',
    'regions' => '更多分区',
    'video-parts' => '视频分 P',
    'season' => '合集',
    'series' => '系列',
    'favorite' => '收藏夹',
    'collected' => '订阅的收藏夹与合集',
    'watch-later' => '稍后再看',
    'user-collections' => '合集与系列',
    _ => '浏览',
  };
}

/// Icon helper for a [BrowseKind] entry without a cover image.
IconData browseKindIcon(BrowseKind? kind) {
  if (kind == null) return AppIcons.discover;
  if (kind == BrowseKind.valueDaily) return AppIcons.discover;
  if (kind == BrowseKind.valueRadar) return AppIcons.related;
  if (kind == BrowseKind.valueToplist) return AppIcons.ordered;
  if (kind == BrowseKind.valueFm) return AppIcons.waveform;
  if (kind == BrowseKind.valueRadios ||
      kind == BrowseKind.valueRadio ||
      kind == BrowseKind.valueRadioSub ||
      kind == BrowseKind.valueRadioRecommend ||
      kind == BrowseKind.valueRadioCategories ||
      kind == BrowseKind.valueRadioCategory ||
      kind == BrowseKind.valueRadioPrograms) {
    return AppIcons.podcast;
  }
  if (kind == BrowseKind.valuePopular) return AppIcons.related;
  if (kind == BrowseKind.valueRanking) return AppIcons.ordered;
  if (kind == BrowseKind.valueRegion || kind == BrowseKind.valueRegions) {
    return AppIcons.library;
  }
  if (kind == BrowseKind.valueVideoParts) return AppIcons.ordered;
  if (kind == BrowseKind.valueSeason ||
      kind == BrowseKind.valueSeries ||
      kind == BrowseKind.valueUserCollections) {
    return AppIcons.library;
  }
  if (kind == BrowseKind.valueFavorite || kind == BrowseKind.valueCollected) {
    return AppIcons.folder;
  }
  if (kind == BrowseKind.valueWatchLater) return AppIcons.queue;
  if (kind == BrowseKind.valuePlaylist) return AppIcons.queue;
  if (kind == BrowseKind.valueArtist ||
      kind == BrowseKind.valueUser ||
      kind == BrowseKind.valueUserPrograms) {
    return AppIcons.person;
  }
  return AppIcons.discover;
}

bool _isBrowseImported(List<Playlist> playlists, BrowseRef target) {
  final browseRemoteId = switch (target.kind.value) {
    'daily' => 'daily',
    'playlist' => target.id,
    _ =>
      target.id.isEmpty
          ? 'browse:${target.kind.value}'
          : 'browse:${target.kind.value}:${target.id}',
  };
  final expectedRemoteIds = <String>{
    browseRemoteId,
    if (target.kind == BrowseKind.valueSeason && target.id.isNotEmpty)
      'season:${target.id}',
    if (target.kind == BrowseKind.valueSeries && target.id.isNotEmpty)
      'series:${target.id}',
    if (target.kind == BrowseKind.valueFavorite && target.id.isNotEmpty)
      target.id,
    if (target.kind == BrowseKind.valueWatchLater) 'watchlater',
  };
  return playlists.any(
    (p) => p.source == target.source && expectedRemoteIds.contains(p.remoteId),
  );
}

class _RelatedPane extends ConsumerWidget {
  const _RelatedPane({required this.song, this.scrollController, super.key});

  final Song song;
  final ScrollController? scrollController;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    if (isNetEaseProgram(song)) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Text(
            '播客单集暂无相似歌曲，可前往所属电台查看更多节目',
            textAlign: TextAlign.center,
            style: TextStyle(color: context.zero.muted),
          ),
        ),
      );
    }
    final api = ref.watch(coreApiProvider);
    return SongSelectionScope(
      target: song.id,
      child: AsyncFeature<RelatedPage>(
        target: song.id,
        load: () => api.related(songRef(song)),
        builder: (context, data, reload) {
          final songs = [
            for (final candidate in data.candidates)
              songFromTrack(candidate.track),
          ];
          return songs.isEmpty
              ? const Center(child: Text('暂无相关推荐'))
              : ListView.builder(
                  controller: scrollController,
                  padding: const EdgeInsets.only(bottom: 16),
                  itemCount: songs.length + 1,
                  itemBuilder: (context, index) {
                    if (index == 0) return const SongSelectionBar();
                    final candidate = data.candidates[index - 1];
                    return FeatureSong(
                      song: songs[index - 1],
                      partCount: candidate.track.partCount,
                      queue: songs,
                    );
                  },
                );
        },
      ),
    );
  }
}

class _CommentsPane extends ConsumerStatefulWidget {
  const _CommentsPane({required this.song, this.scrollController, super.key});

  final Song song;
  final ScrollController? scrollController;

  @override
  ConsumerState<_CommentsPane> createState() => _CommentsPaneState();
}

class _CommentsPaneState extends ConsumerState<_CommentsPane> {
  final ScrollController _ownedController = ScrollController();
  final ScrollController _threadController = ScrollController();

  final List<Comment> _comments = <Comment>[];
  String _notice = '';
  int _page = 0;
  bool _hasMore = true;
  bool _loading = false;
  Object? _error;
  int _generation = 0;

  // In-sheet second-level reply thread state.
  Comment? _threadRoot;
  Comment? _threadRootLoaded;
  final List<Comment> _threadReplies = <Comment>[];
  String _threadNotice = '';
  int _threadPage = 0;
  bool _threadHasMore = true;
  bool _threadLoading = false;
  Object? _threadError;
  int _threadGen = 0;
  double _savedMainOffset = 0;

  ScrollController get _controller =>
      widget.scrollController ?? _ownedController;

  @override
  void initState() {
    super.initState();
    _loadNextMainPage(reset: true);
  }

  @override
  void didUpdateWidget(_CommentsPane oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.song.id != widget.song.id) {
      _threadRoot = null;
      _loadNextMainPage(reset: true);
    }
  }

  @override
  void dispose() {
    _ownedController.dispose();
    _threadController.dispose();
    super.dispose();
  }

  Future<void> _loadNextMainPage({bool reset = false}) async {
    if (_loading && !reset) return;
    if (!reset && !_hasMore) return;
    final gen = reset ? ++_generation : _generation;
    final nextPage = reset ? 1 : _page + 1;
    setState(() {
      _loading = true;
      _error = null;
      if (reset) {
        _comments.clear();
        _notice = '';
        _page = 0;
        _hasMore = true;
      }
    });
    try {
      final res = await ref
          .read(coreApiProvider)
          .comments(songRef(widget.song), nextPage);
      if (!mounted || gen != _generation) return;
      final existingIds = {for (final c in _comments) c.id};
      setState(() {
        _page = res.page > 0 ? res.page : nextPage;
        _hasMore = res.hasMore;
        if (res.notice.isNotEmpty) _notice = res.notice;
        for (final item in res.comments) {
          if (item.id.isEmpty || existingIds.add(item.id)) {
            _comments.add(item);
          }
        }
        _loading = false;
      });
    } catch (error) {
      if (!mounted || gen != _generation) return;
      DeveloperLog.instance.warning(
        '评论',
        '加载评论失败 (song=${widget.song.id}, page=$nextPage)：${errorText(error)}',
      );
      setState(() {
        _error = error;
        _loading = false;
      });
    }
  }

  void _openThread(Comment root) {
    if (_controller.hasClients) {
      _savedMainOffset = _controller.offset;
    }
    setState(() {
      _threadRoot = root;
      _threadRootLoaded = null;
      _threadReplies.clear();
      _threadNotice = '';
      _threadPage = 0;
      _threadHasMore = true;
      _threadError = null;
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _controller.hasClients) {
        _controller.jumpTo(0);
      }
    });
    _loadNextThreadPage(reset: true);
  }

  void _closeThread() {
    _threadGen++;
    setState(() {
      _threadRoot = null;
      _threadLoading = false;
      _threadError = null;
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_controller.hasClients) return;
      final target = _savedMainOffset.clamp(
        0.0,
        _controller.position.maxScrollExtent,
      );
      _controller.jumpTo(target);
    });
  }

  Future<void> _loadNextThreadPage({bool reset = false}) async {
    final root = _threadRoot;
    if (root == null) return;
    if (_threadLoading && !reset) return;
    if (!reset && !_threadHasMore) return;
    final gen = reset ? ++_threadGen : _threadGen;
    final nextPage = reset ? 1 : _threadPage + 1;
    final rootId = root.rootId.isNotEmpty ? root.rootId : root.id;
    setState(() {
      _threadLoading = true;
      _threadError = null;
      if (reset) {
        _threadReplies.clear();
        _threadPage = 0;
        _threadHasMore = true;
      }
    });
    try {
      final res = await ref
          .read(coreApiProvider)
          .comments(songRef(widget.song), nextPage, commentId: rootId);
      if (!mounted || gen != _threadGen) return;
      final existingIds = {for (final c in _threadReplies) c.id};
      setState(() {
        _threadPage = res.page > 0 ? res.page : nextPage;
        _threadHasMore = res.hasMore;
        if (res.notice.isNotEmpty) _threadNotice = res.notice;
        if (res.root != null) _threadRootLoaded = res.root;
        for (final item in res.comments) {
          if (item.id.isEmpty || existingIds.add(item.id)) {
            _threadReplies.add(item);
          }
        }
        _threadLoading = false;
      });
    } catch (error) {
      if (!mounted || gen != _threadGen) return;
      DeveloperLog.instance.warning(
        '评论',
        '加载回复失败 (song=${widget.song.id}, root=$rootId, page=$nextPage)：${errorText(error)}',
      );
      setState(() {
        _threadError = error;
        _threadLoading = false;
      });
    }
  }

  bool _onScroll(ScrollNotification notification) {
    if (notification.metrics.extentAfter < 240) {
      if (_threadRoot != null) {
        if (!_threadLoading && _threadHasMore && _threadError == null) {
          _loadNextThreadPage();
        }
      } else {
        if (!_loading && _hasMore && _error == null) {
          _loadNextMainPage();
        }
      }
    }
    return false;
  }

  @override
  Widget build(BuildContext context) {
    final activeThread = _threadRoot;
    return PopScope(
      canPop: activeThread == null,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop && _threadRoot != null) {
          _closeThread();
        }
      },
      child: AnimatedSwitcher(
        duration: const Duration(milliseconds: 220),
        switchInCurve: Curves.easeOutCubic,
        switchOutCurve: Curves.easeInCubic,
        transitionBuilder: (child, animation) => FadeTransition(
          opacity: animation,
          child: SlideTransition(
            position: Tween<Offset>(
              begin: const Offset(0.06, 0),
              end: Offset.zero,
            ).animate(animation),
            child: child,
          ),
        ),
        child: activeThread != null
            ? _buildThreadView(context, activeThread)
            : _buildMainView(context),
      ),
    );
  }

  Widget _buildMainView(BuildContext context) {
    if (_loading && _comments.isEmpty) {
      return const Center(
        key: ValueKey('comments-main-loading'),
        child: CircularProgressIndicator(),
      );
    }
    if (_error != null && _comments.isEmpty) {
      return Center(
        key: const ValueKey('comments-main-error'),
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                '加载失败：${errorText(_error!)}',
                textAlign: TextAlign.center,
              ),
              const SizedBox(height: 12),
              FilledButton(
                onPressed: () => _loadNextMainPage(reset: true),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }
    return NotificationListener<ScrollNotification>(
      key: const ValueKey('comments-main'),
      onNotification: _onScroll,
      child: Column(
        children: [
          if (_notice.isNotEmpty) _NoticeBanner(text: _notice),
          Expanded(
            child: _comments.isEmpty
                ? const Center(child: Text('暂无评论'))
                : ListView.separated(
                    controller: _controller,
                    padding: const EdgeInsets.fromLTRB(0, 4, 0, 20),
                    itemCount: _comments.length + 1,
                    separatorBuilder: (context, index) => index < _comments.length - 1
                        ? const Divider(height: 1, indent: 60, endIndent: 16)
                        : const SizedBox.shrink(),
                    itemBuilder: (context, index) {
                      if (index == _comments.length) {
                        return _ListLoadFooter(
                          loading: _loading,
                          hasMore: _hasMore,
                          error: _error,
                          onRetry: () => _loadNextMainPage(),
                        );
                      }
                      final comment = _comments[index];
                      return _CommentCard(
                        comment: comment,
                        onOpenThread: comment.id.isNotEmpty
                            ? () => _openThread(comment)
                            : null,
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }

  Widget _buildThreadView(BuildContext context, Comment root) {
    final displayRoot = _threadRootLoaded ?? root;
    final replyTotal = displayRoot.replyCount > _threadReplies.length
        ? displayRoot.replyCount
        : (_threadReplies.isNotEmpty
              ? _threadReplies.length
              : displayRoot.replies.length);
    final replies = _threadReplies.isNotEmpty
        ? _threadReplies
        : (_threadError != null ? displayRoot.replies : const <Comment>[]);

    return NotificationListener<ScrollNotification>(
      key: ValueKey('comments-thread-${root.id}'),
      onNotification: _onScroll,
      child: Column(
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(4, 4, 16, 4),
            child: Row(
              children: [
                IconButton(
                  tooltip: '返回评论列表',
                  onPressed: _closeThread,
                  icon: const Icon(Icons.arrow_back_rounded),
                ),
                Expanded(
                  child: Text(
                    replyTotal > 0 ? '回复详情 ($replyTotal)' : '回复详情',
                    style: Theme.of(context).textTheme.titleMedium,
                  ),
                ),
              ],
            ),
          ),
          const Divider(height: 1),
          if (_threadNotice.isNotEmpty) _NoticeBanner(text: _threadNotice),
          Expanded(
            child: ListView.builder(
              controller: _threadController,
              padding: const EdgeInsets.only(bottom: 20),
              itemCount: replies.length + 2,
              itemBuilder: (context, index) {
                if (index == 0) {
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      _CommentCard(comment: displayRoot, showReplyPreview: false),
                      Container(
                        height: 8,
                        color: context.zero.surfaceMuted.withValues(alpha: 0.7),
                      ),
                    ],
                  );
                }
                if (index == replies.length + 1) {
                  if (_threadError != null && _threadReplies.isEmpty) {
                    return Padding(
                      padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
                      child: Column(
                        children: [
                          Text(
                            '无法加载更多回复：${errorText(_threadError!)}',
                            textAlign: TextAlign.center,
                            style: TextStyle(
                              color: context.zero.muted,
                              fontSize: 13,
                            ),
                          ),
                          const SizedBox(height: 8),
                          TextButton(
                            onPressed: () => _loadNextThreadPage(reset: true),
                            child: const Text('重试'),
                          ),
                        ],
                      ),
                    );
                  }
                  if (!_threadLoading && replies.isEmpty && _threadError == null) {
                    return Padding(
                      padding: const EdgeInsets.all(24),
                      child: Center(
                        child: Text(
                          '暂无更多回复',
                          style: TextStyle(
                            color: context.zero.muted,
                            fontSize: 13,
                          ),
                        ),
                      ),
                    );
                  }
                  return _ListLoadFooter(
                    loading: _threadLoading,
                    hasMore: _threadHasMore,
                    error: _threadError,
                    onRetry: () => _loadNextThreadPage(),
                  );
                }
                final reply = replies[index - 1];
                return Column(
                  children: [
                    _CommentCard(
                      comment: reply,
                      showReplyPreview: false,
                      showQuoted: true,
                    ),
                    if (index < replies.length)
                      const Divider(height: 1, indent: 60, endIndent: 16),
                  ],
                );
              },
            ),
          ),
        ],
      ),
    );
  }
}

class _NoticeBanner extends StatelessWidget {
  const _NoticeBanner({required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
      color: context.zero.surfaceMuted,
      child: Text(
        text,
        style: TextStyle(color: context.zero.muted, fontSize: 12),
      ),
    );
  }
}

class _ListLoadFooter extends StatelessWidget {
  const _ListLoadFooter({
    required this.loading,
    required this.hasMore,
    required this.error,
    required this.onRetry,
  });

  final bool loading;
  final bool hasMore;
  final Object? error;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    if (loading) {
      return const Padding(
        padding: EdgeInsets.symmetric(vertical: 18),
        child: Center(
          child: SizedBox(
            width: 20,
            height: 20,
            child: CircularProgressIndicator(strokeWidth: 2),
          ),
        ),
      );
    }
    if (error != null) {
      return Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Flexible(
              child: Text(
                '加载失败：${errorText(error!)}',
                style: TextStyle(color: context.zero.danger, fontSize: 12),
              ),
            ),
            const SizedBox(width: 8),
            TextButton(onPressed: onRetry, child: const Text('重试')),
          ],
        ),
      );
    }
    if (hasMore) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Center(
          child: TextButton(onPressed: onRetry, child: const Text('加载更多')),
        ),
      );
    }
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 16),
      child: Center(
        child: Text(
          '没有更多内容了',
          style: TextStyle(color: context.zero.muted, fontSize: 12),
        ),
      ),
    );
  }
}

String _formatLikes(BigInt count) {
  if (count >= BigInt.from(10000)) {
    final val = count.toDouble() / 10000.0;
    return '${val.toStringAsFixed(val >= 100 ? 0 : 1)}万';
  }
  return count.toString();
}

String _formatRelativeTime(DateTime? dt) {
  if (dt == null) return '';
  final local = dt.toLocal();
  final now = DateTime.now();
  final diff = now.difference(local);
  if (diff.isNegative || diff.inMinutes < 1) return '刚刚';
  if (diff.inHours < 1) return '${diff.inMinutes}分钟前';
  if (diff.inHours < 24) return '${diff.inHours}小时前';
  if (diff.inDays < 7) return '${diff.inDays}天前';
  final m = local.month.toString().padLeft(2, '0');
  final d = local.day.toString().padLeft(2, '0');
  return '${local.year}-$m-$d';
}

class _CommentCard extends StatelessWidget {
  const _CommentCard({
    required this.comment,
    this.onOpenThread,
    this.showReplyPreview = true,
    this.showQuoted = false,
  });

  final Comment comment;
  final VoidCallback? onOpenThread;
  final bool showReplyPreview;
  final bool showQuoted;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final badges = <({String label, bool accent})>[
      for (final b in comment.authorBadges.where((e) => e.trim().isNotEmpty).take(2))
        (label: b.trim(), accent: true),
      if (comment.authorBadges.where((e) => e.trim().isNotEmpty).length < 2 &&
          comment.authorLevel > 0)
        (label: 'LV${comment.authorLevel}', accent: false),
    ];

    final timeText = _formatRelativeTime(comment.createdAt);
    final metaText = <String>[
      if (timeText.isNotEmpty) timeText,
      if (comment.location.trim().isNotEmpty) comment.location.trim(),
    ].join(' · ');

    final hasReplies =
        showReplyPreview &&
        (comment.replies.isNotEmpty || comment.replyCount > 0);
    final totalReplies = comment.replyCount > comment.replies.length
        ? comment.replyCount
        : comment.replies.length;

    void openAuthor() {
      final ref = comment.authorRef;
      if (ref == null) return;
      openFeature(context, comment.author, BrowseBody(ref: ref));
    }

    Future<void> copyContent() async {
      await Clipboard.setData(ClipboardData(text: comment.content));
      if (!context.mounted) return;
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(const SnackBar(content: Text('已复制评论内容')));
    }

    return InkWell(
      onLongPress: copyContent,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            GestureDetector(
              onTap: comment.authorRef != null ? openAuthor : null,
              child: _CommentAvatar(avatar: comment.avatar),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    crossAxisAlignment: CrossAxisAlignment.center,
                    children: [
                      Expanded(
                        child: GestureDetector(
                          onTap: comment.authorRef != null ? openAuthor : null,
                          child: Wrap(
                            spacing: 6,
                            runSpacing: 4,
                            crossAxisAlignment: WrapCrossAlignment.center,
                            children: [
                              Text(
                                comment.author,
                                style: TextStyle(
                                  fontWeight: FontWeight.w600,
                                  fontSize: 13.5,
                                  color: context.zero.text,
                                ),
                              ),
                              for (final badge in badges)
                                _MicroBadge(
                                  text: badge.label,
                                  color: badge.accent
                                      ? context.zero.accent
                                      : context.zero.muted,
                                  background: badge.accent
                                      ? context.zero.accentSoft
                                      : context.zero.surfaceMuted,
                                ),
                            ],
                          ),
                        ),
                      ),
                      if (comment.likes > BigInt.zero) ...[
                        const SizedBox(width: 8),
                        Text(
                          '${_formatLikes(comment.likes)} 赞',
                          style: TextStyle(
                            color: context.zero.muted,
                            fontSize: 12,
                          ),
                        ),
                      ],
                    ],
                  ),
                  if (showQuoted && comment.quoted != null) ...[
                    const SizedBox(height: 6),
                    _QuotedBlock(quoted: comment.quoted!),
                  ],
                  const SizedBox(height: 6),
                  Text.rich(
                    TextSpan(
                      children: [
                        if (comment.pinned)
                          WidgetSpan(
                            alignment: PlaceholderAlignment.middle,
                            child: Padding(
                              padding: const EdgeInsets.only(right: 6),
                              child: _MicroBadge(
                                text: '置顶',
                                color: context.zero.accent,
                                background: context.zero.accentSoft,
                              ),
                            ),
                          ),
                        if (comment.hot)
                          WidgetSpan(
                            alignment: PlaceholderAlignment.middle,
                            child: Padding(
                              padding: const EdgeInsets.only(right: 6),
                              child: _MicroBadge(
                                text: '热评',
                                color: context.zero.warning,
                                background: context.zero.warning.withValues(
                                  alpha: 0.14,
                                ),
                              ),
                            ),
                          ),
                        TextSpan(text: comment.content),
                      ],
                    ),
                    style: TextStyle(
                      fontSize: 14.5,
                      height: 1.48,
                      color: scheme.onSurface,
                    ),
                  ),
                  if (metaText.isNotEmpty || comment.upLiked) ...[
                    const SizedBox(height: 6),
                    Wrap(
                      spacing: 8,
                      runSpacing: 4,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: [
                        if (metaText.isNotEmpty)
                          Text(
                            metaText,
                            style: TextStyle(
                              fontSize: 11,
                              color: context.zero.muted,
                            ),
                          ),
                        if (comment.upLiked)
                          _MicroBadge(
                            text: 'UP主觉得很赞',
                            color: context.zero.accent,
                            background: context.zero.accentSoft,
                          ),
                      ],
                    ),
                  ],
                  if (hasReplies) ...[
                    const SizedBox(height: 8),
                    Material(
                      color: context.zero.surfaceMuted,
                      borderRadius: BorderRadius.circular(10),
                      clipBehavior: Clip.antiAlias,
                      child: InkWell(
                        onTap: onOpenThread,
                        child: Padding(
                          padding: const EdgeInsets.symmetric(
                            horizontal: 10,
                            vertical: 8,
                          ),
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              for (final reply in comment.replies.take(2))
                                Padding(
                                  padding: const EdgeInsets.only(bottom: 4),
                                  child: Text.rich(
                                    TextSpan(
                                      children: [
                                        TextSpan(
                                          text: '${reply.author}：',
                                          style: TextStyle(
                                            fontWeight: FontWeight.w600,
                                            color: context.zero.text,
                                          ),
                                        ),
                                        TextSpan(
                                          text: reply.content,
                                          style: TextStyle(
                                            color: context.zero.muted,
                                          ),
                                        ),
                                      ],
                                    ),
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                    style: const TextStyle(
                                      fontSize: 12.5,
                                      height: 1.35,
                                    ),
                                  ),
                                ),
                              if (onOpenThread != null)
                                Text(
                                  '共 $totalReplies 条回复 ›',
                                  style: TextStyle(
                                    color: context.zero.accent,
                                    fontSize: 12,
                                    fontWeight: FontWeight.w600,
                                  ),
                                ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _CommentAvatar extends StatelessWidget {
  const _CommentAvatar({required this.avatar});

  final String avatar;

  @override
  Widget build(BuildContext context) {
    if (avatar.trim().isNotEmpty) {
      return CoverArt(cover: avatar, size: 32, radius: 16);
    }
    return Container(
      width: 32,
      height: 32,
      decoration: BoxDecoration(
        color: context.zero.surfaceMuted,
        shape: BoxShape.circle,
      ),
      child: Icon(AppIcons.person, size: 16, color: context.zero.muted),
    );
  }
}

class _MicroBadge extends StatelessWidget {
  const _MicroBadge({
    required this.text,
    required this.color,
    required this.background,
  });

  final String text;
  final Color color;
  final Color background;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: background,
        borderRadius: BorderRadius.circular(5),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
        child: Text(
          text,
          style: TextStyle(
            color: color,
            fontSize: 10.5,
            fontWeight: FontWeight.w600,
            height: 1.3,
          ),
        ),
      ),
    );
  }
}

class _QuotedBlock extends StatelessWidget {
  const _QuotedBlock({required this.quoted});

  final CommentQuote quoted;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.only(left: 8),
      decoration: BoxDecoration(
        border: Border(
          left: BorderSide(color: context.zero.line, width: 2),
        ),
      ),
      child: Text(
        quoted.deleted
            ? '该评论已删除'
            : '${quoted.author.isEmpty ? '' : '${quoted.author}：'}${quoted.content}',
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(
          fontSize: 12.5,
          height: 1.35,
          fontStyle: quoted.deleted ? FontStyle.italic : FontStyle.normal,
          color: context.zero.muted,
        ),
      ),
    );
  }
}

class BrowseBody extends ConsumerStatefulWidget {
  const BrowseBody({required this.ref, super.key});

  final BrowseRef ref;

  @override
  ConsumerState<BrowseBody> createState() => _BrowseBodyState();
}

class _BrowseBodyState extends ConsumerState<BrowseBody> {
  final List<BrowseEntry> _entries = <BrowseEntry>[];
  String _title = '';
  String _description = '';
  String _cover = '';
  String _notice = '';
  bool _importable = false;
  bool _importing = false;
  bool _enqueuing = false;
  bool _startingFm = false;
  int _page = 0;
  bool _hasMore = true;
  bool _loading = false;
  Object? _error;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    _loadNext(reset: true);
  }

  @override
  void didUpdateWidget(BrowseBody oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.ref.source != widget.ref.source ||
        oldWidget.ref.kind != widget.ref.kind ||
        oldWidget.ref.id != widget.ref.id) {
      _loadNext(reset: true);
    }
  }

  Future<void> _loadNext({bool reset = false}) async {
    if (_loading && !reset) return;
    if (!reset && !_hasMore) return;
    final gen = reset ? ++_generation : _generation;
    final nextPage = reset ? 1 : _page + 1;
    final keepExisting = reset && (_entries.isNotEmpty || _title.isNotEmpty);
    setState(() {
      _loading = true;
      _error = null;
      if (reset && !keepExisting) {
        _entries.clear();
        _title = '';
        _description = '';
        _cover = '';
        _notice = '';
        _importable = false;
        _page = 0;
        _hasMore = true;
      }
    });
    try {
      final data = await ref.read(coreApiProvider).browse(widget.ref, nextPage);
      if (!mounted || gen != _generation) return;
      setState(() {
        if (reset) {
          _entries.clear();
          _title = data.title;
          _description = data.description;
          _cover = data.cover;
          _notice = data.notice;
          _importable = data.importable;
        } else {
          if (data.title.isNotEmpty) _title = data.title;
          if (data.description.isNotEmpty) _description = data.description;
          if (data.cover.isNotEmpty) _cover = data.cover;
          if (data.notice.isNotEmpty) _notice = data.notice;
          if (data.importable) _importable = true;
        }
        _page = data.page > 0 ? data.page : nextPage;
        _hasMore = data.hasMore;
        _entries.addAll(data.entries);
        _loading = false;
      });
    } catch (error) {
      if (!mounted || gen != _generation) return;
      DeveloperLog.instance.warning(
        '发现',
        '加载浏览页失败 (${widget.ref.source.value}/${widget.ref.kind.value}/${widget.ref.id}, page=$nextPage)：${errorText(error)}',
      );
      setState(() {
        _error = error;
        _loading = false;
      });
    }
  }

  Future<void> _importPage() async {
    if (_importing) return;
    setState(() => _importing = true);
    try {
      await perform(context, () async {
        final api = ref.read(coreApiProvider);
        final effectiveTitle = _title.trim().isNotEmpty
            ? _title.trim()
            : browseKindLabel(widget.ref.kind);
        await api.importBrowse(widget.ref, title: effectiveTitle);
        await ref.read(libraryProvider.notifier).refresh();
        if (mounted) {
          ScaffoldMessenger.of(context)
            ..hideCurrentSnackBar()
            ..showSnackBar(SnackBar(content: Text('已将「$effectiveTitle」加入曲库')));
        }
      });
    } finally {
      if (mounted) setState(() => _importing = false);
    }
  }

  Future<void> _enqueueAll(List<Song> songs) async {
    if (_enqueuing || songs.isEmpty) return;
    setState(() => _enqueuing = true);
    try {
      await perform(context, () async {
        final api = ref.read(coreApiProvider);
        if (api is CoreFeatureTransport) {
          final result = await api.batch('enqueue', songs: songs);
          if (mounted) {
            final message = result.failed.isEmpty
                ? '已将 ${result.succeeded.length} 首加入播放队列'
                : '已加入 ${result.succeeded.length} 首，失败 ${result.failed.length} 首：${result.failed.first.error}';
            ScaffoldMessenger.of(context)
              ..hideCurrentSnackBar()
              ..showSnackBar(SnackBar(content: Text(message)));
          }
        } else {
          for (final song in songs) {
            await api.enqueue(song);
          }
          if (mounted) {
            ScaffoldMessenger.of(context)
              ..hideCurrentSnackBar()
              ..showSnackBar(
                SnackBar(content: Text('已将 ${songs.length} 首加入播放队列')),
              );
          }
        }
      });
    } finally {
      if (mounted) setState(() => _enqueuing = false);
    }
  }

  Future<void> _startFm() async {
    if (_startingFm) return;
    setState(() => _startingFm = true);
    try {
      await perform(context, () async {
        ref.read(interruptionPolicyProvider).noteUserTransport();
        await ref
            .read(coreApiProvider)
            .startFm(source: widget.ref.source.value);
        if (mounted) {
          ScaffoldMessenger.of(context)
            ..hideCurrentSnackBar()
            ..showSnackBar(const SnackBar(content: Text('已开启私人漫游')));
        }
      });
    } finally {
      if (mounted) setState(() => _startingFm = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    if (_loading && _entries.isEmpty && _title.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_error != null && _entries.isEmpty && _title.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text('加载失败：${errorText(_error!)}', textAlign: TextAlign.center),
              const SizedBox(height: 12),
              FilledButton(
                onPressed: () => _loadNext(reset: true),
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      );
    }
    final allPageSongs = <Song>[
      for (final e in _entries)
        if (e.track != null) songFromTrack(e.track!),
    ];
    final hasTracks = allPageSongs.isNotEmpty;
    final isFm = widget.ref.kind == BrowseKind.valueFm;
    final playlists = ref.watch(libraryProvider.select((s) => s.playlists));
    final alreadyImported = _isBrowseImported(playlists, widget.ref);
    final showActions = isFm || hasTracks || _importable;
    final headerTitle = _title.trim().isNotEmpty
        ? _title.trim()
        : browseKindLabel(widget.ref.kind);

    return SongSelectionScope(
      target: (widget.ref.source, widget.ref.kind, widget.ref.id),
      child: NotificationListener<ScrollNotification>(
        onNotification: (n) {
          if (n.metrics.extentAfter < 240 &&
              !_loading &&
              _hasMore &&
              _error == null) {
            _loadNext();
          }
          return false;
        },
        child: RefreshIndicator(
          onRefresh: () => _loadNext(reset: true),
          child: ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            padding: EdgeInsets.only(
              bottom: 20 + FloatingBottomInset.of(context),
            ),
            children: [
              if (_notice.isNotEmpty) _NoticeBanner(text: _notice),
              if (headerTitle.isNotEmpty ||
                  _description.isNotEmpty ||
                  _cover.isNotEmpty ||
                  showActions)
                Padding(
                  padding: const EdgeInsets.fromLTRB(20, 16, 20, 12),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (_cover.isNotEmpty ||
                          headerTitle.isNotEmpty ||
                          _description.isNotEmpty)
                        Row(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            if (_cover.isNotEmpty) ...[
                              CoverArt(cover: _cover, size: 72, radius: 14),
                              const SizedBox(width: 14),
                            ],
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  if (headerTitle.isNotEmpty)
                                    Text(
                                      headerTitle,
                                      style: Theme.of(
                                        context,
                                      ).textTheme.headlineSmall,
                                    ),
                                  if (_description.isNotEmpty)
                                    Padding(
                                      padding: EdgeInsets.only(
                                        top: headerTitle.isNotEmpty ? 8 : 0,
                                      ),
                                      child: Text(
                                        _description,
                                        style: TextStyle(
                                          color: context.zero.muted,
                                        ),
                                      ),
                                    ),
                                ],
                              ),
                            ),
                          ],
                        ),
                      if (showActions) ...[
                        const SizedBox(height: 14),
                        Wrap(
                          spacing: 10,
                          runSpacing: 8,
                          children: [
                            if (isFm) ...[
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browseStartFm,
                                  child: FilledButton.icon(
                                    onPressed: _startingFm ? null : _startFm,
                                    icon: const Icon(
                                      AppIcons.waveform,
                                      size: 17,
                                    ),
                                    label: const Text('开启私人漫游'),
                                  ),
                                ),
                              ),
                              FilledButton.tonalIcon(
                                onPressed: _loading
                                    ? null
                                    : () => _loadNext(reset: true),
                                icon: const Icon(AppIcons.refresh, size: 17),
                                label: const Text('换一批'),
                              ),
                            ] else if (hasTracks) ...[
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browsePlayAll,
                                  child: FilledButton.icon(
                                    onPressed: () => perform(
                                      context,
                                      () => ref
                                          .read(transportProvider)
                                          .playSong(
                                            allPageSongs.first,
                                            context: allPageSongs,
                                          ),
                                    ),
                                    icon: const Icon(AppIcons.play, size: 17),
                                    label: const Text('播放全部'),
                                  ),
                                ),
                              ),
                              FilledButton.tonalIcon(
                                key: const Key('browse-enqueue-all'),
                                onPressed: _enqueuing
                                    ? null
                                    : () => _enqueueAll(allPageSongs),
                                icon: const Icon(AppIcons.queue, size: 17),
                                label: const Text('全部入队'),
                              ),
                            ],
                            if (_importable)
                              MergeSemantics(
                                child: Semantics(
                                  identifier: SemanticsIds.browseImport,
                                  child: alreadyImported
                                      ? OutlinedButton.icon(
                                          onPressed: null,
                                          icon: const Icon(
                                            AppIcons.library,
                                            size: 17,
                                          ),
                                          label: const Text('已在曲库'),
                                        )
                                      : FilledButton.tonalIcon(
                                          onPressed: _importing
                                              ? null
                                              : _importPage,
                                          icon: const Icon(
                                            AppIcons.addToPlaylist,
                                            size: 17,
                                          ),
                                          label: const Text('加入曲库'),
                                        ),
                                ),
                              ),
                          ],
                        ),
                      ],
                    ],
                  ),
                ),
              if (hasTracks) const SongSelectionBar(),
              for (final e in _entries)
                if (e.track != null)
                  FeatureSong(
                    song: songFromTrack(e.track!),
                    partCount: e.track!.partCount,
                    queue: allPageSongs,
                  )
                else if (e.ref != null)
                  ListTile(
                    leading: e.cover.isNotEmpty
                        ? CoverArt(cover: e.cover, size: 48, radius: 10)
                        : Container(
                            width: 48,
                            height: 48,
                            decoration: BoxDecoration(
                              color: context.zero.surfaceMuted,
                              borderRadius: BorderRadius.circular(10),
                            ),
                            child: Icon(
                              browseKindIcon(e.ref?.kind),
                              size: 22,
                              color: context.zero.muted,
                            ),
                          ),
                    title: Text(
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                    ),
                    subtitle: e.subtitle.isEmpty
                        ? null
                        : Text(
                            e.subtitle,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () => openFeature(
                      context,
                      e.title.trim().isNotEmpty
                          ? e.title
                          : browseKindLabel(e.ref?.kind),
                      BrowseBody(ref: e.ref!),
                    ),
                  ),
              if (_entries.isEmpty && !_loading)
                const Padding(
                  padding: EdgeInsets.all(24),
                  child: Center(child: Text('暂无公开内容')),
                )
              else
                _ListLoadFooter(
                  loading: _loading,
                  hasMore: _hasMore,
                  error: _error,
                  onRetry: () => _loadNext(),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

class BrowseRootsBody extends ConsumerWidget {
  const BrowseRootsBody({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) =>
      AsyncFeature<ProfileList>(
        load: () => ref.read(coreApiProvider).browseRoots(),
        builder: (context, data, reload) => RefreshIndicator(
          onRefresh: () async => reload(),
          child: ListView(
            physics: const AlwaysScrollableScrollPhysics(),
            padding: EdgeInsets.only(
              bottom: 16 + FloatingBottomInset.of(context),
            ),
            children: [
              for (final e in data.entries)
                ListTile(
                  leading: e.cover.isNotEmpty
                      ? CoverArt(cover: e.cover, size: 40, radius: 10)
                      : Container(
                          width: 40,
                          height: 40,
                          decoration: BoxDecoration(
                            color: context.zero.surfaceMuted,
                            borderRadius: BorderRadius.circular(10),
                          ),
                          child: Center(
                            child: e.ref != null &&
                                    e.ref!.kind == BrowseKind.valueRadios &&
                                    BrandMark.supports(e.ref!.source.value)
                                ? Icon(
                                    AppIcons.podcast,
                                    size: 20,
                                    color: context.zero.accent,
                                  )
                                : Icon(
                                    browseKindIcon(e.ref?.kind),
                                    size: 20,
                                    color: context.zero.text,
                                  ),
                          ),
                        ),
                  title: Text(
                    e.title.trim().isNotEmpty
                        ? e.title
                        : browseKindLabel(e.ref?.kind),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  subtitle: e.subtitle.isEmpty
                      ? null
                      : Text(
                          e.subtitle,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                        ),
                  trailing: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      if (e.ref != null &&
                          BrandMark.supports(e.ref!.source.value)) ...[
                        BrandMark(
                          source: e.ref!.source.value,
                          size: 16,
                          excludeFromSemantics: true,
                        ),
                        const SizedBox(width: 6),
                      ],
                      const Icon(AppIcons.chevronRight, size: 18),
                    ],
                  ),
                  onTap: e.ref == null
                      ? null
                      : () => openFeature(
                          context,
                          e.title.trim().isNotEmpty
                              ? e.title
                              : browseKindLabel(e.ref?.kind),
                          BrowseBody(ref: e.ref!),
                        ),
                ),
            ],
          ),
        ),
      );
}

class PageControls extends StatelessWidget {
  const PageControls({
    required this.page,
    required this.hasNext,
    required this.onPage,
    super.key,
  });

  final int page;
  final bool hasNext;
  final ValueChanged<int> onPage;

  @override
  Widget build(BuildContext context) => SafeArea(
    top: false,
    child: Row(
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        TextButton(
          onPressed: page > 1 ? () => onPage(page - 1) : null,
          child: const Text('上一页'),
        ),
        Text('第 $page 页'),
        TextButton(
          onPressed: hasNext ? () => onPage(page + 1) : null,
          child: const Text('下一页'),
        ),
      ],
    ),
  );
}

class FeatureSong extends StatelessWidget {
  const FeatureSong({
    required this.song,
    this.partCount = 0,
    this.queue,
    super.key,
  });

  final Song song;
  final int partCount;
  final List<Song>? queue;

  @override
  Widget build(BuildContext context) =>
      SelectableSong(song: song, partCount: partCount, queue: queue);
}
