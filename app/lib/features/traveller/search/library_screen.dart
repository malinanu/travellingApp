// "My guides": the paid audio guides and stories this traveller has
// unlocked, from the profile screen.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/api/api_client.dart';
import '../../../core/theme/palette.dart';
import '../../../data/repositories/content_repository.dart';
import '../stories/story_paywall.dart' show StoryResultRow;
import 'package:spotto/core/widgets/stagger_in.dart';
import 'package:spotto/core/widgets/load_states.dart';

class LibraryScreen extends ConsumerWidget {
  const LibraryScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final lib = ref.watch(libraryProvider);
    Widget centred(List<Widget> children) => Center(
          child: Padding(
            padding: const EdgeInsets.all(32),
            child: Column(mainAxisSize: MainAxisSize.min, children: children),
          ),
        );
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: const Text('My guides'),
        backgroundColor: SpottoColors.sand,
        surfaceTintColor: Colors.transparent,
      ),
      body: switch (lib) {
        AsyncData(:final value) when value.isEmpty => centred([
            const Icon(Icons.headphones_rounded, size: 40, color: SpottoColors.muted),
            const SizedBox(height: 10),
            Text('No guides yet.', style: text.titleMedium),
            const SizedBox(height: 4),
            Text('Guides and stories you unlock show up here.',
                style: text.bodyMedium?.copyWith(color: SpottoColors.muted), textAlign: TextAlign.center),
            const SizedBox(height: 12),
            FilledButton(
              onPressed: () => context.push('/t/search?q=${Uri.encodeQueryComponent('audio guides')}'),
              child: const Text('Find audio guides'),
            ),
          ]),
        AsyncData(:final value) => RefreshIndicator(
            onRefresh: () => ref.refresh(libraryProvider.future),
            child: ListView(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
              children: [
                for (final (i, item) in value.indexed)
                  StaggerIn(
                    index: i,
                    child: StoryResultRow(
                      key: ValueKey('library_${item.id}'),
                      item: item,
                      onTap: () => context.push('/story/${Uri.encodeComponent(item.id)}'),
                    ),
                  ),
              ],
            ),
          ),
        AsyncError(:final error) => centred([
            const Icon(Icons.cloud_off_rounded, size: 40, color: SpottoColors.muted),
            const SizedBox(height: 10),
            Text(ApiClient.errorMessage(error), textAlign: TextAlign.center),
            TextButton(onPressed: () => ref.invalidate(libraryProvider), child: const Text('Try again')),
          ]),
        _ => const PlaceholderList(),
      },
    );
  }
}
