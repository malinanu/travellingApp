// Every main screen at phone, phone-landscape and tablet sizes: no overflow
// stripes, no layout exceptions, nothing pushed off the side of the screen.
//
// Pictures: LAYOUT_SHOTS=build/layout_shots flutter test test/layout

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';

import 'layout_harness.dart';

const screens = <String, String>{
  'discover': '/t',
  'spots': '/t/spots',
  'trip': '/t/trip',
  'search': '/t/search',
  'profile': '/t/profile',
  'weather': '/t/weather',
  'bookings': '/t/bookings',
  'experiences': '/t/experiences',
  'library': '/t/library',
  'inspiration': '/t/inspiration',
  'support': '/t/support',
  'guide': '/t/guide',
  'sign-in': '/t/auth',
  'language': '/t/language',
};

void main() {
  setUpAll(loadLayoutFonts);
  tearDownAll(debugPrintMissingFixtures);

  for (final entry in screens.entries) {
    group(entry.key, () {
      for (final size in layoutSizes) {
        testWidgets('$size', (tester) async {
          final errors = await collectLayoutErrors(() async {
            await pumpSpottoAt(tester, size, entry.value);
          });
          await maybeSaveShot(tester, '${entry.key}__${size.name}');
          final crash = tester.takeException();
          expect(crash, isNull, reason: 'exception on ${entry.key} at $size');
          expect(errors, isEmpty, reason: '${entry.key} at $size');
          await tester.pumpWidget(const SizedBox.shrink());
          await tester.pump(const Duration(seconds: 1));
        });
      }
    });
  }
}
