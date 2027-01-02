// The app's one search: places, audio guides, stories, guides and tips in
// one list. "Sigiriya" finds the rock and every guide about it; "Sigiriya
// audio guide" puts the audio guides first (the server reads the intent
// words). One sponsored result may lead the list, always labelled.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/api/api_client.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/verified_badge.dart';
import '../../../core_engine/discovery_slots.dart';
import '../../../data/catalog/discovery.dart';
import '../../../data/models/ads.dart';
import '../../../data/models/content.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/ads_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../ads/ad_tile.dart';
import '../place_detail/business_drawer.dart';
import '../stories/story_paywall.dart';
import 'package:spotto/core/widgets/stagger_in.dart';
import 'package:spotto/core/widgets/load_states.dart';

/// What GET /search returned for one query.
class SearchResults {
  final List<String> placeIds;

  /// The found places in full. The server sends them because a place found
  /// by meaning (AI search) may sit on a page of the spot list the app
  /// hasn't loaded. Older servers send none, and the screen then shows only
  /// the places it has loaded.
  final List<Place> placeItems;
  final List<ContentItem> content;
  final List<String> types;
  const SearchResults({
    this.placeIds = const [],
    this.placeItems = const [],
    this.content = const [],
    this.types = const [],
  });

  factory SearchResults.fromJson(Map<String, dynamic> j) => SearchResults(
        placeIds: [for (final v in (j['places'] as List? ?? const [])) if (v is String) v],
        placeItems: [
          for (final v in (j['placeItems'] as List? ?? const []))
            if (v is Map<String, dynamic>) ?_placeOrNull(v),
        ],
        content: [
          for (final v in (j['content'] as List? ?? const []))
            if (v is Map<String, dynamic>) ContentItem.fromJson(v),
        ],
        types: [for (final v in (j['types'] as List? ?? const [])) if (v is String) v],
      );
}

Place? _placeOrNull(Map<String, dynamic> j) {
  try {
    return Place.fromJson(j);
  } catch (_) {
    return null; // one odd place mustn't hide the rest
  }
}

/// Searches places and content, nearest regions first when the position is
/// known (it's never waited on).
final searchProvider = FutureProvider.autoDispose.family<SearchResults, String>((ref, q) async {
  if (q.trim().isEmpty) return const SearchResults();
  final pos = ref.read(devicePositionProvider).value;
  final granted = pos != null && pos.$2 == DeviceLocationResult.granted;
  final res = await ref.read(apiProvider).dio.get('/search', queryParameters: {
    'q': q.trim(),
    if (granted) 'lat': pos.$1.lat,
    if (granted) 'lng': pos.$1.lng,
  });
  return SearchResults.fromJson(Map<String, dynamic>.from(res.data as Map));
});

const _kRecentKey = 'search_recent';
const _kMaxRecent = 8;

/// Quick searches shown before anything is typed, until the admin's list
/// (discovery) arrives.
const kSearchSuggestions = [
  (label: 'Audio guides', query: 'audio guides', icon: Icons.headphones_rounded),
  (label: 'Stories', query: 'stories', icon: Icons.auto_stories_rounded),
  (label: 'Itineraries', query: 'itinerary', icon: Icons.route_rounded),
  (label: 'Tips', query: 'tips', icon: Icons.lightbulb_outline_rounded),
  (label: 'Sigiriya', query: 'Sigiriya', icon: Icons.landscape_rounded),
  (label: 'Galle', query: 'Galle', icon: Icons.fort_rounded),
  (label: 'Kandy', query: 'Kandy', icon: Icons.temple_buddhist_rounded),
  (label: 'Ella', query: 'Ella', icon: Icons.terrain_rounded),
];

class SearchScreen extends ConsumerStatefulWidget {
  const SearchScreen({super.key, this.initialQuery = ''});
  final String initialQuery;

  @override
  ConsumerState<SearchScreen> createState() => _SearchScreenState();
}

class _SearchScreenState extends ConsumerState<SearchScreen> {
  late final _field = TextEditingController(text: widget.initialQuery);
  final _focus = FocusNode();
  Timer? _debounce;
  late String _query = widget.initialQuery.trim();

  @override
  void initState() {
    super.initState();
    if (_query.isEmpty) WidgetsBinding.instance.addPostFrameCallback((_) => _focus.requestFocus());
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _field.dispose();
    _focus.dispose();
    super.dispose();
  }

  void _onChanged(String v) {
    setState(() {}); // the clear button
    _debounce?.cancel();
    _debounce = Timer(const Duration(milliseconds: 300), () {
      if (mounted) setState(() => _query = v.trim());
    });
  }

