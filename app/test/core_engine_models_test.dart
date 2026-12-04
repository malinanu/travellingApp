import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core_engine/core_engine.dart';

void main() {
  group('UserProfile', () {
    test('JSON roundtrip, copyWith, and value equality', () {
      final updatedAt = DateTime.utc(2026, 12, 1, 8, 30);
      final profile = UserProfile(
        id: 'user_1',
        displayName: 'Anushka',
        homeCountry: 'LK',
        travelStyles: ['nomad', 'surf'],
        preferredTags: ['specialty-coffee', 'surf', 'coworking'],
        avoidedTags: ['crowded'],
        budgetTier: BudgetTier.midRange,
        pace: PacePreference.balanced,
        tagWeights: {'surf': 0.95, 'specialty-coffee': 0.85},
        updatedAt: updatedAt,
      );

      final json = profile.toJson();
      final decoded = UserProfile.fromJson(json);
      expect(decoded, equals(profile));
      expect(decoded.hashCode, equals(profile.hashCode));

      final updated = profile.copyWith(
        budgetTier: BudgetTier.luxury,
        pace: PacePreference.relaxed,
      );
      expect(updated.budgetTier, BudgetTier.luxury);
      expect(updated.pace, PacePreference.relaxed);
      expect(updated.displayName, 'Anushka');
      expect(updated, isNot(equals(profile)));
    });

    test('enforces unmodifiable collections and safe defaults on empty JSON', () {
      final empty = UserProfile.fromJson({});
      expect(empty.id, '');
      expect(empty.budgetTier, BudgetTier.midRange);
      expect(empty.pace, PacePreference.balanced);
      expect(() => empty.preferredTags.add('surf'), throwsUnsupportedError);
      expect(() => empty.tagWeights['surf'] = 1.0, throwsUnsupportedError);
    });
  });

  group('TravelContext', () {
    test('JSON roundtrip, copyWith, and value equality', () {
      final timestamp = DateTime.utc(2026, 12, 4, 7, 15);
      final context = TravelContext(
        currentAreaId: 'weligama',
        lat: 5.9723,
        lng: 80.4287,
        timestamp: timestamp,
        timeSlot: 'morning',
        partyType: PartyType.friends,
        partySize: 3,
        weatherCondition: 'sunny',
        transportMode: 'scooter-rental',
        maxRadiusKm: 8.5,
        activeIntentTags: ['surf', 'specialty-coffee'],
      );

      final decoded = TravelContext.fromJson(context.toJson());
      expect(decoded, equals(context));
      expect(decoded.hashCode, equals(context.hashCode));

      final shifted = context.copyWith(
        currentAreaId: 'ahangama',
        partySize: 2,
      );
      expect(shifted.currentAreaId, 'ahangama');
      expect(shifted.partySize, 2);
      expect(shifted.transportMode, 'scooter-rental');
    });

    test('handles partial JSON with safe defaults', () {
      final decoded = TravelContext.fromJson({'partyType': 'couple'});
      expect(decoded.partyType, PartyType.couple);
      expect(decoded.partySize, 1);
      expect(decoded.activeIntentTags, isEmpty);
    });
  });

  group('VendorMode', () {
    test('JSON roundtrip, copyWith, and value equality', () {
      final mode = VendorMode(
        id: 'vm_1',
        type: VendorModeType.sessionBooking,
        label: 'Dawn Surf Lesson',
        isAvailableNow: true,
        requiresAdvanceBooking: true,
        leadTimeMinutes: 120,
        minPriceLkr: 5500.0,
        maxPriceLkr: 9500.0,
        supportedTags: ['surf', 'chill'],
        bookingUrl: 'https://spotto.lk/book/vm_1',
      );

      final decoded = VendorMode.fromJson(mode.toJson());
      expect(decoded, equals(mode));
      expect(decoded.hashCode, equals(mode.hashCode));

      final updated = mode.copyWith(isAvailableNow: false, leadTimeMinutes: 60);
      expect(updated.isAvailableNow, isFalse);
      expect(updated.leadTimeMinutes, 60);
      expect(updated.type, VendorModeType.sessionBooking);
    });
  });

  group('Moment', () {
    test('JSON roundtrip, copyWith, and value equality', () {
      final moment = Moment(
        id: 'mom_galle_sunset',
        title: 'Galle Fort Ramparts Golden Hour',
        subtitle: 'Walk the Flag Rock bastion before dinner',
        areaId: 'galle',
        placeId: 'place_flag_rock',
        tags: ['sunset-spot', 'walkable', 'heritage-fort-stay'],
        bestTimeSlots: ['evening'],
        vendorMode: VendorModeType.walkIn,
        lat: 6.0246,
        lng: 80.2170,
        estimatedDurationMinutes: 60,
        relevanceScore: 0.92,
        isBookable: false,
        metadata: {'source': 'editorial', 'seasonPeak': true},
      );

      final decoded = Moment.fromJson(moment.toJson());
      expect(decoded, equals(moment));
      expect(decoded.hashCode, equals(moment.hashCode));

      final bookable = moment.copyWith(
        isBookable: true,
        vendorMode: VendorModeType.reservation,
      );
      expect(bookable.isBookable, isTrue);
      expect(bookable.vendorMode, VendorModeType.reservation);
      expect(bookable.areaId, 'galle');
    });

    test('enforces unmodifiable tags and metadata', () {
      final moment = Moment(
        id: 'm1',
        title: 'Test',
        areaId: 'colombo',
        tags: ['specialty-coffee'],
        metadata: {'k': 'v'},
      );
      expect(() => moment.tags.add('surf'), throwsUnsupportedError);
      expect(() => moment.metadata['x'] = 1, throwsUnsupportedError);
    });
  });
}
