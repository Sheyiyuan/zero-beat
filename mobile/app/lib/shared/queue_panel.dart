import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/semantics.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/navigation.dart';
import '../features/session.dart';
import '../features/song_actions.dart';
import 'playback.dart';
import 'player_bar.dart';
import 'song_tile.dart';

class QueuePanel extends ConsumerStatefulWidget {
  const QueuePanel({
    this.embedded = false,
    this.scrollController,
    super.key,
  });

  final bool embedded;
  final ScrollController? scrollController;

  @override
  ConsumerState<QueuePanel> createState() => _QueuePanelState();
}

class _QueuePanelState extends ConsumerState<QueuePanel> {
  /// Rough row height; used only for the initial scroll offset, the post-frame
  /// pass then snaps the exact current row into view.
  static const double _estimatedItemExtent = 68;

  ScrollController? _ownedScroll;
  final GlobalKey _currentTileKey = GlobalKey();
  bool _scheduledReveal = false;

  ScrollController get _scroll => widget.scrollController ?? _ownedScroll!;

  @override
  void initState() {
    super.initState();
    if (widget.scrollController == null) {
      final snapshot = ref.read(playerProvider).snapshot;
      _ownedScroll = ScrollController(
        initialScrollOffset: _offsetFor(snapshot.index, snapshot.queue.length),
      );
    }
  }

