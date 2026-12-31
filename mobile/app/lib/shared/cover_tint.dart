import 'dart:async';
import 'dart:io';
import 'dart:math' as math;
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:zero_beat_core/zero_beat_core.dart';

import 'cover_art.dart';

const _maxCacheEntries = 64;
final _cache = <String, Color>{};
final _inFlight = <String, Future<Color?>>{};

/// Album-tinted color tokens for the borderless Scheme B mini-player card.
@immutable
class CoverTintPalette {
  const CoverTintPalette({
    required this.surface,
    required this.titleColor,
    required this.subtitleColor,
    required this.progressTrack,
    required this.progressFill,
  });

  final Color surface, titleColor, subtitleColor, progressTrack, progressFill;

  factory CoverTintPalette.fromSeed(
    Color seed, {
    required Brightness brightness,
    ColorScheme? scheme,
  }) {
    final dark = brightness == Brightness.dark;
    final hsl = HSLColor.fromColor(seed);
    final achromatic = hsl.saturation < 0.06;
    final sat = achromatic ? hsl.saturation : hsl.saturation.clamp(0.20, 0.48);
    final light = dark ? hsl.lightness.clamp(0.34, 0.54) : hsl.lightness.clamp(0.46, 0.60);
    final tint = HSLColor.fromAHSL(1.0, hsl.hue, sat, light).toColor();
    final base = dark ? const Color(0xFF19191E) : const Color(0xFFF6F5F7);
    final surface = Color.alphaBlend(tint.withValues(alpha: dark ? 0.18 : 0.115), base);
    final title = dark ? const Color(0xFFF8F5F7) : (scheme?.onSurface ?? const Color(0xFF1A181C));
    final subtitle = Color.alphaBlend(title.withValues(alpha: dark ? 0.68 : 0.64), surface);
    final track = dark
        ? Colors.white.withValues(alpha: 0.16)
        : Color.alphaBlend(tint.withValues(alpha: 0.20), surface);
    final fillSat = achromatic ? 0.0 : hsl.saturation.clamp(dark ? 0.30 : 0.45, dark ? 0.58 : 0.72);
    final fill = HSLColor.fromAHSL(1.0, hsl.hue, fillSat, dark ? 0.74 : 0.44).toColor();
    return CoverTintPalette(
      surface: surface,
      titleColor: title,
      subtitleColor: subtitle,
      progressTrack: track,
      progressFill: fill,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is CoverTintPalette &&
      other.surface == surface &&
      other.titleColor == titleColor &&
      other.subtitleColor == subtitleColor &&
      other.progressTrack == progressTrack &&
      other.progressFill == progressFill;

  @override
  int get hashCode =>
      Object.hash(surface, titleColor, subtitleColor, progressTrack, progressFill);
}

/// Samples a chroma-weighted dominant color from raw RGBA8888 pixel bytes.
Color? extractDominantColorFromRgba(Uint8List rgba) {
  var rSum = 0.0, gSum = 0.0, bSum = 0.0, wSum = 0.0;
  for (var i = 0; i + 3 < rgba.length; i += 4) {
    if (rgba[i + 3] < 128) continue;
    final r = rgba[i], g = rgba[i + 1], b = rgba[i + 2];
    final chroma = (math.max(r, math.max(g, b)) - math.min(r, math.min(g, b))) / 255.0;
    final luma = (0.299 * r + 0.587 * g + 0.114 * b) / 255.0;
    final w = (luma > 0.08 && luma < 0.92) ? 0.25 + chroma * 2.5 : 0.08;
    rSum += r * w;
    gSum += g * w;
    bSum += b * w;
    wSum += w;
  }
  if (wSum <= 0) return null;
  int ch(double sum) => (sum / wSum).round().clamp(0, 255);
  return Color.fromARGB(255, ch(rSum), ch(gSum), ch(bSum));
}

String _keyFor(String raw) => raw.trim().isEmpty ? '' : coverImageUrl(raw.trim(), edge: 128);

Color? cachedCoverSeed(String rawCover) {
  final key = _keyFor(rawCover);
  final hit = key.isEmpty ? null : _cache.remove(key);
  if (hit != null) _cache[key] = hit;
  return hit;
}

void _putSeed(String key, Color color) {
  _cache.remove(key);
  if (_cache.length >= _maxCacheEntries) _cache.remove(_cache.keys.first);
  _cache[key] = color;
}

@visibleForTesting
void clearCoverTintCache() {
  _cache.clear();
  _inFlight.clear();
}

@visibleForTesting
void seedCoverTintCache(String rawCover, Color color) {
  final key = _keyFor(rawCover);
  if (key.isNotEmpty) _putSeed(key, color);
}

ImageProvider? _resolveProvider(String rawCover, Map<String, String> headers) {
  final trimmed = rawCover.trim();
  if (trimmed.isEmpty) return null;
  final requested = coverImageUrl(trimmed, edge: 128);
  final uri = Uri.tryParse(requested);
  if (uri != null && (uri.isScheme('http') || uri.isScheme('https'))) {
    return ResizeImage(
      CoverImageProvider(requested, headers: headers),
      width: 16,
      height: 16,
    );
  }
  final file = uri != null && uri.isScheme('file')
      ? File.fromUri(uri)
      : (trimmed.startsWith('/') ? File(trimmed) : null);
  return file != null && file.existsSync() ? ResizeImage(FileImage(file), width: 16, height: 16) : null;
}

Future<Color?> extractColorFromImageProvider(ImageProvider provider) {
  final completer = Completer<Color?>();
  final stream = provider.resolve(ImageConfiguration.empty);
  late final ImageStreamListener listener;
  listener = ImageStreamListener((ImageInfo info, bool _) async {
    stream.removeListener(listener);
    try {
      final data = await info.image.toByteData(format: ui.ImageByteFormat.rawRgba);
      if (!completer.isCompleted) {
        completer.complete(data == null ? null : extractDominantColorFromRgba(data.buffer.asUint8List()));
      }
    } catch (_) {
      if (!completer.isCompleted) completer.complete(null);
    } finally {
      info.dispose();
    }
  }, onError: (Object _, StackTrace? _) {
    stream.removeListener(listener);
    if (!completer.isCompleted) completer.complete(null);
  });
  stream.addListener(listener);
  return completer.future;
}

Future<Color?> extractCoverSeed(
  String rawCover, {
  Map<String, String> headers = const {},
}) {
  final key = _keyFor(rawCover);
  if (key.isEmpty) return Future<Color?>.value(null);
  final cached = cachedCoverSeed(rawCover);
  if (cached != null) return Future<Color?>.value(cached);
  final pending = _inFlight[key];
  if (pending != null) return pending;
  final provider = _resolveProvider(rawCover, headers);
  if (provider == null) return Future<Color?>.value(null);
  return _inFlight[key] = extractColorFromImageProvider(provider)
      .then((color) {
        if (color != null) _putSeed(key, color);
        return color;
      })
      .whenComplete(() => _inFlight.remove(key));
}

final coverSeedColorProvider = FutureProvider.autoDispose
    .family<Color?, (String, Map<String, String>)>(
      (ref, input) => extractCoverSeed(input.$1, headers: input.$2),
    );

CoverTintPalette coverTintFor(
  Song? song,
  Brightness brightness,
  ColorScheme scheme,
) => CoverTintPalette.fromSeed(
  cachedCoverSeed(song?.cover ?? '') ?? scheme.primary,
  brightness: brightness,
  scheme: scheme,
);
