part of 'song_actions.dart';

const _appChannel = MethodChannel('zero_beat/app');

/// Test seam for verifying external URL launches without a host Activity.
@visibleForTesting
Future<void> Function(String url)? externalUrlOpenerOverride;

/// Test seam for verifying local file/directory opens without a host Activity.
@visibleForTesting
Future<void> Function(String path)? localLocationOpenerOverride;

final _windowsDrivePattern = RegExp(r'^[a-zA-Z]:[\\/]');

/// Returns a direct local path or content URI when [song.remoteId] itself
/// stores a filesystem location or Android SAF URI.
String? localSongPathHint(Song song) {
  final raw = song.remoteId.trim();
  if (raw.isEmpty) return null;
  if (raw.startsWith('content://') ||
      raw.startsWith('file://') ||
      raw.startsWith('/') ||
      raw.startsWith(r'\\') ||
      _windowsDrivePattern.hasMatch(raw)) {
    return raw;
  }
  return null;
}

/// Whether [song] supports the unified "在来源打开" action.
bool canOpenInSource(Song song, TrackPolicy? policy) =>
    song.source == SourceID.valueLocal || policy?.canOpenLink == true;

Future<void> openExternalUrl(
  String url, {
  String? appUrl,
  List<String> preferredPackages = const [],
}) async {
  final override = externalUrlOpenerOverride;
  if (override != null) {
    await override(url);
    return;
  }
  try {
    await _appChannel.invokeMethod<void>('openExternalUrl', {
      'url': url,
      if (appUrl != null && appUrl.isNotEmpty) 'appUrl': appUrl,
      if (preferredPackages.isNotEmpty) 'preferredPackages': preferredPackages,
    });
  } on MissingPluginException {
    if (!_canRunDesktopCommand()) rethrow;
    await _openDesktopTarget(url, revealFile: false);
  }
}

Future<void> openLocalLocation(String path) async {
  final trimmed = path.trim();
  if (trimmed.isEmpty) {
    throw StateError('未找到该本地曲目的文件位置');
  }
  final override = localLocationOpenerOverride;
  if (override != null) {
    await override(trimmed);
    return;
  }
  try {
    await _appChannel.invokeMethod<void>('openLocalLocation', {
      'path': trimmed,
    });
  } on MissingPluginException {
    if (!_canRunDesktopCommand()) rethrow;
    await _openDesktopTarget(trimmed, revealFile: true);
  }
}

bool _canRunDesktopCommand() =>
    !kIsWeb &&
    !Platform.isAndroid &&
    !Platform.isIOS &&
    !Platform.environment.containsKey('FLUTTER_TEST');

Future<void> _openDesktopTarget(
  String rawTarget, {
  required bool revealFile,
}) async {
  var target = rawTarget;
  if (revealFile && target.startsWith('file://')) {
    target = Uri.parse(target).toFilePath();
  }
  if (Platform.isMacOS) {
    final isFile = revealFile && File(target).existsSync();
    await Process.run('open', isFile ? ['-R', target] : [target]);
    return;
  }
  if (Platform.isWindows) {
    final isFile = revealFile && File(target).existsSync();
    await Process.run('explorer', isFile ? ['/select,$target'] : [target]);
    return;
  }
  if (Platform.isLinux) {
    final isFile = revealFile && File(target).existsSync();
    final dest = isFile ? File(target).parent.path : target;
    await Process.run('xdg-open', [dest]);
    return;
  }
  throw UnsupportedError('当前平台暂不支持打开来源位置');
}

Future<String?> _resolveLocalSongPath(WidgetRef ref, Song song) async {
  final direct = localSongPathHint(song);
  if (direct != null) return direct;

  final api = ref.read(coreApiProvider);
  final library = ref.read(libraryProvider);
  var playlists = library.playlists;
  if (playlists.isEmpty) {
    try {
      playlists = (await api.playlists()).playlists;
    } catch (_) {}
  }

  final folders = [
    for (final p in playlists)
      if (p.kind == PlaylistKind.valueFolder && p.rootPath.trim().isNotEmpty) p,
  ];
  final selectedId = library.selectedPlaylistId;
  if (selectedId != null) {
    for (final folder in folders) {
      if (folder.id == selectedId &&
          (library.songs.any((s) => s.id == song.id) || folders.length == 1)) {
        return folder.rootPath.trim();
      }
    }
  }

  if (api is CoreFeatureTransport) {
    for (final folder in folders) {
      try {
        final matches = await api.localSearch(
          song.title,
          playlistId: folder.id,
        );
        if (matches.any((s) => s.id == song.id)) {
          return folder.rootPath.trim();
        }
      } catch (_) {}
    }
    try {
      final downloads = await api.downloads();
      for (final entry in downloads) {
        if (entry.download.songId == song.id &&
            entry.download.path.trim().isNotEmpty) {
          return entry.download.path.trim();
        }
      }
    } catch (_) {}
  }

  if (folders.length == 1) {
    return folders.first.rootPath.trim();
  }
  return null;
}

Future<void> _openInSource(WidgetRef ref, Song song) async {
  final playerSnap = ref.read(playerProvider).snapshot;
  final isCurrent = playerSnap.current?.id == song.id;
  if (song.source != SourceID.valueLocal) {
    final position = isCurrent
        ? ref.read(playbackClockProvider).positionMs ~/ 1000
        : 0;
    final context = ref.context;
    final link = await ref
        .read(coreApiProvider)
        .openTrackLink(songRef(song), position);
    if (!context.mounted) return;
    final uri = Uri.tryParse(link.webUrl);
    if (uri == null ||
        uri.host.isEmpty ||
        !(uri.isScheme('https') || uri.isScheme('http'))) {
      throw StateError('无法打开${link.label.isEmpty ? '来源' : link.label}链接');
    }
    final now = ref.read(playerProvider).snapshot;
    if (now.current?.id == song.id &&
        (now.state == PlaybackStatus.valuePlaying ||
            now.state == PlaybackStatus.valueBuffering)) {
      unawaited(ref.read(transportProvider).pause().catchError((Object _) {}));
    }
    await openExternalUrl(
      link.webUrl,
      appUrl: link.appUrl,
      preferredPackages: link.androidPackages,
    );
    return;
  }
  final path = await _resolveLocalSongPath(ref, song);
  if (path == null || path.isEmpty) {
    throw StateError('未找到该本地曲目的文件位置');
  }
  await openLocalLocation(path);
}

SongAction _openSourceActionFor(Song song) => SongAction(
  id: 'open-source',
  label: '在来源打开',
  icon: song.source == SourceID.valueLocal
      ? AppIcons.folderOpen
      : AppIcons.externalLink,
);
