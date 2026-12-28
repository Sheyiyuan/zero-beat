import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/providers.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../core/developer_log.dart';
import '../features/content_pages.dart';
import '../features/navigation.dart';
import '../shared/brand_mark.dart';
import '../shared/cover_art.dart';
import '../shared/playback.dart';
import '../shared/search_box.dart';

class DiscoverPage extends ConsumerStatefulWidget {
  const DiscoverPage({super.key});

  @override
  ConsumerState<DiscoverPage> createState() => _DiscoverPageState();
}

class _DiscoverPageState extends ConsumerState<DiscoverPage> {
  CoreApi? _loadedApi;
  List<BrowseEntry> _roots = const <BrowseEntry>[];
  bool _loadingRoots = false;
  Object? _rootsError;
  int _generation = 0;

  @override
  void initState() {
    super.initState();
    Future<void>.microtask(_ensureLoaded);
  }

  void _ensureLoaded() {
    if (!mounted) return;
    final api = ref.read(coreApiProvider);
    if (identical(_loadedApi, api)) return;
    _loadedApi = api;
    _loadRoots(api);
  }

  Future<void> _loadRoots(CoreApi api) async {
    if (api is! CoreFeatureTransport) {
      if (!mounted) return;
      setState(() {
        _roots = const <BrowseEntry>[];
        _loadingRoots = false;
        _rootsError = null;
      });
      return;
    }
    final gen = ++_generation;
    setState(() {
      _loadingRoots = true;
      _rootsError = null;
    });
    try {
      final list = await api.browseRoots();
      if (!mounted || gen != _generation) return;
      setState(() {
        _roots = list.entries;
        _loadingRoots = false;
        _rootsError = null;
      });
    } catch (error) {
      if (!mounted || gen != _generation) return;
      DeveloperLog.instance.warning('发现', '加载发现入口失败：${errorText(error)}');
      setState(() {
        _rootsError = error;
        _loadingRoots = false;
      });
    }
  }

  Future<void> _refresh() async {
    final api = ref.read(coreApiProvider);
    _loadedApi = api;
    await _loadRoots(api);
  }

  String _rootKey(BrowseEntry entry, int fallbackIndex) {
    final target = entry.ref;
    if (target == null) return 'item.$fallbackIndex';
    final base = '${target.source.value}.${target.kind.value}';
    return target.id.isEmpty ? base : '$base.${target.id}';
  }

