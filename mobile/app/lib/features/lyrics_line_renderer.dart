part of 'lyrics_page.dart';

int _lyricLineAt(List<LyricLine> lines, int offsetMs, int positionMs) {
  var current = -1;
  for (var i = 0; i < lines.length; i++) {
    if (lines[i].startMs + offsetMs <= positionMs) current = i;
  }
  return current;
}

double _lyricWordProgress(LyricWord word, int offsetMs, double posMs) {
  final start = word.startMs + offsetMs;
  if (word.durationMs <= 0) {
    return posMs >= start ? 1.0 : 0.0;
  }
  return ((posMs - start) / word.durationMs).clamp(0.0, 1.0);
}

int _lyricLineDurationMs(List<LyricLine> lines, int index) {
  final line = lines[index];
  final int rawDuration;
  if (line.endMs > line.startMs) {
    rawDuration = line.endMs - line.startMs;
  } else if (index + 1 < lines.length &&
      lines[index + 1].startMs > line.startMs) {
    rawDuration = lines[index + 1].startMs - line.startMs;
  } else {
    rawDuration = 4000;
  }
  return rawDuration.clamp(500, 15000);
}

class _LyricLineTile extends StatelessWidget {
  const _LyricLineTile({
    required this.lineKey,
    required this.index,
    required this.line,
    required this.lineDurationMs,
    required this.localOffsetMs,
    required this.livePosMs,
    required this.fallbackStyle,
    required this.isCurrent,
    required this.selecting,
    required this.isSelected,
    required this.showTranslation,
    required this.onTap,
    required this.onLongPress,
  });

  final GlobalKey lineKey;
  final int index;
  final LyricLine line;
  final int lineDurationMs;
  final int localOffsetMs;
  final ValueNotifier<double> livePosMs;
  final LyricFallbackStyle fallbackStyle;
  final bool isCurrent;
  final bool selecting;
  final bool isSelected;
  final bool showTranslation;
  final VoidCallback onTap;
  final VoidCallback onLongPress;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final baseColor = isCurrent
        ? scheme.primary
        : scheme.onSurface.withValues(alpha: selecting ? 0.72 : 0.44);
    final translationColor = isCurrent
        ? scheme.onSurface.withValues(alpha: 0.78)
        : scheme.onSurface.withValues(alpha: selecting ? 0.56 : 0.36);

