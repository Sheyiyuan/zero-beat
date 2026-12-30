import 'dart:async';

import 'package:flutter/material.dart';

import '../app/chrome.dart';
import '../app/icons.dart';

enum ZeroToastTone { info, warning, error }

@immutable
class _BannerStyle {
  const _BannerStyle({
    required this.fill,
    required this.border,
    required this.iconColor,
    required this.textColor,
  });

  final Color fill;
  final Color border;
  final Color iconColor;
  final Color textColor;

  static _BannerStyle resolve(ZeroToastTone tone, Brightness brightness) {
    final dark = brightness == Brightness.dark;
    if (tone == ZeroToastTone.warning) {
      return dark
          ? _BannerStyle(
              fill: const Color(0xFF2B2112),
              border: const Color(0xFFFBBF24).withValues(alpha: 0.28),
              iconColor: const Color(0xFFFBBF24),
              textColor: const Color(0xFFFEF3C7),
            )
          : _BannerStyle(
              fill: const Color(0xFFFFFBEB),
              border: const Color(0xFFD97706).withValues(alpha: 0.20),
              iconColor: const Color(0xFFD97706),
              textColor: const Color(0xFF92400E),
            );
    }
    return dark
        ? _BannerStyle(
            fill: const Color(0xFF2C161B),
            border: const Color(0xFFF87171).withValues(alpha: 0.28),
            iconColor: const Color(0xFFFF6B72),
            textColor: const Color(0xFFFFD9DE),
          )
        : _BannerStyle(
            fill: const Color(0xFFFEF2F2),
            border: const Color(0xFFDC2626).withValues(alpha: 0.18),
            iconColor: const Color(0xFFDC2626),
            textColor: const Color(0xFF991B1B),
          );
  }
}

class _BannerEntry {
  const _BannerEntry({
    required this.seq,
    required this.message,
    required this.tone,
    this.action,
  });

  final int seq;
  final String message;
  final ZeroToastTone tone;
  final SnackBarAction? action;
}

class _ZeroBannerScope extends InheritedWidget {
  const _ZeroBannerScope({required this.host, required super.child});

  final ZeroBannerHostState host;

  @override
  bool updateShouldNotify(_ZeroBannerScope oldWidget) => host != oldWidget.host;
}

/// Top-edge floating banner host for error and warning notices so critical
/// alerts never collide with the bottom mini-player or navigation bar.
class ZeroBannerHost extends StatefulWidget {
  const ZeroBannerHost({required this.child, super.key});

  final Widget child;

  static ZeroBannerHostState? maybeOf(BuildContext context) {
    return context
        .getInheritedWidgetOfExactType<_ZeroBannerScope>()
        ?.host;
  }

  @override
  State<ZeroBannerHost> createState() => ZeroBannerHostState();
}

