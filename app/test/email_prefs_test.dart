import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/features/traveller/profile/email_prefs_section.dart';

void main() {
  test('parses the server list of email switches', () {
    final prefs = EmailPref.listFrom({
      'topics': [
        {'key': 'notification', 'label': 'Updates by email', 'about': 'Optional emails', 'on': true},
        {'key': 'marketing', 'label': 'News and offers', 'on': false},
        {'label': 'no key'},
        'junk',
      ],
    });
    expect(prefs.map((p) => p.key), ['notification', 'marketing']);
    expect(prefs[0].on, isTrue);
    expect(prefs[1].on, isFalse);
    expect(prefs[1].about, '');
  });

  test('anything else gives no switches', () {
    expect(EmailPref.listFrom(null), isEmpty);
    expect(EmailPref.listFrom({'topics': 'x'}), isEmpty);
    expect(EmailPref.listFrom([1, 2]), isEmpty);
  });
}
