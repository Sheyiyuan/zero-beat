import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../app/chrome.dart';
import '../app/icons.dart';
import '../app/semantics_ids.dart';
import '../app/theme.dart';
import '../features/content_pages.dart';
import '../features/navigation.dart';
import '../shared/search_box.dart';

class DiscoverPage extends ConsumerWidget {
  const DiscoverPage({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return NotificationListener<ScrollNotification>(
      onNotification: (notification) {
        if (notification.metrics.extentAfter < 280) {
          loadMoreSearchResultsIfNeeded(ref);
        }
        return false;
      },
      child: ListView(
        padding: const EdgeInsets.fromLTRB(20, 12, 20, 24),
        children: [
          const PageHeader(title: '发现', subtitle: '搜索哔哩哔哩、网易云与本机歌曲。'),
          const SearchBox(semanticIdentifier: SemanticsIds.discoverSearch),
          const SizedBox(height: 12),
          const SearchBody(),
          const SizedBox(height: 12),
          const GroupLabel('继续浏览'),
          InsetGroup(
            children: [
              MergeSemantics(
                child: Semantics(
                  identifier: SemanticsIds.discoverRadio,
                  child: ListTile(
                    title: const Row(
                      children: [
                        Flexible(
                          child: Text(
                            '电台与公开主页',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                          ),
                        ),
                        SizedBox(width: 8),
                        _BetaMark(),
                      ],
                    ),
                    subtitle: const Text('电台、歌手和用户的公开内容'),
                    leading: const Icon(AppIcons.podcast),
                    trailing: const Icon(AppIcons.chevronRight, size: 18),
                    onTap: () =>
                        openFeature(context, '发现与电台', const BrowseRootsBody()),
                  ),
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _BetaMark extends StatelessWidget {
  const _BetaMark();

  @override
  Widget build(BuildContext context) {
    final color = context.zero.warning;
    return Semantics(
      label: 'Beta，未完成',
      container: true,
      child: ExcludeSemantics(
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: color.withValues(alpha: 0.14),
            borderRadius: BorderRadius.circular(4),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
            child: Text(
              'Beta',
              style: TextStyle(
                color: color,
                fontSize: 11,
                fontWeight: FontWeight.w700,
                height: 1.3,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
