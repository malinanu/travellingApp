import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/features/traveller/spots/running_now_section.dart';

ExperienceListing listing(String id, {String placeId = 'pl_1', DateTime? endAt, double? km}) =>
    ExperienceListing.fromJson({
      'service': {'id': id, 'name': id},
      'placeId': placeId,
      if (km != null) 'distanceKm': km,
      if (endAt != null)
        'nextOccurrence': {
          'id': 'occ_$id',
          'startAt': endAt.subtract(const Duration(hours: 2)).toUtc().toIso8601String(),
          'endAt': endAt.toUtc().toIso8601String(),
        },
    });

void main() {
  final now = DateTime(2026, 12, 24, 18);

  test('keeps undated and not-yet-ended listings, drops ended ones', () {
    final out = mergeRunningListings(
      [listing('tour'), listing('class_done', endAt: now.subtract(const Duration(minutes: 1)))],
      [listing('gig', endAt: now.add(const Duration(hours: 3)))],
      now,
    );
    expect(out.map((l) => l.service.id), ['tour', 'gig']);
  });

  test('dedupes an event that is in both feeds and sorts nearest first', () {
    final out = mergeRunningListings(
      [listing('far', km: 12), listing('both', km: 3)],
      [listing('both', km: 3), listing('near', km: 1)],
      now,
    );
    expect(out.map((l) => l.service.id), ['near', 'both', 'far']);
  });

  test('skips listings with no place to open', () {
    expect(mergeRunningListings([listing('orphan', placeId: '')], const [], now), isEmpty);
  });
}
