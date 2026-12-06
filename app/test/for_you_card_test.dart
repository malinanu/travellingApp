import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/features/traveller/discover/for_you_card.dart';

void main() {
  testWidgets('For you now swipes between its slides', (tester) async {
    var events = 0;
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: Center(
          child: SizedBox(
            width: 360,
            child: ForYouCard(slides: [
              const Text('Moment slide', key: Key('core_engine_moment_bar')),
              ForYouSlide(
                key: const Key('discover_events_entry'),
                icon: Icons.celebration_outlined,
                title: 'Events nearby',
                subtitle: 'Live nights',
                onTap: () => events++,
              ),
            ]),
          ),
        ),
      ),
    ));

    expect(find.byKey(const Key('core_engine_moment_bar')), findsOneWidget);
    expect(find.text('Events nearby'), findsNothing); // second page, not built yet

    await tester.drag(find.byType(PageView), const Offset(-300, 0));
    await tester.pumpAndSettle();
    expect(find.text('Events nearby'), findsOneWidget);
    await tester.tap(find.byKey(const Key('discover_events_entry')));
    await tester.pumpAndSettle();
    expect(events, 1);
  });

  testWidgets('one slide shows no page dots', (tester) async {
    await tester.pumpWidget(const MaterialApp(
      home: Scaffold(body: ForYouCard(slides: [Text('Only')])),
    ));
    expect(find.byType(AnimatedContainer), findsNothing);
  });
}
