import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/group/group_ws_provider.dart';
import 'package:spotto/main.dart' show buildErrorFallback;

void main() {
  testWidgets('buildErrorFallback renders error details and copies without Scaffold', (tester) async {
    String? copiedText;
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      SystemChannels.platform,
      (call) async {
        if (call.method == 'Clipboard.setData') {
          copiedText = (call.arguments as Map)['text'] as String?;
        }
        return null;
      },
    );
    addTearDown(() {
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null);
    });

    final details = FlutterErrorDetails(
      exception: StateError('Test Discover failure'),
      stack: StackTrace.fromString('#0 DiscoverScreen.build (discover_screen.dart:570)'),
    );

    await tester.pumpWidget(buildErrorFallback(details));

    expect(find.text('Something went wrong'), findsOneWidget);
    expect(find.textContaining('Test Discover failure'), findsOneWidget);
    expect(find.text('Copy details'), findsOneWidget);

    await tester.tap(find.text('Copy details'));
    await tester.pump();

    expect(find.text('Copied'), findsOneWidget);
    expect(copiedText, contains('Test Discover failure'));
    expect(copiedText, contains('DiscoverScreen.build'));
  });

  test('nearbyTravellersProvider and groupLiveLocationsProvider initialize without StateError when opted in', () async {
    SharedPreferences.setMockInitialValues({
      StoreKeys.me: jsonEncode({'id': 'u1', 'name': 'Anu', 'shareLocation': true}),
      StoreKeys.group: jsonEncode({
        'id': 'g1',
        'name': 'Crew',
        'code': 'ABC123',
        'memberIds': ['u2'],
        'members': [],
      }),
    });
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => call.method == 'read' && call.arguments['key'] == StoreKeys.token ? 'tok' : null,
    );
    addTearDown(() {
      TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
        const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
        null,
      );
    });

    final store = await LocalStore.init();
    final api = ApiClient(store);
    api.dio.interceptors.add(InterceptorsWrapper(
      onRequest: (options, handler) => handler.reject(DioException(requestOptions: options, message: 'offline')),
    ));

    final container = ProviderContainer(
      retry: (_, _) => null,
      overrides: [
        localStoreProvider.overrideWithValue(store),
        apiProvider.overrideWithValue(api),
      ],
    );
    addTearDown(container.dispose);

    expect(container.read(nearbyTravellersProvider), isEmpty);
    expect(container.read(groupLiveLocationsProvider), isEmpty);
  });
}
