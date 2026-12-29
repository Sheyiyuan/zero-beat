part of 'tag_filter_page.dart';

class _CompactFilterChip extends StatelessWidget {
  const _CompactFilterChip({
    required this.label,
    required this.selected,
    required this.onSelected,
    super.key,
  });

  final String label;
  final bool selected;
  final ValueChanged<bool> onSelected;

  @override
  Widget build(BuildContext context) {
    return FilterChip(
      visualDensity: VisualDensity.compact,
      materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
      padding: const EdgeInsets.symmetric(horizontal: 6),
      labelPadding: const EdgeInsets.symmetric(horizontal: 2),
      showCheckmark: false,
      label: Text(
        label,
        style: TextStyle(
          fontSize: 12.5,
          fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
          color: selected ? context.zero.accent : context.zero.text,
        ),
      ),
      selected: selected,
      onSelected: onSelected,
    );
  }
}

/// Compact semantic metadata rendered beneath a [SongTile]: up to 4 tag pills,
/// 1-2 line AI summary, and highlighted lyric snippet when lyrics matched.
class SemanticHitMeta extends StatelessWidget {
  const SemanticHitMeta({
    required this.hit,
    this.query = '',
    this.selectedTags = const <String>{},
    this.onTapTag,
    super.key,
  });

  final SemanticSearchHit hit;
  final String query;
  final Set<String> selectedTags;
  final ValueChanged<String>? onTapTag;

  @override
  Widget build(BuildContext context) {
    final visibleTags = hit.tags.take(4).toList(growable: false);
    final summary = hit.summary.trim();
    final showLyric =
        hit.matchedFields.contains('lyrics') &&
        hit.lyricSnippet.trim().isNotEmpty;
    if (visibleTags.isEmpty && summary.isEmpty && !showLyric) {
      return const SizedBox.shrink();
    }

    return Padding(
      padding: const EdgeInsets.fromLTRB(76, 0, 16, 10),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          if (visibleTags.isNotEmpty)
            Wrap(
              spacing: 6,
              runSpacing: 4,
              children: [
                for (final tag in visibleTags)
                  _ResultTagPill(
                    tag: tag,
                    selected: selectedTags.contains(tag),
                    onTap: onTapTag == null ? null : () => onTapTag!(tag),
                  ),
              ],
            ),
          if (summary.isNotEmpty) ...[
            if (visibleTags.isNotEmpty) const SizedBox(height: 5),
            Text(
              summary,
              key: ValueKey('semantic-summary-${hit.song.id}'),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 12,
                height: 1.4,
                color: context.zero.muted,
              ),
            ),
          ],
          if (showLyric) ...[
            if (visibleTags.isNotEmpty || summary.isNotEmpty)
              const SizedBox(height: 5),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
              decoration: BoxDecoration(
                color: context.zero.surfaceMuted,
                borderRadius: BorderRadius.circular(8),
              ),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: Icon(
                      AppIcons.lyrics,
                      size: 12,
                      color: context.zero.accent,
                    ),
                  ),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text.rich(
                      _highlightLyricSnippet(
                        hit.lyricSnippet.trim(),
                        query,
                        baseStyle: TextStyle(
                          fontSize: 11.5,
                          height: 1.35,
                          color: context.zero.muted,
                        ),
                        highlightStyle: TextStyle(
                          fontSize: 11.5,
                          height: 1.35,
                          fontWeight: FontWeight.w600,
                          color: context.zero.accent,
                        ),
                      ),
                      key: ValueKey('semantic-lyric-${hit.song.id}'),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                ],
              ),
            ),
          ],
        ],
      ),
    );
  }
}

class _ResultTagPill extends StatelessWidget {
  const _ResultTagPill({
    required this.tag,
    required this.selected,
    this.onTap,
  });

  final String tag;
  final bool selected;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final pill = DecoratedBox(
      decoration: BoxDecoration(
        color: selected ? context.zero.accentSoft : context.zero.surfaceMuted,
        borderRadius: BorderRadius.circular(6),
      ),
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
        child: Text(
          tag,
          style: TextStyle(
            fontSize: 11,
            fontWeight: selected ? FontWeight.w600 : FontWeight.w500,
            color: selected ? context.zero.accent : context.zero.muted,
            height: 1.3,
          ),
        ),
      ),
    );
    if (onTap == null) return pill;
    return Material(
      type: MaterialType.transparency,
      child: InkWell(
        borderRadius: BorderRadius.circular(6),
        onTap: onTap,
        child: pill,
      ),
    );
  }
}

TextSpan _highlightLyricSnippet(
  String text,
  String query, {
  required TextStyle baseStyle,
  required TextStyle highlightStyle,
}) {
  final needle = query.trim();
  if (needle.isEmpty) {
    return TextSpan(text: text, style: baseStyle);
  }
  final lowerText = text.toLowerCase();
  final lowerNeedle = needle.toLowerCase();
  final spans = <InlineSpan>[];
  var cursor = 0;
  while (cursor < text.length) {
    final match = lowerText.indexOf(lowerNeedle, cursor);
    if (match < 0) {
      spans.add(TextSpan(text: text.substring(cursor), style: baseStyle));
      break;
    }
    if (match > cursor) {
      spans.add(
        TextSpan(text: text.substring(cursor, match), style: baseStyle),
      );
    }
    spans.add(
      TextSpan(
        text: text.substring(match, match + needle.length),
        style: highlightStyle,
      ),
    );
    cursor = match + needle.length;
  }
  return TextSpan(children: spans, style: baseStyle);
}
