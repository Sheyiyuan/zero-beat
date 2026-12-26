import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/core/developer_log.dart';
import 'package:zero_beat_gui/core/rotating_log_store.dart';

void main() {
  late Directory tempDir;

  setUp(() async {
    tempDir = await Directory.systemTemp.createTemp('zero-beat-rotlog-');
  });

  tearDown(() async {
    if (await tempDir.exists()) {
      await tempDir.delete(recursive: true);
    }
  });

  group('RotatingFileLogStore', () {
    test('rotates at maxBytes and caps backup count at maxBackups', () async {
      final store = RotatingFileLogStore(
        tempDir,
        maxBytes: 60,
        maxBackups: 2,
      );
      await store.init();

      // Each line is ~22 bytes + newline = 23 bytes, so 2 lines = 46 bytes,
      // 3rd line triggers rotation. Writing 10 lines produces multiple rotations.
      for (var i = 0; i < 10; i++) {
        store.append('line-${i.toString().padLeft(2, '0')} 0123456789abcd');
      }
      await store.flush();

      final appLog = File('${tempDir.path}/app.log');
      final backup1 = File('${tempDir.path}/app.log.1');
      final backup2 = File('${tempDir.path}/app.log.2');
      final backup3 = File('${tempDir.path}/app.log.3');

      expect(await appLog.exists(), isTrue);
      expect(await backup1.exists(), isTrue);
      expect(await backup2.exists(), isTrue);
      expect(await backup3.exists(), isFalse);

      expect(await appLog.length(), lessThanOrEqualTo(60));
      expect(await backup1.length(), lessThanOrEqualTo(60));
      expect(await backup2.length(), lessThanOrEqualTo(60));

      final total = await store.totalBytes();
      expect(total, lessThanOrEqualTo(60 * 3));
      expect(total, greaterThan(0));

      // Oldest rotated lines were dropped, newest lines remain in chronological order.
      final exported = await store.readPersistedExport();
      expect(exported, startsWith('# 零拍运行日志\n'));
      expect(exported, isNot(contains('line-00')));
      expect(exported, contains('line-08'));
      expect(exported, contains('line-09'));
      expect(exported.indexOf('line-08'), lessThan(exported.indexOf('line-09')));
    });

    test('prunes rotated backups older than maxAge on init()', () async {
      final now = DateTime(2026, 12, 26, 12, 0, 0);
      final stale = File('${tempDir.path}/app.log.2');
      final fresh = File('${tempDir.path}/app.log.1');
      final active = File('${tempDir.path}/app.log');
      await stale.writeAsString('stale backup\n');
      await fresh.writeAsString('fresh backup\n');
      await active.writeAsString('active log\n');

      await stale.setLastModified(now.subtract(const Duration(days: 8)));
      await fresh.setLastModified(now.subtract(const Duration(days: 3)));
      await active.setLastModified(now.subtract(const Duration(days: 10)));

      final store = RotatingFileLogStore(
        tempDir,
        maxAge: const Duration(days: 7),
        clock: () => now,
      );
      await store.init();

      expect(await stale.exists(), isFalse);
      expect(await fresh.exists(), isTrue);
      expect(await active.exists(), isTrue);
    });

    test('exports app.log.2 -> app.log.1 -> app.log chronologically and appends core.log', () async {
      await File('${tempDir.path}/app.log.2').writeAsString('app-oldest\n');
      await File('${tempDir.path}/app.log.1').writeAsString('app-middle\n');
      await File('${tempDir.path}/app.log').writeAsString('app-newest\n');

      await File('${tempDir.path}/core.log.2').writeAsString('core-oldest\n');
      await File('${tempDir.path}/core.log.1').writeAsString('core-middle\n');
      await File('${tempDir.path}/core.log').writeAsString('core-newest\n');

      final store = RotatingFileLogStore(tempDir);
      final exported = await store.readPersistedExport();

      expect(exported, contains('# 零拍运行日志'));
      expect(exported, contains('# 核心运行日志 (core.log)'));

      final iAppOld = exported.indexOf('app-oldest');
      final iAppMid = exported.indexOf('app-middle');
      final iAppNew = exported.indexOf('app-newest');
      final iCoreHeader = exported.indexOf('# 核心运行日志 (core.log)');
      final iCoreOld = exported.indexOf('core-oldest');
      final iCoreMid = exported.indexOf('core-middle');
      final iCoreNew = exported.indexOf('core-newest');

      expect(iAppOld, greaterThan(0));
      expect(iAppOld, lessThan(iAppMid));
      expect(iAppMid, lessThan(iAppNew));
      expect(iAppNew, lessThan(iCoreHeader));
      expect(iCoreHeader, lessThan(iCoreOld));
      expect(iCoreOld, lessThan(iCoreMid));
      expect(iCoreMid, lessThan(iCoreNew));

      final bytes = await store.totalBytes();
      expect(
        bytes,
        await File('${tempDir.path}/app.log.2').length() +
            await File('${tempDir.path}/app.log.1').length() +
            await File('${tempDir.path}/app.log').length() +
            await File('${tempDir.path}/core.log.2').length() +
            await File('${tempDir.path}/core.log.1').length() +
            await File('${tempDir.path}/core.log').length(),
      );
    });

    test('clearAppLogs removes app.log* without deleting core.log', () async {
      await File('${tempDir.path}/app.log.2').writeAsString('a2\n');
      await File('${tempDir.path}/app.log.1').writeAsString('a1\n');
      await File('${tempDir.path}/app.log').writeAsString('a0\n');
      await File('${tempDir.path}/core.log').writeAsString('core-alive\n');

      final store = RotatingFileLogStore(tempDir);
      await store.clearAppLogs();

      expect(await File('${tempDir.path}/app.log').exists(), isFalse);
      expect(await File('${tempDir.path}/app.log.1').exists(), isFalse);
      expect(await File('${tempDir.path}/app.log.2').exists(), isFalse);
      expect(await File('${tempDir.path}/core.log').exists(), isTrue);
    });
  });

  group('DeveloperLog with RotatingFileLogStore', () {
    test('forwards redacted entries to disk, exports persisted logs, and clears app logs', () async {
      final store = RotatingFileLogStore(tempDir);
      await store.init();
      final log = DeveloperLog(
        capacity: 10,
        clock: () => DateTime(2026, 12, 26, 10, 0, 0),
      )..attachStore(store);

      expect(log.hasPersistentStore, isTrue);
      log.info('登录', 'Authorization: Bearer secretvalue123456');
      log.warning('RPC', 'library.playlists 失败');
      await File('${tempDir.path}/core.log').writeAsString('core startup ok\n');

      final exported = await log.exportPersistedText();
      expect(exported, contains('library.playlists 失败'));
      expect(exported, isNot(contains('secretvalue123456')));
      expect(exported, contains('# 核心运行日志 (core.log)'));
      expect(exported, contains('core startup ok'));
      expect(await log.persistedBytes(), greaterThan(0));

      log.clear();
      await store.flush();
      expect(log.isEmpty, isTrue);
      expect(await File('${tempDir.path}/app.log').exists(), isFalse);
      expect(await File('${tempDir.path}/core.log').exists(), isTrue);
    });
  });
}
