part of 'library_actions.dart';

class MixinEditor extends ConsumerStatefulWidget {
  const MixinEditor({this.playlist, super.key});
  final Playlist? playlist;
  @override
  ConsumerState<MixinEditor> createState() => _MixinEditorState();
}

class _MixinEditorState extends ConsumerState<MixinEditor> {
  final selected = <String>{};
  bool initialized = false;
  bool busy = false;
  @override
  Widget build(BuildContext context) => AsyncFeature<List<Playlist>>(
    load: () async {
      final api = ref.read(coreApiProvider);
      final all = (await api.playlists()).playlists;
      if (!initialized && widget.playlist != null) {
        selected.addAll(
          (await api.mixinRefs(widget.playlist!.id)).map((p) => p.id),
        );
      }
      initialized = true;
      return all.where((p) => p.kind.value != 'mixin').toList();
    },
    builder: (context, data, reload) => Column(
      children: [
        const Padding(
          padding: EdgeInsets.all(16),
          child: Text('选择要合并的歌单，歌曲会随所选歌单更新。包含文件夹或仅本机歌单时，混合歌单也只保留在本机。'),
        ),
        Expanded(
          child: ListView(
            children: [
              for (final p in data)
                CheckboxListTile(
                  title: Text(p.title),
                  subtitle: p.syncExcluded ? const Text('仅本机') : null,
                  value: selected.contains(p.id),
                  onChanged: busy
                      ? null
                      : (on) => setState(() {
                          if (on == true) {
                            selected.add(p.id);
                          } else {
                            selected.remove(p.id);
                          }
                        }),
                ),
            ],
          ),
        ),
        Padding(
          padding: const EdgeInsets.all(16),
          child: FilledButton(
            onPressed: busy || selected.isEmpty
                ? null
                : () => perform(context, () async {
                    setState(() => busy = true);
                    try {
                      final api = ref.read(coreApiProvider);
                      if (widget.playlist != null) {
                        await api.editPlaylist(
                          'refs.set',
                          widget.playlist!.id,
                          refs: selected.toList(),
                        );
                      } else {
                        final title = await askText(context, '混合歌单名称');
                        if (title == null || title.isEmpty) return;
                        await api.createPlaylist(
                          title,
                          kind: 'mixin',
                          refs: selected.toList(),
                        );
                      }
                      if (context.mounted) Navigator.pop(context);
                    } finally {
                      if (mounted) setState(() => busy = false);
                    }
                  }, success: '已保存'),
            child: const Text('保存'),
          ),
        ),
      ],
    ),
  );
}

class ImportBody extends ConsumerStatefulWidget {
  const ImportBody({super.key});
  @override
  ConsumerState<ImportBody> createState() => _ImportBodyState();
}

class _ImportBodyState extends ConsumerState<ImportBody> {
  String? selected;
  final importing = <String>{};
  @override
  Widget build(BuildContext context) {
    final state = ref.watch(sourcesProvider);
    final sources = (state.valueOrNull ?? const <SourceInfo>[])
        .where((s) => s.has('remote_playlists'))
        .toList();
    if (sources.isEmpty) {
      if (state.isLoading) {
        return const Center(child: CircularProgressIndicator());
      }
      if (state.hasError) {
        return Center(
          child: TextButton(
            onPressed: () => ref.invalidate(sourcesProvider),
            child: const Text('加载平台失败，重试'),
          ),
        );
      }
      return const Center(child: Text('暂无支持导入歌单的平台'));
    }
    final source = sources.any((s) => s.id.value == selected)
        ? selected!
        : sources.first.id.value;
    return Column(
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
          child: SingleChildScrollView(
            scrollDirection: Axis.horizontal,
            child: PlaylistSourceChoices(
              sources: sources,
              selected: source,
              keyPrefix: 'import-playlist-source',
              onSelected: (id) => setState(() => selected = id),
            ),
          ),
        ),
        Expanded(
          child: AsyncFeature<List<RemotePlaylist>>(
            target: source,
            load: () => ref.read(coreApiProvider).remotePlaylists(source),
            builder: (context, data, reload) => data.isEmpty
                ? Center(
                    child: Padding(
                      padding: const EdgeInsets.all(24),
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            '暂无可导入的歌单。请确认已登录该平台，且账号中有歌单或收藏夹。',
                            textAlign: TextAlign.center,
                            style: TextStyle(color: context.zero.muted),
                          ),
                          const SizedBox(height: 16),
                          FilledButton.tonal(
                            onPressed: () async {
                              await openFeature(
                                context,
                                '账号',
                                const AccountsBody(),
                              );
                              if (mounted) reload();
                            },
                            child: const Text('前往登录'),
                          ),
                        ],
                      ),
                    ),
                  )
                : ListView(
                    children: [
                      for (final p in data)
                        ListTile(
                          title: Text(p.title),
                          subtitle: _RemotePlaylistSubtitle(playlist: p),
                          trailing: TextButton(
                            onPressed: importing.contains(p.id)
                                ? null
                                : () => perform(context, () async {
                                    setState(() => importing.add(p.id));
                                    try {
                                      await ref
                                          .read(coreApiProvider)
                                          .importPlaylist(p);
                                      ref
                                          .read(libraryProvider.notifier)
                                          .reload();
                                    } finally {
                                      if (mounted) {
                                        setState(() => importing.remove(p.id));
                                      }
                                    }
                                  }, success: '已导入'),
                            child: Text(
                              importing.contains(p.id) ? '导入中' : '导入',
                            ),
                          ),
                        ),
                    ],
                  ),
          ),
        ),
      ],
    );
  }
}

class _RemotePlaylistSubtitle extends StatelessWidget {
  const _RemotePlaylistSubtitle({required this.playlist});

  final RemotePlaylist playlist;

  @override
  Widget build(BuildContext context) {
    final countText = playlist.count > 0 || !playlist.readOnly
        ? '${playlist.count} 首'
        : '';
    if (!playlist.readOnly) {
      return Text(countText);
    }
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (countText.isNotEmpty) ...[
          Text(countText),
          const SizedBox(width: 6),
        ],
        DecoratedBox(
          key: ValueKey('remote-readonly-${playlist.id}'),
          decoration: BoxDecoration(
            color: context.zero.surfaceMuted,
            borderRadius: BorderRadius.circular(5),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
            child: Text(
              '只读',
              style: TextStyle(
                fontSize: 10.5,
                fontWeight: FontWeight.w600,
                color: context.zero.muted,
                height: 1.3,
              ),
            ),
          ),
        ),
      ],
    );
  }
}

class LocalSearchBody extends StatelessWidget {
  const LocalSearchBody({
    this.playlistId = '',
    this.initialTags = const <String>[],
    this.initialQuery = '',
    super.key,
  });

  final String playlistId;
  final List<String> initialTags;
  final String initialQuery;

  @override
  Widget build(BuildContext context) => TagFilterBody(
    playlistId: playlistId,
    initialTags: initialTags,
    initialQuery: initialQuery,
  );
}