  void _run(String q) {
    _debounce?.cancel();
    _field.text = q;
    _field.selection = TextSelection.collapsed(offset: q.length);
    setState(() => _query = q.trim());
    _remember(q);
  }

  List<String> _recent() {
    final raw = ref.read(localStoreProvider).getJsonList(_kRecentKey) ?? const [];
    return [for (final v in raw) if (v is String && v.isNotEmpty) v];
  }

  void _remember(String q) {
    q = q.trim();
    if (q.length < 2) return;
    final next = [q, ..._recent().where((r) => r.toLowerCase() != q.toLowerCase())].take(_kMaxRecent).toList();
    ref.read(localStoreProvider).setJsonList(_kRecentKey, next);
  }

  Future<void> _clearRecent() async {
    await ref.read(localStoreProvider).remove(_kRecentKey);
    if (mounted) setState(() {});
  }

  void _openPlace(Place place) {
    _remember(_query);
    showBusinessDrawer(context, place, source: PlaceEventSource.search);
  }

  void _openStory(ContentItem item) {
    _remember(_query);
    context.push('/story/${Uri.encodeComponent(item.id)}');
  }

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        backgroundColor: SpottoColors.sand,
        surfaceTintColor: Colors.transparent,
        titleSpacing: 0,
        title: Padding(
          padding: const EdgeInsets.only(right: 12),
          child: TextField(
            key: const Key('search_field'),
            controller: _field,
            focusNode: _focus,
            textInputAction: TextInputAction.search,
            onChanged: _onChanged,
            onSubmitted: _run,
            decoration: InputDecoration(
              hintText: 'Places, audio guides, stories…',
              prefixIcon: const Icon(Icons.search_rounded),
              suffixIcon: _field.text.isEmpty
                  ? null
                  : IconButton(
                      tooltip: 'Clear',
                      icon: const Icon(Icons.close_rounded),
                      onPressed: () {
                        _field.clear();
                        _onChanged('');
                        _focus.requestFocus();
                      },
                    ),
              filled: true,
              fillColor: Colors.white,
              isDense: true,
              border: OutlineInputBorder(borderRadius: BorderRadius.circular(999), borderSide: BorderSide.none),
            ),
          ),
        ),
      ),
      body: _query.isEmpty ? _idle() : _results(_query),
    );
  }

  Widget _idle() {
    final text = Theme.of(context).textTheme;
    final recent = _recent();
    final managed = ref.watch(discoverySlotProvider(DiscoverySlot.searchSuggestion));
    final lang = ref.watch(discoveryLanguageProvider);
    final suggestions = managed == null
        ? kSearchSuggestions
        : [
            for (final it in managed)
              (label: it.labelFor(lang), query: it.searchQuery, icon: discoveryIcon(it.icon)),
          ];
    return ListView(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
      children: [
        if (suggestions.isNotEmpty) ...[
          Text('Try', style: text.labelLarge?.copyWith(color: SpottoColors.muted)),
          const SizedBox(height: 8),
        ],
        Wrap(spacing: 8, runSpacing: 8, children: [
          for (final s in suggestions)
            ActionChip(
              avatar: Icon(s.icon, size: 16, color: SpottoColors.accent),
              label: Text(s.label),
              backgroundColor: Colors.white,
              side: const BorderSide(color: SpottoColors.line),
              shape: const StadiumBorder(),
              onPressed: () => _run(s.query),
            ),
        ]),
        if (recent.isNotEmpty) ...[
          const SizedBox(height: 20),
          Row(children: [
            Expanded(child: Text('Recent', style: text.labelLarge?.copyWith(color: SpottoColors.muted))),
            TextButton(onPressed: _clearRecent, child: const Text('Clear')),
          ]),
          for (final r in recent)
            ListTile(
              contentPadding: EdgeInsets.zero,
              leading: const Icon(Icons.history_rounded, color: SpottoColors.muted),
              title: Text(r),
              onTap: () => _run(r),
            ),
        ],
      ],
    );
  }

  Widget _results(String q) {
    final results = ref.watch(searchProvider(q));
    final ads = ref.watch(adsProvider((placement: AdPlacement.search, q: q, limit: 1))).value ?? const <Ad>[];
    final hidden = ref.watch(hiddenAdsProvider);
    final ad = ads.where((a) => !hidden.contains(a.campaignId)).firstOrNull;

    return switch (results) {
      AsyncError(:final error) => _Message(
          icon: Icons.cloud_off_rounded,
          title: "Search couldn't load.",
          body: ApiClient.errorMessage(error),
          action: TextButton(onPressed: () => ref.invalidate(searchProvider(q)), child: const Text('Try again')),
        ),
      AsyncData(:final value) => _list(q, value, ad),
      _ => const PlaceholderList(),
    };
  }

  Widget _list(String q, SearchResults r, Ad? ad) {
    // Loaded spots first (they carry this session's vibe and saved state),
    // then the places the search sent in full.
    final byId = {
      for (final p in r.placeItems) p.id: p,
      for (final p in ref.watch(placesProvider)) p.id: p,
    };
    final places = [for (final id in r.placeIds) if (byId[id] != null) byId[id]!];
    // "Sigiriya audio guide" asked for content: show it before places.
    final contentFirst = r.types.isNotEmpty;

    final sections = <Widget>[];
    void placesSection() {
      if (places.isEmpty) return;
      sections.add(const _SectionLabel('Places'));
      for (final p in places.take(8)) {
        sections.add(_PlaceRow(key: ValueKey('search_place_${p.id}'), place: p, onTap: () => _openPlace(p)));
      }
      sections.add(const SizedBox(height: 12));
    }

    void contentSection() {
      if (r.content.isEmpty) return;
      sections.add(const _SectionLabel('Audio guides & stories'));
      for (final item in r.content) {
        sections.add(StoryResultRow(
          key: ValueKey('search_story_${item.id}'),
          item: item,
          onTap: () => _openStory(item),
        ));
      }
      sections.add(const SizedBox(height: 12));
    }

    if (ad != null) {
      sections.add(Padding(
        padding: const EdgeInsets.only(bottom: 14),
        child: AdTile(key: ValueKey('search_ad_${ad.campaignId}'), ad: ad, compact: true),
      ));
    }
    if (contentFirst) {
      contentSection();
      placesSection();
    } else {
      placesSection();
      contentSection();
    }
    if (places.isEmpty && r.content.isEmpty) {
      sections.add(_Message(
        icon: Icons.search_off_rounded,
        title: 'Nothing for "$q" yet.',
        body: 'Try an area or a place name, like Nugegoda or Colombo 7.',
      ));
    }
    return ListView(
      key: const Key('search_results'),
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 32),
      keyboardDismissBehavior: ScrollViewKeyboardDismissBehavior.onDrag,
      children: [for (var i = 0; i < sections.length; i++) StaggerIn(index: i, child: sections[i])],
    );
  }
}

