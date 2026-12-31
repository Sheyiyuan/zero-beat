import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart' hide Clip;
import 'package:zero_beat_rpc/zero_beat_rpc.dart';

import '../app/icons.dart';
import '../app/providers.dart';
import '../app/theme.dart';
import '../shared/playback.dart';
import '../shared/sources.dart';
import '../shared/zero_toast.dart';
import 'library_actions.dart';
import 'navigation.dart';
import 'session.dart';

/// Whether [playlist] is a remote platform playlist whose title, contents, or
/// lifecycle can be mutated on the remote platform.
bool isWritableRemotePlaylist(Playlist playlist, SourceInfo? source) =>
    source != null &&
    source.id == playlist.source &&
    source.supportsPlaylistManage &&
    playlist.kind == PlaylistKind.valueRemote &&
    playlist.remoteId.trim().isNotEmpty &&
    !isReadOnlyRemotePlaylist(playlist, source);

/// Whether [song] can be explicitly removed from the remote platform playlist
/// backing [playlist].
bool canRemoveSongFromCloudPlaylist(
  Playlist playlist,
  Song song,
  SourceInfo? source,
  TrackPolicy? policy,
) =>
    isWritableRemotePlaylist(playlist, source) &&
    song.source == playlist.source &&
    policy?.canWrite == true;

enum RemotePlaylistDeleteMode { localOnly, cloudDelete, cloudUnsubscribe }

class _CreatePlaylistSpec {
  const _CreatePlaylistSpec({
    required this.title,
    required this.cloud,
    required this.localOnly,
    required this.source,
    required this.private,
  });

  final String title;
  final bool cloud;
  final bool localOnly;
  final String source;
  final bool private;
}

/// Opens the create-playlist dialog supporting both local playlists (default)
/// and any registered cloud playlist manager.
Future<void> showCreatePlaylistFlow(BuildContext context, WidgetRef ref) async {
  final all = await ref
      .read(sourcesProvider.future)
      .catchError((Object _) => const <SourceInfo>[]);
  if (!context.mounted) return;
  final sources = all.where((s) => s.supportsPlaylistManage).toList();
  final spec = await showDialog<_CreatePlaylistSpec>(
    context: context,
    builder: (_) => _CreatePlaylistDialog(sources: sources),
  );
  if (spec == null || spec.title.isEmpty || !context.mounted) return;
  await perform(
    context,
    () async {
      final api = ref.read(coreApiProvider);
      if (spec.cloud) {
        await api.createPlaylist(
          spec.title,
          kind: 'cloud',
          source: spec.source,
          private: spec.private,
        );
      } else {
        await api.createPlaylist(spec.title, localOnly: spec.localOnly);
      }
    },
    success: spec.cloud ? '已创建云端歌单' : null,
    source: spec.cloud ? '新建云端歌单' : '新建歌单',
  );
  if (context.mounted) ref.read(libraryProvider.notifier).reload();
}

/// Renames a writable remote playlist on its upstream platform (`syncCloud: true`).
Future<void> renameCloudPlaylistFlow(
  BuildContext context,
  WidgetRef ref,
  Playlist playlist,
) async {
  final nextTitle = await showDialog<String>(
    context: context,
    builder: (_) => _CloudRenamePlaylistDialog(playlist: playlist),
  );
  if (nextTitle == null ||
      nextTitle.isEmpty ||
      nextTitle == playlist.title ||
      !context.mounted) {
    return;
  }
  await ref
      .read(coreApiProvider)
      .renamePlaylist(playlist.id, nextTitle, syncCloud: true);
  if (!context.mounted) return;
  ref.read(libraryProvider.notifier).reload();
  showZeroToast(context, '已同步重命名云端歌单');
}

/// Confirms deleting a remote playlist with safe mirror-only removal as default
/// and explicit opt-in choices for cloud deletion or unsubscription.
Future<RemotePlaylistDeleteMode?> confirmDeleteRemotePlaylist(
  BuildContext context,
  Playlist playlist,
) {
  return showDialog<RemotePlaylistDeleteMode>(
    context: context,
    builder: (_) => _RemotePlaylistDeleteDialog(playlist: playlist),
  );
}

