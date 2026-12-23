import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';

import '../../../core/theme/palette.dart';
import '../../../data/catalog/trip_catalog.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/repositories.dart';

/// Adds an event/place to the active trip on the matching occurrence date (or Day 1).
int addEventToTrip(
  WidgetRef ref, {
  required String placeId,
  required String name,
  required String type,
  required double lat,
  required double lng,
  required int cost,
  DateTime? when,
}) {
  final trip = ref.read(tripProvider);
  var dayIx = 0;
  var mins = 18 * 60;
  if (when != null && trip.days.isNotEmpty) {
    mins = when.hour * 60 + when.minute;
    final start = DateTime.tryParse(trip.startDate);
    if (start != null) {
      final diff = DateTime(when.year, when.month, when.day)
          .difference(DateTime(start.year, start.month, start.day))
          .inDays;
      if (diff >= 0 && diff < trip.days.length) {
        dayIx = diff;
      }
    }
  }
  if (trip.days.isEmpty) {
    ref.read(tripProvider.notifier).addDay();
  }
  ref.read(tripProvider.notifier).addStop(
        dayIx,
        TripStop(
          id: tripNewId('ev_'),
          placeId: placeId,
          time: mins,
          custom: CustomStopInfo(
            name: name,
            type: type,
            icon: 'Sparkles',
            lat: lat,
            lng: lng,
            cost: cost,
          ),
        ),
      );
  return dayIx + 1;
}

/// Shows traveler-facing "What's happening nearby" Events discovery sheet,
/// backed by `GET /experiences?type=event` (with local places fallback).
class EventsSheet extends ConsumerWidget {
  const EventsSheet({super.key, required this.onSelectPlace});

  final ValueChanged<Place> onSelectPlace;

  static void show(BuildContext context, ValueChanged<Place> onSelectPlace) {
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (ctx) => EventsSheet(onSelectPlace: onSelectPlace),
    );
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final pos = ref.watch(devicePositionProvider).value?.$1;
    final eventsAsync = ref.watch(eventsFeedProvider((lat: pos?.lat, lng: pos?.lng)));
    final places = ref.watch(placesProvider);
    final placesById = {for (final p in places) p.id: p};
    final text = Theme.of(context).textTheme;

