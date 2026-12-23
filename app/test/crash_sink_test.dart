import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/utils/analytics_service.dart';

void main() {
  test('crashes caught before a reporter attaches are replayed, then sent live', () {
    final analytics = AnalyticsService.instance;
    analytics.logCrash(StateError('early'), StackTrace.current, context: 'startup', fatal: true);

    final seen = <(String, String?, bool)>[];
    analytics.attachCrashSink((error, stack, {String? context, bool fatal = false}) {
      seen.add((error.toString(), context, fatal));
    });
    expect(seen, [('Bad state: early', 'startup', true)]);

    analytics.logCrash(ArgumentError('later'), null, context: 'screen');
    expect(seen.length, 2);
    expect(seen.last.$2, 'screen');
    expect(seen.last.$3, isFalse);
  });
}
