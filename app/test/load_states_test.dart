import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/widgets/load_states.dart';
import 'package:spotto/core/widgets/press_scale.dart';

void main() {
  testWidgets('LoadErrorView says what failed and Try again retries', (tester) async {
    var retries = 0;
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(body: LoadErrorView(title: "Couldn't load events", onRetry: () => retries++)),
    ));
    expect(find.text("Couldn't load events"), findsOneWidget);
    await tester.tap(find.byKey(const Key('load-error-retry')));
    expect(retries, 1);
  });

  testWidgets('PlaceholderList shows rows and no spinner', (tester) async {
    await tester.pumpWidget(const MaterialApp(home: Scaffold(body: PlaceholderList(rows: 3))));
    expect(find.byType(PlaceholderRow), findsNWidgets(3));
    expect(find.byType(CircularProgressIndicator), findsNothing);
  });

  testWidgets('PressScale gives a light tap buzz, unless turned off', (tester) async {
    final calls = <String>[];
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'HapticFeedback.vibrate') calls.add(call.arguments as String);
      return null;
    });
    var taps = 0;
    await tester.pumpWidget(MaterialApp(
      home: Column(children: [
        PressScale(key: const Key('on'), onTap: () => taps++, child: const SizedBox(width: 80, height: 80)),
        PressScale(key: const Key('off'), haptic: false, onTap: () => taps++, child: const SizedBox(width: 80, height: 80)),
      ]),
    ));
    await tester.tap(find.byKey(const Key('on')));
    await tester.tap(find.byKey(const Key('off')));
    expect(taps, 2);
    expect(calls, ['HapticFeedbackType.lightImpact']);
  });
}
