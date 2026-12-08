import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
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
}
