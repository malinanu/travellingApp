// Saved guides ("Save to read later"): saving sends the picked track,
// the list comes from the server, and a failed remove puts the guide back.

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/saved_guides_repository.dart';

Map<String, dynamic> _saved(String id, String lang, String depth) => {
      'guide': {'id': id, 'type': 'audio', 'title': 'Guide $id'},
      'language': lang,
      'depth': depth,
      'savedAt': '2026-12-26T10:00:00Z',
    };

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('save sends the track, remove rolls back when the server refuses', () async {
    SharedPreferences.setMockInitialValues({StoreKeys.auth: true});
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'tok' : null,
    );
    final store = await LocalStore.init();
    final server = <Map<String, dynamic>>[];
    final puts = <Object?>[];
    var failDelete = false;
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(onRequest: (o, h) {
      final ok = Response(requestOptions: o, statusCode: 200);
      if (o.method == 'GET' && o.path == '/me/saved-guides') {
        h.resolve(ok..data = {'items': List.of(server), 'max': 200});
      } else if (o.method == 'PUT' && o.path.startsWith('/me/saved-guides/')) {
        puts.add(o.data);
        final body = o.data as Map;
        server.insert(0, _saved(o.path.split('/').last, body['language'] as String, body['depth'] as String));
        h.resolve(ok..data = {'saved': true});
      } else if (o.method == 'DELETE' && !failDelete) {
        server.removeWhere((g) => (g['guide'] as Map)['id'] == o.path.split('/').last);
        h.resolve(ok..data = {'saved': false});
      } else {
        h.reject(DioException(requestOptions: o, message: 'refused'));
      }
    }));
    final container = ProviderContainer(
      retry: (_, _) => null,
      overrides: [localStoreProvider.overrideWithValue(store), apiProvider.overrideWithValue(api)],
    );
    addTearDown(container.dispose);

    final notifier = container.read(savedGuidesProvider.notifier);
    await notifier.save('g1', language: 'si', depth: 'quick');
    expect(puts.single, {'language': 'si', 'depth': 'quick'});
    final list = container.read(savedGuidesProvider);
    expect(list.single.guide.id, 'g1');
    expect(list.single.route, '/story/g1?lang=si&depth=quick');
    expect(notifier.isSaved('g1'), isTrue);
    expect(store.getJsonList(savedGuidesStoreKey), hasLength(1), reason: 'kept for offline');

    failDelete = true;
    await expectLater(notifier.remove('g1'), throwsA(isA<DioException>()));
    expect(notifier.isSaved('g1'), isTrue, reason: 'a refused remove puts the guide back');

    failDelete = false;
    await notifier.remove('g1');
    expect(container.read(savedGuidesProvider), isEmpty);
    expect(server, isEmpty);
  });
}
