// F1 "Typed or spoken request": the mic in "+ Something else" (spec 9).

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core_engine/core_engine.dart';

import 'support/fake_speech_recognizer.dart';

Future<void> _openSheet(
  WidgetTester tester, {
  required SpeechRecognizer recognizer,
  bool appInSinhala = false,
  void Function(SomethingElseResult?)? onResult,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () async {
              final r = await showSomethingElseSheet(
                context,
                speechRecognizer: recognizer,
                appInSinhala: appInSinhala,
              );
              onResult?.call(r);
            },
            child: const Text('Open'),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

String _fieldText(WidgetTester tester) =>
    tester.widget<TextField>(find.byKey(const Key('something_else_text_field'))).controller!.text;

void main() {
  group('pickSpeechLocale', () {
    test('prefers en_LK, then en_US, then any English', () {
      expect(pickSpeechLocale(['en_US', 'en_LK', 'si_LK']), 'en_LK');
      expect(pickSpeechLocale(['en-US', 'fr_FR']), 'en-US');
      expect(pickSpeechLocale(['fr_FR', 'en_GB']), 'en_GB');
      expect(pickSpeechLocale(['fr_FR']), isNull);
    });

    test('uses Sinhala only when asked and supported', () {
      expect(pickSpeechLocale(['en_US', 'si_LK']), 'en_US');
      expect(pickSpeechLocale(['en_US', 'si_LK'], preferSinhala: true), 'si_LK');
      expect(pickSpeechLocale(['en_US'], preferSinhala: true), 'en_US');
    });
  });

  testWidgets('sheet shows its heading, then cycles example hints in the empty field', (tester) async {
    await _openSheet(tester, recognizer: FakeSpeechRecognizer());
    expect(find.text(kSomethingElseTitle), findsOneWidget);
    expect(find.text(kSomethingElsePlaceholder), findsOneWidget);
    for (final e in kSomethingElseExamples) {
      await tester.pump(kSomethingElseHintEvery);
      expect(find.text('Try "$e"'), findsOneWidget);
    }
    await tester.pump(kSomethingElseHintEvery);
    expect(find.text(kSomethingElsePlaceholder), findsOneWidget);
  });

  testWidgets('tapping the mic fills the field with the transcript and parses it', (tester) async {
    final fake = FakeSpeechRecognizer(
      partials: const ['cheap beers', 'cheap beers and live'],
      finalText: 'cheap beers and live music, 4 of us',
    );
    SomethingElseResult? result;
    await _openSheet(tester, recognizer: fake, onResult: (r) => result = r);

    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();

    expect(fake.lastLocaleId, 'en_LK');
    expect(_fieldText(tester), 'cheap beers and live music, 4 of us');
    // Parsed like typed text: the detected tags show under the field.
    final tags = parseIntentTagsFromText('cheap beers and live music, 4 of us');
    expect(tags, isNotEmpty);
    expect(find.text(TagTaxonomyConfig.resolve(tags.first)?.label ?? tags.first), findsOneWidget);
    expect(find.byKey(const Key('something_else_not_understood')), findsNothing);

    await tester.tap(find.byKey(const Key('something_else_apply_button')));
    await tester.pumpAndSettle();
    expect(result?.source, MomentOverrideSource.voice);
    expect(result?.query, 'cheap beers and live music, 4 of us');
    expect(result?.moment?.tags, tags);
  });

  testWidgets('shows listening state and live partial text, stops on tap', (tester) async {
    final fake = FakeSpeechRecognizer(
      partials: const ['quiet café'],
      finalText: 'quiet café to work, AC please',
      holdUntilStopped: true,
    );
    await _openSheet(tester, recognizer: fake);

    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pump();
    expect(_fieldText(tester), 'quiet café');
    expect(find.byTooltip('Stop listening'), findsOneWidget);

    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(_fieldText(tester), 'quiet café to work, AC please');
    expect(find.byTooltip('Speak your request'), findsOneWidget);
  });

  testWidgets('denied permission disables the mic with a short message', (tester) async {
    final fake = FakeSpeechRecognizer(availability: SpeechAvailability.permissionDenied);
    await _openSheet(tester, recognizer: fake);

    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();

    expect(find.text(kSpeechPermissionDeniedMessage), findsOneWidget);
    final mic = tester.widget<IconButton>(find.byKey(const Key('something_else_mic_button')));
    expect(mic.onPressed, isNull);
    // Typing still works.
    await tester.enterText(find.byKey(const Key('something_else_text_field')), 'sunset drinks');
    await tester.pump();
    expect(find.byKey(const Key('something_else_apply_button')), findsOneWidget);
  });

  testWidgets('no speech service hides the mic with a short message', (tester) async {
    final fake = FakeSpeechRecognizer(availability: SpeechAvailability.unavailable);
    await _openSheet(tester, recognizer: fake);

    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();

    expect(find.text(kSpeechUnavailableMessage), findsOneWidget);
    expect(find.byKey(const Key('something_else_mic_button')), findsNothing);
  });

  testWidgets('unusable typed text keeps the sheet open with the spec message', (tester) async {
    SomethingElseResult? result;
    var closed = false;
    await _openSheet(tester, recognizer: FakeSpeechRecognizer(), onResult: (r) {
      result = r;
      closed = true;
    });

    await tester.enterText(find.byKey(const Key('something_else_text_field')), 'zzqx blorp');
    await tester.pump();
    await tester.tap(find.byKey(const Key('something_else_apply_button')));
    await tester.pumpAndSettle();

    expect(find.text(kSomethingElseNotUnderstood), findsOneWidget);
    expect(find.text("Didn't quite get that. Try picking a chip?"), findsOneWidget);
    expect(closed, isFalse);
    expect(result, isNull);
  });

  testWidgets('unusable spoken text shows the spec message right away', (tester) async {
    await _openSheet(tester, recognizer: FakeSpeechRecognizer(finalText: 'zzqx blorp'));
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(find.text(kSomethingElseNotUnderstood), findsOneWidget);
  });

  testWidgets('heard nothing shows the spec message', (tester) async {
    await _openSheet(tester, recognizer: FakeSpeechRecognizer(failure: SpeechFailure.noMatch));
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(find.text(kSomethingElseNotUnderstood), findsOneWidget);
  });

  testWidgets('Sinhala speech is offered only when the app is in Sinhala', (tester) async {
    final fake = FakeSpeechRecognizer(locales: const ['en_US', 'si_LK'], finalText: 'quiet coffee');
    await _openSheet(tester, recognizer: fake);
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(find.byKey(const Key('something_else_speech_si')), findsNothing);
    expect(fake.lastLocaleId, 'en_US');

    Navigator.of(tester.element(find.byKey(const Key('something_else_text_field')))).pop();
    await tester.pumpAndSettle();

    final siFake = FakeSpeechRecognizer(locales: const ['en_US', 'si_LK'], finalText: 'quiet coffee');
    await _openSheet(tester, recognizer: siFake, appInSinhala: true);
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(siFake.lastLocaleId, 'en_US');
    await tester.tap(find.byKey(const Key('something_else_speech_si')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();
    expect(siFake.lastLocaleId, 'si_LK');
  });
}
