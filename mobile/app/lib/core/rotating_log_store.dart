import 'dart:async';
import 'dart:convert';
import 'dart:io';

/// Bounded, rotating on-disk log store for developer diagnostics.
///
/// Writes to `<logsDir>/app.log` with rotation (`app.log.1`, `app.log.2`, ...)
/// so disk usage stays bounded (default: 512 KiB × 3 = 1.5 MiB). All mutations
/// are serialized onto an async chain so concurrent [append] calls never race
/// and never block the UI isolate.
class RotatingFileLogStore {
  RotatingFileLogStore(
    Directory logsDir, {
    this.maxBytes = defaultMaxBytes,
    this.maxBackups = defaultMaxBackups,
    this.maxAge = defaultMaxAge,
    DateTime Function()? clock,
  }) : assert(maxBytes > 0),
       assert(maxBackups >= 0),
       _logsDir = logsDir,
       _clock = clock ?? DateTime.now;

  static const int defaultMaxBytes = 512 * 1024;
  static const int defaultMaxBackups = 2;
  static const Duration defaultMaxAge = Duration(days: 7);
  static const int defaultMaxCoreBytes = 1536 * 1024;

  final Directory _logsDir;
  final int maxBytes;
  final int maxBackups;
  final Duration maxAge;
  final DateTime Function() _clock;

  Future<void> _chain = Future<void>.value();
  bool _initialized = false;

  Directory get logsDir => _logsDir;

  bool get initialized => _initialized;

  File _file(String name) =>
      File('${_logsDir.path}${Platform.pathSeparator}$name');

  File _backupFile(String base, int index) => _file('$base.$index');

  /// Ensures the logs directory exists and prunes rotated `app.log.*` backups
  /// older than [maxAge]. Safe to call more than once.
  Future<void> init() {
    return _enqueue(() async {
      await _logsDir.create(recursive: true);
      await _pruneExpiredBackups();
      _initialized = true;
    });
  }

  /// Queues a single line to be appended asynchronously.
  void append(String line) {
    _enqueue(() => _appendLocked(line));
  }

  /// Waits for all previously queued operations to finish.
  Future<void> flush() => _chain;

  /// Reads rotated and active app logs in chronological order (`app.log.2` →
  /// `app.log.1` → `app.log`), and appends Go core logs (`core.log.2` →
  /// `core.log.1` → `core.log`) under a separate section when present.
  Future<String> readPersistedExport({
    int maxCoreBytes = defaultMaxCoreBytes,
  }) async {
    await flush();
    final buffer = StringBuffer();

    final appParts = <String>[];
    for (var i = maxBackups; i >= 1; i--) {
      final content = await _readLossy(_backupFile('app.log', i));
      if (content.isNotEmpty) appParts.add(content);
    }
    final activeApp = await _readLossy(_file('app.log'));
    if (activeApp.isNotEmpty) appParts.add(activeApp);

    if (appParts.isNotEmpty) {
      buffer.writeln('# 零拍运行日志');
      for (final part in appParts) {
        buffer.write(part);
        if (!part.endsWith('\n')) buffer.writeln();
      }
    }

    final coreText = await _readCoreLogs(maxCoreBytes: maxCoreBytes);
    if (coreText.isNotEmpty) {
      if (buffer.isNotEmpty) buffer.writeln();
      buffer.writeln('# 核心运行日志 (core.log)');
      buffer.write(coreText);
      if (!coreText.endsWith('\n')) buffer.writeln();
    }

    return buffer.toString().trimRight();
  }

  /// Total persisted size in bytes across `app.log*` and `core.log*`.
  Future<int> totalBytes() async {
    await flush();
    try {
      if (!await _logsDir.exists()) return 0;
      var total = 0;
      await for (final entity in _logsDir.list(followLinks: false)) {
        if (entity is! File) continue;
        final name = _basename(entity.path);
        if (!_isManagedLogName(name)) continue;
        try {
          total += await entity.length();
        } catch (_) {}
      }
      return total;
    } catch (_) {
      return 0;
    }
  }

  /// Removes `app.log` and rotated `app.log.*` files safely. Does not touch
  /// `core.log*` which may still be held open by the Go core.
  Future<void> clearAppLogs() {
    return _enqueue(() async {
      if (!await _logsDir.exists()) return;
      await _deleteIfExists(_file('app.log'));
      await for (final entity in _logsDir.list(followLinks: false)) {
        if (entity is! File) continue;
        final name = _basename(entity.path);
        if (name == 'app.log' || name.startsWith('app.log.')) {
          await _deleteIfExists(entity);
        }
      }
    });
  }

