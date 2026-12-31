import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_svg/flutter_svg.dart';
import 'package:zero_beat_core/zero_beat_core.dart';

import '../app/theme.dart';
import 'sources.dart';

class BrandMark extends StatelessWidget {
  const BrandMark({
    required this.source,
    this.size = 18,
    this.color,
    this.excludeFromSemantics = false,
    super.key,
  });

  final String source;
  final double size;
  final Color? color;
  final bool excludeFromSemantics;

  static final _assets = AssetManifest.loadFromAssetBundle(
    rootBundle,
  ).then((manifest) => manifest.listAssets().toSet());

  static Color? accent(BuildContext context, String source) {
    final hex =
        SourceScope.lookup(context, SourceID(source))?.brand.accentHex ?? '';
    if (!RegExp(r'^#?[0-9a-fA-F]{6}$').hasMatch(hex)) return null;
    return Color(0xff000000 | int.parse(hex.replaceFirst('#', ''), radix: 16));
  }

  @override
  Widget build(BuildContext context) {
    final info = SourceScope.lookup(context, SourceID(source));
    final brand = info?.brand;
    final tint = color ?? accent(context, source) ?? context.zero.accent;
    final filter = ColorFilter.mode(tint, BlendMode.srcIn);
    final badge = [
      brand?.badgeText,
      info?.mark,
      source.characters.take(1).toString(),
      '?',
    ].whereType<String>().firstWhere((s) => s.trim().isNotEmpty);
    Widget fallback() => DecoratedBox(
      decoration: BoxDecoration(
        color: tint.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(size * 0.22),
      ),
      child: Padding(
        padding: EdgeInsets.all(size * 0.09),
        child: FittedBox(
          child: Text(
            badge,
            style: TextStyle(color: tint, fontWeight: FontWeight.w700),
          ),
        ),
      ),
    );

    Widget inline() => brand == null || brand.iconSvg.trim().isEmpty
        ? fallback()
        : SvgPicture.string(
            brand.iconSvg,
            colorFilter: filter,
            errorBuilder: (_, _, _) => fallback(),
          );

    final key = brand?.iconKey ?? '';
    final path = 'assets/brands/$key.svg';
    return Semantics(
      excludeSemantics: true,
      label: excludeFromSemantics ? null : info?.displayName ?? source,
      child: SizedBox.square(
        dimension: size,
        child: !RegExp(r'^[a-zA-Z0-9_-]+$').hasMatch(key)
            ? inline()
            : FutureBuilder<Set<String>>(
                future: _assets,
                builder: (context, assets) =>
                    assets.data?.contains(path) == true
                    ? SvgPicture.asset(
                        path,
                        colorFilter: filter,
                        errorBuilder: (_, _, _) => inline(),
                      )
                    : inline(),
              ),
      ),
    );
  }
}
