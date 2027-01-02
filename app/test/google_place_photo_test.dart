import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:spotto/core/widgets/illustration.dart';
import 'package:spotto/features/traveller/place_detail/google_place_photo.dart';

void main() {
  test('parses the live photo and keeps only named authors', () {
    final p = GooglePlacePhoto.fromJson({
      'url': 'https://lh3.googleusercontent.com/p/x=w1000',
      'authors': [
        {'name': 'Nimal', 'uri': 'https://maps.google.com/maps/contrib/1'},
        {'name': ''},
      ],
    });
    expect(p.url, 'https://lh3.googleusercontent.com/p/x=w1000');
    expect(p.authors.map((a) => a.name), ['Nimal']);
    expect(p.source, 'Google Maps');
  });

  testWidgets('credit names the author and Google Maps', (tester) async {
    const photo = GooglePlacePhoto(
      url: 'https://lh3.googleusercontent.com/p/x',
      authors: [GooglePhotoAuthor(name: 'Nimal', uri: 'https://maps.google.com/maps/contrib/1')],
      source: 'Google Maps',
    );
    await tester.pumpWidget(const MaterialApp(home: Scaffold(body: GooglePhotoCredit(photo: photo))));
    expect(find.text('Photo: Nimal · Google Maps'), findsOneWidget);
  });

  testWidgets('header falls back to the illustration when there is no Google photo', (tester) async {
    await tester.pumpWidget(ProviderScope(
      overrides: [googlePlacePhotoProvider('plc_1').overrideWith((ref) async => null)],
      child: const MaterialApp(
        home: Scaffold(
          body: SizedBox(height: 170, child: GooglePlacePhotoHeader(placeId: 'plc_1', illustrationKind: 'surf')),
        ),
      ),
    ));
    await tester.pump();
    expect(find.byType(Illustration), findsOneWidget);
    expect(find.byType(GooglePhotoCredit), findsNothing);
  });
}
