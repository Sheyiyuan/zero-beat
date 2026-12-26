import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../app/chrome.dart';
import '../core/developer_log.dart';
import '../shared/player_bar.dart';
import '../shared/playback.dart';
import '../shared/queue_panel.dart';
import '../mobile/full_player_page.dart';
import 'session.dart';

class FeatureNavigation extends InheritedWidget {
  const FeatureNavigation({
    required this.navigatorKey,
    required super.child,
    super.key,
  });
  final GlobalKey<NavigatorState> navigatorKey;

  @override
  bool updateShouldNotify(FeatureNavigation oldWidget) =>
      navigatorKey != oldWidget.navigatorKey;
}

class _StandaloneFloatingPlayerBody extends ConsumerWidget {
  const _StandaloneFloatingPlayerBody({
    required this.child,
    required this.onQueue,
    required this.onOpen,
  });

  final Widget child;
  final VoidCallback onQueue;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final hasTrack = ref.watch(
      playerProvider.select(
        (view) =>
            view.snapshot.current != null || view.snapshot.queue.isNotEmpty,
      ),
    );
    final bottomPadding = MediaQuery.paddingOf(context).bottom;
    return Stack(
      children: [
        Positioned.fill(
          child: FloatingBottomInset(
            bottom: hasTrack ? PlayerBar.floatingHeight + bottomPadding : 0,
            child: SafeArea(bottom: !hasTrack, child: child),
          ),
        ),
        Positioned(
          left: 0,
          right: 0,
          bottom: 0,
          child: SafeArea(
            top: false,
            child: PlayerBar(onQueue: onQueue, onOpen: onOpen),
          ),
        ),
      ],
    );
  }
}

Future<T?> openFeature<T>(
  BuildContext context,
  String title,
  Widget body, {
  List<Widget>? actions,
  bool showMiniPlayer = true,
}) {
  final host = context.dependOnInheritedWidgetOfExactType<FeatureNavigation>();
  final navigator = host?.navigatorKey.currentState ?? Navigator.of(context);
  final hostContext = host?.navigatorKey.currentContext;
  if (hostContext != null) {
    final scaffold = Scaffold.maybeOf(hostContext);
    if (scaffold?.isDrawerOpen == true) scaffold!.closeDrawer();
    if (scaffold?.isEndDrawerOpen == true) scaffold!.closeEndDrawer();
  }
  final floatStandaloneMiniPlayer = host == null && showMiniPlayer;
  return navigator.push<T>(
    MaterialPageRoute(
      builder: (context) => Scaffold(
        appBar: AppBar(title: Text(title), actions: actions),
        body: floatStandaloneMiniPlayer
            ? _StandaloneFloatingPlayerBody(
                onQueue: () => showQueueSheet(context),
                onOpen: () => _returnToPlayer(context),
                child: body,
              )
            : SafeArea(bottom: host == null, child: body),
      ),
    ),
  );
}

void _returnToPlayer(BuildContext context) {
  final nav = Navigator.of(context);
  var reachedPlayer = false;
  nav.popUntil((route) {
    if (route.settings.name == fullPlayerRouteName) {
      reachedPlayer = true;
      return true;
    }
    return route.isFirst;
  });
  if (!reachedPlayer) {
    showFullPlayerSheet(nav.context);
  }
}

Future<void> perform(
  BuildContext context,
  Future<void> Function() operation, {
  String? success,
  String source = '操作',
}) async {
  try {
    await operation();
    if (context.mounted && success != null) {
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(success)));
    }
  } catch (error) {
    final message = error is FormatException ? error.message : errorText(error);
    DeveloperLog.instance.warning(source, message);
    if (context.mounted) {
      ScaffoldMessenger.of(
        context,
      ).showSnackBar(SnackBar(content: Text(message)));
    }
  }
}

Future<String?> askText(
  BuildContext context,
  String title, {
  String initial = '',
  String hint = '',
  bool secret = false,
}) async {
  final controller = TextEditingController(text: initial);
  final result = await showDialog<String>(
    context: context,
    builder: (context) => AlertDialog(
      title: Text(title),
      content: TextField(
        controller: controller,
        autofocus: true,
        obscureText: secret,
        decoration: InputDecoration(hintText: hint),
        onSubmitted: (v) => Navigator.pop(context, v),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(context, controller.text.trim()),
          child: const Text('确定'),
        ),
      ],
    ),
  );
  // The dialog route may still animate after the future resolves.
  await Future<void>.delayed(const Duration(milliseconds: 250));
  controller.dispose();
  return result;
}

Future<bool> confirmAction(
  BuildContext context,
  String title,
  String details,
) async =>
    await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text(title),
        content: Text(details),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('取消'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('确定'),
          ),
        ],
      ),
    ) ??
    false;

class AsyncFeature<T> extends StatefulWidget {
  const AsyncFeature({
    required this.load,
    required this.builder,
    this.target = '',
    this.retain = false,
    super.key,
  });
  final Future<T> Function() load;
  final Widget Function(BuildContext, T, VoidCallback) builder;
  final Object target;
  final bool retain;
  @override
  State<AsyncFeature<T>> createState() => _AsyncFeatureState<T>();
}

class _AsyncFeatureState<T> extends State<AsyncFeature<T>> {
  T? _data;
  Object? _error;
  bool _busy = true;
  int _generation = 0;
  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void didUpdateWidget(covariant AsyncFeature<T> old) {
    super.didUpdateWidget(old);
    if (old.target != widget.target) {
      if (!widget.retain) _data = null;
      _load();
    }
  }

  Future<void> _load() async {
    final generation = ++_generation;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final data = await widget.load();
      if (mounted && generation == _generation) setState(() => _data = data);
    } catch (e) {
      if (mounted && generation == _generation) {
        final target = widget.target.toString();
        DeveloperLog.instance.warning(
          '页面',
          '加载失败${target.isEmpty ? '' : ' ($target)'}：${errorText(e)}',
        );
        setState(() => _error = e);
      }
    } finally {
      if (mounted && generation == _generation) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) => Column(
    children: [
      if (_busy) const LinearProgressIndicator(),
      if (_error != null)
        Padding(
          padding: const EdgeInsets.all(16),
          child: Row(
            children: [
              Expanded(child: Text('加载失败：${errorText(_error!)}')),
              TextButton(
                onPressed: _busy ? null : _load,
                child: const Text('重试'),
              ),
            ],
          ),
        ),
      if (_data != null)
        Expanded(child: widget.builder(context, _data as T, _load))
      else if (!_busy && _error == null)
        const Expanded(child: Center(child: Text('暂无内容'))),
    ],
  );
}
