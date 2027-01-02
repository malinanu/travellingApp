// Typed requests in the vibe sheet ("What do you feel like?"): plain
// sentences are understood, a named town moves the search there, and the AI
// search's places come back with a short title.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core_engine/core_engine.dart';
import 'package:spotto/core_engine/todays_plan.dart';
import 'package:spotto/core_engine/voice_search.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/features/traveller/discover/todays_plan_ui.dart';

import 'support/fake_speech_recognizer.dart';

VibeMatch _match(String id, {double lat = 9.66, double lng = 80.02, int pct = 88}) => VibeMatch(
      place: Place.fromJson({'id': id, 'name': id, 'type': 'Restaurant', 'lat': lat, 'lng': lng}),
      percent: pct,
      distanceKm: 1.2,
    );

Future<void> _openSheet(
  WidgetTester tester, {
  TypedVibeSearch? textSearch,
  required void Function(SomethingElseResult?) onResult,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: Builder(
          builder: (context) => ElevatedButton(
            onPressed: () async => onResult(await showSomethingElseSheet(
              context,
              speechRecognizer: FakeSpeechRecognizer(),
              textSearch: textSearch,
            )),
            child: const Text('Open'),
          ),
        ),
      ),
    ),
  );
  await tester.tap(find.text('Open'));
  await tester.pumpAndSettle();
}

Future<void> _send(WidgetTester tester, String text) async {
  await tester.enterText(find.byKey(const Key('something_else_text_field')), text);
  await tester.pump();
  await tester.tap(find.byKey(const Key('something_else_apply_button')));
}

