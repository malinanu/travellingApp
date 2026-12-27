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

  testWidgets('a slide taller than the old fixed height fits without overflow', (tester) async {
    await tester.pumpWidget(MaterialApp(
      home: MediaQuery(
        data: const MediaQueryData(size: Size(320, 640), textScaler: TextScaler.linear(1.5)),
        child: Scaffold(
          body: Align(
            alignment: Alignment.bottomCenter,
            child: ForYouCard(slides: [
              Column(
                key: const Key('tall_slide'),
                mainAxisSize: MainAxisSize.min,
                children: [for (var i = 0; i < 5; i++) const Text('A line of the moment card')],
              ),
              const Text('Second'),
            ]),
          ),
        ),
      ),
    ));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    final slide = tester.getSize(find.byKey(const Key('tall_slide')));
    expect(slide.height, greaterThan(kForYouCardHeight));
    final page = tester.getSize(find.byType(PageView));
    expect(page.height, closeTo(slide.height, 0.5), reason: 'the card takes the slide\'s own height');
  });
}