    return MergeSemantics(
      key: lineKey,
      child: Semantics(
        identifier: SemanticsIds.lyricsLine(index),
        selected: selecting ? isSelected : isCurrent,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 2),
          child: Material(
            color: isSelected
                ? scheme.primaryContainer.withValues(alpha: 0.75)
                : Colors.transparent,
            borderRadius: BorderRadius.circular(14),
            child: InkWell(
              borderRadius: BorderRadius.circular(14),
              onTap: onTap,
              onLongPress: onLongPress,
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: 14,
                  vertical: 10,
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (selecting) ...[
                      Padding(
                        padding: const EdgeInsets.only(top: 3, right: 10),
                        child: Icon(
                          isSelected
                              ? Icons.check_circle_rounded
                              : Icons.radio_button_unchecked_rounded,
                          size: 20,
                          color: isSelected
                              ? scheme.primary
                              : scheme.onSurfaceVariant,
                        ),
                      ),
                    ],
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          _LyricLineText(
                            index: index,
                            line: line,
                            lineDurationMs: lineDurationMs,
                            localOffsetMs: localOffsetMs,
                            livePosMs: livePosMs,
                            fallbackStyle: fallbackStyle,
                            isCurrent: isCurrent,
                            selecting: selecting,
                            baseColor: baseColor,
                          ),
                          if (showTranslation &&
                              line.translation.trim().isNotEmpty) ...[
                            const SizedBox(height: 4),
                            Text(
                              line.translation,
                              style: TextStyle(
                                fontSize: isCurrent ? 15 : 14,
                                height: 1.4,
                                color: translationColor,
                              ),
                            ),
                          ],
                        ],
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _LyricLineText extends StatelessWidget {
  const _LyricLineText({
    required this.index,
    required this.line,
    required this.lineDurationMs,
    required this.localOffsetMs,
    required this.livePosMs,
    required this.fallbackStyle,
    required this.isCurrent,
    required this.selecting,
    required this.baseColor,
  });

  final int index;
  final LyricLine line;
  final int lineDurationMs;
  final int localOffsetMs;
  final ValueNotifier<double> livePosMs;
  final LyricFallbackStyle fallbackStyle;
  final bool isCurrent;
  final bool selecting;
  final Color baseColor;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final activeColor = scheme.primary;
    final dimColor = scheme.onSurface.withValues(alpha: 0.42);
    final textStyle = TextStyle(
      fontSize: isCurrent ? 22 : 17,
      height: 1.4,
      fontWeight: isCurrent ? FontWeight.w700 : FontWeight.w500,
      color: baseColor,
    );

    Widget content;
    if (isCurrent && !selecting) {
      // 1. Word-level YRC sweep (enabled unless plain mode is chosen).
      if (line.words.isNotEmpty &&
          fallbackStyle != LyricFallbackStyle.plain) {
        content = ValueListenableBuilder<double>(
          valueListenable: livePosMs,
          builder: (context, posMs, _) {
            return Text.rich(
              TextSpan(
                children: [
                  for (final word in line.words)
                    TextSpan(
                      text: word.text,
                      style: TextStyle(
                        color: Color.lerp(
                          dimColor,
                          activeColor,
                          Curves.easeOut.transform(
                            _lyricWordProgress(word, localOffsetMs, posMs),
                          ),
                        ),
                      ),
                    ),
                ],
              ),
              key: Key('lyric-yrc-line-$index'),
            );
          },
        );
      } else if (line.words.isEmpty &&
          fallbackStyle == LyricFallbackStyle.smoothFade) {
        // 2. Default plain-LRC fallback: smooth whole-line deepening into the
        // theme accent color proportional to line progress.
        final lineStart = line.startMs + localOffsetMs;
        final startColor = Color.lerp(
          scheme.onSurface.withValues(alpha: 0.52),
          activeColor,
          0.25,
        )!;
        content = ValueListenableBuilder<double>(
          valueListenable: livePosMs,
          builder: (context, posMs, _) {
            final t = ((posMs - lineStart) / lineDurationMs).clamp(0.0, 1.0);
            final color = Color.lerp(
              startColor,
              activeColor,
              Curves.easeOut.transform(t),
            );
            return Text(
              line.text,
              key: Key('lyric-fade-line-$index'),
              style: TextStyle(color: color),
            );
          },
        );
      } else if (line.words.isEmpty &&
          fallbackStyle == LyricFallbackStyle.lineSweep) {
        // 3. Optional plain-LRC fallback: per-character left-to-right sweep
        // that naturally tracks exact text width and wrapped multi-line flow.
        final lineStart = line.startMs + localOffsetMs;
        final chars = line.text.characters.toList(growable: false);
        content = chars.isEmpty
            ? Text(line.text)
            : ValueListenableBuilder<double>(
                valueListenable: livePosMs,
                builder: (context, posMs, _) {
                  final t = ((posMs - lineStart) / lineDurationMs).clamp(
                    0.0,
                    1.0,
                  );
                  const feather = 2.2;
                  final total = chars.length.toDouble();
                  final head = t * (total + feather);
                  return Text.rich(
                    TextSpan(
                      children: [
                        for (var i = 0; i < chars.length; i++)
                          TextSpan(
                            text: chars[i],
                            style: TextStyle(
                              color: Color.lerp(
                                dimColor,
                                activeColor,
                                ((head - i) / feather).clamp(0.0, 1.0),
                              ),
                            ),
                          ),
                      ],
                    ),
                    key: Key('lyric-sweep-line-$index'),
                  );
                },
              );
      } else {
        content = Text(line.text);
      }
    } else {
      content = Text(line.text);
    }

    // Keep AnimatedDefaultTextStyle permanently at the outer level so fontSize
    // and fontWeight always animate smoothly when switching active lines.
    return AnimatedDefaultTextStyle(
      duration: Duration(
        milliseconds: fallbackStyle == LyricFallbackStyle.plain ? 140 : 260,
      ),
      curve: fallbackStyle == LyricFallbackStyle.plain
          ? Curves.linear
          : Curves.easeOutCubic,
      style: textStyle,
      child: content,
    );
  }
}

class _LyricsScrollList extends StatelessWidget {
  const _LyricsScrollList({
    required this.controller,
    required this.lines,
    required this.lineKeys,
    required this.localOffsetMs,
    required this.livePosMs,
    required this.fallbackStyle,
    required this.currentLine,
    required this.selecting,
    required this.selectedIndices,
    required this.showTranslation,
    required this.onScrollNotification,
    required this.onTapLine,
    required this.onLongPressLine,
  });

  final ScrollController controller;
  final List<LyricLine> lines;
  final List<GlobalKey> lineKeys;
  final int localOffsetMs;
  final ValueNotifier<double> livePosMs;
  final LyricFallbackStyle fallbackStyle;
  final int currentLine;
  final bool selecting;
  final Set<int> selectedIndices;
  final bool showTranslation;
  final NotificationListenerCallback<ScrollNotification> onScrollNotification;
  final void Function(int index, LyricLine line) onTapLine;
  final ValueChanged<int> onLongPressLine;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final topPad = (constraints.maxHeight * 0.18).clamp(32.0, 120.0);
        final bottomPad = (constraints.maxHeight * 0.35).clamp(120.0, 240.0);
        return ShaderMask(
          shaderCallback: (bounds) => const LinearGradient(
            begin: Alignment.topCenter,
            end: Alignment.bottomCenter,
            stops: [0.0, 0.08, 0.88, 1.0],
            colors: [
              Colors.transparent,
              Colors.black,
              Colors.black,
              Colors.transparent,
            ],
          ).createShader(bounds),
          blendMode: BlendMode.dstIn,
          child: NotificationListener<ScrollNotification>(
            onNotification: onScrollNotification,
            child: SingleChildScrollView(
              controller: controller,
              padding: EdgeInsets.fromLTRB(0, topPad, 0, bottomPad),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (var index = 0; index < lines.length; index++)
                    _LyricLineTile(
                      lineKey: lineKeys[index],
                      index: index,
                      line: lines[index],
                      lineDurationMs: _lyricLineDurationMs(lines, index),
                      localOffsetMs: localOffsetMs,
                      livePosMs: livePosMs,
                      fallbackStyle: fallbackStyle,
                      isCurrent: index == currentLine,
                      selecting: selecting,
                      isSelected: selecting && selectedIndices.contains(index),
                      showTranslation: showTranslation,
                      onTap: () => onTapLine(index, lines[index]),
                      onLongPress: () => onLongPressLine(index),
                    ),
                ],
              ),
            ),
          ),
        );
      },
    );
  }
}