void main() {
  group('reading a plain request on the phone', () {
    test('a drink with friends', () {
      const q = 'can you suggest me a place that me and my friends can go and have a drink';
      expect(queryIsUnderstood(q), isTrue);
      expect(categoriesForQuery(q), contains('bars'));
      expect(parseIntentTagsFromText(q), containsAll(['social', 'nightlife']));
      expect(areaNamedIn(q), isNull);
      expect(shortLabelFor(q), 'Drinks with friends');
    });

    test('dinner in a named town, even misheard', () {
      for (final q in ['find a dinner place in Colombo', 'final dinner place in Colombo']) {
        expect(queryIsUnderstood(q), isTrue, reason: q);
        expect(categoriesForQuery(q), contains('restaurants'));
        expect(areaNamedIn(q)?.name, 'Colombo');
        expect(shortLabelFor(q), 'Dinner in Colombo');
      }
      expect(areaNamedIn('dinner somewhere in Jaffna')?.name, 'Jaffna');
    });

    test('"here" and everyday words are never a town', () {
      expect(areaNamedIn('I want to have a drink with my friends here'), isNull);
      expect(areaNamedIn('quiet café to work, AC please'), isNull);
      expect(shortLabelFor('quiet café to work'), 'Coffee');
    });

    test('nonsense is still not understood', () {
      expect(queryIsUnderstood('zzqx blorp'), isFalse);
      expect(shortLabelFor('zzqx blorp'), isNull);
    });
  });

  group('where the circle goes', () {
    const jaffna = (name: 'Jaffna', lat: 9.6615, lng: 80.0255);
    const mirissa = (lat: 5.9483, lng: 80.4716);
    TodaysPlan plan({SearchArea? area}) => TodaysPlan(day: '2027-01-02', customQuery: 'dinner', area: area);

    test('a named town far away moves the circle there', () {
      final c = planCenter(plan: plan(area: jaffna), device: mirissa, mapCenter: null, radiusKm: 5);
      expect(c?.$1.lat, jaffna.lat);
      expect(c?.$2, isFalse);
    });

    test('already in the named town, or no town named: around the traveller', () {
      final inTown = planCenter(
          plan: plan(area: jaffna), device: (lat: 9.665, lng: 80.03), mapCenter: null, radiusKm: 5);
      expect(inTown?.$2, isTrue);
      final here = planCenter(plan: plan(), device: mirissa, mapCenter: null, radiusKm: 5);
      expect(here?.$1.lat, mirissa.lat);
      expect(here?.$2, isTrue);
    });

    test('the town is kept with the plan across a restart', () {
      final p = TodaysPlan(day: '2027-01-02', customQuery: 'dinner in Jaffna', label: 'Dinner in Jaffna', area: jaffna);
      final back = TodaysPlan.fromJson(p.toJson());
      expect(back.area?.name, 'Jaffna');
      expect(back.area?.lat, jaffna.lat);
      expect(back.label, 'Dinner in Jaffna');
    });
  });

  group('the sheet with the AI search on', () {
    testWidgets('sends what they typed and hands back its places, title and town', (tester) async {
      String? sent;
      SomethingElseResult? result;
      await _openSheet(
        tester,
        textSearch: (text, {sinhala = false}) async {
          sent = text;
          return VoiceSearchReply.results('Here are dinner spots in Jaffna.', [_match('a'), _match('b')],
              label: 'Dinner in Jaffna', area: (name: 'Jaffna', lat: 9.6615, lng: 80.0255));
        },
        onResult: (r) => result = r,
      );
      await _send(tester, 'I want dinner somewhere in Jaffna');
      await tester.pump();
      await tester.pumpAndSettle();

      expect(sent, 'I want dinner somewhere in Jaffna');
      expect(result?.query, 'I want dinner somewhere in Jaffna');
      expect(result?.searchReply?.matches.length, 2);
      expect(result?.searchReply?.label, 'Dinner in Jaffna');
      expect(result?.searchReply?.area?.name, 'Jaffna');
    });

    testWidgets('shows that it is finding places while it waits', (tester) async {
      await _openSheet(
        tester,
        textSearch: (text, {sinhala = false}) => Future<VoiceSearchReply>.delayed(
            const Duration(seconds: 1), () => const VoiceSearchReply.results('ok', [])),
        onResult: (_) {},
      );
      await _send(tester, 'dinner in Colombo');
      await tester.pump();
      expect(find.text(kSomethingElseSearching), findsOneWidget);
      await tester.pump(const Duration(seconds: 1));
      await tester.pumpAndSettle();
      expect(find.text(kSomethingElseSearching), findsNothing);
    });

    testWidgets('when the AI search fails, the phone reads the words instead', (tester) async {
      SomethingElseResult? result;
      var closed = false;
      await _openSheet(
        tester,
        textSearch: (text, {sinhala = false}) async => throw Exception('offline'),
        onResult: (r) {
          result = r;
          closed = true;
        },
      );
      await _send(tester, 'find a dinner place in Colombo');
      await tester.pumpAndSettle();
      expect(closed, isTrue);
      expect(result?.searchReply, isNull);
      expect(result?.source, MomentOverrideSource.text);
      expect(result?.query, 'find a dinner place in Colombo');
    });

    testWidgets('a failed search on nonsense still says it did not understand', (tester) async {
      var closed = false;
      await _openSheet(
        tester,
        textSearch: (text, {sinhala = false}) async => throw Exception('offline'),
        onResult: (_) => closed = true,
      );
      await _send(tester, 'zzqx blorp');
      await tester.pumpAndSettle();
      expect(find.text(kSomethingElseNotUnderstood), findsOneWidget);
      expect(closed, isFalse);
    });
  });

  testWidgets('the found spots show side by side, each with its match %', (tester) async {
    Place? opened;
    await tester.pumpWidget(ProviderScope(
      overrides: [
        vibeMatchesProvider.overrideWithValue(VibeMatches(
          center: (lat: 9.66, lng: 80.02),
          radiusKm: 5,
          matches: [_match('a', pct: 92), _match('b', pct: 81), _match('c', pct: 74)],
        )),
      ],
      child: MaterialApp(
        home: Scaffold(body: VibeSpotStrip(onOpenPlace: (p) => opened = p)),
      ),
    ));
    await tester.pumpAndSettle();
    for (final (id, pct) in [('a', 92), ('b', 81), ('c', 74)]) {
      expect(find.byKey(Key('vibe_spot_$id')), findsOneWidget);
      expect(
        find.descendant(of: find.byKey(Key('vibe_spot_percent_$id')), matching: find.text('$pct%')),
        findsOneWidget,
      );
    }
    await tester.tap(find.byKey(const Key('vibe_spot_b')));
    await tester.pumpAndSettle();
    expect(opened?.id, 'b');
  });
}
