// Sponsored places live in their own labelled slot ("Featured Partners",
// the ad tiles, the plan's sponsored row) and never inside a list ranked
// by match, distance or rating (build spec section 8, product scope 19.4).
// Sponsorship never changes a score; it only decides which slot a place
// is shown in.

import '../data/models/models.dart';

/// [places] without the sponsored ones, in the order given.
List<Place> organicOnly(Iterable<Place> places) => [for (final p in places) if (!p.isSponsored) p];

/// The sponsored places in [places], in the order given, for the labelled
/// slot. At most [limit].
List<Place> sponsoredSlot(Iterable<Place> places, {int limit = 8}) =>
    places.where((p) => p.isSponsored).take(limit).toList();

/// Where the labelled slot goes in a feed whose sections run from
/// [sectionsStart] to [sectionsEnd]: [position] sections above it, or last
/// when fewer are shown.
int sponsoredSectionIndex({required int sectionsStart, required int sectionsEnd, required int position}) =>
    sectionsStart + position.clamp(0, sectionsEnd - sectionsStart);