    return Container(
      height: MediaQuery.of(context).size.height * 0.72,
      decoration: BoxDecoration(
        color: Theme.of(context).scaffoldBackgroundColor,
        borderRadius: const BorderRadius.vertical(top: Radius.circular(24)),
      ),
      child: Column(
        children: [
          const SizedBox(height: 12),
          Container(
            width: 40,
            height: 4,
            decoration: BoxDecoration(
              color: SpottoColors.line,
              borderRadius: BorderRadius.circular(2),
            ),
          ),
          const SizedBox(height: 16),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 20),
            child: Row(
              children: [
                const Text('🎉', style: TextStyle(fontSize: 22)),
                const SizedBox(width: 10),
                Text("What's Happening Nearby", style: text.headlineSmall),
              ],
            ),
          ),
          const SizedBox(height: 12),
          Expanded(
            child: eventsAsync.when(
              loading: () => const Center(child: CircularProgressIndicator()),
              error: (_, _) => _fallbackPlacesList(context, ref, places, text),
              data: (listings) {
                if (listings.isEmpty) {
                  return _fallbackPlacesList(context, ref, places, text);
                }
                return ListView.separated(
                  padding: const EdgeInsets.all(20),
                  itemCount: listings.length,
                  separatorBuilder: (_, _) => const SizedBox(height: 12),
                  itemBuilder: (context, index) {
                    final item = listings[index];
                    final linkedPlace = placesById[item.placeId];
                    final occ = item.nextOccurrence;
                    final whenLabel = occ != null
                        ? DateFormat('EEE, MMM d · h:mm a').format(occ.start)
                        : null;
                    return InkWell(
                      onTap: linkedPlace == null
                          ? null
                          : () {
                              Navigator.pop(context);
                              onSelectPlace(linkedPlace);
                            },
                      borderRadius: BorderRadius.circular(16),
                      child: Container(
                        padding: const EdgeInsets.all(16),
                        decoration: BoxDecoration(
                          color: Theme.of(context).colorScheme.surface,
                          borderRadius: BorderRadius.circular(16),
                          border: Border.all(color: SpottoColors.line),
                        ),
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            Row(
                              children: [
                                Expanded(
                                  child: Text(
                                    item.service.name,
                                    style: text.titleMedium?.copyWith(fontWeight: FontWeight.bold),
                                  ),
                                ),
                                Container(
                                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                                  decoration: BoxDecoration(
                                    color: SpottoColors.accentTint,
                                    borderRadius: BorderRadius.circular(8),
                                  ),
                                  child: Text(
                                    item.town.isNotEmpty ? item.town : item.category,
                                    style: text.bodySmall?.copyWith(
                                      color: SpottoColors.accent,
                                      fontWeight: FontWeight.bold,
                                    ),
                                  ),
                                ),
                              ],
                            ),
                            const SizedBox(height: 4),
                            Text(
                              item.vendorName,
                              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                            ),
                            if (whenLabel != null) ...[
                              const SizedBox(height: 6),
                              Text(
                                whenLabel,
                                style: text.labelMedium?.copyWith(
                                  color: SpottoColors.ink,
                                  fontWeight: FontWeight.w700,
                                ),
                              ),
                            ],
                            const SizedBox(height: 10),
                            Row(
                              children: [
                                OutlinedButton.icon(
                                  onPressed: () {
                                    final dayNum = addEventToTrip(
                                      ref,
                                      placeId: item.placeId,
                                      name: item.service.name,
                                      type: 'Event',
                                      lat: linkedPlace?.lat ?? 6.9271,
                                      lng: linkedPlace?.lng ?? 79.8612,
                                      cost: item.service.priceMinor ~/ 100,
                                      when: occ?.start,
                                    );
                                    ScaffoldMessenger.of(context).showSnackBar(
                                      SnackBar(content: Text('Added "${item.service.name}" to Day $dayNum')),
                                    );
                                  },
                                  icon: const Icon(Icons.event_available_rounded, size: 16),
                                  label: const Text('Add to trip'),
                                ),
                                const Spacer(),
                                if (linkedPlace != null)
                                  TextButton(
                                    onPressed: () {
                                      Navigator.pop(context);
                                      onSelectPlace(linkedPlace);
                                    },
                                    child: const Text('View details'),
                                  ),
                              ],
                            ),
                          ],
                        ),
                      ),
                    );
                  },
                );
              },
            ),
          ),
        ],
      ),
    );
  }

  Widget _fallbackPlacesList(
    BuildContext context,
    WidgetRef ref,
    List<Place> places,
    TextTheme text,
  ) {
    final events = places.where((p) {
      final type = p.type.toLowerCase();
      final tags = p.tags.join(' ').toLowerCase();
      final deal = (p.deal.label ?? '').toLowerCase();
      return type.contains('event') ||
          type.contains('party') ||
          type.contains('music') ||
          type.contains('festival') ||
          tags.contains('event') ||
          tags.contains('party') ||
          tags.contains('music') ||
          deal.contains('dj') ||
          deal.contains('music') ||
          deal.contains('event') ||
          deal.contains('party');
    }).toList();

    if (events.isEmpty) {
      return Center(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              const Text('🌙', style: TextStyle(fontSize: 40)),
              const SizedBox(height: 12),
              Text('No events scheduled for tonight', style: text.titleMedium),
              const SizedBox(height: 4),
              Text(
                'Check back soon for live music, pop-ups and nights out.',
                style: text.bodyMedium?.copyWith(color: SpottoColors.muted),
                textAlign: TextAlign.center,
              ),
            ],
          ),
        ),
      );
    }

    return ListView.separated(
      padding: const EdgeInsets.all(20),
      itemCount: events.length,
      separatorBuilder: (_, _) => const SizedBox(height: 12),
      itemBuilder: (context, index) {
        final item = events[index];
        return InkWell(
          onTap: () {
            Navigator.pop(context);
            onSelectPlace(item);
          },
          child: Container(
            padding: const EdgeInsets.all(16),
            decoration: BoxDecoration(
              color: Theme.of(context).colorScheme.surface,
              borderRadius: BorderRadius.circular(16),
              border: Border.all(color: SpottoColors.line),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(
                      child: Text(
                        item.name,
                        style: text.titleMedium?.copyWith(fontWeight: FontWeight.bold),
                      ),
                    ),
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                      decoration: BoxDecoration(
                        color: SpottoColors.accentTint,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: Text(
                        item.region.isNotEmpty ? item.region : item.type,
                        style: text.bodySmall?.copyWith(
                          color: SpottoColors.accent,
                          fontWeight: FontWeight.bold,
                        ),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 8),
                OutlinedButton.icon(
                  onPressed: () {
                    final dayNum = addEventToTrip(
                      ref,
                      placeId: item.id,
                      name: item.name,
                      type: 'Event',
                      lat: item.lat,
                      lng: item.lng,
                      cost: 0,
                    );
                    ScaffoldMessenger.of(context).showSnackBar(
                      SnackBar(content: Text('Added "${item.name}" to Day $dayNum')),
                    );
                  },
                  icon: const Icon(Icons.event_available_rounded, size: 16),
                  label: const Text('Add to trip'),
                ),
              ],
            ),
          ),
        );
      },
    );
  }
}
