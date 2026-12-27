// Conversational voice search: the mic in "+ Something else" starts a short
// spoken conversation, then shows places (voice_search.dart).

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core_engine/core_engine.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/features/traveller/discover/voice_search_sheet.dart';

import 'support/fake_speech_recognizer.dart';

/// Answers each listen with the next scripted line ('' = heard nothing).
class _ScriptedRecognizer implements SpeechRecognizer {
  _ScriptedRecognizer(this.answers);
  final List<String> answers;
  int listens = 0;

  @override
  Future<SpeechAvailability> initialize() async => SpeechAvailability.ready;

  @override
  Future<List<String>> localeIds() async => const ['en_US'];

  @override
  Future<void> listen({
    required String? localeId,
    required void Function(String text, bool isFinal) onResult,
    required void Function() onDone,
    required void Function(SpeechFailure failure) onError,
  }) async {
    final text = listens < answers.length ? answers[listens] : '';
    listens++;
    if (text.isNotEmpty) onResult(text, true);
    onDone();
  }

  @override
  Future<void> stop() async {}

  @override
  Future<void> cancel() async {}
}

class _FakeSpeaker implements VoiceSpeaker {
  final spoken = <String>[];

  @override
  Future<void> speak(String text, {bool sinhala = false}) async => spoken.add(text);

  @override
  Future<void> stop() async {}
}

Map<String, dynamic> _matchBody(List<String> names) => {
      'results': [
        for (final n in names)
          {
            'place': {'id': n.toLowerCase(), 'name': n, 'type': 'Cafe'},
            'matchPercent': 88,
            'distanceKm': 1.2,
            'label': 'great',
            'reasonTexts': ['Quiet, good for talking'],
          },
      ],
    };

const _notPopped = VoiceSearchOutcome.fallback('not popped');

