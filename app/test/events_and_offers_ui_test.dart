import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/events_sheet.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';

void _mockSecureStorage() {
  const channel = MethodChannel('plugins.it_nomads.com/flutter_secure_storage');
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger
      .setMockMethodCallHandler(channel, (call) async {
    switch (call.method) {
      case 'read':
        return null;
      case 'readAll':
        return <String, String>{};
      case 'containsKey':
        return false;
      default:
        return null;
    }
  });
}

Future<ProviderContainer> _makeContainer() async {
  SharedPreferences.setMockInitialValues({});
  _mockSecureStorage();
  final store = await LocalStore.init();
  final container = ProviderContainer(overrides: [
    localStoreProvider.overrideWithValue(store),
  ]);
  addTearDown(container.dispose);
  return container;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('Deal & Place sponsored models', () {
    test('Deal.fromJson parses schedule, terms, category, and reservationRequired', () {
      final deal = Deal.fromJson({
        'id': 'off_1',
        'active': true,
        'label': '20% off Sunset Cocktails',
        'tag': '20% OFF',
        'start': 'Today 5:00 PM',
        'end': 'Today 7:00 PM',
        'startsAt': '2026-12-10T17:00:00Z',
        'endsAt': '2026-12-10T19:00:00Z',
        'terms': 'Valid for dine-in only.',
        'category': 'happy_hour',
        'reservationRequired': true,
      });

      expect(deal.active, isTrue);
      expect(deal.start, 'Today 5:00 PM');
      expect(deal.end, 'Today 7:00 PM');
      expect(deal.startsAt, isNotNull);
      expect(deal.endsAt, isNotNull);
      expect(deal.terms, 'Valid for dine-in only.');
      expect(deal.category, 'happy_hour');
      expect(deal.reservationRequired, isTrue);
    });

    test('Place.fromJson parses sponsored and isSponsored flags', () {
      final p1 = Place.fromJson({'id': 'p1', 'name': 'Sponsored A', 'sponsored': true});
      final p2 = Place.fromJson({'id': 'p2', 'name': 'Sponsored B', 'isSponsored': true});
      final p3 = Place.fromJson({'id': 'p3', 'name': 'Organic C'});

      expect(p1.isSponsored, isTrue);
      expect(p2.isSponsored, isTrue);
      expect(p3.isSponsored, isFalse);
    });
  });

  group('DealCard schedule, T&Cs, and reserve-to-unlock UI', () {
    testWidgets('renders schedule, T&Cs, and Reserve & Claim confirmation dialog', (tester) async {
      final container = await _makeContainer();
      final place = Place.fromJson({
        'id': 'p_deal',
        'name': 'Fort Terrace',
        'type': 'Cafe',
        'region': 'Galle',
        'deal': {
          'id': 'off_rsv',
          'active': true,
          'label': 'Free Dessert',
          'tag': 'FREEBIE',
          'start': 'Today 6:00 PM',
          'end': 'Today 9:00 PM',
          'terms': 'Min spend Rs 3,000.',
          'reservationRequired': true,
        },
      });

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Scaffold(
              body: Padding(
                padding: const EdgeInsets.all(16),
                child: DealCard(place: place, claimedCode: null),
              ),
            ),
          ),
        ),
      );
      await tester.pump();

      expect(find.text('Reserve & Claim'), findsOneWidget);
      expect(find.textContaining('Today 6:00 PM'), findsOneWidget);
      expect(find.text('· Reservation required'), findsOneWidget);
      expect(find.text('T&Cs: Min spend Rs 3,000.'), findsOneWidget);

      await tester.tap(find.byKey(const Key('deal_card_claim_button')));
      await tester.pump(const Duration(milliseconds: 200));

      expect(find.text('Reservation required'), findsOneWidget);
      expect(find.text('Not yet'), findsOneWidget);
      await tester.tap(find.text('Not yet'));
      await tester.pump(const Duration(milliseconds: 200));
    });
  });

  group('Events addEventToTrip helper', () {
    testWidgets('adds event stop to matching trip day based on occurrence date', (tester) async {
      final container = await _makeContainer();
      final trip = container.read(tripProvider);
      final start = DateTime.parse(trip.startDate);
      final eventTime = DateTime(start.year, start.month, start.day + 1, 19, 30);

      late int addedDay;
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            home: Consumer(
              builder: (context, ref, _) => ElevatedButton(
                onPressed: () {
                  addedDay = addEventToTrip(
                    ref,
                    placeId: 'p_ev',
                    name: 'Beach Fire Night',
                    type: 'Event',
                    lat: 6.03,
                    lng: 80.21,
                    cost: 2500,
                    when: eventTime,
                  );
                },
                child: const Text('Add Event'),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Add Event'));
      await tester.pump();

      expect(addedDay, 2);
      final updatedTrip = container.read(tripProvider);
      final day2Stops = updatedTrip.days[1].stops;
      expect(day2Stops.any((s) => s.custom?.name == 'Beach Fire Night' && s.time == 19 * 60 + 30), isTrue);
    });
  });
}