  Future<void> _enqueue(Future<void> Function() task) {
    final next = _chain.then((_) async {
      try {
        await task();
      } catch (_) {}
    });
    _chain = next;
    return next;
  }

  Future<void> _appendLocked(String line) async {
    if (!_initialized) {
      await _logsDir.create(recursive: true);
      _initialized = true;
    }
    final bytes = utf8.encode('$line\n');
    final active = _file('app.log');
    var currentSize = 0;
    if (await active.exists()) {
      currentSize = await active.length();
    }
    if (currentSize > 0 && currentSize + bytes.length > maxBytes) {
      await _rotateLocked();
    }
    await active.writeAsBytes(bytes, mode: FileMode.append, flush: false);
  }

  Future<void> _rotateLocked() async {
    final active = _file('app.log');
    if (maxBackups == 0) {
      await _deleteIfExists(active);
      return;
    }
    await _deleteIfExists(_backupFile('app.log', maxBackups));
    for (var i = maxBackups - 1; i >= 1; i--) {
      final src = _backupFile('app.log', i);
      if (await src.exists()) {
        await src.rename(_backupFile('app.log', i + 1).path);
      }
    }
    if (await active.exists()) {
      await active.rename(_backupFile('app.log', 1).path);
    }
  }

  Future<void> _pruneExpiredBackups() async {
    if (!await _logsDir.exists()) return;
    final cutoff = _clock().subtract(maxAge);
    await for (final entity in _logsDir.list(followLinks: false)) {
      if (entity is! File) continue;
      final name = _basename(entity.path);
      if (!name.startsWith('app.log.')) continue;
      try {
        final modified = await entity.lastModified();
        if (modified.isBefore(cutoff)) {
          await _deleteIfExists(entity);
        }
      } catch (_) {}
    }
  }

  Future<String> _readCoreLogs({required int maxCoreBytes}) async {
    if (maxCoreBytes <= 0) return '';
    // Read newest-to-oldest so truncation keeps the most recent tail.
    final candidates = <File>[
      _file('core.log'),
      _backupFile('core.log', 1),
      _backupFile('core.log', 2),
    ];
    final chunksNewestFirst = <List<int>>[];
    var remaining = maxCoreBytes;
    for (final file in candidates) {
      if (remaining <= 0) break;
      final raw = await _readBytesSafe(file);
      if (raw.isEmpty) continue;
      if (raw.length <= remaining) {
        chunksNewestFirst.add(raw);
        remaining -= raw.length;
      } else {
        var slice = raw.sublist(raw.length - remaining);
        final firstNewline = slice.indexOf(10);
        if (firstNewline >= 0 && firstNewline + 1 < slice.length) {
          slice = slice.sublist(firstNewline + 1);
        }
        if (slice.isNotEmpty) chunksNewestFirst.add(slice);
        remaining = 0;
      }
    }
    if (chunksNewestFirst.isEmpty) return '';
    final buffer = StringBuffer();
    for (final chunk in chunksNewestFirst.reversed) {
      final text = utf8.decode(chunk, allowMalformed: true);
      if (text.isEmpty) continue;
      buffer.write(text);
      if (!text.endsWith('\n')) buffer.writeln();
    }
    return buffer.toString();
  }

  static Future<String> _readLossy(File file) async {
    final bytes = await _readBytesSafe(file);
    if (bytes.isEmpty) return '';
    return utf8.decode(bytes, allowMalformed: true);
  }

  static Future<List<int>> _readBytesSafe(File file) async {
    try {
      if (!await file.exists()) return const <int>[];
      return await file.readAsBytes();
    } catch (_) {
      return const <int>[];
    }
  }

  static Future<void> _deleteIfExists(File file) async {
    try {
      if (await file.exists()) await file.delete();
    } catch (_) {}
  }

  static String _basename(String path) {
    final slash = path.lastIndexOf('/');
    final backslash = path.lastIndexOf(r'\');
    final sep = slash > backslash ? slash : backslash;
    return sep < 0 ? path : path.substring(sep + 1);
  }

  static bool _isManagedLogName(String name) =>
      name == 'app.log' ||
      name.startsWith('app.log.') ||
      name == 'core.log' ||
      name.startsWith('core.log.');
}
