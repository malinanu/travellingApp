// Web sources under a Local Guide reply: when the guide searched the web
// (server/internal/http/guide_web_search.go), the pages its answer came
// from show as small tappable links, plus the Google searches it ran.

import 'package:flutter/material.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/theme/palette.dart';

class GuideWebSource {
  final String title;
  final Uri url;
  const GuideWebSource(this.title, this.url);
}

class GuideWebSources {
  final List<GuideWebSource> sources;
  final List<String> queries;
  const GuideWebSources({this.sources = const [], this.queries = const []});

  static const empty = GuideWebSources();

  bool get isEmpty => sources.isEmpty;

  /// From POST /guide/chat's `sources` and `webSearchQueries`, or a stored
  /// message's payload (`sources` / `searchQueries`). Only http(s) links
  /// are kept.
  static GuideWebSources parse(Object? sources, Object? queries) {
    final out = <GuideWebSource>[];
    for (final s in (sources is List ? sources : const [])) {
      if (s is! Map) continue;
      final url = Uri.tryParse((s['url'] as String? ?? '').trim());
      if (url == null || (url.scheme != 'https' && url.scheme != 'http') || url.host.isEmpty) continue;
      final title = (s['title'] as String? ?? '').trim();
      out.add(GuideWebSource(title.isEmpty ? url.host : title, url));
      if (out.length >= 5) break;
    }
    final qs = [
      for (final q in (queries is List ? queries : const []))
        if (q is String && q.trim().isNotEmpty) q.trim(),
    ].take(3).toList();
    return GuideWebSources(sources: out, queries: out.isEmpty ? const [] : qs);
  }

  static GuideWebSources fromPayload(Object? payload) =>
      payload is Map ? parse(payload['sources'], payload['searchQueries']) : empty;
}

Future<void> _openExternal(Uri url) => launchUrl(url, mode: LaunchMode.externalApplication);

/// The links shown under the guide's message.
class GuideSourceLinks extends StatelessWidget {
  final GuideWebSources sources;
  final Future<void> Function(Uri url) onOpen;
  const GuideSourceLinks({super.key, required this.sources, this.onOpen = _openExternal});

  @override
  Widget build(BuildContext context) {
    if (sources.isEmpty) return const SizedBox.shrink();
    final muted = Theme.of(context).colorScheme.onSurface.withValues(alpha: 0.6);
    return Padding(
      padding: const EdgeInsets.only(top: 6, left: 4, right: 24),
      child: Wrap(
        spacing: 6,
        runSpacing: 6,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          Text('Sources', style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w700, color: muted)),
          for (final s in sources.sources)
            _LinkChip(icon: Icons.public, label: s.title, onTap: () => onOpen(s.url)),
          for (final q in sources.queries)
            _LinkChip(
              icon: Icons.search,
              label: 'Google: $q',
              onTap: () => onOpen(Uri.https('www.google.com', '/search', {'q': q})),
            ),
        ],
      ),
    );
  }
}

class _LinkChip extends StatelessWidget {
  final IconData icon;
  final String label;
  final VoidCallback onTap;
  const _LinkChip({required this.icon, required this.label, required this.onTap});

  @override
  Widget build(BuildContext context) {
    return Semantics(
      link: true,
      label: label,
      child: InkWell(
        onTap: onTap,
        borderRadius: BorderRadius.circular(999),
        child: Container(
          constraints: const BoxConstraints(maxWidth: 220, minHeight: 28),
          padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 5),
          decoration: BoxDecoration(
            color: Theme.of(context).colorScheme.surface,
            borderRadius: BorderRadius.circular(999),
            border: Border.all(color: SpottoColors.line),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(icon, size: 13, color: SpottoColors.accent),
              const SizedBox(width: 4),
              Flexible(
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 11.5,
                    fontWeight: FontWeight.w600,
                    color: Theme.of(context).colorScheme.onSurface,
                    decoration: TextDecoration.underline,
                    decorationColor: SpottoColors.line,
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
