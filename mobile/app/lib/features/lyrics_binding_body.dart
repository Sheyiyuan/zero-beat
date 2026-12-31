part of 'lyrics_page.dart';

class LyricBindingBody extends ConsumerStatefulWidget {
  const LyricBindingBody({required this.song, super.key});

  final Song song;

  @override
  ConsumerState<LyricBindingBody> createState() => _LyricBindingBodyState();
}

class _LyricBindingBodyState extends ConsumerState<LyricBindingBody> {
  late final TextEditingController input = TextEditingController(
    text: songDisplayTitle(widget.song),
  );
  late String query = songDisplayTitle(widget.song);
  String filter = '';

  @override
  void initState() {
    super.initState();
    ref.listenManual(lyricProvidersProvider, (_, next) {
      if (filter.isEmpty || next.isLoading || next.hasError) return;
      final available = next.requireValue.any(
        (provider) => provider.id == filter && provider.supportsSearch,
      );
      if (!available) setState(() => filter = '');
    });
  }

  @override
  void dispose() {
    input.dispose();
    super.dispose();
  }

  Future<void> _bind(LyricCandidate candidate) async {
    await perform(context, () async {
      final api = ref.read(coreApiProvider);
      final preview = await api.previewLyrics(widget.song, candidate);
      if (!mounted) return;
      if (await confirmAction(
        context,
        '使用「${preview.label}」',
        '${preview.count} 行\n${preview.lines.take(5).map((l) => l.text).join('\n')}',
      )) {
        await api.bindLyrics(widget.song, candidate);
        if (mounted) Navigator.pop(context);
      }
    });
  }

  Future<void> _importLrc() async {
    await perform(context, () async {
      final file = await openFile(
        acceptedTypeGroups: [
          const XTypeGroup(label: 'LRC 歌词', extensions: ['lrc']),
        ],
      );
      if (file == null) return;
      var bindingPath = file.path;
      if (Platform.isAndroid) {
        final dir = Directory(
          '${(await getApplicationSupportDirectory()).path}/lyrics-imports',
        );
        await dir.create(recursive: true);
        bindingPath = '${dir.path}/${DateTime.now().microsecondsSinceEpoch}.lrc';
        await file.saveTo(bindingPath);
      }
      await _bind(
        LyricCandidate(
          kind: BindingKind.valueLocalFile,
          source: SourceID.valueLocal,
          externalId: '',
          page: 1,
          cid: BigInt.zero,
          lrclibId: BigInt.zero,
          path: bindingPath,
          songId: '',
          title: file.name,
          artist: '',
          durationMs: 0,
          hasSynced: false,
          known: false,
          mark: '本地',
        ),
      );
    });
  }

  Future<void> _useLocalSongLyrics() async {
    await perform(context, () async {
      final songs = (await ref.read(coreApiProvider).localSearch(''))
          .where((song) => song.source.value == 'local')
          .toList();
      if (!mounted) return;
      final selected = await showModalBottomSheet<Song>(
        context: context,
        useRootNavigator: false,
        showDragHandle: true,
        builder: (sheetContext) => SafeArea(
          top: false,
          child: songs.isEmpty
              ? const Padding(
                  padding: EdgeInsets.all(24),
                  child: Text('曲库中还没有本机音频文件。'),
                )
              : ListView(
                  shrinkWrap: true,
                  children: [
                    for (final song in songs)
                      ListTile(
                        title: Text(songDisplayTitle(song)),
                        subtitle: song.artist.isEmpty
                            ? null
                            : Text(song.artist),
                        onTap: () => Navigator.pop(sheetContext, song),
                      ),
                  ],
                ),
        ),
      );
      if (selected != null) {
        await _bind(
          LyricCandidate(
            kind: BindingKind.valueLocalSong,
            source: SourceID.valueLocal,
            externalId: '',
            page: 1,
            cid: BigInt.zero,
            lrclibId: BigInt.zero,
            path: '',
            songId: selected.id,
            title: selected.title,
            artist: selected.artist,
            durationMs: selected.durationMs,
            hasSynced: false,
            known: false,
            mark: '本机曲目',
          ),
        );
      }
    });
  }

