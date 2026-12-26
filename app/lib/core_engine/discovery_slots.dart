// What each discovery list shows this traveller right now: the admin's
// list (discoveryProvider) checked against today's date and where they are
// (their device, else the map centre). Null until a list has arrived, so
// the screens keep their bundled lists.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/l10n/l10n_provider.dart';
import '../data/catalog/discovery.dart';
import '../data/repositories/discovery_repository.dart';
import '../data/repositories/repositories.dart';
import 'todays_plan.dart';

final discoverySlotProvider = Provider.family<List<DiscoveryItem>?, DiscoverySlot>((ref, slot) {
  final feed = ref.watch(discoveryProvider);
  if (feed == null) return null;
  final list = feed.slots[slot];
  if (list == null) return null;
  double? lat, lng;
  if (list.any((it) => it.areas.isNotEmpty)) {
    final device = ref.watch(devicePositionProvider).value;
    final center = device != null && device.$2 == DeviceLocationResult.granted ? device.$1 : ref.watch(mapCenterProvider);
    if (center != null && center.lat.isFinite && center.lng.isFinite) {
      lat = center.lat;
      lng = center.lng;
    }
  }
  return feed.visible(slot, ref.watch(planClockProvider)(), lat: lat, lng: lng);
});

/// The app's language code, for an item's translated wording.
final discoveryLanguageProvider = Provider<String>((ref) => ref.watch(appLanguageProvider).code);
