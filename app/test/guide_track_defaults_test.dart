import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/data/repositories/saved_guides_repository.dart';
import 'package:spotto/features/traveller/stories/guide_track_defaults.dart';

void main() {
  group('pickGuideLanguage', () {
    test('a saved track wins, then the app language, then English, then the first', () {
      const langs = ['si', 'en', 'de'];
      expect(pickGuideLanguage(langs, requested: 'de', appLanguage: 'si'), 'de');
      expect(pickGuideLanguage(langs, appLanguage: 'si'), 'si');
      expect(pickGuideLanguage(langs, requested: 'fr', appLanguage: 'nl'), 'en');
      expect(pickGuideLanguage(const ['ru', 'de'], appLanguage: 'nl'), 'ru');
    });

    test('no tracks falls back to the post language', () {
      expect(pickGuideLanguage(const [], appLanguage: 'si', fallback: 'fr'), 'fr');
    });
  });

  group('pickGuideDepth', () {
    test('a saved depth wins, then the last picked, then Standard, then the first', () {
      const depths = ['quick', 'standard', 'in_depth'];
      expect(pickGuideDepth(depths, requested: 'in_depth', lastPicked: 'quick'), 'in_depth');
      expect(pickGuideDepth(depths, lastPicked: 'quick'), 'quick');
      expect(pickGuideDepth(depths), 'standard');
      expect(pickGuideDepth(const ['quick', 'in_depth'], lastPicked: 'standard'), 'quick');
      expect(pickGuideDepth(const []), 'standard');
    });
  });

  test('a saved guide opens on its saved track', () {
    final g = SavedGuide.fromJson({
      'guide': {'id': 'cnt 1', 'type': 'audio', 'title': 'Galle Fort'},
      'language': 'si',
      'depth': 'quick',
      'savedAt': '2026-12-26T10:00:00Z',
    });
    expect(g.guide.title, 'Galle Fort');
    expect(g.route, '/story/cnt%201?lang=si&depth=quick');
    final plain = SavedGuide.fromJson({'guide': {'id': 'abc', 'type': 'blog', 'title': 'Tips'}});
    expect(plain.route, '/story/abc');
  });
}
