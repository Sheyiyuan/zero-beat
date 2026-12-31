import 'dart:ui' show ImageFilter;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../app/theme.dart';
import '../features/session.dart';
import '../shared/cover_art.dart';
import '../shared/player_bar.dart';
import '../shared/sources.dart';

/// Route name registered by [showFullPlayerSheet] so secondary routes pushed on
/// top of the player can pop back to the existing player sheet instead of
/// pushing duplicates.
const fullPlayerRouteName = '/full-player';

Future<void> showFullPlayerSheet(BuildContext context) {
  return Navigator.of(context).push<void>(
    PageRouteBuilder<void>(
      settings: const RouteSettings(name: fullPlayerRouteName),
      opaque: true,
      transitionDuration: const Duration(milliseconds: 280),
      reverseTransitionDuration: const Duration(milliseconds: 240),
      pageBuilder: (context, animation, secondaryAnimation) =>
          const FullPlayerPage(),
      transitionsBuilder: (context, animation, secondaryAnimation, child) {
        final curved = CurvedAnimation(
          parent: animation,
          curve: Curves.easeOutCubic,
          reverseCurve: Curves.easeInCubic,
        );
        return SlideTransition(
          position: Tween<Offset>(
            begin: const Offset(0, 1),
            end: Offset.zero,
          ).animate(curved),
          child: child,
        );
      },
    ),
  );
}

class FullPlayerPage extends ConsumerStatefulWidget {
  const FullPlayerPage({super.key});

  @override
  ConsumerState<FullPlayerPage> createState() => _FullPlayerPageState();
}

class _FullPlayerPageState extends ConsumerState<FullPlayerPage>
    with SingleTickerProviderStateMixin {
  late final AnimationController _snapBack = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 220),
  );
  double _dismissOffset = 0;
  double _snapStart = 0;

  @override
  void initState() {
    super.initState();
    _snapBack.addListener(() {
      if (!mounted) return;
      final t = Curves.easeOutCubic.transform(_snapBack.value);
      setState(() => _dismissOffset = _snapStart * (1 - t));
    });
  }

  @override
  void dispose() {
    _snapBack.dispose();
    super.dispose();
  }

  void _onDragStart(DragStartDetails details) {
    _snapBack.stop();
  }

  void _onDragUpdate(DragUpdateDetails details) {
    final next = (_dismissOffset + details.delta.dy).clamp(
      0.0,
      double.infinity,
    );
    if (next != _dismissOffset) {
      setState(() => _dismissOffset = next);
    }
  }

  void _onDragEnd(DragEndDetails details) {
    final velocity = details.primaryVelocity ?? 0;
    final height = MediaQuery.sizeOf(context).height;
    final threshold = (height * 0.16).clamp(96.0, 160.0);
    if (_dismissOffset >= threshold || velocity >= 700) {
      Navigator.of(context).maybePop();
      return;
    }
    _animateSnapBack();
  }

  void _onDragCancel() {
    _animateSnapBack();
  }

  void _animateSnapBack() {
    if (_dismissOffset <= 0) return;
    _snapStart = _dismissOffset;
    _snapBack
      ..value = 0
      ..forward();
  }

  @override
  Widget build(BuildContext context) {
    final song = ref.watch(
      playerProvider.select((view) => view.snapshot.current),
    );
    final dragging = _dismissOffset > 0;
    final overlayStyle = Theme.of(context).brightness == Brightness.dark
        ? SystemUiOverlayStyle.light
        : SystemUiOverlayStyle.dark;
    return AnnotatedRegion<SystemUiOverlayStyle>(
      value: overlayStyle,
      child: Transform.translate(
        offset: Offset(0, _dismissOffset),
        child: ClipRRect(
          borderRadius: dragging
              ? const BorderRadius.vertical(top: Radius.circular(24))
              : BorderRadius.zero,
          child: Stack(
            children: [
              Positioned.fill(
                child: CoverBackdrop(
                  cover: song?.cover ?? '',
                  headers:
                      SourceScope.lookup(context, song?.source)?.coverHeaders ??
                      const {},
                ),
              ),
              Scaffold(
                backgroundColor: Colors.transparent,
                body: SafeArea(
                  child: NowPlayingBody(
                    onClose: () => Navigator.of(context).maybePop(),
                    onDismissDragStart: _onDragStart,
                    onDismissDragUpdate: _onDragUpdate,
                    onDismissDragEnd: _onDragEnd,
                    onDismissDragCancel: _onDragCancel,
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

ColorFilter _saturate(double s) {
  const r = 0.2126, g = 0.7152, b = 0.0722;
  final i = 1 - s;
  return ColorFilter.matrix([
    r * i + s, g * i, b * i, 0, 0, //
    r * i, g * i + s, b * i, 0, 0, //
    r * i, g * i, b * i + s, 0, 0, //
    0, 0, 0, 1, 0,
  ]);
}

/// Soft wash of the current cover behind the now-playing page. The image is
/// decoded at a tiny size, so the blur stays cheap, and it fades into the
/// canvas before the text and controls start.
class CoverBackdrop extends StatelessWidget {
  const CoverBackdrop({
    required this.cover,
    this.headers = const {},
    super.key,
  });
  final Map<String, String> headers;

  final String cover;

  @override
  Widget build(BuildContext context) {
    final canvas = context.zero.canvas;
    final dark = Theme.of(context).brightness == Brightness.dark;
    final requested = coverImageUrl(cover);
    final uri = Uri.tryParse(requested);
    final remote =
        uri != null && (uri.isScheme('http') || uri.isScheme('https'));
    return ExcludeSemantics(
      child: RepaintBoundary(
        child: ColoredBox(
          color: canvas,
          child: Stack(
            fit: StackFit.expand,
            children: [
              AnimatedSwitcher(
                duration: const Duration(milliseconds: 600),
                layoutBuilder: (current, previous) => Stack(
                  fit: StackFit.expand,
                  children: [...previous, ?current],
                ),
                child: remote
                    ? Opacity(
                        key: ValueKey(requested),
                        opacity: dark ? 0.6 : 0.55,
                        child: ImageFiltered(
                          imageFilter: ImageFilter.blur(
                            sigmaX: 40,
                            sigmaY: 40,
                            tileMode: TileMode.clamp,
                          ),
                          child: ColorFiltered(
                            colorFilter: _saturate(1.6),
                            child: Image(
                              image: ResizeImage.resizeIfNeeded(
                                48,
                                null,
                                CoverImageProvider(requested, headers: headers),
                              ),
                              fit: BoxFit.cover,
                              filterQuality: FilterQuality.low,
                              errorBuilder: (context, error, stackTrace) =>
                                  const SizedBox.shrink(),
                            ),
                          ),
                        ),
                      )
                    : const SizedBox.shrink(key: ValueKey('no-cover')),
              ),
              DecoratedBox(
                decoration: BoxDecoration(
                  gradient: LinearGradient(
                    begin: Alignment.topCenter,
                    end: Alignment.bottomCenter,
                    stops: const [0, 0.45, 0.8],
                    colors: [
                      canvas.withValues(alpha: dark ? 0.15 : 0.1),
                      canvas.withValues(alpha: dark ? 0.55 : 0.6),
                      canvas,
                    ],
                  ),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}
