// Launch is for locals in Sri Lanka, in everyday life (scope 3A.1). The
// sign-in welcome line, the Discover entries, empty states and settings copy
// speak to someone at home, not to a visitor on a trip.

import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/l10n/app_language.dart';
import 'package:spotto/core/l10n/app_strings.dart';
import 'package:spotto/core/l10n/translations/translations.dart';

List<String> launchCopy(AppStrings s) => [
      s.welcomeSubtitle,
      s.travelStyle,
      s.vibeTravelAlerts,
      s.experiencesSubtitle,
      s.experiencesEntrySubtitle,
      s.noBookingsHint,
    ];

void main() {
  test('English launch copy does not talk about travel or trips', () {
    const en = EnStrings();
    expect(en.welcomeSubtitle, 'The right spot for right now, near you');
    for (final line in launchCopy(en)) {
      final lower = line.toLowerCase();
      for (final word in ['travel', 'trip', 'tourist', 'surf lesson', 'whale']) {
        expect(lower.contains(word), isFalse, reason: '"$line" mentions "$word"');
      }
    }
  });

  test('every language has its own translation of the launch copy', () {
    final en = launchCopy(const EnStrings());
    for (final lang in AppLanguage.values.where((l) => l != AppLanguage.en)) {
      final lines = launchCopy(lookupStrings(lang));
      for (var i = 0; i < lines.length; i++) {
        expect(lines[i].trim(), isNotEmpty, reason: '${lang.name} line $i is empty');
        expect(lines[i], isNot(en[i]), reason: '${lang.name} line $i is still English');
      }
    }
  });
}
