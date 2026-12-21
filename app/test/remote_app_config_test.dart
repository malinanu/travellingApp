import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/remote_config/remote_app_config.dart';

void main() {
  group('compareAppVersions', () {
    test('treats missing parts as zero', () {
      expect(compareAppVersions('1.4', '1.4.0'), 0);
      expect(compareAppVersions('1.4.1', '1.4'), greaterThan(0));
    });
    test('compares numerically, not as text', () {
      expect(compareAppVersions('1.10.0', '1.9.9'), greaterThan(0));
      expect(compareAppVersions('0.9', '1.0'), lessThan(0));
    });
    test('ignores build and pre-release suffixes', () {
      expect(compareAppVersions('1.3.0+42', '1.3.0'), 0);
      expect(compareAppVersions('1.3.0-beta', '1.3'), 0);
    });
  });

  group('RemoteAppConfig', () {
    test('reads the /config app block', () {
      final cfg = RemoteAppConfig.fromJson({
        'android': {'minVersion': '1.2.0', 'latestVersion': '1.3.0', 'storeUrl': 'https://play.example'},
        'maintenance': {'enabled': true, 'message': 'Back soon', 'endsAt': '2027-01-01T10:00:00Z'},
        'flags': {'local_guide': false},
        'links': {'supportEmail': 'help@example.com', 'privacyUrl': 'https://example.com/p', 'termsUrl': ''},
      });
      expect(cfg.android.minVersion, '1.2.0');
      expect(cfg.maintenance, isTrue);
      expect(cfg.maintenanceMessage, 'Back soon');
      expect(cfg.maintenanceEndsAt, isNotNull);
      expect(cfg.flagOn(AppFlags.localGuide), isFalse);
      expect(cfg.flagOn(AppFlags.bookings), isTrue, reason: 'unknown flags count as on');
      expect(cfg.links.supportEmail, 'help@example.com');
      expect(cfg.links.termsUrl, isNotEmpty, reason: 'empty links fall back to the defaults');
    });

    test('never caches maintenance mode', () {
      final cfg = RemoteAppConfig.fromJson({'maintenance': {'enabled': true, 'message': 'x'}});
      final restored = RemoteAppConfig.fromJson(cfg.toCacheJson());
      expect(restored.maintenance, isFalse);
    });

    test('defaults keep every feature on and links filled', () {
      const cfg = RemoteAppConfig();
      expect(cfg.flagOn(AppFlags.inspirationBoard), isTrue);
      expect(cfg.links.privacyUrl, startsWith('https://'));
      expect(cfg.maintenance, isFalse);
    });
  });
}
