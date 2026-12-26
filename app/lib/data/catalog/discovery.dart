// Discovery merchandising: the "What's the plan today?" options, the quick
// searches on the search screen and the Local Guide's prompt chips, which
// admins edit, schedule and area-target (GET /api/v1/discovery, see
// server/internal/http/discovery.go). The screens keep their bundled lists
// as the fallback when no list has arrived yet.
//
// The server sends the same list to everyone; each item carries its dates
// (Sri Lanka calendar days) and target areas, and [DiscoveryFeed.visible]
// decides what this traveller sees today, where they are.

import 'dart:math' as math;

import 'package:flutter/material.dart';

/// The four lists.
enum DiscoverySlot {
  todaysPlan('todays_plan'),
  searchSuggestion('search_suggestion'),
  guidePrompt('guide_prompt'),
  guidePromptRainy('guide_prompt_rainy');

  final String wire;
  const DiscoverySlot(this.wire);
}

/// An area an item is limited to, with its centre.
class DiscoveryArea {
  final String id;
  final double lat;
  final double lng;
  final double radiusKm;

  const DiscoveryArea({required this.id, required this.lat, required this.lng, required this.radiusKm});

  static DiscoveryArea? tryParse(Object? j) {
    if (j is! Map) return null;
    final id = j['id'], lat = j['lat'], lng = j['lng'], r = j['radiusKm'];
    if (id is! String || lat is! num || lng is! num || r is! num || r <= 0) return null;
    return DiscoveryArea(id: id, lat: lat.toDouble(), lng: lng.toDouble(), radiusKm: r.toDouble());
  }

  bool contains(double lat, double lng) => _haversineKm(lat, lng, this.lat, this.lng) <= radiusKm;
}

double _haversineKm(double lat1, double lng1, double lat2, double lng2) {
  const r = 6371.0;
  const rad = math.pi / 180;
  final dLat = (lat2 - lat1) * rad;
  final dLng = (lng2 - lng1) * rad;
  final a = math.sin(dLat / 2) * math.sin(dLat / 2) +
      math.cos(lat1 * rad) * math.cos(lat2 * rad) * math.sin(dLng / 2) * math.sin(dLng / 2);
  return 2 * r * math.asin(math.sqrt(a));
}

/// One entry of a list.
class DiscoveryItem {
  final String key;
  final String label;
  final String subtitle;
  final String icon;

  /// What a quick search searches for, or the phrase a typed plan runs;
  /// empty means the label.
  final String query;

  /// The built-in plan whose matching a Today's-plan option reuses.
  final String? moment;

  /// Extra keywords a typed plan adds to its phrase.
  final List<String> tags;

  /// Inclusive days, "2027-01-13"; null is open-ended.
  final String? startsOn;
  final String? endsOn;

  /// Empty: everywhere.
  final List<DiscoveryArea> areas;

  /// Language code -> {label, subtitle}.
  final Map<String, ({String label, String subtitle})> translations;

  /// Ships with the app and hasn't been edited: the app's own (translated)
  /// wording and icon apply.
  final bool builtIn;
  final bool edited;

  const DiscoveryItem({
    required this.key,
    required this.label,
    this.subtitle = '',
    this.icon = '',
    this.query = '',
    this.moment,
    this.tags = const [],
    this.startsOn,
    this.endsOn,
    this.areas = const [],
    this.translations = const {},
    this.builtIn = false,
    this.edited = false,
  });

  bool get untouchedBuiltIn => builtIn && !edited;

  bool get scheduled => startsOn != null || endsOn != null;

  static DiscoveryItem? tryParse(Object? j) {
    if (j is! Map) return null;
    final key = j['key'], label = j['label'];
    if (key is! String || key.isEmpty || label is! String || label.isEmpty) return null;
    String str(String k) => j[k] is String ? j[k] as String : '';
    String? date(String k) => j[k] is String && (j[k] as String).length == 10 ? j[k] as String : null;
    final areasRaw = j['areas'] is List ? j['areas'] as List : const [];
    final areas = [for (final a in areasRaw) ?DiscoveryArea.tryParse(a)];
    // Targeted at areas none of which parse: show it nowhere, not everywhere.
    if (areasRaw.isNotEmpty && areas.isEmpty) return null;
    final tr = <String, ({String label, String subtitle})>{};
    if (j['translations'] is Map) {
      (j['translations'] as Map).forEach((lang, t) {
        if (lang is String && t is Map && t['label'] is String && (t['label'] as String).isNotEmpty) {
          tr[lang] = (label: t['label'] as String, subtitle: t['subtitle'] is String ? t['subtitle'] as String : '');
        }
      });
    }
    return DiscoveryItem(
      key: key,
      label: label,
      subtitle: str('subtitle'),
      icon: str('icon'),
      query: str('query'),
      moment: str('moment').isEmpty ? null : str('moment'),
      tags: [for (final t in (j['tags'] is List ? j['tags'] as List : const [])) if (t is String && t.isNotEmpty) t],
      startsOn: date('startsOn'),
      endsOn: date('endsOn'),
      areas: areas,
      translations: tr,
      builtIn: j['builtIn'] == true,
      edited: j['edited'] == true,
    );
  }

