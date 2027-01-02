import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/widgets/stagger_in.dart';

void main() {
  testWidgets('first rows rise in, later rows and reduced motion appear at once', (tester) async {
    await tester.pumpWidget(const MaterialApp(
      home: Column(children: [
        StaggerIn(index: 0, child: Text('first')),
        StaggerIn(index: kStaggerMaxIndex + 1, child: Text('late')),
      ]),
    ));
    expect(find.ancestor(of: find.text('first'), matching: find.byType(Opacity)), findsOneWidget);
    expect(find.ancestor(of: find.text('late'), matching: find.byType(Opacity)), findsNothing);
    await tester.pumpAndSettle();
    expect(find.ancestor(of: find.text('first'), matching: find.byType(Opacity)), findsNothing);

    await tester.pumpWidget(const MaterialApp(
      home: MediaQuery(
        data: MediaQueryData(disableAnimations: true),
        child: StaggerIn(index: 0, child: Text('calm')),
      ),
    ));
    expect(find.ancestor(of: find.text('calm'), matching: find.byType(Opacity)), findsNothing);
  });

  testWidgets('a rising row can be tapped straight away', (tester) async {
    var taps = 0;
    await tester.pumpWidget(MaterialApp(
      home: StaggerIn(index: 3, child: TextButton(onPressed: () => taps++, child: const Text('tap'))),
    ));
    await tester.pump(const Duration(milliseconds: 10));
    await tester.tap(find.text('tap'), warnIfMissed: false);
    expect(taps, 1);
  });
}
