part of 'song_actions.dart';

const _appChannel = MethodChannel('zero_beat/app');

/// Test seam for verifying external URL launches without a host Activity.
@visibleForTesting
Future<void> Function(String url)? externalUrlOpenerOverride;

/// Test seam for verifying local file/directory opens without a host Activity.
@visibleForTesting
Future<void> Function(String path)? localLocationOpenerOverride;

/// Whether [song] is a NetEase Cloud Music podcast/radio program episode.
bool isNetEaseProgram(Song song) =>
    song.source == SourceID.valueNetease &&
    song.remoteId.startsWith('program:');

/// Builds the Bilibili video watch URL for [song], carrying multi-part page and
/// optional playback timestamp when opening the currently playing track.
String? bilibiliVideoUrl(Song song, {int positionSeconds = 0}) {
  if (song.source != SourceID.valueBilibili) return null;
  final bvid = song.remoteId.trim();
  if (bvid.isEmpty) return null;
  final query = <String, String>{};
  if (song.page > 1) {
    query['p'] = '${song.page}';
  }
  if (positionSeconds > 0) {
    query['t'] = '$positionSeconds';
  }
  return Uri.https(
    'www.bilibili.com',
    '/video/$bvid',
    query.isEmpty ? null : query,
  ).toString();
}

const _bilibiliAndroidPackages = <String>[
  'tv.danmaku.bili',
  'com.bilibili.app.in',
  'com.bilibili.app.blue',
  'tv.danmaku.bilibilihd',
];

const _neteaseAndroidPackages = <String>[
  'com.netease.cloudmusic',
  'com.netease.cloudmusic.lite',
];

/// Builds the Bilibili app deep-link URI for [song], used as a secondary
/// client-direct target when an installed Bilibili app is detected.
String? bilibiliAppUrl(Song song, {int positionSeconds = 0}) {
  if (song.source != SourceID.valueBilibili) return null;
  final bvid = song.remoteId.trim();
  if (bvid.isEmpty) return null;
  final query = <String, String>{};
  if (song.page > 1) {
    query['page'] = '${song.page}';
  }
  if (positionSeconds > 0) {
    query['start_progress'] = '${positionSeconds * 1000}';
  }
  return Uri(
    scheme: 'bilibili',
    host: 'video',
    path: '/$bvid',
    queryParameters: query.isEmpty ? null : query,
  ).toString();
}

/// Builds the NetEase Cloud Music Web URL for [song], supporting both regular
/// songs and `program:<id>` podcast episodes.
String? neteaseSourceUrl(Song song) {
  if (song.source != SourceID.valueNetease) return null;
  if (isNetEaseProgram(song)) {
    final programId = song.remoteId.substring('program:'.length).trim();
    if (programId.isEmpty) return null;
    return 'https://music.163.com/#/program?id=${Uri.encodeQueryComponent(programId)}';
  }
  final id = song.remoteId.trim();
  if (id.isEmpty) return null;
  return 'https://music.163.com/#/song?id=${Uri.encodeQueryComponent(id)}';
}

/// Builds the NetEase Cloud Music app deep-link URI for [song].
String? neteaseAppUrl(Song song) {
  if (song.source != SourceID.valueNetease) return null;
  if (isNetEaseProgram(song)) {
    final programId = song.remoteId.substring('program:'.length).trim();
    if (programId.isEmpty) return null;
    return Uri(
      scheme: 'orpheus',
      host: 'program',
      path: '/$programId',
    ).toString();
  }
  final id = song.remoteId.trim();
  if (id.isEmpty) return null;
  return Uri(scheme: 'orpheus', host: 'song', path: '/$id').toString();
}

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
bool canOpenInSource(Song song) =>
    bilibiliVideoUrl(song) != null ||
    neteaseSourceUrl(song) != null ||
    song.source == SourceID.valueLocal ||
    localSongPathHint(song) != null;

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
  final isActive =
      isCurrent &&
      (playerSnap.state == PlaybackStatus.valuePlaying ||
          playerSnap.state == PlaybackStatus.valueBuffering);

  if (song.source == SourceID.valueBilibili) {
    final posSeconds = isCurrent
        ? ref.read(playbackClockProvider).positionMs ~/ 1000
        : 0;
    final url = bilibiliVideoUrl(song, positionSeconds: posSeconds);
    if (url == null) return;
    if (isActive) {
      unawaited(ref.read(transportProvider).pause().catchError((Object _) {}));
    }
    await openExternalUrl(
      url,
      appUrl: bilibiliAppUrl(song, positionSeconds: posSeconds),
      preferredPackages: _bilibiliAndroidPackages,
    );
    return;
  }

  if (song.source == SourceID.valueNetease) {
    final url = neteaseSourceUrl(song);
    if (url == null) return;
    if (isActive) {
      unawaited(ref.read(transportProvider).pause().catchError((Object _) {}));
    }
    await openExternalUrl(
      url,
      appUrl: neteaseAppUrl(song),
      preferredPackages: _neteaseAndroidPackages,
    );
    return;
  }

  if (song.source == SourceID.valueLocal || localSongPathHint(song) != null) {
    final path = await _resolveLocalSongPath(ref, song);
    if (path == null || path.isEmpty) {
      throw StateError('未找到该本地曲目的文件位置');
    }
    await openLocalLocation(path);
  }
}

SongAction _openSourceActionFor(Song song) => SongAction(
  id: 'open-source',
  label: '在来源打开',
  icon: song.source == SourceID.valueLocal
      ? AppIcons.folderOpen
      : AppIcons.externalLink,
);