  @override
  void didUpdateWidget(covariant QueuePanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.scrollController == null && widget.scrollController != null) {
      _ownedScroll?.dispose();
      _ownedScroll = null;
    } else if (oldWidget.scrollController != null &&
        widget.scrollController == null) {
      final snapshot = ref.read(playerProvider).snapshot;
      _ownedScroll = ScrollController(
        initialScrollOffset: _offsetFor(snapshot.index, snapshot.queue.length),
      );
    }
  }

  @override
  void dispose() {
    _ownedScroll?.dispose();
    super.dispose();
  }

  double _offsetFor(int index, int length) {
    if (index <= 0 || length <= 0) return 0;
    return (index * _estimatedItemExtent - 96).clamp(0.0, double.infinity);
  }

  /// Opens the queue with the playing row already in view instead of at the
  /// top of the list. Runs once, after the first frame has laid the rows out.
  void _scheduleReveal(int index, int length) {
    if (_scheduledReveal) return;
    _scheduledReveal = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final current = _currentTileKey.currentContext;
      if (current != null) {
        Scrollable.ensureVisible(
          current,
          alignment: 0.35,
          duration: const Duration(milliseconds: 180),
          curve: Curves.easeOut,
        );
        return;
      }
      if (_scroll.hasClients) {
        final target = _offsetFor(index, length);
        _scroll.jumpTo(target.clamp(0.0, _scroll.position.maxScrollExtent));
      }
    });
  }

  Future<void> _clearQueue(int count) async {
    if (count > 1) {
      final confirmed = await confirmAction(
        context,
        '清空待播队列',
        '确定清空当前队列中的 $count 首歌曲吗？',
      );
      if (!confirmed || !mounted) return;
    }
    if (!mounted) return;
    await perform(context, () => ref.read(coreApiProvider).clearQueue());
  }

  Future<bool> _removeItem(int itemIndex, Song song) async {
    final api = ref.read(coreApiProvider);
    final messenger = ScaffoldMessenger.maybeOf(context);
    try {
      await api.removeQueueAt(itemIndex);
    } catch (error) {
      if (mounted) {
        final message = error is FormatException
            ? error.message
            : errorText(error);
        messenger
          ?..hideCurrentSnackBar()
          ..showSnackBar(SnackBar(content: Text(message)));
      }
      return false;
    }
    messenger
      ?..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: const Text('已从队列移除'),
          action: SnackBarAction(
            label: '撤销',
            onPressed: () {
              unawaited(_undoRemove(api, song, itemIndex, messenger));
            },
          ),
        ),
      );
    return true;
  }

  Future<void> _undoRemove(
    CoreApi api,
    Song song,
    int removedIndex,
    ScaffoldMessengerState messenger,
  ) async {
    try {
      final inserted = await api.insertNext(song);
      final target = mounted
          ? removedIndex.clamp(
              0,
              ref.read(playerProvider).snapshot.queue.length,
            )
          : (removedIndex < 0 ? 0 : removedIndex);
      final delta = target - inserted;
      if (delta != 0) {
        await api.moveQueue(inserted, delta);
      }
    } catch (error) {
      final message = error is FormatException
          ? error.message
          : errorText(error);
      messenger
        ..hideCurrentSnackBar()
        ..showSnackBar(SnackBar(content: Text(message)));
    }
  }

  @override
  Widget build(BuildContext context) {
    final view = ref.watch(playerProvider);
    final queue = view.snapshot.queue;
    final index = view.snapshot.index;
    if (queue.isNotEmpty) _scheduleReveal(index, queue.length);
    return Semantics(
      identifier: SemanticsIds.queueSheet,
      container: true,
      explicitChildNodes: true,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SizedBox(
            height: 48,
            child: Padding(
              padding: EdgeInsets.fromLTRB(widget.embedded ? 20 : 16, 0, 8, 0),
              child: Row(
                children: [
                  Expanded(
                    child: Semantics(
                      header: true,
                      child: Text(
                        '待播队列 (${queue.length})',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 16,
                          fontWeight: FontWeight.w700,
                          color: context.zero.text,
                        ),
                      ),
                    ),
                  ),
                  PlaybackModeButton(
                    mode: view.snapshot.mode.value,
                    compact: true,
                  ),
                  MergeSemantics(
                    child: Semantics(
                      identifier: SemanticsIds.queueClear,
                      child: TextButton(
                        onPressed: queue.isEmpty
                            ? null
                            : () => _clearQueue(queue.length),
                        child: const Text('清空'),
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
          Expanded(
            child: queue.isEmpty
                ? Center(
                    child: Text(
                      '队列是空的',
                      style: TextStyle(color: context.zero.muted),
                    ),
                  )
                : ReorderableListView.builder(
                    key: const Key('queue-list'),
                    scrollController: _scroll,
                    buildDefaultDragHandles: false,
                    autoScrollerVelocityScalar: 36,
                    proxyDecorator: (child, itemIndex, animation) =>
                        _QueueDragProxy(animation: animation, child: child),
                    onReorder: (from, to) => perform(
                      context,
                      () => ref
                          .read(coreApiProvider)
                          .moveQueue(from, (to > from ? to - 1 : to) - from),
                    ),
                    itemCount: queue.length,
                    itemBuilder: (context, itemIndex) {
                      final song = queue[itemIndex];
                      final isCurrent = itemIndex == index;
                      void play() =>
                          ref.read(transportProvider).playIndex(itemIndex);
                      final tile = SongTile(
                        semanticIdentifier: SemanticsIds.queueItem(song.id),
                        customSemanticsActions: {
                          const CustomSemanticsAction(label: '从队列移除'): () {
                            unawaited(_removeItem(itemIndex, song));
                          },
                        },
                        trailing: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            ReorderableDragStartListener(
                              key: Key('queue-drag-handle-$itemIndex'),
                              index: itemIndex,
                              child: Semantics(
                                label: '拖动排序',
                                child: SizedBox(
                                  width: 44,
                                  height: 48,
                                  child: Icon(
                                    AppIcons.drag,
                                    size: 20,
                                    color: context.zero.muted,
                                  ),
                                ),
                              ),
                            ),
                            SongActions(
                              song: song,
                              extra: const [
                                SongAction(
                                  id: 'remove',
                                  label: '从队列移除',
                                  icon: AppIcons.removeFromList,
                                ),
                              ],
                              onExtra: (_) => _removeItem(itemIndex, song),
                            ),
                          ],
                        ),
                        song: song,
                        current: isCurrent,
                        onTap: play,
                      );
                      return Dismissible(
                        key: ValueKey('$itemIndex:${song.id}'),
                        direction: DismissDirection.endToStart,
                        confirmDismiss: (_) => _removeItem(itemIndex, song),
                        background: Container(
                          alignment: Alignment.centerRight,
                          padding: const EdgeInsets.only(right: 20),
                          color: context.zero.danger.withValues(alpha: 0.14),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                AppIcons.delete,
                                size: 20,
                                color: context.zero.danger,
                              ),
                              const SizedBox(width: 6),
                              Text(
                                '移除',
                                style: TextStyle(
                                  color: context.zero.danger,
                                  fontWeight: FontWeight.w600,
                                ),
                              ),
                            ],
                          ),
                        ),
                        child: isCurrent
                            ? KeyedSubtree(key: _currentTileKey, child: tile)
                            : tile,
                      );
                    },
                  ),
          ),
        ],
      ),
    );
  }
}

class _QueueDragProxy extends StatelessWidget {
  const _QueueDragProxy({required this.animation, required this.child});

  final Animation<double> animation;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: animation,
      child: child,
      builder: (context, child) {
        final t = Curves.easeOut.transform(animation.value.clamp(0.0, 1.0));
        return Transform.scale(
          scale: 1 + 0.02 * t,
          child: Material(
            elevation: 10 * t,
            color: context.zero.surface,
            shadowColor: context.zero.text.withValues(alpha: 0.35),
            borderRadius: BorderRadius.circular(12),
            child: child,
          ),
        );
      },
    );
  }
}

Future<void> showQueueSheet(BuildContext context) {
  return showModalBottomSheet<void>(
    context: context,
    useRootNavigator: true,
    isScrollControlled: true,
    showDragHandle: true,
    backgroundColor: context.zero.surface,
    builder: (context) {
      return DraggableScrollableSheet(
        expand: false,
        initialChildSize: 0.62,
        minChildSize: 0.45,
        maxChildSize: 0.92,
        builder: (context, scrollController) => SafeArea(
          top: false,
          child: QueuePanel(scrollController: scrollController),
        ),
      );
    },
  );
}
