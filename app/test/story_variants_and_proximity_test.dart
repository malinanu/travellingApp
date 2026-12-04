import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/audio/guide_proximity.dart';
import 'package:spotto/data/models/content.dart';

void main() {
  group('AudioVariant & ContentItem depth/language resolution', () {
    test('parses audioVariants and resolves language + depth tracks', () {
      final item = ContentItem.fromJson({
        'id': 'story_1',
        'type': 'audio',
        'title': 'Galle Fort Walk',
        'language': 'en',
        'audioUrl': '/media/raw/en-standard.mp3',
        'audioSeconds': 240,
        'audioVariants': [
          {
            'id': 'v1',
            'language': 'en',
            'depth': 'quick',
            'audioUrl': '/media/raw/en-quick.mp3',
            'audioSeconds': 90,
            'readLaterText': 'Quick summary of Galle Fort.',
            'isAiVoice': false,
          },
          {
            'id': 'v2',
            'language': 'de',
            'depth': 'in_depth',
            'audioUrl': '/media/raw/de-indepth.mp3',
            'audioSeconds': 520,
            'readLaterText': 'Ausführliche Geschichte von Galle Fort.',
            'isAiVoice': true,
          },
        ],
      });

      expect(item.availableLanguages, ['en', 'de']);
      expect(item.availableDepthsFor('en'), ['quick', 'standard']);
      expect(item.availableDepthsFor('de'), ['in_depth']);

      final quickEn = item.resolveVariant(language: 'en', depth: 'quick');
      expect(quickEn, isNotNull);
      expect(quickEn!.audioUrl, '/media/raw/en-quick.mp3');
      expect(quickEn.readLaterText, 'Quick summary of Galle Fort.');

      final overridden = item.withVariant(quickEn);
      expect(overridden.audioUrl, '/media/raw/en-quick.mp3');
      expect(overridden.audioSeconds, 90);
      expect(overridden.language, 'en');
    });
  });

  group('findNearestAudioGuide proximity matching', () {
    const galleGuide = ContentItem(
      id: 'g_galle',
      kind: ContentKind.audio,
      title: 'Galle Fort Audio Walk',
      regionLat: 6.0304,
      regionLng: 80.2170,
      places: [
        ContentPlace(
          id: 'p1',
          name: 'Galle Lighthouse',
          lat: 6.0246,
          lng: 80.2194,
        ),
      ],
    );
    const kandyGuide = ContentItem(
      id: 'g_kandy',
      kind: ContentKind.audio,
      title: 'Kandy Lake Walk',
      regionLat: 7.2936,
      regionLng: 80.6413,
    );
    const blogPost = ContentItem(
      id: 'b_galle',
      kind: ContentKind.blog,
      title: 'Galle Cafes',
      regionLat: 6.0246,
      regionLng: 80.2194,
    );

    test('matches closest audio guide within radius and skips dismissed/non-audio items', () {
      // ~100m from Galle Lighthouse
      final match = findNearestAudioGuide(
        lat: 6.0252,
        lng: 80.2194,
        items: const [blogPost, kandyGuide, galleGuide],
      );
      expect(match, isNotNull);
      expect(match!.item.id, 'g_galle');
      expect(match.distanceMeters, lessThan(150));

      // Dismissed guide is not returned again
      final afterDismiss = findNearestAudioGuide(
        lat: 6.0252,
        lng: 80.2194,
        items: const [blogPost, kandyGuide, galleGuide],
        dismissedIds: const {'g_galle'},
      );
      expect(afterDismiss, isNull);
    });
  });
}
