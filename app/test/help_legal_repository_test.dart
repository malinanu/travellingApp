import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/repositories/help_legal_repository.dart';

void main() {
  group('HelpArticle.parseList', () {
    test('parses entries and skips broken ones', () {
      final list = HelpArticle.parseList({
        'articles': [
          {'id': 'a', 'category': 'Deals', 'question': 'Q1', 'answer': '**A1**'},
          {'id': 'b', 'question': '', 'answer': 'no question'},
          'junk',
          {'id': 'c', 'question': 'Q3', 'answer': 'A3'},
        ],
      });
      expect(list, isNotNull);
      expect(list!.map((a) => a.id), ['a', 'c']);
      expect(list.first.category, 'Deals');
      expect(list.first.answer, '**A1**');
    });

    test('null for an empty or malformed body, so the built-in list shows', () {
      expect(HelpArticle.parseList({'articles': []}), isNull);
      expect(HelpArticle.parseList(null), isNull);
      expect(HelpArticle.parseList({'articles': 'x'}), isNull);
    });
  });

  test('LegalDoc.tryParse', () {
    final d = LegalDoc.tryParse({
      'type': 'terms',
      'version': 3,
      'title': 'Terms of use',
      'body': '# Terms',
      'changeNote': 'Refunds',
      'publishedAt': '2026-12-20T10:00:00Z',
    });
    expect(d, isNotNull);
    expect(d!.version, 3);
    expect(d.changeNote, 'Refunds');
    expect(d.publishedAt, isNotNull);
    expect(LegalDoc.tryParse({'version': 0, 'body': 'x'}), isNull);
    expect(LegalDoc.tryParse({'error': 'not found'}), isNull);
  });

  test('LegalStatus.tryParse', () {
    final st = LegalStatus.tryParse({'type': 'terms', 'required': true, 'currentVersion': 2, 'title': 'Terms of use', 'changeNote': 'x'});
    expect(st.required, isTrue);
    expect(st.currentVersion, 2);
    expect(LegalStatus.tryParse(null).required, isFalse);
    expect(LegalStatus.tryParse({'required': 'yes'}).required, isFalse);
  });
}
