// Every bottom sheet in the traveller app shows the same grab handle and
// rounded top. This guard fails when a sheet sets its own top radius other
// than 28 or draws a hand-made handle instead of SheetHandle.

import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

void main() {
  test('bottom sheets use one handle and one top radius', () {
    final problems = <String>[];
    final files = [
      ...Directory('lib/features/traveller').listSync(recursive: true),
      ...Directory('lib/core_engine').listSync(recursive: true),
      ...Directory('lib/core/l10n').listSync(recursive: true),
    ].whereType<File>().where((f) => f.path.endsWith('.dart'));
    final handMadeHandle = RegExp(r'width:\s*(3[2-9]|4[0-8]),\s*height:\s*[3-6],');
    final sheetRadius = RegExp(r'showModalBottomSheet[\s\S]{0,400}?shape:\s*const RoundedRectangleBorder');
    for (final f in files) {
      final src = f.readAsStringSync();
      if (!src.contains('showModalBottomSheet') && !src.contains('Sheet')) continue;
      if (handMadeHandle.hasMatch(src)) problems.add('${f.path}: hand-made grab handle, use SheetHandle');
      if (sheetRadius.hasMatch(src)) problems.add('${f.path}: sheet sets its own shape, the theme gives the 28pt top');
    }
    expect(problems, isEmpty, reason: problems.join('\n'));
  });
}
