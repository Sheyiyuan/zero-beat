import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:path_provider/path_provider.dart';

import '../platform/storage.dart';

/// Clipboard seam; tests can record copied text without a platform channel.
abstract interface class DeveloperLogClipboard {
  Future<void> setText(String text);
}

class SystemDeveloperLogClipboard implements DeveloperLogClipboard {
  const SystemDeveloperLogClipboard();

  @override
  Future<void> setText(String text) =>
      Clipboard.setData(ClipboardData(text: text));
}

final developerLogClipboardProvider = Provider<DeveloperLogClipboard>(
  (ref) => const SystemDeveloperLogClipboard(),
);

class DeveloperLogExportResult {
  const DeveloperLogExportResult.exported(this.path) : cancelled = false;

  const DeveloperLogExportResult.cancelled() : path = '', cancelled = true;

  /// User-facing destination shown in the confirmation snackbar.
  final String path;
  final bool cancelled;
}

abstract interface class DeveloperLogExporter {
  Future<DeveloperLogExportResult> export({
    required String fileName,
    required String contents,
  });
}

typedef DeveloperLogWriteFile =
    Future<void> Function(String path, String contents);
typedef DeveloperLogAndroidExport = Future<bool> Function(String path);

/// Mobile log exporter: writes a temporary file and hands it to the storage
/// channel, which opens the system save UI.
class PlatformDeveloperLogFileExporter implements DeveloperLogExporter {
  PlatformDeveloperLogFileExporter({
    Future<Directory> Function()? temporaryDirectory,
    DeveloperLogWriteFile? writeFile,
    DeveloperLogAndroidExport? exportToDownloads,
  }) : _temporaryDirectory = temporaryDirectory ?? getTemporaryDirectory,
       _writeFile = writeFile ?? _defaultWriteFile,
       _exportToDownloads = exportToDownloads ?? _defaultAndroidExport;

  final Future<Directory> Function() _temporaryDirectory;
  final DeveloperLogWriteFile _writeFile;
  final DeveloperLogAndroidExport _exportToDownloads;

  @override
  Future<DeveloperLogExportResult> export({
    required String fileName,
    required String contents,
  }) async {
    final safeName = fileName.trim().isEmpty ? 'zero-beat-log.txt' : fileName;
    final directory = await _temporaryDirectory();
    final file = File('${directory.path}${Platform.pathSeparator}$safeName');
    if (!await file.parent.exists()) {
      await file.parent.create(recursive: true);
    }
    await _writeFile(file.path, contents);
    final exported = await _exportToDownloads(file.path);
    if (!exported) return const DeveloperLogExportResult.cancelled();
    return DeveloperLogExportResult.exported('下载/$safeName');
  }

  static Future<void> _defaultWriteFile(String path, String contents) async {
    await File(path).writeAsString(contents, flush: true);
  }

  static Future<bool> _defaultAndroidExport(String path) =>
      AndroidStorage.exportDownload(path, saveAs: true);
}

final developerLogExporterProvider = Provider<DeveloperLogExporter>(
  (ref) => PlatformDeveloperLogFileExporter(),
);

String developerLogFileName(DateTime time) {
  String two(int value) => value.toString().padLeft(2, '0');
  return 'zero-beat-log-${time.year}${two(time.month)}${two(time.day)}-'
      '${two(time.hour)}${two(time.minute)}${two(time.second)}.txt';
}
