// The sponsored slot's admin settings (GET /config "app.sponsoredSlot"):
// the Spots feed slot's size and position.

import 'package:flutter_test/flutter_test.dart';
import 'package:spotto/core/remote_config/remote_app_config.dart';
import 'package:spotto/core_engine/sponsored_slots.dart';
import 'package:spotto/data/models/models.dart';

Place _place(String id, {bool sponsored = false}) => Place.fromJson({
      'id': id,
      'name': 'Place $id',
      'lat': 6.01,
      'lng': 80.25,
      'isSponsored': sponsored,
    });

void main() {
  group('settings', () {
    test('defaults keep today\'s feed: 8 partners after two sections', () {
      const d = RemoteAppConfig();
      expect(d.sponsoredSlot.slots, 8);
      expect(d.sponsoredSlot.position, 2);
      final missing = RemoteAppConfig.fromJson(const {});
      expect(missing.sponsoredSlot.slots, 8);
    });

    test('reads, clamps and caches the server block', () {
      final cfg = RemoteAppConfig.fromJson({
        'sponsoredSlot': {'slots': 3, 'position': 99},
      });
      expect(cfg.sponsoredSlot.slots, 3);
      expect(cfg.sponsoredSlot.position, 10);
      final again = RemoteAppConfig.fromJson(cfg.toCacheJson());
      expect(again.sponsoredSlot.toJson(), cfg.sponsoredSlot.toJson());
    });
  });

  group('feed slot', () {
    test('size follows the setting; 0 hides the slot', () {
      final places = [for (var i = 0; i < 5; i++) _place('s$i', sponsored: true), _place('o')];
      expect(sponsoredSlot(places, limit: 2).map((p) => p.id), ['s0', 's1']);
      expect(sponsoredSlot(places, limit: 0), isEmpty);
    });

    test('position counts the sections shown above it', () {
      expect(sponsoredSectionIndex(sectionsStart: 4, sectionsEnd: 9, position: 2), 6);
      expect(sponsoredSectionIndex(sectionsStart: 4, sectionsEnd: 9, position: 0), 4);
      // Fewer sections than the position: the slot goes last.
      expect(sponsoredSectionIndex(sectionsStart: 4, sectionsEnd: 6, position: 5), 6);
    });
  });
}
