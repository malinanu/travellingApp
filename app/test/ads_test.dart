import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/ads.dart';
import 'package:spotto/data/repositories/ads_repository.dart';
import 'package:spotto/features/traveller/ads/ad_tile.dart';
import 'package:visibility_detector/visibility_detector.dart';

Map<String, dynamic> brandAdJson() => {
      'campaignId': 'adc_1',
      'objective': 'brand',
      'advertiserName': 'Lion Brewery',
      'placement': 'spots_feed',
      'creative': {
        'id': 'adcr_1',
        'kind': 'image',
        'mediaUrl': '',
        'headline': 'Cold Lion tonight',
        'body': 'Ask for it at the bar',
        'cta': 'Get offer',
      },
      'venues': [
        {'vendorId': 'ven_near', 'name': 'Weligama Bar', 'town': 'Weligama', 'distanceKm': 0.4, 'offerNote': '2 for 1 till 8pm', 'lat': 5.97, 'lng': 80.43},
        {'vendorId': 'ven_mid', 'name': 'Mirissa Bar', 'town': 'Mirissa', 'distanceKm': 4.3, 'lat': 5.95, 'lng': 80.46, 'openNow': true},
      ],
      'nearestVenue': {'vendorId': 'ven_near', 'name': 'Weligama Bar', 'distanceKm': 0.4, 'offerNote': '2 for 1 till 8pm', 'lat': 5.97, 'lng': 80.43},
    };

void main() {
  test('Ad.fromJson reads the creative, venues and nearest venue', () {
    final ad = Ad.fromJson(brandAdJson());
    expect(ad.isBrand, isTrue);
    expect(ad.creative.cta, 'Get offer');
    expect(ad.venues.map((v) => v.vendorId), ['ven_near', 'ven_mid']);
    expect(ad.target?.vendorId, 'ven_near');
    expect(ad.target?.distanceLabel, '400 m');
    expect(ad.venues[1].distanceLabel, '4.3 km');
    expect(ad.target?.offerLine, '2 for 1 till 8pm');
  });

  test('AdEventsBatcher counts one impression per served tile, every click', () async {
    final sent = <Map<String, Object?>>[];
    final b = AdEventsBatcher(send: (e) async => sent.addAll(e), autoFlush: false);
    b.log('adc_1', AdEventKind.impression, serveKey: 'a');
    b.log('adc_1', AdEventKind.impression, serveKey: 'a');
    b.log('adc_1', AdEventKind.impression, serveKey: 'b');
    b.log('adc_1', AdEventKind.click);
    await b.flush();
    b.log('adc_1', AdEventKind.click);
    b.log('adc_1', AdEventKind.venueClick, vendorId: 'ven_mid');
    await b.flush();
    expect(sent.map((e) => e['kind']), ['impression', 'impression', 'click', 'click', 'venue_click']);
    expect(sent.last['vendorId'], 'ven_mid');
  });

  test('AdEventsBatcher retries a failed batch once, then drops it', () async {
    var calls = 0;
    final b = AdEventsBatcher(send: (e) async { calls++; throw Exception('offline'); }, autoFlush: false);
    b.log('adc_1', AdEventKind.click); // flushes (1st try)
    await Future<void>.delayed(Duration.zero);
    expect(b.pending, 1);
    await b.flush(); // 2nd try fails, dropped
    expect(b.pending, 0);
    expect(calls, 2);
  });

  group('AdTile', () {
    late List<Map<String, Object?>> sent;
    late AdEventsBatcher batcher;

    setUp(() {
      VisibilityDetectorController.instance.updateInterval = Duration.zero;
      sent = [];
      batcher = AdEventsBatcher(send: (e) async => sent.addAll(e), autoFlush: false);
    });

    Future<void> pump(WidgetTester tester, Ad ad) async {
      await tester.pumpWidget(ProviderScope(
        overrides: [adEventsProvider.overrideWithValue(batcher)],
        child: MaterialApp(home: Scaffold(body: ListView(children: [AdTile(ad: ad)]))),
      ));
      await tester.pump();
    }

    testWidgets('shows Sponsored, the headline and the nearest venue', (tester) async {
      await pump(tester, Ad.fromJson(brandAdJson()));
      expect(find.text('Sponsored'), findsOneWidget);
      expect(find.text('Cold Lion tonight'), findsOneWidget);
      expect(find.textContaining('Weligama Bar', findRichText: true), findsOneWidget);
      expect(find.text('Get offer'), findsOneWidget);
    });

    testWidgets('counts an impression after a second on screen', (tester) async {
      await pump(tester, Ad.fromJson(brandAdJson()));
      await tester.pump(const Duration(milliseconds: 1100));
      await batcher.flush();
      expect(sent.where((e) => e['kind'] == 'impression'), hasLength(1));
    });

    testWidgets('a brand ad opens its venues, nearest first', (tester) async {
      tester.view.physicalSize = const Size(1080, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await pump(tester, Ad.fromJson(brandAdJson()));
      await tester.tap(find.byKey(const Key('ad_tile')));
      await tester.pumpAndSettle();
      expect(find.text('NEAREST TO YOU'), findsOneWidget);
      final near = tester.getTopLeft(find.byKey(const Key('ad_venue_ven_near')));
      final mid = tester.getTopLeft(find.byKey(const Key('ad_venue_ven_mid')));
      expect(near.dy, lessThan(mid.dy));
      expect(find.textContaining('Open now'), findsOneWidget);
      await batcher.flush();
      expect(sent.where((e) => e['kind'] == 'click'), hasLength(1));
    });

    testWidgets('Hide this ad removes the tile', (tester) async {
      await pump(tester, Ad.fromJson(brandAdJson()));
      await tester.tap(find.byKey(const Key('ad_menu')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Hide this ad'));
      await tester.pumpAndSettle();
      expect(find.byKey(const Key('ad_tile')), findsNothing);
    });
  });
}
