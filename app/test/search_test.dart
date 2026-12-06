import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/ads.dart';
import 'package:spotto/data/models/content.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/data/repositories/ads_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/search/search_screen.dart';
import 'package:spotto/features/traveller/stories/story_paywall.dart';

class _FixedPlaces extends PlacesNotifier {
  @override
  List<Place> build() => [
        Place.fromJson({'id': 'plc_rock', 'name': 'Sigiriya Rock', 'type': 'Heritage', 'region': 'Sigiriya'}),
      ];
}

const _audio = ContentItem(
  id: 'cnt_audio',
  kind: ContentKind.audio,
  title: 'The story of Sigiriya',
  priceMinor: 150000,
  locked: true,
  approxUsdMinor: 500,
);
const _blog = ContentItem(id: 'cnt_blog', kind: ContentKind.blog, title: 'Sigiriya in one day');

Future<void> _pump(WidgetTester tester, String q, SearchResults results) async {
  await tester.pumpWidget(ProviderScope(
    overrides: [
      placesProvider.overrideWith(_FixedPlaces.new),
      searchProvider.overrideWith((ref, query) async => results),
      adsProvider.overrideWith((ref, req) async => const <Ad>[]),
    ],
    child: MaterialApp(home: SearchScreen(initialQuery: q)),
  ));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a place search lists places, then guides with their price', (tester) async {
    await _pump(
      tester,
      'Sigiriya',
      const SearchResults(placeIds: ['plc_rock', 'plc_not_loaded'], content: [_audio, _blog]),
    );
    expect(find.text('PLACES'), findsOneWidget);
    expect(find.text('AUDIO GUIDES & STORIES'), findsOneWidget);
    expect(find.text('Sigiriya Rock'), findsOneWidget);
    expect(find.byKey(const ValueKey('search_place_plc_not_loaded')), findsNothing);
    expect(tester.getTopLeft(find.text('PLACES')).dy,
        lessThan(tester.getTopLeft(find.text('AUDIO GUIDES & STORIES')).dy));
    expect(find.text('LKR 1,500'), findsOneWidget); // the paid guide
    expect(find.text('Free'), findsOneWidget); // the blog
  });

  testWidgets('asking for audio guides puts guides before places', (tester) async {
    await _pump(
      tester,
      'Sigiriya audio guide',
      const SearchResults(placeIds: ['plc_rock'], content: [_audio], types: ['audio']),
    );
    expect(tester.getTopLeft(find.text('AUDIO GUIDES & STORIES')).dy,
        lessThan(tester.getTopLeft(find.text('PLACES')).dy));
  });

  testWidgets('no results says so', (tester) async {
    await _pump(tester, 'zzz', const SearchResults());
    expect(find.text('Nothing for "zzz" yet.'), findsOneWidget);
  });

  test('price labels carry an approximate dollar price', () {
    expect(storyPriceLabel(_audio), 'LKR 1,500 (~US\$5)');
    expect(storyPriceLabel(const ContentItem(id: 'x', kind: ContentKind.blog, title: '', priceMinor: 20000)),
        'LKR 200');
  });

  testWidgets('the paywall offers the unlock at its price', (tester) async {
    await tester.pumpWidget(const ProviderScope(
      child: MaterialApp(home: Scaffold(body: SingleChildScrollView(child: StoryPaywall(item: _audio))))),
    );
    expect(find.text('Unlock the full audio guide'), findsOneWidget);
    expect(find.text('Unlock · LKR 1,500 (~US\$5)'), findsOneWidget);
    final button = tester.widget<FilledButton>(find.byKey(const Key('story_unlock')));
    expect(button.onPressed, isNotNull);
  });
}