  Future<void> _bindByLinkOrId() async {
    await perform(context, () async {
      final value = await askText(
        context,
        '指定歌词来源',
        hint: '歌曲链接或 LRCLIB:数字 ID',
      );
      if (value == null || value.isEmpty) return;
      LyricCandidate candidate;
      if (value.toLowerCase().startsWith('lrclib:')) {
        final id = BigInt.tryParse(value.split(':').last);
        if (id == null || id <= BigInt.zero) {
          throw const FormatException('LRCLIB ID 无效');
        }
        candidate = LyricCandidate(
          kind: BindingKind.valueLrclib,
          source: SourceID(''),
          externalId: '',
          page: 1,
          cid: BigInt.zero,
          lrclibId: id,
          path: '',
          songId: '',
          title: value,
          artist: '',
          durationMs: 0,
          hasSynced: false,
          known: false,
          mark: 'LRCLIB',
        );
      } else {
        final link = await ref.read(coreApiProvider).openLink(value);
        final song = link.song;
        if (song == null || link.kind != 'track') {
          throw const FormatException('请输入歌曲或分 P 链接');
        }
        candidate = LyricCandidate(
          kind: BindingKind.valueSource,
          source: song.source,
          externalId: song.remoteId,
          page: song.page,
          cid: song.cid,
          lrclibId: BigInt.zero,
          path: '',
          songId: '',
          title: song.title,
          artist: song.artist,
          durationMs: song.durationMs,
          hasSynced: false,
          known: false,
          mark: '平台',
        );
      }
      await _bind(candidate);
    });
  }

  Future<void> _disableLyrics() async {
    await perform(context, () async {
      await ref
          .read(coreApiProvider)
          .bindLyrics(widget.song, _noneLyricCandidate());
      if (mounted) Navigator.pop(context);
    });
  }

  Future<void> _restoreAuto() async {
    await perform(context, () async {
      await ref.read(coreApiProvider).unbindLyrics(widget.song.id);
      if (mounted) Navigator.pop(context);
    });
  }

