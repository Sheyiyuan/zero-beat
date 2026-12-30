import 'dart:math' as math;
import 'dart:typed_data';
import 'dart:ui' as ui;

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:zero_beat_gui/app/theme.dart';
import 'package:zero_beat_gui/shared/cover_tint.dart';

import 'support/samples.dart';

double _contrastRatio(Color a, Color b) {
  final l1 = a.computeLuminance();
  final l2 = b.computeLuminance();
  final hi = math.max(l1, l2);
  final lo = math.min(l1, l2);
  return (hi + 0.05) / (lo + 0.05);
}

void main() {
  tearDown(clearCoverTintCache);

  test('fallback coverTintFor produces readable dark and light palettes', () {
    final song = sampleSong();
    for (final brightness in Brightness.values) {
      final theme = buildZeroTheme(brightness: brightness);
      final palette = coverTintFor(song, brightness, theme.colorScheme);
      final neutral = brightness == Brightness.dark
          ? const Color(0xFF19191E)
          : const Color(0xFFF6F5F7);

      expect(palette.surface, isNot(equals(neutral)));
      expect(_contrastRatio(palette.titleColor, palette.surface), greaterThan(7.0));
      expect(
        _contrastRatio(palette.subtitleColor, palette.surface),
        greaterThan(4.5),
      );
      expect(palette.progressFill, isNot(equals(palette.surface)));
    }
  });

  test('saturation clamping preserves WCAG AA+ contrast across extreme seeds', () {
    const seeds = <Color>[
      Color(0xFFFF0000),
      Color(0xFFFFFF00),
      Color(0xFF00FF00),
      Color(0xFF00FFFF),
      Color(0xFF0000FF),
      Color(0xFFFF00FF),
      Color(0xFFFFFFFF),
      Color(0xFF000000),
      Color(0xFF808080),
    ];

    for (final brightness in Brightness.values) {
      final scheme = buildZeroTheme(brightness: brightness).colorScheme;
      for (final seed in seeds) {
        final palette = CoverTintPalette.fromSeed(
          seed,
          brightness: brightness,
          scheme: scheme,
        );
        final hslSurface = HSLColor.fromColor(palette.surface);
        expect(hslSurface.saturation, lessThanOrEqualTo(0.45));
        expect(
          _contrastRatio(palette.titleColor, palette.surface),
          greaterThanOrEqualTo(7.0),
          reason: 'title contrast failed for $seed in $brightness',
        );
        expect(
          _contrastRatio(palette.subtitleColor, palette.surface),
          greaterThanOrEqualTo(4.5),
          reason: 'subtitle contrast failed for $seed in $brightness',
        );
      }
    }
  });

  test('extractDominantColorFromRgba ignores transparent pixels and favors chroma', () {
    expect(extractDominantColorFromRgba(Uint8List(0)), isNull);
    expect(
      extractDominantColorFromRgba(Uint8List.fromList([255, 0, 0, 0])),
      isNull,
    );

    final pixels = <int>[
      // Fully transparent bright green should be ignored.
      0, 255, 0, 0,
      // Near-black border pixels have low weight.
      4, 4, 4, 255,
      // Vibrant rose pixels dominate.
      200, 50, 90, 255,
      200, 50, 90, 255,
      200, 50, 90, 255,
    ];
    final color = extractDominantColorFromRgba(Uint8List.fromList(pixels));
    expect(color, isNotNull);
    expect((color!.r * 255).round(), greaterThan(160));
    expect((color.g * 255).round(), lessThan(80));
  });

  test('LRU cache evicts oldest entry past 64 and refreshes recency on read', () {
    for (var i = 0; i < 64; i++) {
      seedCoverTintCache('https://example.com/c$i.jpg', Color(0xFF000000 | i));
    }
    // Touch entry 0 so entry 1 becomes the oldest.
    expect(cachedCoverSeed('https://example.com/c0.jpg'), isNotNull);

    seedCoverTintCache('https://example.com/c64.jpg', const Color(0xFF123456));
    expect(cachedCoverSeed('https://example.com/c1.jpg'), isNull);
    expect(cachedCoverSeed('https://example.com/c0.jpg'), isNotNull);
    expect(cachedCoverSeed('https://example.com/c64.jpg'), const Color(0xFF123456));
  });

  testWidgets('extractColorFromImageProvider decodes a MemoryImage safely', (
    tester,
  ) async {
    final extracted = await tester.runAsync(() async {
      final recorder = ui.PictureRecorder();
      final canvas = Canvas(recorder);
      canvas.drawRect(
        const Rect.fromLTWH(0, 0, 8, 8),
        Paint()..color = const Color(0xFF2266CC),
      );
      final picture = recorder.endRecording();
      final image = await picture.toImage(8, 8);
      final pngBytes = await image.toByteData(format: ui.ImageByteFormat.png);
      image.dispose();
      picture.dispose();
      return extractColorFromImageProvider(
        MemoryImage(pngBytes!.buffer.asUint8List()),
      );
    });
    expect(extracted, isNotNull);
    expect((extracted!.b * 255).round(), greaterThan(170));
    expect((extracted.r * 255).round(), lessThan(60));
  });
}
