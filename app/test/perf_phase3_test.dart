import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/repositories/repositories.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  test('CategoriesNotifier serves LocalStore cache on cold start and honors 304 Not Modified', () async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    await store.setJsonList(StoreKeys.categories, [
      {'id': 'food', 'label': 'Food & Drink', 'segment': 'food', 'icon': 'restaurant'},
    ]);
    await store.setString(StoreKeys.categoriesEtag, '"cat-v1"');

    String? sentIfNoneMatch;
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(onRequest: (options, handler) {
      if (options.path == '/categories') {
        sentIfNoneMatch = options.headers['If-None-Match'] as String?;
        handler.resolve(Response(requestOptions: options, statusCode: 304));
        return;
      }
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: []));
    }));

    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);

    final initial = container.read(categoriesProvider);
    expect(initial, hasLength(1));
    expect(initial.first.id, 'food');

    await container.read(categoriesProvider.notifier).refresh();
    expect(sentIfNoneMatch, '"cat-v1"');
    expect(container.read(categoriesProvider).first.label, 'Food & Drink');
  });

  test('PlacesNotifier loadMore appends next page via offset/limit without duplicating', () async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    await store.setJsonList(StoreKeys.places, [
      for (var i = 0; i < kPlacesPageSize; i++)
        {'id': 'plc_$i', 'name': 'Place $i', 'lat': 6.0, 'lng': 80.0},
    ]);

    final requestedOffsets = <dynamic>[];
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(onRequest: (options, handler) {
      if (options.path == '/places') {
        requestedOffsets.add(options.queryParameters['offset']);
        handler.resolve(Response(
          requestOptions: options,
          statusCode: 200,
          data: [
            {'id': 'plc_0', 'name': 'Place 0', 'lat': 6.0, 'lng': 80.0},
            {'id': 'plc_next', 'name': 'Place Next', 'lat': 6.0, 'lng': 80.0},
          ],
        ));
        return;
      }
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: []));
    }));

    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);

    final initial = container.read(placesProvider);
    expect(initial, hasLength(kPlacesPageSize));

    container.read(placesHasMoreProvider.notifier).state = true;
    await container.read(placesProvider.notifier).loadMore();

    expect(requestedOffsets, contains(kPlacesPageSize));
    final updated = container.read(placesProvider);
    expect(updated, hasLength(kPlacesPageSize + 1));
    expect(updated.last.id, 'plc_next');
    expect(container.read(placesHasMoreProvider), isFalse);
  });

  test('BookingsNotifier skips corrupt cached entries instead of crashing cold start', () async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    await store.setJsonList(StoreKeys.bookings, [
      'not-a-map',
      {'id': 'bkg_1', 'placeId': 'plc_1', 'serviceId': 'svc_1', 'status': 'confirmed', 'partySize': 2},
    ]);

    final api = ApiClient(store);
    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
    ]);
    addTearDown(container.dispose);

    final bookings = container.read(bookingsProvider);
    expect(bookings, hasLength(1));
    expect(bookings.first.id, 'bkg_1');
  });
}
