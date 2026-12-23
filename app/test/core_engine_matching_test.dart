import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/analytics/place_events.dart';
import 'package:spotto/core/utils/analytics_service.dart';
import 'package:spotto/core_engine/core_engine.dart';
import 'package:spotto/data/models/models.dart';

import 'support/fake_speech_recognizer.dart';

Place _makePlace({
  required String id,
  required String name,
  String categoryId = 'coffee',
  String region = 'Weligama',
  String regionId = 'weligama',
  double rating = 4.6,
  int reviews = 42,
  double? distanceKm = 1.2,
  String priceLevel = r'$$',
  bool openNow = true,
  List<String> bestTimes = const ['morning', 'afternoon'],
  List<String> tags = const ['cafe', 'coworking', 'quiet'],
  List<String> styles = const ['digital-nomad'],
  bool seaView = false,
  bool indoor = true,
  bool hasWifi = true,
  double lat = 5.972,
  double lng = 80.429,
}) {
  return Place(
    id: id,
    name: name,
    type: categoryId,
    categoryId: categoryId,
    region: region,
    regionId: regionId,
    icon: 'Coffee',
    color: 'teal',
    x: 50,
    y: 50,
    lat: lat,
    lng: lng,
    rating: rating,
    reviews: reviews,
    distance: distanceKm != null ? '${distanceKm.toStringAsFixed(1)} km' : '',
    distanceKm: distanceKm,
    priceLevel: priceLevel,
    wifi: WifiInfo(
      score: hasWifi ? 4.5 : 0.0,
      speed: hasWifi ? '50 Mbps' : '',
      label: hasWifi ? 'Fast Wi-Fi' : '',
    ),
    hours: '08:00 - 20:00',
    openNow: openNow,
    bestTimes: bestTimes,
    deal: Deal.none,
    tags: tags,
    blurb: 'Test spot',
    seaView: seaView,
    indoor: indoor,
    photo: 'cowork',
    styles: styles,
  );
}

