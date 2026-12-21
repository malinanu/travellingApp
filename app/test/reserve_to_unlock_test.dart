// Reserve-to-unlock and scheduled deals: the deal card's reserve and
// "starts at" states, and the deal panel a confirmed booking carries.
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/l10n/translations/en.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/bookings/booking_payment.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  Place placeWith(Map<String, dynamic> deal) => Place.fromJson({
        'id': 'plc_rtu',
        'name': 'Harbour Grill',
        'category': 'restaurant',
        'lat': 5.94,
        'lng': 80.45,
        'deal': deal,
      });

  Future<ProviderContainer> containerWith({List<BookableService> services = const []}) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final container = ProviderContainer(
      overrides: [
        localStoreProvider.overrideWithValue(store),
        placeServicesProvider.overrideWith((ref, placeId) async => services),
      ],
    );
    addTearDown(container.dispose);
    return container;
  }

  Widget host(ProviderContainer c, Widget child) => UncontrolledProviderScope(
        container: c,
        child: MaterialApp(home: Scaffold(body: child)),
      );

  test('Deal parses the reserve-to-unlock service and the upcoming flag', () {
    final d = Deal.fromJson({
      'id': 'off_1',
      'active': false,
      'upcoming': true,
      'reservationRequired': true,
      'serviceId': 'svc_1',
      'startsAt': '2027-01-10T12:30:00Z',
    });
    expect(d.upcoming, isTrue);
    expect(d.serviceId, 'svc_1');
    expect(d.unlocksWithBooking, isTrue);
    expect(d.startsAt, DateTime.utc(2027, 1, 10, 12, 30));

    // Reservation required with no linked service is checked in person.
    expect(Deal.fromJson({'active': true, 'reservationRequired': true}).unlocksWithBooking, isFalse);
  });

  test('Booking carries its deal through the local cache', () {
    final b = Booking.fromJson({
      'id': 'bkg_1',
      'code': 'BOOK-AAAA',
      'vendorId': 'ven_1',
      'serviceId': 'svc_1',
      'type': 'table',
      'placeId': 'plc_rtu',
      'startAt': '2027-01-10T12:30:00Z',
      'endAt': '2027-01-10T14:00:00Z',
      'deal': {'offerId': 'off_1', 'title': 'Free dessert', 'code': 'SPOTTO-XY12', 'claimStatus': 'claimed'},
    });
    expect(b.deal?.unlocked, isTrue);
    final again = Booking.fromJson(b.toJson());
    expect(again.deal?.code, 'SPOTTO-XY12');
    expect(again.copyWith(status: 'completed').deal?.offerId, 'off_1');
  });

  test('dealStartLabel shows the time today and the weekday this week', () {
    const l10n = EnStrings();
    final now = DateTime(2027, 1, 4, 9); // a Monday
    expect(dealStartLabel(l10n, DateTime(2027, 1, 4, 18), now: now), 'Starts 18:00');
    expect(dealStartLabel(l10n, DateTime(2027, 1, 6, 18), now: now), 'Starts Wed 18:00');
    expect(dealStartLabel(l10n, DateTime(2027, 2, 1, 18), now: now), 'Starts Feb 1 18:00');
  });

  testWidgets('a scheduled deal shows when it starts and cannot be claimed yet', (tester) async {
    final c = await containerWith();
    final starts = DateTime.now().add(const Duration(hours: 3));
    final place = placeWith({
      'id': 'off_sched',
      'active': false,
      'upcoming': true,
      'label': 'Happy hour',
      'tag': '2 for 1',
      'startsAt': starts.toUtc().toIso8601String(),
    });
    await tester.pumpWidget(host(c, DealCard(place: place, claimedCode: null)));
    await tester.pump();

    expect(find.byKey(const Key('deal_card_starts_at')), findsOneWidget);
    expect(find.byKey(const Key('deal_card_claim_button')), findsNothing);
    expect(find.byKey(const Key('deal_card_reserve_button')), findsNothing);
    await tester.pump(const Duration(seconds: 1));
  });

  testWidgets('Reserve to unlock asks the booking section to book the linked service', (tester) async {
    final c = await containerWith(services: [
      BookableService.fromJson({'id': 'svc_table', 'vendorId': 'ven_1', 'type': 'table', 'name': 'Dinner table'}),
    ]);
    final place = placeWith({
      'id': 'off_rtu',
      'active': true,
      'label': 'Free dessert',
      'tag': 'FREE',
      'reservationRequired': true,
      'serviceId': 'svc_table',
    });
    // Keep the autoDispose request alive for the assertion.
    final sub = c.listen(reserveDealProvider('plc_rtu'), (_, _) {});
    addTearDown(sub.close);
    await c.read(placeServicesProvider('plc_rtu').future);

    await tester.pumpWidget(host(c, DealCard(place: place, claimedCode: null)));
    await tester.pump();

    expect(find.byKey(const Key('deal_card_claim_button')), findsNothing);
    await tester.tap(find.byKey(const Key('deal_card_reserve_button')));
    await tester.pump();

    final req = c.read(reserveDealProvider('plc_rtu'));
    expect(req?.offerId, 'off_rtu');
    expect(req?.serviceId, 'svc_table');
    await tester.pump(const Duration(seconds: 1));
  });

  testWidgets('the booking deal panel shows the code once confirmed', (tester) async {
    final c = await containerWith();
    await tester.pumpWidget(host(
      c,
      const BookingDealPanel(deal: BookingDeal(offerId: 'off_1', title: 'Free dessert', code: 'SPOTTO-XY12')),
    ));
    expect(find.byKey(const Key('booking_deal_code')), findsOneWidget);
    expect(find.text('SPOTTO-XY12'), findsOneWidget);

    await tester.pumpWidget(host(c, const BookingDealPanel(deal: BookingDeal(offerId: 'off_1'))));
    expect(find.byKey(const Key('booking_deal_code')), findsNothing);
    expect(find.text(const EnStrings().bookingDealPending), findsOneWidget);
  });
}
