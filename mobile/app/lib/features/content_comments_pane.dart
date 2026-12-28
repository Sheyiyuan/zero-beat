part of 'content_pages.dart';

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