Future<void> deletePlaylistWithMode(
  CoreApi api,
  Playlist playlist,
  RemotePlaylistDeleteMode mode,
) {
  return switch (mode) {
    RemotePlaylistDeleteMode.localOnly => api.deletePlaylist(playlist.id),
    RemotePlaylistDeleteMode.cloudDelete => api.deletePlaylist(
      playlist.id,
      syncCloud: true,
      unsubscribe: false,
    ),
    RemotePlaylistDeleteMode.cloudUnsubscribe => api.deletePlaylist(
      playlist.id,
      syncCloud: true,
      unsubscribe: true,
    ),
  };
}

/// Confirms and removes [song] from a writable remote playlist on the platform
/// (`syncCloud: true`), then refreshes the open playlist.
Future<void> removeSongFromCloudPlaylistFlow(
  BuildContext context,
  WidgetRef ref, {
  required String playlistId,
  required Song song,
}) async {
  final api = ref.read(coreApiProvider);
  if (api is! CoreFeatureTransport) {
    throw UnsupportedError('当前核心未提供云端歌单移除功能');
  }
  final confirmed =
      await showDialog<bool>(
        context: context,
        builder: (dialogContext) => AlertDialog(
          title: Text('从云端歌单移除「${songDisplayTitle(song)}」'),
          content: Text(
            '将同步从${sourceLabel(context, song.source)}的原歌单中移除此曲目。本地音频文件不受影响。',
          ),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(dialogContext, false),
              child: const Text('取消'),
            ),
            FilledButton(
              key: const Key('cloud-remove-song-confirm'),
              style: FilledButton.styleFrom(
                backgroundColor: dialogContext.zero.danger,
                foregroundColor: Theme.of(dialogContext).colorScheme.onError,
              ),
              onPressed: () => Navigator.pop(dialogContext, true),
              child: const Text('同步移除'),
            ),
          ],
        ),
      ) ??
      false;
  if (!confirmed || !context.mounted) return;
  await api.removeSongFromPlaylist(playlistId, song: song, syncCloud: true);
  if (!context.mounted) return;
  await ref.read(libraryProvider.notifier).refresh();
  if (!context.mounted) return;
  showZeroToast(context, '已从云端歌单移除');
}

class _CreatePlaylistDialog extends StatefulWidget {
  const _CreatePlaylistDialog({required this.sources});
  final List<SourceInfo> sources;

  @override
  State<_CreatePlaylistDialog> createState() => _CreatePlaylistDialogState();
}

class _CreatePlaylistDialogState extends State<_CreatePlaylistDialog> {
  final _controller = TextEditingController();
  bool _cloud = false;
  bool _localOnly = false;
  late String _source = widget.sources.firstOrNull?.id.value ?? '';
  bool _private = false;

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _submit() {
    final title = _controller.text.trim();
    if (title.isEmpty) return;
    Navigator.pop(
      context,
      _CreatePlaylistSpec(
        title: title,
        cloud: _cloud,
        localOnly: _localOnly,
        source: _source,
        private: _private,
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      title: const Text('新建歌单'),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (widget.sources.isNotEmpty)
              SegmentedButton<bool>(
                showSelectedIcon: false,
                segments: const [
                  ButtonSegment<bool>(
                    value: false,
                    label: Text(
                      '本地歌单',
                      key: ValueKey('create-playlist-mode-local'),
                    ),
                  ),
                  ButtonSegment<bool>(
                    value: true,
                    label: Text(
                      '云端歌单',
                      key: ValueKey('create-playlist-mode-cloud'),
                    ),
                  ),
                ],
                selected: {_cloud},
                onSelectionChanged: (selection) {
                  if (selection.isNotEmpty) {
                    setState(() => _cloud = selection.first);
                  }
                },
              ),
            const SizedBox(height: 12),
            TextField(
              key: const Key('create-playlist-title'),
              controller: _controller,
              autofocus: true,
              decoration: const InputDecoration(hintText: '输入歌单名称'),
              onSubmitted: (_) => _submit(),
            ),
            const SizedBox(height: 10),
            if (!_cloud)
              CheckboxListTile(
                key: const Key('create-playlist-local-only'),
                contentPadding: EdgeInsets.zero,
                controlAffinity: ListTileControlAffinity.leading,
                value: _localOnly,
                onChanged: (value) =>
                    setState(() => _localOnly = value ?? false),
                title: const Text('仅保存在本机'),
                subtitle: const Text('不参与曲库同步，仅当前设备可见'),
              )
            else ...[
              Text(
                '目标平台',
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: FontWeight.w600,
                  color: context.zero.muted,
                ),
              ),
              const SizedBox(height: 6),
              PlaylistSourceChoices(
                sources: widget.sources,
                selected: _source,
                onSelected: (id) => setState(() => _source = id),
                keyPrefix: 'create-playlist-source',
              ),
              const SizedBox(height: 8),
              SwitchListTile(
                key: const Key('create-playlist-private'),
                contentPadding: EdgeInsets.zero,
                value: _private,
                onChanged: (value) => setState(() => _private = value),
                title: const Text('私密歌单'),
                subtitle: const Text('仅自己可见，创建后同步导入零拍'),
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          key: const Key('create-playlist-submit'),
          onPressed: _submit,
          child: const Text('创建'),
        ),
      ],
    );
  }
}

