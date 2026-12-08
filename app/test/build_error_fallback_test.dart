import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/widgets/build_error_fallback.dart';

class _Throws extends StatelessWidget {
  const _Throws();

  @override
  Widget build(BuildContext context) => throw StateError('predictedMoments was empty');
}

void main() {
  testWidgets('shows the error and copies its details, with no Directionality or Scaffold above it', (tester) async {
    String? copied;
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, (call) async {
      if (call.method == 'Clipboard.setData') copied = (call.arguments as Map)['text'] as String?;
      return null;
    });
    addTearDown(() => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(SystemChannels.platform, null));

    final details = FlutterErrorDetails(
      exception: StateError('predictedMoments was empty'),
      stack: StackTrace.current,
      context: ErrorDescription('building DiscoverScreen'),
    );
    await tester.pumpWidget(buildErrorFallback(details));

    expect(find.text('This screen hit an error'), findsOneWidget);
    expect(find.textContaining('predictedMoments was empty'), findsOneWidget);
    await tester.tap(find.byKey(const Key('build_error_copy')));
    await tester.pump();
    expect(find.text('Copied'), findsOneWidget);
    expect(copied, contains('predictedMoments was empty'));
    expect(copied, contains('While building DiscoverScreen'));
  });

  testWidgets('replaces a widget that throws while building once set as ErrorWidget.builder', (tester) async {
    final previous = ErrorWidget.builder;
    ErrorWidget.builder = buildErrorFallback;
    addTearDown(() => ErrorWidget.builder = previous);

    await tester.pumpWidget(const MaterialApp(home: Scaffold(body: _Throws())));
    // The test framework records the build error; take it so the test passes.
    expect(tester.takeException(), isA<StateError>());
    expect(find.text('This screen hit an error'), findsOneWidget);
    expect(find.textContaining('predictedMoments was empty'), findsOneWidget);
  });
}