void main() {
  group('Core Engine 5/9 — MomentPredictor & MomentBar', () {
    test('predicts morning surf/coffee moments in morning and sunset/dinner in evening', () {
      final predictor = MomentPredictor(clock: () => DateTime(2026, 12, 5, 8, 30));
      final profile = UserProfile(
        id: 'u1',
        displayName: 'Alex',
        preferredTags: ['surf', 'cafe'],
      );

      final morningMoments = predictor.predict(
        profile: profile,
        context: TravelContext(currentAreaId: 'weligama', timeSlot: 'morning'),
      );
      expect(morningMoments, isNotEmpty);
      expect(
        morningMoments.first.bestTimeSlots,
        contains('morning'),
      );

      final eveningMoments = predictor.predict(
        profile: profile,
        context: TravelContext(currentAreaId: 'weligama', timeSlot: 'evening'),
      );
      expect(eveningMoments, isNotEmpty);
      expect(
        eveningMoments.first.bestTimeSlots,
        contains('evening'),
      );
      expect(eveningMoments.first.id, isNot(morningMoments.first.id));
    });

    test('rainy weather boosts indoor-friendly moments over outdoor ones', () {
      final predictor = MomentPredictor(clock: () => DateTime(2026, 12, 5, 14, 0));
      final rainyMoments = predictor.predict(
        context: TravelContext(
          currentAreaId: 'galle-fort',
          timeSlot: 'afternoon',
          weatherCondition: 'Heavy Rain',
        ),
      );
      expect(rainyMoments.first.id, anyOf('rainy_day_wellness', 'specialty_coffee_work', 'local_rice_curry'));
    });

    test('respects avoidedTags and activeIntentTags', () {
      final predictor = MomentPredictor();
      final profile = UserProfile(
        id: 'u2',
        displayName: 'Maya',
        avoidedTags: ['surf'],
      );
      final moments = predictor.predict(
        profile: profile,
        context: TravelContext(
          timeSlot: 'morning',
          activeIntentTags: ['heritage-temple'],
        ),
      );
      expect(moments.any((m) => m.tags.contains('surf')), isFalse);
      expect(moments.first.id, 'heritage_walk');
    });

    testWidgets('MomentBar renders active moment, alternatives, and callbacks', (tester) async {
      final active = Moment(
        id: 'dawn_surf',
        title: 'Dawn Patrol Surf',
        subtitle: 'Catch clean morning swells · Weligama',
        areaId: 'weligama',
        tags: const ['surf'],
        bestTimeSlots: const ['morning'],
      );
      final alt = Moment(
        id: 'specialty_coffee_work',
        title: 'Coffee & Deep Work',
        areaId: 'weligama',
        tags: const ['cafe', 'coworking'],
        bestTimeSlots: const ['morning'],
      );

      Moment? selected;
      var somethingElseTapped = false;
      var resetTapped = false;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: MomentBar(
              activeMoment: active,
              alternatives: [active, alt],
              isOverridden: true,
              onSelectMoment: (m) => selected = m,
              onSomethingElse: () => somethingElseTapped = true,
              onClearOverride: () => resetTapped = true,
            ),
          ),
        ),
      );

      expect(find.text('Dawn Patrol Surf'), findsOneWidget);
      expect(find.text('Your vibe'), findsOneWidget);
      expect(find.text('Coffee & Deep Work'), findsOneWidget);

      await tester.tap(find.text('Coffee & Deep Work'));
      expect(selected?.id, 'specialty_coffee_work');

      await tester.tap(find.byKey(const Key('moment_bar_something_else')));
      expect(somethingElseTapped, isTrue);

      await tester.tap(find.byKey(const Key('moment_bar_reset_override')));
      expect(resetTapped, isTrue);
    });
  });

  group('Core Engine 6/9 — MatchingEngine', () {
    const engine = MatchingEngine();

    test('scores and ranks matching place higher with percentage, label, and reasons', () {
      final cafe = _makePlace(
        id: 'p_cafe',
        name: 'Kaffeine Lab',
        categoryId: 'coffee',
        tags: ['cafe', 'coworking', 'quiet'],
        bestTimes: ['morning', 'afternoon'],
        openNow: true,
        priceLevel: r'$$',
        rating: 4.8,
        distanceKm: 0.8,
      );
      final club = _makePlace(
        id: 'p_club',
        name: 'Loud Beach Club',
        categoryId: 'nightlife',
        tags: ['nightlife', 'social'],
        bestTimes: ['night'],
        openNow: false,
        priceLevel: r'$$$',
        rating: 3.9,
        distanceKm: 6.5,
        indoor: false,
        hasWifi: false,
      );

      final profile = UserProfile(
        id: 'u1',
        displayName: 'Sam',
        preferredTags: ['cafe', 'coworking', 'quiet'],
        budgetTier: BudgetTier.midRange,
      );
      final context = TravelContext(
        currentAreaId: 'weligama',
        timeSlot: 'morning',
        weatherCondition: 'Rain',
      );
      final moment = Moment(
        id: 'specialty_coffee_work',
        title: 'Coffee & Deep Work',
        areaId: 'weligama',
        tags: const ['cafe', 'coworking', 'quiet'],
        bestTimeSlots: const ['morning'],
      );

      final ranked = engine.rankPlaces(
        [club, cafe],
        profile: profile,
        context: context,
        moment: moment,
      );

      expect(ranked.length, 2);
      expect(ranked.first.place.id, 'p_cafe');
      expect(ranked.first.matchPercent, greaterThanOrEqualTo(85));
      expect(ranked.first.label, 'Great match');
      expect(ranked.first.reasons, isNotEmpty);
      expect(ranked.first.matchPercent, greaterThan(ranked.last.matchPercent));
    });

    test('applies hard filters for avoidedTags, onlyOpenNow, maxDistanceKm, and minRating', () {
      final closedPlace = _makePlace(id: 'p1', name: 'Closed Spot', openNow: false);
      final farPlace = _makePlace(id: 'p2', name: 'Far Spot', distanceKm: 25.0);
      final avoidedPlace = _makePlace(id: 'p3', name: 'Party Spot', tags: ['nightlife']);
      final lowRated = _makePlace(id: 'p4', name: 'Low Spot', rating: 3.2);
      final goodPlace = _makePlace(id: 'p5', name: 'Great Spot', rating: 4.7, distanceKm: 1.5);

      final profile = UserProfile(
        id: 'u1',
        displayName: 'Sam',
        avoidedTags: ['nightlife'],
      );
      const filter = MatchingFilter(
        onlyOpenNow: true,
        maxDistanceKm: 10.0,
        minRating: 4.0,
      );

      final ranked = engine.rankPlaces(
        [closedPlace, farPlace, avoidedPlace, lowRated, goodPlace],
        profile: profile,
        filter: filter,
      );

      expect(ranked.map((r) => r.place.id).toList(), ['p5']);

      final withFiltered = engine.rankPlaces(
        [closedPlace, goodPlace],
        profile: profile,
        filter: filter,
        includeFiltered: true,
      );
      expect(withFiltered.length, 2);
      expect(withFiltered.last.filteredOut, isTrue);
      expect(withFiltered.last.label, 'Filtered');
    });
  });

  group('Core Engine 7/9 — Overrides & Something else (text & voice)', () {
    test('parseIntentTagsFromText resolves natural language queries to canonical tags', () {
      final workTags = parseIntentTagsFromText('Need a quiet coffee spot with fast wifi');
      expect(workTags, containsAll(['quiet', 'specialty-coffee', 'coworking']));

      final sunsetTags = parseIntentTagsFromText('sunset drinks on the beach');
      expect(sunsetTags, containsAll(['sunset-spot', 'nightlife', 'beach-lounging']));
    });

    testWidgets('SomethingElseSheet supports preset chips, text input, and voice capture', (tester) async {
      SomethingElseResult? result;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) => ElevatedButton(
                onPressed: () async {
                  result = await showSomethingElseSheet(
                    context,
                    speechRecognizer: FakeSpeechRecognizer(finalText: 'authentic local curry'),
                  );
                },
                child: const Text('Open'),
              ),
            ),
          ),
        ),
      );

      // 1. Test voice capture flow
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('something_else_mic_button')));
      await tester.pumpAndSettle();
      expect(find.text('authentic local curry'), findsOneWidget);

      await tester.tap(find.byKey(const Key('something_else_apply_button')));
      await tester.pumpAndSettle();

      expect(result, isNotNull);
      expect(result!.source, MomentOverrideSource.voice);
      expect(result!.moment?.tags, containsAll(['sri-lankan-local', 'rice-and-curry']));

      // 2. Test preset chip flow
      result = null;
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();

      await tester.tap(find.byKey(const Key('something_else_preset_preset_quiet_coffee')));
      await tester.pumpAndSettle();

      expect(result, isNotNull);
      expect(result!.source, MomentOverrideSource.preset);
      expect(result!.moment?.id, 'preset_quiet_coffee');
    });
  });

  group('Core Engine 8/9 — Event logging & PostVisitFeedbackSheet', () {
    test('PostVisitFeedbackLogger logs feedback_submitted and updates UserProfile tagWeights', () async {
      final tracker = PlaceEventTracker(autoFlush: false, send: (_) async {});
      PostVisitFeedback? persisted;
      final logger = PostVisitFeedbackLogger(
        tracker: tracker,
        onFeedback: (f) => persisted = f,
      );

      final feedback = PostVisitFeedback(
        placeId: 'place_123',
        visitKind: VisitKind.claim,
        visitRef: 'clm_1',
        vibe: VibeAnswer.asExpected,
        wouldReturn: true,
        rating: 5,
      );

      logger.logFeedback(feedback);
      expect(persisted?.placeId, 'place_123');
      final logged = AnalyticsService.instance.getRecentEvents().last;
      expect(logged['event'], 'feedbackSubmitted');
      expect(logged['name'], 'feedback_submitted');
      expect(logged['vibe'], 'as_expected');

      final profile = UserProfile(id: 'u1', displayName: 'Alex');
      final updated = logger.applyFeedbackToProfile(
        profile,
        feedback,
        placeTags: ['cafe', 'quiet'],
      );
      // Would go back with 5 stars: +0.25 on each of the place's tags.
      expect(updated.tagWeights['specialty-coffee'], 0.25);
      expect(updated.tagWeights['quiet'], 0.25);

      final notAgain = PostVisitFeedback(
        placeId: 'place_123',
        visitKind: VisitKind.claim,
        visitRef: 'clm_1',
        vibe: VibeAnswer.livelier,
        wouldReturn: false,
      );
      expect(logger.applyFeedbackToProfile(updated, notAgain, placeTags: ['quiet']).tagWeights['quiet'], 0.05);
      expect(PostVisitFeedbackLogger.tagDelta(PostVisitFeedback(
        placeId: 'p', visitKind: VisitKind.booking, visitRef: 'b', vibe: VibeAnswer.quieter, wouldReturn: true,
      )), 0.10);
    });

    testWidgets('PostVisitFeedbackSheet asks the spec questions and returns the answers', (tester) async {
      PostVisitFeedback? submitted;

      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (context) => ElevatedButton(
                onPressed: () async {
                  submitted = await showPostVisitFeedbackSheet(
                    context,
                    placeId: 'place_99',
                    placeName: 'Ceylon Brew',
                    visitKind: VisitKind.booking,
                    visitRef: 'bkg_9',
                  );
                },
                child: const Text('Feedback'),
              ),
            ),
          ),
        ),
      );

      await tester.tap(find.text('Feedback'));
      await tester.pumpAndSettle();

      expect(find.text('How was Ceylon Brew?'), findsOneWidget);
      expect(find.text('The vibe was…'), findsOneWidget);
      for (final label in ['Quieter than expected', 'As expected', 'Livelier than expected', 'Would you go back?', 'Yes', 'No']) {
        expect(find.text(label), findsOneWidget, reason: label);
      }

      // Send waits for both required questions; stars are optional.
      final send = find.byKey(const Key('feedback_submit_button'));
      expect(tester.widget<FilledButton>(send).onPressed, isNull);
      await tester.tap(find.byKey(const Key('feedback_vibe_livelier')));
      await tester.pump();
      expect(tester.widget<FilledButton>(send).onPressed, isNull);
      await tester.tap(find.byKey(const Key('feedback_return_yes')));
      await tester.tap(find.byKey(const Key('feedback_star_4')));
      await tester.pumpAndSettle();

      await tester.tap(send);
      await tester.pumpAndSettle();

      expect(submitted, isNotNull);
      expect(submitted!.vibe, VibeAnswer.livelier);
      expect(submitted!.wouldReturn, isTrue);
      expect(submitted!.rating, 4);
      expect(submitted!.toJson(), {
        'visitKind': 'booking',
        'visitRef': 'bkg_9',
        'vibeAnswer': 'livelier',
        'wouldReturn': true,
        'rating': 4,
      });
    });
  });
}
