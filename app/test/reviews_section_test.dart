import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  setUp(() {
    TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
      const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
      (call) async => null,
    );
  });

  final place = Place.fromJson({'id': 'plc_1', 'name': 'Harbour Cafe', 'lat': 5.94, 'lng': 80.45});

  Map<String, dynamic> review(String id, int rating, String name) => {
        'id': id, 'placeId': 'plc_1', 'rating': rating, 'text': 'Lovely spot $id', 'travellerName': name,
        'createdAt': DateTime.now().subtract(const Duration(days: 2)).toUtc().toIso8601String(),
      };

  Future<(ProviderContainer, List<Map<String, dynamic>>)> setUpContainer(List<Map<String, dynamic>> reviews) async {
    SharedPreferences.setMockInitialValues({});
    final store = await LocalStore.init();
    final api = ApiClient(store);
    final posted = <Map<String, dynamic>>[];
    api.dio.interceptors.add(InterceptorsWrapper(onRequest: (options, handler) {
      if (options.method == 'POST') {
        posted.add((options.data as Map).cast<String, dynamic>());
        handler.resolve(Response(requestOptions: options, statusCode: 200, data: {'id': 'rev_new'}));
        return;
      }
      handler.resolve(Response(requestOptions: options, statusCode: 200, data: reviews));
    }));
    final container = ProviderContainer(overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(api),
      placeDetailsProvider(place.id).overrideWith((ref) async => place),
    ]);
    return (container, posted);
  }

  Widget host(ProviderContainer c) => UncontrolledProviderScope(
        container: c,
        child: const MaterialApp(home: Scaffold(body: SingleChildScrollView(child: _Body()))),
      );

  testWidgets('shows the average, the rating bars and the first three reviews', (tester) async {
    final (container, _) = await setUpContainer([
      review('a', 5, 'Ana'),
      review('b', 4, 'Ben'),
      review('c', 3, 'Chen'),
      review('d', 4, 'Dee'),
    ]);
    addTearDown(container.dispose);
    _place = place;
    await tester.pumpWidget(host(container));
    await tester.pumpAndSettle();

    expect(find.byKey(const Key('reviews_summary')), findsOneWidget);
    expect(find.text('4.0'), findsOneWidget);
    expect(find.text('4 reviews'), findsOneWidget);
    expect(find.text('Ana'), findsOneWidget);
    expect(find.text('Dee'), findsNothing, reason: 'only three inline');
    expect(find.text('See all 4 reviews'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    container.dispose();
  });

  testWidgets('tapping a star opens the review screen with that rating and posts it', (tester) async {
    final (container, posted) = await setUpContainer([]);
    addTearDown(container.dispose);
    _place = place;
    await tester.pumpWidget(host(container));
    await tester.pumpAndSettle();

    expect(find.text('Rate and review'), findsOneWidget);
    await tester.tap(find.byKey(const Key('review_star_4')));
    await tester.pumpAndSettle();

    expect(find.byType(ReviewComposerPage), findsOneWidget);
    expect(find.text('Good'), findsOneWidget);
    await tester.tap(find.byKey(const Key('composer_star_5')));
    await tester.pump();
    expect(find.text('Excellent'), findsOneWidget);
    await tester.enterText(find.byKey(const Key('composer_text')), 'Great coffee');
    await tester.tap(find.byKey(const Key('composer_post')));
    await tester.pumpAndSettle();

    expect(posted.single['rating'], 5);
    expect(posted.single['text'], 'Great coffee');
    expect(find.byType(ReviewComposerPage), findsNothing);
    expect(find.text('Thanks! Your review is posted.'), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    container.dispose();
  });
}

late Place _place;

class _Body extends StatelessWidget {
  const _Body();
  @override
  Widget build(BuildContext context) => ReviewsSection(place: _place);
}