class _CloudRenamePlaylistDialog extends StatefulWidget {
  const _CloudRenamePlaylistDialog({required this.playlist});

  final Playlist playlist;

  @override
  State<_CloudRenamePlaylistDialog> createState() =>
      _CloudRenamePlaylistDialogState();
}

class _CloudRenamePlaylistDialogState
    extends State<_CloudRenamePlaylistDialog> {
  late final TextEditingController _controller = TextEditingController(
    text: widget.playlist.title,
  );

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _submit() {
    final title = _controller.text.trim();
    if (title.isEmpty) return;
    Navigator.pop(context, title);
  }

  @override
  Widget build(BuildContext context) {
    final platform = sourceLabel(context, widget.playlist.source);
    return AlertDialog(
      title: const Text('重命名云端歌单'),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(
            '将同步修改$platform上的原歌单名称。',
            style: TextStyle(fontSize: 13, color: context.zero.muted),
          ),
          const SizedBox(height: 10),
          TextField(
            key: const Key('cloud-rename-field'),
            controller: _controller,
            autofocus: true,
            decoration: const InputDecoration(hintText: '输入新歌单名称'),
            onSubmitted: (_) => _submit(),
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          key: const Key('cloud-rename-submit'),
          onPressed: _submit,
          child: const Text('同步重命名'),
        ),
      ],
    );
  }
}

class _RemotePlaylistDeleteDialog extends StatefulWidget {
  const _RemotePlaylistDeleteDialog({required this.playlist});

  final Playlist playlist;

  @override
  State<_RemotePlaylistDeleteDialog> createState() =>
      _RemotePlaylistDeleteDialogState();
}

