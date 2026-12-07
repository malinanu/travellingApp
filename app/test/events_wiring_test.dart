import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  test('ExperienceListing.fromEventJson maps /events payload', () {
    final item = ExperienceListing.fromEventJson({
      'id': 'evt_1',
      'title': 'Sunset Acoustic Night',
      'description': 'Live music by the beach',
      'category': 'music',
      'startsAt': '2026-12-20T18:00:00Z',
      'priceMinor': 150000,
      'currency': 'LKR',
      'placeId': 'plc_1',
      'regionId': 'mirissa',
      'venueName': 'Salt House',
      'isCommunity': false,
    });
    expect(item.service.id, 'evt_1');
    expect(item.service.name, 'Sunset Acoustic Night');
    expect(item.service.priceMinor, 150000);
    expect(item.vendorName, 'Salt House');
    expect(item.placeId, 'plc_1');
    expect(item.nextOccurrence, isNotNull);
  });

  test('eventsFeedProvider merges /events and /experiences?type=event', () async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(onRequest: (options, handler) {
      if (options.path == '/events') {
        handler.resolve(Response(requestOptions: options, statusCode: 200, data: [
          {'id': 'evt_1', 'title': 'Beach Cleanup', 'startsAt': '2026-12-20T08:00:00Z', 'isCommunity': true},
        ]));
        return;
      }
      if (options.path == '/experiences') {
        handler.resolve(Response(requestOptions: options, statusCode: 200, data: [
          {'service': {'id': 'svc_1', 'name': 'Full Moon Party', 'type': 'event'}, 'vendorName': 'Club', 'vendorKind': 'venue', 'category': 'nightlife', 'placeId': 'plc_2'},
        ]));
        return;
      }
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: []));
    }));

    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);

    final list = await container.read(eventsFeedProvider((lat: null, lng: null)).future);
    expect(list, hasLength(2));
    expect(list.map((e) => e.service.id), containsAll(['evt_1', 'svc_1']));
  });
}