class _PlaceRow extends StatelessWidget {
  const _PlaceRow({super.key, required this.place, required this.onTap});
  final Place place;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final sub = [
      if (place.type.isNotEmpty) place.type,
      if (place.region.isNotEmpty) place.region,
      if (place.distance.isNotEmpty) place.distance,
    ].join(' · ');
    return ListTile(
      contentPadding: EdgeInsets.zero,
      onTap: onTap,
      leading: Container(
        width: 44,
        height: 44,
        decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(12)),
        child: const Icon(Icons.place_rounded, color: SpottoColors.accent),
      ),
      title: Row(
        children: [
          Flexible(child: Text(place.name, style: text.titleSmall, maxLines: 1, overflow: TextOverflow.ellipsis)),
          if (place.verified) ...[const SizedBox(width: 4), const VerifiedBadge(compact: true)],
        ],
      ),
      subtitle: sub.isEmpty ? null : Text(sub, maxLines: 1, overflow: TextOverflow.ellipsis),
      trailing: place.deal.active
          ? const Icon(Icons.local_offer_rounded, size: 18, color: SpottoColors.sun)
          : null,
    );
  }
}

class _SectionLabel extends StatelessWidget {
  const _SectionLabel(this.label);
  final String label;

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 4, top: 4),
        child: Text(label.toUpperCase(),
            style: Theme.of(context).textTheme.labelSmall?.copyWith(color: SpottoColors.muted, letterSpacing: 1.1)),
      );
}

class _Message extends StatelessWidget {
  const _Message({required this.icon, required this.title, required this.body, this.action});
  final IconData icon;
  final String title;
  final String body;
  final Widget? action;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 32, horizontal: 12),
      child: Column(mainAxisSize: MainAxisSize.min, children: [
        Icon(icon, size: 40, color: SpottoColors.muted),
        const SizedBox(height: 10),
        Text(title, style: text.titleMedium, textAlign: TextAlign.center),
        const SizedBox(height: 4),
        Text(body, style: text.bodyMedium?.copyWith(color: SpottoColors.muted), textAlign: TextAlign.center),
        if (action != null) ...[const SizedBox(height: 8), action!],
      ]),
    );
  }
}
