// Profile > Interests: category tabs only (no "All"), a few chips each and
// "View more" for the rest (profile_screen.dart, InterestsPicker).

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/catalog/signup_options.dart';
import 'package:spotto/features/traveller/profile/profile_screen.dart';

void main() {
  final options = SignupOptions(travelStyles: const [], interests: [
    for (var i = 0; i < 12; i++) SignupOption(slug: 'act$i', label: 'Activity $i', category: 'activity'),
    const SignupOption(slug: 'quiet', label: 'Quiet', category: 'vibe'),
  ]);

  Future<List<String>> pump(WidgetTester tester, {List<String>? selected}) async {
    final picked = selected ?? <String>[];
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: StatefulBuilder(
          builder: (context, setState) => InterestsPicker(
            options: options,
            selected: picked,
            languageCode: 'en',
            onToggle: (s) => setState(() => picked.contains(s) ? picked.remove(s) : picked.add(s)),
          ),
        ),
      ),
    ));
    return picked;
  }

  testWidgets('no All tab; the first category is open with a few chips and View more', (tester) async {
    await pump(tester);
    expect(find.text('All'), findsNothing);
    expect(find.text('Activity'), findsOneWidget);
    expect(find.text('Vibe'), findsOneWidget);
    expect(find.text('Activity 0'), findsOneWidget);
    expect(find.text('Activity ${kInterestsCollapsedCount - 1}'), findsOneWidget);
    expect(find.text('Activity $kInterestsCollapsedCount'), findsNothing);
    expect(find.text('Quiet'), findsNothing);

    await tester.tap(find.byKey(const Key('profile_interests_more')));
    await tester.pump();
    expect(find.text('Activity 11'), findsOneWidget);
    expect(find.text('Show less'), findsOneWidget);

    await tester.tap(find.text('Vibe'));
    await tester.pump();
    expect(find.text('Quiet'), findsOneWidget);
    expect(find.byKey(const Key('profile_interests_more')), findsNothing, reason: 'one chip needs no View more');
  });

  testWidgets('a tab shows how many of its interests are picked', (tester) async {
    final picked = await pump(tester, selected: ['quiet']);
    expect(find.text('Vibe · 1'), findsOneWidget);
    await tester.tap(find.text('Activity 0'));
    await tester.pump();
    expect(picked, contains('act0'));
    expect(find.text('Activity · 1'), findsOneWidget);
  });
}