  Widget _buildFallbackSection(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const GroupLabel('继续浏览'),
        InsetGroup(
          children: [
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.discoverRadio,
                child: ListTile(
                  title: const Text(
                    '发现与电台',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                  subtitle: const Text('电台、榜单与平台推荐内容'),
                  leading: const Icon(AppIcons.podcast),
                  trailing: const Icon(AppIcons.chevronRight, size: 18),
                  onTap: () =>
                      openFeature(context, '发现与电台', const BrowseRootsBody()),
                ),
              ),
            ),
          ],
        ),
      ],
    );
  }

  Widget _buildDiscoverSections(BuildContext context, CoreApi api) {
    if (api is! CoreFeatureTransport) {
      return _buildFallbackSection(context);
    }

    if (_loadingRoots && _roots.isEmpty) {
      return const Padding(
        padding: EdgeInsets.symmetric(vertical: 28),
        child: Center(
          child: SizedBox(
            width: 20,
            height: 20,
            child: CircularProgressIndicator(strokeWidth: 2),
          ),
        ),
      );
    }

    if (_roots.isEmpty) {
      if (_rootsError != null) {
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.only(bottom: 12),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      '发现内容加载失败：${errorText(_rootsError!)}',
                      style: TextStyle(color: context.zero.muted, fontSize: 13),
                    ),
                  ),
                  TextButton(
                    onPressed: _refresh,
                    child: const Text('重试'),
                  ),
                ],
              ),
            ),
            _buildFallbackSection(context),
          ],
        );
      }
      return _buildFallbackSection(context);
    }

    final grouped = <String, List<BrowseEntry>>{};
    for (final entry in _roots) {
      final source = entry.ref?.source.value ?? '';
      grouped.putIfAbsent(source, () => <BrowseEntry>[]).add(entry);
    }

    final orderedSources = <String>[
      if (grouped.containsKey('netease')) 'netease',
      if (grouped.containsKey('bilibili')) 'bilibili',
      for (final key in grouped.keys)
        if (key != 'netease' && key != 'bilibili') key,
    ];

    BrowseEntry? radioTarget;
    for (final entry in _roots) {
      final target = entry.ref;
      if (target != null &&
          target.source == SourceID.valueNetease &&
          target.kind == BrowseKind.valueRadios) {
        radioTarget = entry;
        break;
      }
    }
    radioTarget ??= _roots.first;

    var itemIndex = 0;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < orderedSources.length; i++) ...[
          if (i > 0) const SizedBox(height: 16),
          _PlatformSectionHeader(source: orderedSources[i]),
          InsetGroup(
            children: [
              for (final entry in grouped[orderedSources[i]]!)
                _DiscoverRootTile(
                  entry: entry,
                  rootKey: _rootKey(entry, itemIndex++),
                  attachDiscoverRadioId: identical(entry, radioTarget),
                ),
            ],
          ),
        ],
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final api = ref.watch(coreApiProvider);
    if (!identical(_loadedApi, api)) {
      _loadedApi = api;
      Future<void>.microtask(() => _loadRoots(api));
    }
    final showingSearch = ref.watch(searchResultsActiveProvider);

    final topInset = MediaQuery.paddingOf(context).top;
    final bottomInset = FloatingBottomInset.of(context);
    return NotificationListener<ScrollNotification>(
      onNotification: (notification) {
        if (notification.metrics.extentAfter < 280) {
          loadMoreSearchResultsIfNeeded(ref);
        }
        return false;
      },
      child: RefreshIndicator(
        edgeOffset: topInset,
        onRefresh: _refresh,
        child: ListView(
          physics: const AlwaysScrollableScrollPhysics(),
          padding: EdgeInsets.fromLTRB(20, topInset + 12, 20, 24 + bottomInset),
          children: [
            const PageHeader(title: '发现', subtitle: '搜索哔哩哔哩、网易云与本机歌曲，探索推荐与播客。'),
            const SearchBox(semanticIdentifier: SemanticsIds.discoverSearch),
            const SizedBox(height: 12),
            const SearchBody(),
            if (!showingSearch) ...[
              const SizedBox(height: 12),
              _buildDiscoverSections(context, api),
            ],
          ],
        ),
      ),
    );
  }
}

class _PlatformSectionHeader extends StatelessWidget {
  const _PlatformSectionHeader({required this.source});

  final String source;

  @override
  Widget build(BuildContext context) {
    final title = switch (source) {
      'netease' => '网易云音乐',
      'bilibili' => '哔哩哔哩',
      _ => '更多发现',
    };
    return Semantics(
      header: true,
      container: true,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
        child: Row(
          children: [
            if (BrandMark.supports(source)) ...[
              BrandMark(source: source, size: 15, excludeFromSemantics: true),
              const SizedBox(width: 8),
            ],
            Text(
              title,
              style: TextStyle(
                color: context.zero.muted,
                fontSize: 13,
                fontWeight: FontWeight.w600,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _DiscoverRootTile extends StatelessWidget {
  const _DiscoverRootTile({
    required this.entry,
    required this.rootKey,
    required this.attachDiscoverRadioId,
  });

  final BrowseEntry entry;
  final String rootKey;
  final bool attachDiscoverRadioId;

  @override
  Widget build(BuildContext context) {
    final target = entry.ref;
    final leading = entry.cover.isNotEmpty
        ? CoverArt(cover: entry.cover, size: 36, radius: 8)
        : Icon(browseKindIcon(target?.kind), size: 22);

    final title = entry.title.trim().isNotEmpty
        ? entry.title
        : browseKindLabel(target?.kind);
    Widget tile = ListTile(
      leading: leading,
      title: Text(
        title,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
      ),
      subtitle: entry.subtitle.isEmpty
          ? null
          : Text(
              entry.subtitle,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
      trailing: const Icon(AppIcons.chevronRight, size: 18),
      onTap: target == null
          ? null
          : () => openFeature(context, title, BrowseBody(ref: target)),
    );

    if (attachDiscoverRadioId) {
      return Semantics(
        identifier: SemanticsIds.discoverRoot(rootKey),
        container: true,
        explicitChildNodes: true,
        child: MergeSemantics(
          child: Semantics(
            identifier: SemanticsIds.discoverRadio,
            child: tile,
          ),
        ),
      );
    }

    return MergeSemantics(
      child: Semantics(
        identifier: SemanticsIds.discoverRoot(rootKey),
        child: tile,
      ),
    );
  }
}
