// The place page (the sheet that opens from any spot) at phone,
// phone-landscape and tablet sizes: no overflow stripes, no layout
// exceptions.
//
// Pictures: LAYOUT_SHOTS=build/layout_shots flutter test test/layout

import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/models/models.dart';
import 'package:spotto/features/traveller/place_detail/business_drawer.dart';
import 'package:spotto/features/traveller/spots/spots_screen.dart';

import 'layout_harness.dart';

void main() {
  setUpAll(loadLayoutFonts);
  tearDownAll(debugPrintMissingFixtures);

  final fixtures = jsonDecode(File('test/layout/fixtures.json').readAsStringSync()) as Map<String, dynamic>;
  final place = Place.fromJson(fixtures['GET /places/seed-cafe'] as Map<String, dynamic>);

  group('place sheet', () {
    for (final size in layoutSizes) {
      testWidgets('$size', (tester) async {
        final errors = await collectLayoutErrors(() async {
          await pumpSpottoAt(tester, size, '/t/spots');
          showBusinessDrawer(tester.element(find.byType(SpotsScreen)), place);
          for (var i = 0; i < 12; i++) {
            await tester.pump(const Duration(milliseconds: 100));
          }
        });
        await maybeSaveShot(tester, 'place-sheet__${size.name}');
        expect(tester.takeException(), isNull, reason: 'exception on the place sheet at $size');
        expect(errors, isEmpty, reason: 'place sheet at $size');
        await tester.pumpWidget(const SizedBox.shrink());
        await tester.pump(const Duration(seconds: 1));
      });
    }
  });
}
