// "Verified by Spotto" badge (M4): the place payload's verified flags, the
// badge's explanation on tap, and ticks on verified facts only.

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/widgets/verified_badge.dart';
import 'package:spotto/data/models/models.dart';

Widget _wrap(Widget child) => MaterialApp(home: Scaffold(body: Center(child: child)));

void main() {
  group('Place.fromJson', () {
    test('reads the verified flag, facts and tags', () {
      final p = Place.fromJson({
        'id': 'plc_1',
        'name': 'Checked Cafe',
        'tags': ['Parking', 'Live music'],
        'verified': true,
        'verifiedFacts': ['feat_wifi', 'amenity:parking'],
        'verifiedTags': ['Parking'],
      });
      expect(p.verified, isTrue);
      expect(p.verifiedFacts, ['feat_wifi', 'amenity:parking']);
      expect(p.verifiedTags, ['Parking']);
    });

    test('defaults to not verified when the server sends nothing', () {
      final p = Place.fromJson({'id': 'plc_2', 'name': 'Curated Viewpoint'});
      expect(p.verified, isFalse);
      expect(p.verifiedFacts, isEmpty);
      expect(p.verifiedTags, isEmpty);
    });
  });

  testWidgets('badge explains itself on tap', (tester) async {
    await tester.pumpWidget(_wrap(const VerifiedBadge()));
    expect(find.text('Verified by Spotto'), findsOneWidget);
    expect(find.text(kVerifiedExplanation), findsNothing);

    await tester.tap(find.byType(VerifiedBadge));
    await tester.pumpAndSettle();
    expect(find.text(kVerifiedExplanation), findsOneWidget);
    expect(find.text("Spotto's team checked this place's details."), findsOneWidget);

    await tester.tap(find.text('Got it'));
    await tester.pumpAndSettle();
    expect(find.text(kVerifiedExplanation), findsNothing);
  });

  testWidgets('compact badge is an icon with a label and the same explanation', (tester) async {
    await tester.pumpWidget(_wrap(const VerifiedBadge(compact: true)));
    expect(find.text('Verified by Spotto'), findsNothing);
    expect(find.byIcon(Icons.verified_rounded), findsOneWidget);
    expect(find.bySemanticsLabel('Verified by Spotto'), findsOneWidget);

    await tester.tap(find.byType(VerifiedBadge));
    await tester.pumpAndSettle();
    expect(find.text(kVerifiedExplanation), findsOneWidget);
  });

  testWidgets('only verified tags get a tick; unverified ones still show', (tester) async {
    final place = Place.fromJson({
      'id': 'plc_3',
      'name': 'Tag Cafe',
      'tags': ['Parking', 'Live music'],
      'verifiedTags': ['Parking'],
    });
    await tester.pumpWidget(_wrap(Wrap(children: [
      for (final t in place.tags) FactTagPill(label: t, verified: place.verifiedTags.contains(t)),
    ])));

    expect(find.text('Parking'), findsOneWidget);
    expect(find.text('Live music'), findsOneWidget);
    expect(find.byIcon(Icons.check_circle_rounded), findsOneWidget);
    final tick = find.ancestor(of: find.byIcon(Icons.check_circle_rounded), matching: find.byType(FactTagPill));
    expect(tester.widget<FactTagPill>(tick).label, 'Parking');
    expect(find.bySemanticsLabel('Parking, checked by Spotto'), findsOneWidget);
    expect(find.bySemanticsLabel('Live music'), findsOneWidget);
  });
}
