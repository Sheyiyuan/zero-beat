part of 'search_box.dart';

/// Search source filter. Changing it reruns a submitted search.
class SearchSourceChips extends ConsumerWidget {
  const SearchSourceChips({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final onlineSource = ref.watch(searchProvider.select((s) => s.source));
    final localActive = ref.watch(_localSearchProvider.select((s) => s.active));
    final selected = localActive ? 'local' : onlineSource;

    void onSelected(String value) {
      final draft = ref.read(_draftKeywordProvider).trim();
      final fallbackKeyword = draft.isNotEmpty
          ? draft
          : ref.read(searchProvider).keyword.trim();
      if (value == 'local') {
        ref.read(searchProvider.notifier).setKind(SearchKind.valueTrack);
        ref
            .read(_localSearchProvider.notifier)
            .setActive(true, keyword: fallbackKeyword);
        return;
      }
      final wasLocal = ref.read(_localSearchProvider).active;
      ref.read(_localSearchProvider.notifier).setActive(false);
      final notifier = ref.read(searchProvider.notifier);
      if (wasLocal) {
        notifier.setSource(value);
        if (fallbackKeyword.isNotEmpty) {
          if (fallbackKeyword != ref.read(searchProvider).keyword) {
            notifier.setKeyword(fallbackKeyword);
          }
          notifier.submit();
        }
      } else {
        notifier.setSource(value);
      }
    }

    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      child: Row(
        spacing: 8,
        children: [
          for (final (label, value) in [
            ('全部', ''),
            for (final source in ref.watch(sourceListProvider))
              if (source.has('search') && source.id != SourceID.valueLocal)
                (source.displayName, source.id.value),
            ('本机曲库', 'local'),
          ])
            _SourceChip(
              label: label,
              value: value,
              selected: selected,
              onSelected: onSelected,
            ),
        ],
      ),
    );
  }
}

class _SourceChip extends StatelessWidget {
  const _SourceChip({
    required this.label,
    required this.value,
    required this.selected,
    required this.onSelected,
  });

  final String label;
  final String value;
  final String selected;
  final ValueChanged<String> onSelected;

  @override
  Widget build(BuildContext context) {
    return ConstrainedBox(
      constraints: const BoxConstraints(minHeight: 48),
      child: ChoiceChip(
        avatar: value.isNotEmpty && value != 'local'
            ? BrandMark(source: value, size: 16)
            : value == 'local'
            ? Icon(AppIcons.local, size: 15, color: context.zero.muted)
            : null,
        labelPadding: const EdgeInsets.symmetric(horizontal: 4),
        padding: const EdgeInsets.symmetric(horizontal: 10),
        showCheckmark: false,
        label: Text(label),
        selected: selected == value,
        onSelected: (_) => onSelected(value),
      ),
    );
  }
}

/// Search content-type filter (songs / podcasts / episodes) for typed search.
class SearchKindChips extends ConsumerWidget {
  const SearchKindChips({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final selected = ref.watch(searchProvider.select((s) => s.kind));
    return SingleChildScrollView(
      scrollDirection: Axis.horizontal,
      child: Row(
        spacing: 8,
        children: [
          for (final (label, kind) in const [
            ('歌曲', SearchKind.valueTrack),
            ('播客', SearchKind.valueRadio),
            ('声音', SearchKind.valueProgram),
          ])
            MergeSemantics(
              child: Semantics(
                identifier: SemanticsIds.discoverSearchKind(kind.value),
                child: ChoiceChip(
                  visualDensity: VisualDensity.compact,
                  materialTapTargetSize: MaterialTapTargetSize.shrinkWrap,
                  labelPadding: const EdgeInsets.symmetric(horizontal: 6),
                  padding: const EdgeInsets.symmetric(horizontal: 8),
                  showCheckmark: false,
                  label: Text(label),
                  selected: selected == kind,
                  onSelected: (_) {
                    final notifier = ref.read(searchProvider.notifier);
                    final draft = ref.read(_draftKeywordProvider).trim();
                    final current = ref.read(searchProvider);
                    final keyword = draft.isNotEmpty
                        ? draft
                        : current.keyword.trim();
                    final alreadySubmitted = current.submitted;
                    notifier.setKind(kind);
                    if (!alreadySubmitted && keyword.isNotEmpty) {
                      if (keyword != ref.read(searchProvider).keyword) {
                        notifier.setKeyword(keyword);
                      }
                      notifier.submit();
                    }
                  },
                ),
              ),
            ),
        ],
      ),
    );
  }
}