Future<VoiceSearchOutcome?> _runSheet(
  WidgetTester tester, {
  required VoiceTurnSender sender,
  required SpeechRecognizer recognizer,
  required VoiceSpeaker speaker,
  String first = 'somewhere for dinner',
}) async {
  VoiceSearchOutcome? fallback = _notPopped;
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        voiceTurnSenderProvider.overrideWithValue(sender),
        voiceSpeakerProvider.overrideWithValue(speaker),
        voiceSearchOriginProvider.overrideWithValue(() async => (lat: 6.9271, lng: 79.8612)),
      ],
      child: MaterialApp(
        home: Scaffold(
          body: Builder(
            builder: (context) => ElevatedButton(
              onPressed: () async {
                fallback = await showVoiceSearchSheet(context, firstUtterance: first, recognizer: recognizer);
              },
              child: const Text('Open'),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
  return fallback;
}

void main() {
  group('VoiceSearchReply.fromJson', () {
    test('reads a question', () {
      final r = VoiceSearchReply.fromJson(
          {'action': 'ask', 'question': 'Who are you with?', 'questionNumber': 1, 'maxQuestions': 3});
      expect(r.isQuestion, isTrue);
      expect(r.question, 'Who are you with?');
      expect(r.maxQuestions, 3);
    });

    test('reads results', () {
      final r = VoiceSearchReply.fromJson({
        'action': 'search',
        'maxQuestions': 3,
        'summary': 'Here are two quiet cafes.',
        'match': _matchBody(['Kumbuk', 'Barefoot']),
      });
      expect(r.isQuestion, isFalse);
      expect(r.summary, 'Here are two quiet cafes.');
      expect(r.matches.map((m) => m.place.name), ['Kumbuk', 'Barefoot']);
    });

    test('rejects an empty question or unknown action', () {
      expect(() => VoiceSearchReply.fromJson({'action': 'ask', 'question': ' '}), throwsFormatException);
      expect(() => VoiceSearchReply.fromJson({'action': 'dance'}), throwsFormatException);
    });
  });

  test('voiceFallbackQuery joins only what the traveller said', () {
    expect(
      voiceFallbackQuery(const [
        VoiceTurn.user('dinner'),
        VoiceTurn.assistant('Who with?'),
        VoiceTurn.user('two of us'),
      ]),
      'dinner, two of us',
    );
  });

  testWidgets('with the conversation on, speaking into the mic hands the words over', (tester) async {
    SomethingElseResult? result;
    await tester.pumpWidget(MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () async {
              result = await showSomethingElseSheet(
                context,
                speechRecognizer: FakeSpeechRecognizer(finalText: 'somewhere nice for dinner'),
                voiceConversation: true,
              );
            },
            child: const Text('Open'),
          ),
        ),
      ),
    ));
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const Key('something_else_mic_button')));
    await tester.pumpAndSettle();

    expect(result?.startsConversation, isTrue);
    expect(result?.query, 'somewhere nice for dinner');
    expect(result?.source, MomentOverrideSource.voice);
    expect(find.byType(SomethingElseSheet), findsNothing);
  });

  testWidgets('asks a question aloud, listens, reads the places and hands them to the map', (tester) async {
    final calls = <List<VoiceTurn>>[];
    LatLngAt? sentAt;
    Future<VoiceSearchReply> sender(List<VoiceTurn> turns, {LatLngAt? at, bool sinhala = false}) async {
      calls.add(List.of(turns));
      sentAt = at;
      if (calls.length == 1) return const VoiceSearchReply.question('Who are you going with?');
      return VoiceSearchReply.fromJson({
        'action': 'search',
        'summary': 'Here are quiet places for two.',
        'match': _matchBody(['Kumbuk Cafe']),
      });
    }

    final speaker = _FakeSpeaker();
    final recognizer = _ScriptedRecognizer(['just the two of us']);
    final fallback = await _runSheet(tester, sender: sender, recognizer: recognizer, speaker: speaker);

    expect(calls, hasLength(2));
    expect(calls[1].map((t) => '${t.role}:${t.text}'), [
      'user:somewhere for dinner',
      'assistant:Who are you going with?',
      'user:just the two of us',
    ]);
    expect(sentAt, (lat: 6.9271, lng: 79.8612));
    expect(speaker.spoken, ['Who are you going with?', 'Here are quiet places for two.']);
    // The sheet closes; the places go on the map as numbered pins.
    expect(find.byType(VoiceSearchSheet), findsNothing);
    expect(fallback?.hasResults, isTrue);
    expect(fallback?.matches.map((m) => m.place.name), ['Kumbuk Cafe']);
    expect(fallback?.matches.single.percent, 88);
    expect(fallback?.query, 'somewhere for dinner, just the two of us');
  });

  testWidgets('when it hears nothing, it shows the mic to try again', (tester) async {
    var calls = 0;
    Future<VoiceSearchReply> sender(List<VoiceTurn> turns, {LatLngAt? at, bool sinhala = false}) async {
      calls++;
      return const VoiceSearchReply.question('What kind of food?');
    }

    final recognizer = _ScriptedRecognizer(['']);
    await _runSheet(tester, sender: sender, recognizer: recognizer, speaker: _FakeSpeaker());

    expect(calls, 1);
    expect(find.text(kVoiceHeardNothing), findsOneWidget);
    expect(find.byKey(const Key('voice_search_mic')), findsOneWidget);
  });

  testWidgets('when the server fails, it hands back what they said', (tester) async {
    Future<VoiceSearchReply> sender(List<VoiceTurn> turns, {LatLngAt? at, bool sinhala = false}) async =>
        throw Exception('503');

    final fallback = await _runSheet(
      tester,
      sender: sender,
      recognizer: _ScriptedRecognizer(const []),
      speaker: _FakeSpeaker(),
    );

    expect(fallback?.query, 'somewhere for dinner');
    expect(fallback?.hasResults, isFalse);
    expect(find.byType(VoiceSearchSheet), findsNothing);
  });
}
