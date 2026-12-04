import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/trip_catalog.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/trip/widgets/stop_card.dart';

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

  group('TripStop & TripDay skipped state', () {
    test('defaults skipped to false and omits it from JSON when false', () {
      const stop = TripStop(id: 's1', placeId: 'p1', time: 540);
      const day = TripDay(id: 'd1', stops: [stop]);

      expect(stop.skipped, isFalse);
      expect(day.skipped, isFalse);
      expect(stop.toJson().containsKey('skipped'), isFalse);
      expect(day.toJson().containsKey('skipped'), isFalse);
    });

    test('round-trips skipped=true through JSON', () {
      const stop = TripStop(id: 's1', placeId: 'p1', time: 540, skipped: true);
      const day = TripDay(id: 'd1', stops: [stop], skipped: true);

      final parsed = TripDay.fromJson(day.toJson());
      expect(parsed.skipped, isTrue);
      expect(parsed.stops.single.skipped, isTrue);
    });
  });

  group('TripNotifier skip toggles', () {
    test('toggleSkipStop marks and restores stop without deleting or changing time', () async {
      final c = await _makeContainer();
      final notifier = c.read(tripProvider.notifier);
      notifier.addCustomStop(0, 'Galle Fort');
      final added = c.read(tripProvider).days[0].stops.single;

      notifier.toggleSkipStop(0, added.id);
      var afterSkip = c.read(tripProvider).days[0].stops.single;
      expect(afterSkip.skipped, isTrue);
      expect(afterSkip.time, added.time);

      notifier.toggleSkipStop(0, added.id);
      afterSkip = c.read(tripProvider).days[0].stops.single;
      expect(afterSkip.skipped, isFalse);
      expect(afterSkip.time, added.time);
    });

    test('toggleSkipDay marks and restores day while keeping its stops', () async {
      final c = await _makeContainer();
      final notifier = c.read(tripProvider.notifier);
      notifier.addCustomStop(0, 'Unawatuna Beach');

      notifier.toggleSkipDay(0);
      expect(c.read(tripProvider).days[0].skipped, isTrue);
      expect(c.read(tripProvider).days[0].stops.length, 1);

      notifier.toggleSkipDay(0);
      expect(c.read(tripProvider).days[0].skipped, isFalse);
      expect(c.read(tripProvider).days[0].stops.length, 1);
    });
  });

  group('StopCard skipped UI', () {
    const place = TripCatalogItem(
      id: 'p1',
      name: 'Fort Printers',
      type: 'Stay',
      icon: 'Bed',
      lat: 6.026,
      lng: 80.217,
      cost: 12000,
      styles: ['heritage'],
      hint: '14:00',
    );

    testWidgets('shows strikethrough + Skipped label when skipped and invokes onToggleSkip', (tester) async {
      var toggled = 0;

      Widget buildCard(bool skipped) => MaterialApp(
            home: Scaffold(
              body: StopCard(
                stop: TripStop(id: 's1', placeId: 'p1', time: 14 * 60, skipped: skipped),
                place: place,
                first: true,
                last: true,
                by: null,
                onTime: (_) {},
                onUp: () {},
                onDown: () {},
                onRemove: () {},
                onToggleSkip: () => toggled++,
              ),
            ),
          );

      await tester.pumpWidget(buildCard(false));
      expect(find.textContaining('Stay ·'), findsOneWidget);
      await tester.tap(find.byIcon(Icons.visibility_off_outlined));
      expect(toggled, 1);

      await tester.pumpWidget(buildCard(true));
      expect(find.text('Skipped · Stay'), findsOneWidget);
      final titleWidget = tester.widget<Text>(find.text('Fort Printers'));
      expect(titleWidget.style?.decoration, TextDecoration.lineThrough);

      await tester.tap(find.byIcon(Icons.undo_rounded));
      expect(toggled, 2);
    });
  });
}
