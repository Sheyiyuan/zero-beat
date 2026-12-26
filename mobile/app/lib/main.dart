import 'dart:io';

import 'package:flutter/semantics.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:path_provider/path_provider.dart';

import 'core/developer_log.dart';
import 'core/rotating_log_store.dart';
import 'core/startup.dart';
import 'core/startup_appearance.dart';

const _forceSemantics = bool.fromEnvironment('ZERO_FORCE_SEMANTICS');

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  if (_forceSemantics) {
    SemanticsBinding.instance.ensureSemantics();
  }
  // Landscape is not laid out yet; a rotation turns the phone into a wide
  // screen and breaks the player. Keep the activity portrait.
  if (Platform.isAndroid || Platform.isIOS) {
    SystemChrome.setPreferredOrientations(const [DeviceOrientation.portraitUp]);
    PaintingBinding.instance.imageCache
      ..maximumSize = 200
      ..maximumSizeBytes = 32 << 20;
  }
  installDeveloperLogErrorHandlers();
  try {
    final supportDir = await getApplicationSupportDirectory().timeout(
      const Duration(seconds: 2),
    );
    final store = RotatingFileLogStore(
      Directory('${supportDir.path}${Platform.pathSeparator}logs'),
    );
    await store.init().timeout(const Duration(seconds: 2));
    DeveloperLog.instance.attachStore(store);
    DeveloperLog.instance.info('应用', '── 应用启动 ──');
  } catch (error) {
    DeveloperLog.instance.warning('日志', '持久化日志初始化失败：$error');
  }
  final appearance = await StartupAppearance.load();
  runApp(CoreStartup(appearance: appearance));
}
