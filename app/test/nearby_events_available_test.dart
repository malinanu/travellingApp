import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/events_sheet.dart';

/// Discover's "Events nearby" slide shows only when a real event exists.
void main() {
  ProviderContainer container(Future<List<ExperienceListing>> Function() feed) {
    final c = ProviderContainer(overrides: [
      devicePositionProvider.overrideWith(
        (ref) async => ((lat: 7.29, lng: 80.63), DeviceLocationResult.granted),
      ),
      eventsFeedProvider.overrideWith((ref, args) => feed()),
    ]);
    addTearDown(c.dispose);
    return c;
  }

  Future<bool> settle(ProviderContainer c) async {
    final sub = c.listen(nearbyEventsAvailableProvider, (_, _) {});
    for (var i = 0; i < 20; i++) {
      await Future<void>.delayed(Duration.zero);
    }
    return sub.read();
  }

  test('hidden when no events are posted nearby', () async {
    expect(await settle(container(() async => const [])), isFalse);
  });

  test('hidden when the events feed fails', () async {
    expect(await settle(container(() async => throw Exception('offline'))), isFalse);
  });

  test('shown once at least one event exists', () async {
    final c = container(
      () async => [ExperienceListing.fromEventJson({'id': 'ev1', 'title': 'Friday DJ night'})],
    );
    expect(await settle(c), isTrue);
  });
}