  /// The label in [lang], else the admin's English one.
  String labelFor(String lang) => translations[lang]?.label ?? label;

  String subtitleFor(String lang) {
    final t = translations[lang];
    return t != null && t.subtitle.isNotEmpty ? t.subtitle : subtitle;
  }

  /// What a quick search searches for.
  String get searchQuery => query.isNotEmpty ? query : label;

  /// The phrase a typed plan runs: its query (or label) and keywords.
  String get planPhrase => [query.isNotEmpty ? query : label, ...tags].join(' ');

  /// Whether it shows on [day] ("2027-01-13").
  bool onDay(String day) =>
      (startsOn == null || day.compareTo(startsOn!) >= 0) && (endsOn == null || day.compareTo(endsOn!) <= 0);

  /// Whether it shows at [lat]/[lng]; an area-targeted item never shows
  /// without a position.
  bool at(double? lat, double? lng) {
    if (areas.isEmpty) return true;
    if (lat == null || lng == null) return false;
    return areas.any((a) => a.contains(lat, lng));
  }
}

/// A parsed GET /api/v1/discovery body.
class DiscoveryFeed {
  /// The discovery time zone's offset from UTC (Sri Lanka: +5:30).
  final int tzOffsetMinutes;

  /// Slot -> items in the admin's order. A slot missing from the body (an
  /// older server) is missing here, and the screen keeps its bundled list.
  final Map<DiscoverySlot, List<DiscoveryItem>> slots;

  const DiscoveryFeed({required this.tzOffsetMinutes, required this.slots});

  static DiscoveryFeed? tryParse(Object? body) {
    if (body is! Map || body['slots'] is! Map) return null;
    final raw = body['slots'] as Map;
    final slots = <DiscoverySlot, List<DiscoveryItem>>{};
    for (final s in DiscoverySlot.values) {
      final list = raw[s.wire];
      if (list is! List) continue;
      slots[s] = [for (final j in list) ?DiscoveryItem.tryParse(j)];
    }
    final off = body['tzOffsetMinutes'];
    return DiscoveryFeed(tzOffsetMinutes: off is num ? off.toInt() : 330, slots: slots);
  }

  /// The calendar day the items' dates are in, at [now].
  String dayAt(DateTime now) {
    final t = now.toUtc().add(Duration(minutes: tzOffsetMinutes));
    return '${t.year.toString().padLeft(4, '0')}-${t.month.toString().padLeft(2, '0')}-${t.day.toString().padLeft(2, '0')}';
  }

  /// What a traveller at [lat]/[lng] sees in [slot] at [now]; null when the
  /// server sent nothing for the slot.
  List<DiscoveryItem>? visible(DiscoverySlot slot, DateTime now, {double? lat, double? lng}) {
    final list = slots[slot];
    if (list == null) return null;
    final day = dayAt(now);
    return [
      for (final it in list)
        if (it.onDay(day) && it.at(lat, lng)) it,
    ];
  }
}

/// The admin's icon names (server/internal/discovery Icons) as Material
/// icons; anything else is the sparkle.
IconData discoveryIcon(String name) => switch (name) {
      'local_bar' => Icons.local_bar_outlined,
      'favorite' => Icons.favorite_border_rounded,
      'family' => Icons.family_restroom_rounded,
      'cafe' => Icons.local_cafe_outlined,
      'music' => Icons.music_note_outlined,
      'explore' => Icons.explore_outlined,
      'headphones' => Icons.headphones_rounded,
      'stories' => Icons.auto_stories_rounded,
      'route' => Icons.route_rounded,
      'lightbulb' => Icons.lightbulb_outline_rounded,
      'landscape' => Icons.landscape_rounded,
      'fort' => Icons.fort_rounded,
      'temple' => Icons.temple_buddhist_rounded,
      'terrain' => Icons.terrain_rounded,
      'celebration' => Icons.celebration_outlined,
      'beach' => Icons.beach_access_outlined,
      'restaurant' => Icons.restaurant_outlined,
      'nightlife' => Icons.nightlife_rounded,
      'spa' => Icons.spa_outlined,
      'hiking' => Icons.hiking_rounded,
      'park' => Icons.park_outlined,
      'shopping' => Icons.shopping_bag_outlined,
      'event' => Icons.event_outlined,
      'star' => Icons.star_border_rounded,
      'offer' => Icons.local_offer_outlined,
      'sunny' => Icons.wb_sunny_outlined,
      'rainy' => Icons.umbrella_outlined,
      'festival' => Icons.festival_outlined,
      'sailing' => Icons.sailing_outlined,
      'surfing' => Icons.surfing_rounded,
      'work' => Icons.laptop_mac_outlined,
      'chat' => Icons.chat_bubble_outline_rounded,
      _ => Icons.auto_awesome_outlined,
    };
