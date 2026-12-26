import 'package:flutter/material.dart';

import '../../data/vendor_categories.dart';

class SubRatingDimension {
  final String id;
  final String label;
  final IconData icon;

  const SubRatingDimension({
    required this.id,
    required this.label,
    required this.icon,
  });
}

const kAllSubRatingDimensions = <String, SubRatingDimension>{
  'wifi': SubRatingDimension(id: 'wifi', label: 'Wi-Fi', icon: Icons.wifi),
  'food': SubRatingDimension(id: 'food', label: 'Food & Drink', icon: Icons.restaurant),
  'atmosphere': SubRatingDimension(id: 'atmosphere', label: 'Atmosphere', icon: Icons.auto_awesome),
  'service': SubRatingDimension(id: 'service', label: 'Service', icon: Icons.room_service_outlined),
  'value': SubRatingDimension(id: 'value', label: 'Value', icon: Icons.sell_outlined),
};

/// Returns the review sub-rating questions for a place's [categoryId].
/// The server's category list is the source (admin picks each category's
/// questions); a category it doesn't know, or an older cached list without
/// questions, falls back to the built-in sets below.
List<SubRatingDimension> subRatingDimensionsForCategory(String categoryId) {
  final fromServer = categoryById(categoryId)?.reviewDimensions;
  if (fromServer != null) {
    return [for (final id in fromServer) subRatingDimension(id)];
  }
  final ids = switch (categoryId.toLowerCase().trim()) {
    'coffee' => const ['wifi', 'food', 'atmosphere', 'service', 'value'],
    'coworking' => const ['wifi', 'atmosphere', 'service', 'value'],
    'restaurants' || 'takeout' || 'street-food' || 'desserts' => const ['food', 'service', 'atmosphere', 'value'],
    'bars' || 'nightlife' || 'rooftop' => const ['atmosphere', 'service', 'value', 'food'],
    'hotels' || 'hostels' || 'villas' || 'stays' => const ['wifi', 'service', 'atmosphere', 'value'],
    _ => const ['atmosphere', 'service', 'value'],
  };
  return [for (final id in ids) kAllSubRatingDimensions[id]!];
}

/// The question for a dimension id: a built-in one, or a readable label
/// with a plain star icon for an id the app doesn't know yet.
SubRatingDimension subRatingDimension(String id) =>
    kAllSubRatingDimensions[id.toLowerCase().trim()] ??
    SubRatingDimension(id: id, label: subRatingLabel(id), icon: Icons.star_outline_rounded);

/// Human-readable label for any sub-rating dimension key (including
/// server-returned keys outside the local preset list).
String subRatingLabel(String dimension) {
  final known = kAllSubRatingDimensions[dimension.toLowerCase().trim()];
  if (known != null) return known.label;
  final words = dimension.replaceAll('_', ' ').trim().split(RegExp(r'\s+'));
  return words
      .where((w) => w.isNotEmpty)
      .map((w) => w[0].toUpperCase() + w.substring(1))
      .join(' ');
}