  Future<void> _showMoreSources() async {
    final action = await showModalBottomSheet<String>(
      context: context,
      useRootNavigator: false,
      showDragHandle: true,
      builder: (sheetContext) => SafeArea(
        top: false,
        child: ListView(
          shrinkWrap: true,
          children: [
            ListTile(
              leading: const Icon(AppIcons.folderOpen),
              title: const Text('导入歌词文件（LRC）'),
              subtitle: const Text('从设备选取本地 .lrc 歌词文件'),
              onTap: () => Navigator.pop(sheetContext, 'lrc'),
            ),
            ListTile(
              leading: const Icon(AppIcons.local),
              title: const Text('使用本机歌曲的歌词'),
              subtitle: const Text('复用曲库中本机音频关联的歌词'),
              onTap: () => Navigator.pop(sheetContext, 'local_song'),
            ),
            ListTile(
              leading: const Icon(AppIcons.link),
              title: const Text('输入歌曲链接或歌词 ID'),
              subtitle: const Text('粘贴歌曲链接或 LRCLIB:数字 ID'),
              onTap: () => Navigator.pop(sheetContext, 'link'),
            ),
            const Divider(height: 1),
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.lyricsDisable,
                child: ListTile(
                  leading: const Icon(AppIcons.lyricsOff),
                  title: const Text('关闭此曲歌词（设为无歌词）'),
                  subtitle: const Text('不再自动匹配或显示歌词，可随时恢复'),
                  onTap: () => Navigator.pop(sheetContext, 'none'),
                ),
              ),
            ),
            ListTile(
              leading: const Icon(AppIcons.restart),
              title: const Text('恢复自动查找歌词'),
              subtitle: const Text('取消手动绑定，按默认策略自动匹配'),
              onTap: () => Navigator.pop(sheetContext, 'auto'),
            ),
          ],
        ),
      ),
    );
    if (action == null || !mounted) return;
    switch (action) {
      case 'lrc':
        await _importLrc();
      case 'local_song':
        await _useLocalSongLyrics();
      case 'link':
        await _bindByLinkOrId();
      case 'none':
        await _disableLyrics();
      case 'auto':
        await _restoreAuto();
    }
  }

  @override
  Widget build(BuildContext context) => Column(
    children: [
      Padding(
        padding: const EdgeInsets.fromLTRB(16, 12, 12, 8),
        child: Row(
          children: [
            Expanded(
              child: Semantics(
                identifier: SemanticsIds.lyricsSearch,
                container: true,
                child: TextField(
                  controller: input,
                  textInputAction: TextInputAction.search,
                  onChanged: (_) => setState(() {}),
                  onSubmitted: (v) => setState(() => query = v.trim()),
                  decoration: InputDecoration(
                    hintText: '搜索歌词',
                    prefixIcon: const Icon(AppIcons.search, size: 20),
                    suffixIcon: input.text.isEmpty
                        ? null
                        : IconButton(
                            tooltip: '清空',
                            onPressed: () {
                              input.clear();
                              setState(() {});
                            },
                            icon: const Icon(AppIcons.close, size: 18),
                          ),
                  ),
                ),
              ),
            ),
            const SizedBox(width: 4),
            IconButton(
              tooltip: '更多来源',
              onPressed: _showMoreSources,
              icon: const Icon(AppIcons.more),
            ),
          ],
        ),
      ),
      SizedBox(
        height: 44,
        child: ListView(
          scrollDirection: Axis.horizontal,
          padding: const EdgeInsets.symmetric(horizontal: 16),
          children: [
            for (final entry in {
              '': '全部',
              for (final provider
                  in ref.watch(lyricProvidersProvider).valueOrNull ??
                      const <LyricProviderInfo>[])
                if (provider.supportsSearch && provider.id.isNotEmpty)
                  provider.id: provider.name.isEmpty
                      ? provider.id
                      : provider.name,
            }.entries)
              Padding(
                padding: const EdgeInsets.only(right: 8),
                child: ChoiceChip(
                  label: Text(entry.value),
                  selected: filter == entry.key,
                  onSelected: (_) => setState(() => filter = entry.key),
                ),
              ),
          ],
        ),
      ),
      const SizedBox(height: 4),
      Expanded(
        child: AsyncFeature<List<LyricCandidate>>(
          target: '$query:$filter',
          load: () => ref
              .read(coreApiProvider)
              .lyricCandidates(widget.song, query, filter: filter),
          builder: (context, data, reload) => data.isEmpty
              ? const Center(child: Text('未找到候选歌词，可尝试调整关键词或点击右上角更多来源'))
              : ListView.separated(
                  itemCount: data.length,
                  separatorBuilder: (_, _) =>
                      const Divider(height: 1, indent: 16, endIndent: 16),
                  itemBuilder: (context, index) {
                    final c = data[index];
                    final meta = <String>[
                      if (c.artist.trim().isNotEmpty) c.artist.trim(),
                      if (c.durationMs > 0) formatClock(c.durationMs),
                      if (c.mark.trim().isNotEmpty) c.mark.trim(),
                    ].join(' · ');
                    return ListTile(
                      title: Row(
                        children: [
                          if (c.hasSynced) ...[
                            Container(
                              padding: const EdgeInsets.symmetric(
                                horizontal: 6,
                                vertical: 1,
                              ),
                              decoration: BoxDecoration(
                                color: context.zero.accentSoft,
                                borderRadius: BorderRadius.circular(5),
                              ),
                              child: Text(
                                '同步',
                                style: TextStyle(
                                  fontSize: 11,
                                  fontWeight: FontWeight.w600,
                                  color: context.zero.accent,
                                ),
                              ),
                            ),
                            const SizedBox(width: 6),
                          ],
                          Expanded(
                            child: Text(
                              c.title,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                        ],
                      ),
                      subtitle: meta.isEmpty
                          ? null
                          : Text(
                              meta,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                      trailing: const Icon(AppIcons.chevronRight, size: 18),
                      onTap: () => _bind(c),
                    );
                  },
                ),
        ),
      ),
    ],
  );
}
