import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

/// Every icon-only button in the traveller app says what it does on long
/// press and to screen readers. A new IconButton without a tooltip fails
/// here, so the app's icons keep explaining themselves.
void main() {
  test('traveller IconButtons all have a tooltip', () {
    final missing = <String>[];
    final files = [
      ...Directory('lib/features/traveller').listSync(recursive: true),
      ...Directory('lib/core_engine').listSync(),
    ].whereType<File>().where((f) => f.path.endsWith('.dart'));
    final start = RegExp(r'(?<![A-Za-z_])IconButton(\.filled|\.outlined|\.filledTonal)?\(');
    for (final file in files) {
      final src = file.readAsStringSync();
      for (final m in start.allMatches(src)) {
        var depth = 0;
        var end = m.end - 1;
        for (var i = m.end - 1; i < src.length; i++) {
          if (src[i] == '(') depth++;
          if (src[i] == ')' && --depth == 0) {
            end = i;
            break;
          }
        }
        if (!src.substring(m.start, end).contains('tooltip:')) {
          final line = '\n'.allMatches(src.substring(0, m.start)).length + 1;
          missing.add('${file.path}:$line');
        }
      }
    }
    expect(missing, isEmpty, reason: 'Give these IconButtons a tooltip');
  });
}
