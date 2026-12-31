part of 'content_pages.dart';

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
              child: _CommentAvatar(
                source: comment.authorRef?.source,
                avatar: comment.avatar,
              ),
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
  const _CommentAvatar({required this.avatar, required this.source});
  final SourceID? source;

  final String avatar;

  @override
  Widget build(BuildContext context) {
    if (avatar.trim().isNotEmpty) {
      return CoverArt(source: source, cover: avatar, size: 32, radius: 16);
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
