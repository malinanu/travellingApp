// Vendor-category taxonomy as the app sees it. The server is the single
// source: GET /categories returns every category with its segment (label and
// order), icon, vibe dimensions, review questions, sort and active flag, and
// CategoriesNotifier (data/repositories) replaces [vendorCategories] with
// it on launch. The short list below is only the offline fallback for a
// first launch with no network.

/// Segment ids the app itself refers to. Segments are data now (admin can
/// add more); these are the built-in ones.
abstract final class VendorSegment {
  static const foodAndDrink = 'food_and_drink';
  static const thingsToDo = 'things_to_do';
  static const shopping = 'shopping';
  static const services = 'services';
  static const brand = 'brand';
  // Affiliate-only partners: never shown as a filter group.
  static const future = 'future';
}

class VendorSegmentInfo {
  final String id;
  final String label;
  const VendorSegmentInfo(this.id, this.label);
}

// Labels for the built-in segments, used when the server sent none (an
// older cached list).
const _fallbackSegmentLabels = <String, String>{
  VendorSegment.foodAndDrink: 'Food & Drink',
  VendorSegment.thingsToDo: 'Things to do',
  VendorSegment.shopping: 'Shopping',
  VendorSegment.services: 'Services',
  VendorSegment.brand: 'Brand Partner',
};

const _fallbackSegmentOrder = [
  VendorSegment.foodAndDrink,
  VendorSegment.thingsToDo,
  VendorSegment.shopping,
  VendorSegment.services,
  VendorSegment.brand,
];

/// Which booking flow a category's vendors use, if any — null means not
/// bookable (walk-in businesses, brand partners). Mirrors
/// server/internal/domain/booking.go's BookingType exactly.
enum BookingType { session, table, stay, rental, experience, event }

class VendorCategory {
  final String id;
  final String label;
  final String segment; // segment id, see VendorSegment
  final String segmentLabel; // '' when the server sent none
  final int segmentSort;
  final bool segmentHidden;
  final String icon; // Lucide/spottoIcon name, see core/widgets/spotto_icons.dart
  final List<String> relevantVibeDimensions; // subset of productive/loud/crowded
  final BookingType? bookingType;
  /// Review sub-rating question ids for this category, in order. null when
  /// the server didn't send them (older cached list): the review form then
  /// uses its built-in fallback. Empty means ask none.
  final List<String>? reviewDimensions;
  final int sort;
  final bool active;

  const VendorCategory({
    required this.id,
    required this.label,
    required this.segment,
    required this.icon,
    this.segmentLabel = '',
    this.segmentSort = 0,
    this.segmentHidden = false,
    this.relevantVibeDimensions = const [],
    this.bookingType,
    this.reviewDimensions,
    this.sort = 0,
    this.active = true,
  });

  /// Shown in filters and pickers: active, in a visible segment that isn't
  /// the affiliate-only one. Hidden categories still resolve by id so
  /// existing businesses keep their icon and label.
  bool get isListed => active && !segmentHidden && segment != VendorSegment.future;

  factory VendorCategory.fromJson(Map<String, dynamic> json) {
    final segment = (json['segment'] as String?)?.trim() ?? '';
    final review = json['reviewDimensions'];
    return VendorCategory(
      id: json['id'] as String? ?? '',
      label: json['label'] as String? ?? '',
      segment: segment.isEmpty ? VendorSegment.brand : segment,
      segmentLabel: json['segmentLabel'] as String? ?? '',
      segmentSort: (json['segmentSort'] as num?)?.toInt() ?? 0,
      segmentHidden: json['segmentHidden'] == true,
      icon: json['icon'] as String? ?? 'MapPin',
      relevantVibeDimensions: (json['relevantVibeDimensions'] as List?)?.whereType<String>().toList() ?? [],
      bookingType: _parseBookingType(json['bookingType'] as String?),
      reviewDimensions: review is List ? review.whereType<String>().toList() : null,
      sort: (json['sort'] as num?)?.toInt() ?? 0,
      active: json['active'] != false,
    );
  }

  static BookingType? _parseBookingType(String? val) {
    if (val == null || val.isEmpty) return null;
    return BookingType.values.firstWhere((e) => e.name == val, orElse: () => BookingType.session);
  }
}

// Default fallback categories. Replaced dynamically by CategoriesNotifier on startup.
var vendorCategories = <VendorCategory>[
  VendorCategory(id: 'restaurants', label: 'Restaurants', segment: VendorSegment.foodAndDrink, icon: 'UtensilsCrossed', relevantVibeDimensions: ['loud', 'crowded'], bookingType: BookingType.table),
  VendorCategory(id: 'coffee', label: 'Coffee', segment: VendorSegment.foodAndDrink, icon: 'Coffee', relevantVibeDimensions: ['productive', 'loud', 'crowded'], bookingType: BookingType.table),
  VendorCategory(id: 'hotels', label: 'Hotels', segment: VendorSegment.services, icon: 'Building2', relevantVibeDimensions: ['crowded'], bookingType: BookingType.stay),
];

VendorCategory? categoryById(String id) {
  final norm = id.toLowerCase().trim();
  for (final c in vendorCategories) {
    if (c.id.toLowerCase() == norm) return c;
  }
  return null;
}

List<VendorCategory> categoriesBySegment(String segment) =>
    [for (final c in vendorCategories) if (c.segment == segment && c.isListed) c];

/// Label for a segment id: the server's, else the built-in one, else the id
/// made readable.
String segmentLabelFor(String segment, [List<VendorCategory>? categories]) {
  for (final c in categories ?? vendorCategories) {
    if (c.segment == segment && c.segmentLabel.isNotEmpty) return c.segmentLabel;
  }
  final known = _fallbackSegmentLabels[segment];
  if (known != null) return known;
  final words = segment.replaceAll('_', ' ').trim();
  return words.isEmpty ? segment : words[0].toUpperCase() + words.substring(1);
}

/// The filter groups for [categories] (default: the loaded list): each
/// segment that has a listed category, in the server's segment order
/// (built-in order for an older cached list).
List<VendorSegmentInfo> segmentsFor([List<VendorCategory>? categories]) {
  final cats = categories ?? vendorCategories;
  final order = <String, int>{};
  for (final c in cats) {
    if (!c.isListed) continue;
    final fallback = _fallbackSegmentOrder.indexOf(c.segment);
    final rank = c.segmentSort != 0 ? c.segmentSort : (fallback >= 0 ? (fallback + 1) * 10 : 1000);
    order.putIfAbsent(c.segment, () => rank);
  }
  final ids = order.keys.toList()
    ..sort((a, b) {
      final byRank = order[a]!.compareTo(order[b]!);
      return byRank != 0 ? byRank : a.compareTo(b);
    });
  return [for (final id in ids) VendorSegmentInfo(id, segmentLabelFor(id, cats))];
}

/// Built-in segment groups, kept for callers that only need the defaults.
List<VendorSegmentInfo> get vendorSegments => segmentsFor();

/// Which of "productive"/"loud"/"crowded" are meaningful to show/score for
/// a place's category (e.g. "productive" doesn't mean anything for a beach
/// bar). Falls back to all 3 for an unknown/blank category id.
List<String> relevantVibeDimensions(String categoryId) {
  final c = categoryById(categoryId);
  if (c != null && c.relevantVibeDimensions.isNotEmpty) return c.relevantVibeDimensions;
  return const ['productive', 'loud', 'crowded'];
}

/// Whether this category's vendors can take real bookings through the
/// platform, and which flow — null means not bookable.
BookingType? bookingTypeFor(String categoryId) => categoryById(categoryId)?.bookingType;
