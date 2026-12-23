import 'package:flutter/material.dart';

import 'theme.dart';

/// Soft vertical alpha gradient along the top status-bar edge so scrolling
/// content fades smoothly into the canvas instead of clipping sharply.
class TopEdgeFade extends StatelessWidget {
  const TopEdgeFade({super.key});

  @override
  Widget build(BuildContext context) {
    final top = MediaQuery.paddingOf(context).top;
    final canvas = context.zero.canvas;
    const fadeTail = 28.0;
    final totalHeight = top + fadeTail;

    final stops = top > 0
        ? [
            0.0,
            (top * 0.72) / totalHeight,
            top / totalHeight,
            (top + fadeTail * 0.36) / totalHeight,
            (top + fadeTail * 0.72) / totalHeight,
            1.0,
          ]
        : const [0.0, 0.25, 0.55, 0.82, 1.0];
    final colors = top > 0
        ? [
            canvas,
            canvas,
            canvas.withValues(alpha: 0.92),
            canvas.withValues(alpha: 0.56),
            canvas.withValues(alpha: 0.18),
            canvas.withValues(alpha: 0.0),
          ]
        : [
            canvas.withValues(alpha: 0.92),
            canvas.withValues(alpha: 0.62),
            canvas.withValues(alpha: 0.28),
            canvas.withValues(alpha: 0.08),
            canvas.withValues(alpha: 0.0),
          ];

    return IgnorePointer(
      child: ExcludeSemantics(
        child: SizedBox(
          height: totalHeight,
          width: double.infinity,
          child: DecoratedBox(
            decoration: BoxDecoration(
              gradient: LinearGradient(
                begin: Alignment.topCenter,
                end: Alignment.bottomCenter,
                stops: stops,
                colors: colors,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Bottom clearance reserved for a floating overlay (such as the docked
/// mini-player card) so scrollable pages can scroll their final item cleanly
/// above the card while letting content remain visible around the card's edges.
class FloatingBottomInset extends InheritedWidget {
  const FloatingBottomInset({
    required this.bottom,
    required super.child,
    super.key,
  });

  final double bottom;

  static double of(BuildContext context) {
    return context
            .dependOnInheritedWidgetOfExactType<FloatingBottomInset>()
            ?.bottom ??
        0;
  }

  @override
  bool updateShouldNotify(FloatingBottomInset oldWidget) =>
      bottom != oldWidget.bottom;
}

class PageHeader extends StatelessWidget {
  const PageHeader({required this.title, this.subtitle, super.key});

  final String title;
  final String? subtitle;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(4, 12, 4, 16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Semantics(
            header: true,
            container: true,
            child: Text(
              title,
              style: TextStyle(
                fontSize: 30,
                height: 1.1,
                fontWeight: FontWeight.w800,
                letterSpacing: -0.5,
                color: context.zero.text,
              ),
            ),
          ),
          if (subtitle != null) ...[
            const SizedBox(height: 6),
            Text(
              subtitle!,
              style: TextStyle(
                color: context.zero.muted,
                height: 1.4,
                fontSize: 13,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

/// Section label above an [InsetGroup].
class GroupLabel extends StatelessWidget {
  const GroupLabel(this.text, {super.key});

  final String text;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      header: true,
      container: true,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(16, 4, 16, 8),
        child: Text(
          text,
          style: TextStyle(
            color: context.zero.muted,
            fontSize: 13,
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
    );
  }
}

class InsetGroup extends StatelessWidget {
  const InsetGroup({
    required this.children,
    this.dividerIndent = 56,
    super.key,
  });

  final List<Widget> children;

  /// Where row separators start; 56 lines up with text after a leading icon.
  final double dividerIndent;

  @override
  Widget build(BuildContext context) {
    return Material(
      color: context.zero.surface,
      borderRadius: BorderRadius.circular(20),
      clipBehavior: Clip.antiAlias,
      child: Column(
        children: [
          for (var i = 0; i < children.length; i++) ...[
            children[i],
            if (i != children.length - 1)
              Divider(height: 1, indent: dividerIndent),
          ],
        ],
      ),
    );
  }
}
