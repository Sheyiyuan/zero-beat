import 'dart:io';

import 'package:flutter/semantics.dart';
import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import 'core/developer_log.dart';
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
  final appearance = await StartupAppearance.load();
  runApp(CoreStartup(appearance: appearance));
}
