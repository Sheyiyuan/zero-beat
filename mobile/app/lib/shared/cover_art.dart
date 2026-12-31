import 'dart:async';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:zero_beat_core/zero_beat_core.dart' show SourceID;

import '../app/icons.dart';
import '../app/theme.dart';
import 'sources.dart';

/// Some CDNs reject the default Dart HTTP agent.
const coverHttpUserAgent =
    'Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36';

final HttpClient _coverHttpClient = HttpClient()
  ..userAgent = coverHttpUserAgent;

Map<String, String> coverImageHeaders(Map<String, String> headers) => {
  HttpHeaders.userAgentHeader: coverHttpUserAgent,
  for (final entry in headers.entries) entry.key.toLowerCase(): entry.value,
};

@immutable
class CoverImageProvider extends ImageProvider<CoverImageProvider> {
  const CoverImageProvider(
    this.url, {
    this.scale = 1.0,
    this.headers = const {},
  });

  final String url;
  final double scale;
  final Map<String, String> headers;

  @override
  Future<CoverImageProvider> obtainKey(ImageConfiguration configuration) {
    return SynchronousFuture<CoverImageProvider>(this);
  }

  @override
  ImageStreamCompleter loadImage(
    CoverImageProvider key,
    ImageDecoderCallback decode,
  ) {
    final chunkEvents = StreamController<ImageChunkEvent>();
    return MultiFrameImageStreamCompleter(
      codec: _load(key, chunkEvents, decode),
      chunkEvents: chunkEvents.stream,
      scale: key.scale,
      debugLabel: key.url,
      informationCollector: () => <DiagnosticsNode>[
        DiagnosticsProperty<ImageProvider>('Image provider', this),
        DiagnosticsProperty<CoverImageProvider>('Image key', key),
      ],
    );
  }

  Future<ui.Codec> _load(
    CoverImageProvider key,
    StreamController<ImageChunkEvent> chunkEvents,
    ImageDecoderCallback decode,
  ) async {
    try {
      final resolved = Uri.base.resolve(key.url);
      final request = await _coverHttpClient.getUrl(resolved);
      coverImageHeaders(key.headers).forEach(request.headers.set);
      final response = await request.close();
      if (response.statusCode != HttpStatus.ok) {
        await response.drain<List<int>>(<int>[]);
        throw NetworkImageLoadException(
          statusCode: response.statusCode,
          uri: resolved,
        );
      }
      final bytes = await consolidateHttpClientResponseBytes(
        response,
        onBytesReceived: (cumulative, total) {
          chunkEvents.add(
            ImageChunkEvent(
              cumulativeBytesLoaded: cumulative,
              expectedTotalBytes: total,
            ),
          );
        },
      );
      if (bytes.isEmpty) {
        throw StateError('封面响应是空的: $resolved');
      }
      return await decode(await ui.ImmutableBuffer.fromUint8List(bytes));
    } catch (error) {
      scheduleMicrotask(() {
        PaintingBinding.instance.imageCache.evict(key);
      });
      rethrow;
    } finally {
      await chunkEvents.close();
    }
  }

  @override
  bool operator ==(Object other) {
    return other is CoverImageProvider &&
        other.url == url &&
        other.scale == scale &&
        mapEquals(other.headers, headers);
  }

  @override
  int get hashCode => Object.hash(
    url,
    scale,
    Object.hashAllUnordered(
      headers.entries.map((e) => Object.hash(e.key, e.value)),
    ),
  );
}

/// CDN originals are often multi-megabyte progressive JPEGs, and Android
/// blocks cleartext HTTP. Ask the CDN for a small HTTPS rendition so list
/// thumbnails and the now-playing cover can actually decode.
String coverImageUrl(String raw, {int edge = 640}) {
  var url = raw.trim();
  if (url.startsWith('//')) url = 'https:$url';
  final host = Uri.tryParse(url)?.host ?? '';
  bool matches(String domain) => host == domain || host.endsWith('.$domain');
  final resize = matches('music.126.net');
  if (url.startsWith('http://') && (resize || matches('hdslb.com'))) {
    url = 'https://${url.substring('http://'.length)}';
  }
  if (!resize || url.contains('param=')) return url;
  final param = '${edge}y$edge';
  return url.contains('?') ? '$url&param=$param' : '$url?param=$param';
}

class CoverArt extends StatelessWidget {
  const CoverArt({
    required this.cover,
    this.source,
    required this.size,
    this.radius,
    super.key,
  });

  final String cover;
  final SourceID? source;
  final double size;
  final double? radius;

  @override
  Widget build(BuildContext context) {
    final requested = coverImageUrl(cover, edge: size <= 96 ? 128 : 640);
    final uri = Uri.tryParse(requested);
    final remote =
        uri != null && (uri.isScheme('http') || uri.isScheme('https'));
    // Covers are square or 16:9 (video sources); decode wide enough that a
    // 16:9 frame still fills the square crop without upscaling.
    final decodeWidth = (size * MediaQuery.devicePixelRatioOf(context) * 1.8)
        .ceil()
        .clamp(1, 960);
    return ClipRRect(
      borderRadius: BorderRadius.circular(radius ?? (size >= 160 ? 20 : 10)),
      child: SizedBox(
        width: size,
        height: size,
        child: remote
            ? Image(
                image: ResizeImage.resizeIfNeeded(
                  decodeWidth,
                  null,
                  CoverImageProvider(
                    requested,
                    headers:
                        SourceScope.lookup(context, source)?.coverHeaders ??
                        const {},
                  ),
                ),
                fit: BoxFit.cover,
                gaplessPlayback: true,
                frameBuilder: (context, child, frame, synchronous) {
                  if (synchronous) return child;
                  return Stack(
                    fit: StackFit.expand,
                    children: [
                      _placeholder(context),
                      AnimatedOpacity(
                        opacity: frame == null ? 0 : 1,
                        duration: const Duration(milliseconds: 180),
                        child: child,
                      ),
                    ],
                  );
                },
                errorBuilder: (context, error, stackTrace) =>
                    _placeholder(context),
              )
            : _placeholder(context),
      ),
    );
  }

  Widget _placeholder(BuildContext context) {
    return ColoredBox(
      color: context.zero.accentSoft,
      child: Center(
        child: Icon(
          AppIcons.album,
          size: (size * 0.42).clamp(16.0, 64.0),
          color: context.zero.accent,
        ),
      ),
    );
  }
}