class _RemotePlaylistDeleteDialogState
    extends State<_RemotePlaylistDeleteDialog> {
  RemotePlaylistDeleteMode _mode = RemotePlaylistDeleteMode.localOnly;

  @override
  Widget build(BuildContext context) {
    final source = SourceScope.lookup(context, widget.playlist.source);
    final writable = isWritableRemotePlaylist(widget.playlist, source);
    final platform = sourceLabel(context, widget.playlist.source);
    final destructive = _mode != RemotePlaylistDeleteMode.localOnly;
    final confirmLabel = switch (_mode) {
      RemotePlaylistDeleteMode.localOnly => '确定',
      RemotePlaylistDeleteMode.cloudDelete => '删除云端歌单',
      RemotePlaylistDeleteMode.cloudUnsubscribe => '取消收藏并移除',
    };
    final warningText = switch (_mode) {
      RemotePlaylistDeleteMode.localOnly => null,
      RemotePlaylistDeleteMode.cloudDelete =>
        '此操作不可恢复，将永久删除$platform上的原歌单。',
      RemotePlaylistDeleteMode.cloudUnsubscribe =>
        '将取消$platform上的收藏或订阅，并从零拍移除此歌单。',
    };

    return AlertDialog(
      title: Text('移除「${widget.playlist.title}」'),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _DeleteOptionTile(
              tileKey: const Key('delete-mode-local'),
              selected: _mode == RemotePlaylistDeleteMode.localOnly,
              title: '仅从零拍移除',
              subtitle: '只移除零拍中的歌单，音频文件和平台上的原歌单保留。',
              danger: false,
              onTap: () => setState(
                () => _mode = RemotePlaylistDeleteMode.localOnly,
              ),
            ),
            const SizedBox(height: 8),
            if (writable) ...[
              _DeleteOptionTile(
                tileKey: const Key('delete-mode-cloud-delete'),
                selected: _mode == RemotePlaylistDeleteMode.cloudDelete,
                title: '同时删除云端歌单',
                subtitle: '删除你在$platform自建的原歌单，并从零拍移除。',
                danger: true,
                onTap: () => setState(
                  () => _mode = RemotePlaylistDeleteMode.cloudDelete,
                ),
              ),
              const SizedBox(height: 8),
              _DeleteOptionTile(
                tileKey: const Key('delete-mode-cloud-unsubscribe'),
                selected: _mode == RemotePlaylistDeleteMode.cloudUnsubscribe,
                title: '取消平台收藏并移除',
                subtitle: '取消$platform上的收藏或订阅，并从零拍移除。',
                danger: true,
                onTap: () => setState(
                  () => _mode = RemotePlaylistDeleteMode.cloudUnsubscribe,
                ),
              ),
            ] else if (source?.supportsPlaylistManage == true)
              _DeleteOptionTile(
                tileKey: const Key('delete-mode-cloud-unsubscribe'),
                selected: _mode == RemotePlaylistDeleteMode.cloudUnsubscribe,
                title: '同时取消平台收藏',
                subtitle: '取消$platform上的收藏或订阅，并从零拍移除。',
                danger: true,
                onTap: () => setState(
                  () => _mode = RemotePlaylistDeleteMode.cloudUnsubscribe,
                ),
              ),
            if (warningText != null) ...[
              const SizedBox(height: 12),
              Container(
                key: const Key('delete-cloud-warning'),
                padding: const EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: 10,
                ),
                decoration: BoxDecoration(
                  color: context.zero.surface,
                  borderRadius: BorderRadius.circular(10),
                  border: Border.all(
                    color: context.zero.danger.withValues(alpha: 0.45),
                  ),
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Padding(
                      padding: const EdgeInsets.only(top: 1),
                      child: Icon(
                        AppIcons.alert,
                        size: 16,
                        color: context.zero.danger,
                      ),
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        warningText,
                        style: TextStyle(
                          fontSize: 12.5,
                          color: context.zero.danger,
                          height: 1.35,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('取消'),
        ),
        FilledButton(
          key: const Key('delete-playlist-confirm'),
          style: destructive
              ? FilledButton.styleFrom(
                  backgroundColor: context.zero.danger,
                  foregroundColor: Theme.of(context).colorScheme.onError,
                )
              : null,
          onPressed: () => Navigator.pop(context, _mode),
          child: Text(confirmLabel),
        ),
      ],
    );
  }
}

class _DeleteOptionTile extends StatelessWidget {
  const _DeleteOptionTile({
    required this.tileKey,
    required this.selected,
    required this.title,
    required this.subtitle,
    required this.danger,
    required this.onTap,
  });

  final Key tileKey;
  final bool selected;
  final String title;
  final String subtitle;
  final bool danger;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final activeColor = danger ? context.zero.danger : context.zero.accent;
    final borderColor = selected
        ? activeColor.withValues(alpha: 0.7)
        : context.zero.line;

    return Material(
      color: context.zero.surface,
      borderRadius: BorderRadius.circular(12),
      clipBehavior: Clip.antiAlias,
      child: InkWell(
        key: tileKey,
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: borderColor, width: 1),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(top: 2),
                child: Container(
                  width: 18,
                  height: 18,
                  decoration: BoxDecoration(
                    shape: BoxShape.circle,
                    border: Border.all(
                      color: selected ? activeColor : context.zero.muted,
                      width: selected ? 5 : 1.5,
                    ),
                  ),
                ),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      style: TextStyle(
                        fontSize: 14,
                        fontWeight: FontWeight.w600,
                        color: danger && selected
                            ? context.zero.danger
                            : context.zero.text,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      subtitle,
                      style: TextStyle(
                        fontSize: 12,
                        color: context.zero.muted,
                        height: 1.35,
                      ),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class PlaylistSourceChoices extends StatelessWidget {
  const PlaylistSourceChoices({
    required this.sources,
    required this.selected,
    required this.onSelected,
    required this.keyPrefix,
    super.key,
  });
  final List<SourceInfo> sources;
  final String selected;
  final ValueChanged<String> onSelected;
  final String keyPrefix;

  @override
  Widget build(BuildContext context) => Wrap(
    spacing: 8,
    children: [
      for (final source in sources)
        ChoiceChip(
          key: ValueKey('$keyPrefix-${source.id.value}'),
          label: Text(source.displayName),
          selected: selected == source.id.value,
          onSelected: (_) => onSelected(source.id.value),
        ),
    ],
  );
}
