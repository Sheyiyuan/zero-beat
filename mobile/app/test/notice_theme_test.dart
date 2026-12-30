import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/app/theme.dart';

void main() {
  test('notices stay readable and distinct from PlayerCard surface', () {
    final light = buildZeroTheme();
    final lightBar = light.snackBarTheme;
    expect(lightBar.behavior, SnackBarBehavior.floating);
    expect(lightBar.shape, isA<RoundedRectangleBorder>());
    expect(
      (lightBar.shape! as RoundedRectangleBorder).borderRadius,
      BorderRadius.circular(20),
    );
    expect(lightBar.backgroundColor, const Color(0xFF1E1E22));
    expect(lightBar.contentTextStyle?.color, const Color(0xFFF5F5F7));
    expect(
      lightBar.backgroundColor,
      isNot(ZeroPalette(light.colorScheme).raised),
    );

    final dark = buildZeroTheme(brightness: Brightness.dark);
    final darkBar = dark.snackBarTheme;
    expect(darkBar.behavior, SnackBarBehavior.floating);
    expect(darkBar.shape, isA<RoundedRectangleBorder>());
    expect(
      (darkBar.shape! as RoundedRectangleBorder).borderRadius,
      BorderRadius.circular(20),
    );
    expect(darkBar.backgroundColor, const Color(0xFFEAEAEF));
    expect(darkBar.contentTextStyle?.color, const Color(0xFF141418));
    expect(
      darkBar.backgroundColor,
      isNot(ZeroPalette(dark.colorScheme).raised),
    );
  });
}