class ZeroBannerHostState extends State<ZeroBannerHost>
    with SingleTickerProviderStateMixin {
  static const Duration _defaultDuration = Duration(milliseconds: 4500);

  late final AnimationController _controller = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 220),
  );
  late final Animation<Offset> _slide = Tween<Offset>(
    begin: const Offset(0, -1),
    end: Offset.zero,
  ).animate(
    CurvedAnimation(
      parent: _controller,
      curve: Curves.easeOutCubic,
      reverseCurve: Curves.easeInCubic,
    ),
  );
  late final Animation<double> _fade = CurvedAnimation(
    parent: _controller,
    curve: Curves.easeOut,
    reverseCurve: Curves.easeIn,
  );

  _BannerEntry? _entry;
  Timer? _dismissTimer;
  int _seq = 0;

  @override
  void dispose() {
    _dismissTimer?.cancel();
    _controller.dispose();
    super.dispose();
  }

  /// Displays a slim floating top banner, immediately replacing any active
  /// banner without stacking.
  void show(
    String message, {
    required ZeroToastTone tone,
    SnackBarAction? action,
    Duration? duration,
  }) {
    _dismissTimer?.cancel();
    final seq = ++_seq;
    setState(() {
      _entry = _BannerEntry(
        seq: seq,
        message: message,
        tone: tone,
        action: action,
      );
    });
    unawaited(_controller.forward(from: 0));
    _dismissTimer = Timer(duration ?? _defaultDuration, () => _animateOut(seq));
  }

  /// Dismisses the active top banner if one is visible.
  void dismiss() {
    final entry = _entry;
    if (entry == null) return;
    _animateOut(entry.seq);
  }

  void _animateOut(int seq) {
    if (!mounted || _entry?.seq != seq) return;
    _dismissTimer?.cancel();
    _dismissTimer = null;
    _controller.reverse().then((_) {
      if (!mounted || _entry?.seq != seq) return;
      setState(() => _entry = null);
    });
  }

  void _clearImmediate(int seq) {
    if (!mounted || _entry?.seq != seq) return;
    _dismissTimer?.cancel();
    _dismissTimer = null;
    _controller.stop();
    setState(() => _entry = null);
  }

  @override
  Widget build(BuildContext context) {
    final entry = _entry;
    final top = MediaQuery.paddingOf(context).top + 8;
    return _ZeroBannerScope(
      host: this,
      child: Stack(
        children: [
          widget.child,
          if (entry != null)
            Positioned(
              top: top,
              left: 12,
              right: 12,
              child: SlideTransition(
                position: _slide,
                child: FadeTransition(
                  opacity: _fade,
                  child: _buildBanner(context, entry),
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildBanner(BuildContext context, _BannerEntry entry) {
    final brightness = Theme.of(context).brightness;
    final dark = brightness == Brightness.dark;
    final style = _BannerStyle.resolve(entry.tone, brightness);
    final action = entry.action;

    final card = Semantics(
      liveRegion: true,
      container: true,
      child: DecoratedBox(
        key: const Key('zero-top-banner'),
        decoration: BoxDecoration(
          borderRadius: BorderRadius.circular(10),
          boxShadow: [
            BoxShadow(
              color: Colors.black.withValues(alpha: dark ? 0.34 : 0.08),
              blurRadius: 12,
              offset: const Offset(0, 4),
            ),
          ],
        ),
        child: Material(
          color: style.fill,
          elevation: 0,
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(10),
            side: BorderSide(color: style.border),
          ),
          clipBehavior: Clip.antiAlias,
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.center,
              children: [
                Icon(AppIcons.alert, size: 16, color: style.iconColor),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    entry.message,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      color: style.textColor,
                      fontSize: 13,
                      height: 1.35,
                      fontWeight: FontWeight.w500,
                    ),
                  ),
                ),
                if (action != null) ...[
                  const SizedBox(width: 8),
                  TextButton(
                    onPressed: () {
                      action.onPressed();
                      _animateOut(entry.seq);
                    },
                    style: TextButton.styleFrom(
                      foregroundColor: action.textColor ?? style.iconColor,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 4,
                      ),
                      minimumSize: Size.zero,
                      tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                      textStyle: const TextStyle(
                        fontSize: 13,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                    child: Text(action.label),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    );

    return Dismissible(
      key: ValueKey('zero-banner-h-${entry.seq}'),
      direction: DismissDirection.horizontal,
      dismissThresholds: const {
        DismissDirection.startToEnd: 0.25,
        DismissDirection.endToStart: 0.25,
      },
      onDismissed: (_) => _clearImmediate(entry.seq),
      child: Dismissible(
        key: ValueKey('zero-banner-v-${entry.seq}'),
        direction: DismissDirection.up,
        dismissThresholds: const {DismissDirection.up: 0.25},
        onDismissed: (_) => _clearImmediate(entry.seq),
        child: card,
      ),
    );
  }
}

/// Builds a floating SnackBar for compact centered info pills or fallback
/// error/warning notices when [ZeroBannerHost] is not mounted.
SnackBar buildZeroSnackBar(
  BuildContext context,
  String message, {
  ZeroToastTone tone = ZeroToastTone.info,
  SnackBarAction? action,
  double? bottomOffset,
  Duration? duration,
}) {
  final theme = Theme.of(context);
  final dark = theme.brightness == Brightness.dark;
  final clearance = bottomOffset ?? FloatingBottomInset.of(context);
  final bottomMargin = clearance > 0 ? clearance + 8 : 16.0;

  if (tone == ZeroToastTone.info) {
    final pillBg = dark ? const Color(0xFFEAEAEF) : const Color(0xFF1E1E22);
    final pillFg = dark ? const Color(0xFF141418) : const Color(0xFFF5F5F7);
    final pillAction = dark ? const Color(0xFFB82952) : const Color(0xFFFF8FA8);

    return SnackBar(
      behavior: SnackBarBehavior.floating,
      backgroundColor: Colors.transparent,
      elevation: 0,
      padding: EdgeInsets.zero,
      margin: EdgeInsets.fromLTRB(16, 0, 16, bottomMargin),
      duration:
          duration ??
          Duration(seconds: action != null ? 4 : 3),
      content: Center(
        heightFactor: 1.0,
        child: Material(
          key: const Key('zero-info-pill'),
          color: pillBg,
          elevation: dark ? 4 : 3,
          shadowColor: Colors.black.withValues(alpha: dark ? 0.40 : 0.18),
          shape: RoundedRectangleBorder(
            borderRadius: BorderRadius.circular(20),
            side: BorderSide.none,
          ),
          clipBehavior: Clip.antiAlias,
          child: Padding(
            padding: EdgeInsets.fromLTRB(16, 9, action != null ? 8 : 16, 9),
            child: Builder(
              builder: (pillContext) => Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Flexible(
                    child: Text(
                      message,
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        color: pillFg,
                        fontSize: 13,
                        height: 1.3,
                        fontWeight: FontWeight.w500,
                      ),
                    ),
                  ),
                  if (action != null) ...[
                    const SizedBox(width: 8),
                    TextButton(
                      onPressed: () {
                        action.onPressed();
                        ScaffoldMessenger.maybeOf(
                          pillContext,
                        )?.hideCurrentSnackBar(
                          reason: SnackBarClosedReason.action,
                        );
                      },
                      style: TextButton.styleFrom(
                        foregroundColor: action.textColor ?? pillAction,
                        padding: const EdgeInsets.symmetric(
                          horizontal: 10,
                          vertical: 4,
                        ),
                        minimumSize: Size.zero,
                        tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                        textStyle: const TextStyle(
                          fontSize: 13,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                      child: Text(action.label),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  final style = _BannerStyle.resolve(tone, theme.brightness);
  return SnackBar(
    behavior: SnackBarBehavior.floating,
    backgroundColor: style.fill,
    elevation: dark ? 4 : 3,
    margin: EdgeInsets.fromLTRB(12, 0, 12, bottomMargin),
    padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 9),
    duration: duration ?? const Duration(milliseconds: 4500),
    shape: RoundedRectangleBorder(
      borderRadius: BorderRadius.circular(10),
      side: BorderSide(color: style.border),
    ),
    action: action,
    content: Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        Icon(AppIcons.alert, size: 16, color: style.iconColor),
        const SizedBox(width: 8),
        Expanded(
          child: Text(
            message,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              color: style.textColor,
              fontSize: 13,
              height: 1.35,
              fontWeight: FontWeight.w500,
            ),
          ),
        ),
      ],
    ),
  );
}

void showZeroToast(
  BuildContext context,
  String message, {
  ZeroToastTone tone = ZeroToastTone.info,
  SnackBarAction? action,
  double? bottomOffset,
  Duration? duration,
}) {
  if (tone == ZeroToastTone.error || tone == ZeroToastTone.warning) {
    final host = ZeroBannerHost.maybeOf(context);
    if (host != null) {
      host.show(
        message,
        tone: tone,
        action: action,
        duration: duration,
      );
      return;
    }
  }
  final messenger = ScaffoldMessenger.maybeOf(context);
  if (messenger == null) return;
  messenger
    ..hideCurrentSnackBar()
    ..showSnackBar(
      buildZeroSnackBar(
        context,
        message,
        tone: tone,
        action: action,
        bottomOffset: bottomOffset,
        duration: duration,
      ),
    );
}
