// The shared tag list (lib/data/catalog/spotto_taxonomy.dart): the bundled
// copy parses, the lookups match the Go helpers in
// server/internal/taxonomy, and spottoTaxonomyProvider serves the bundled
// copy offline and swaps in the server copy (with ETag) when it can.

import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/data/catalog/spotto_taxonomy.dart';
import 'package:spotto/data/repositories/repositories.dart';
import 'package:spotto/data/repositories/spotto_taxonomy_repository.dart';

final _rawAsset = File('assets/taxonomy/taxonomy.json').readAsStringSync();
final SpottoTaxonomy tx = SpottoTaxonomy.tryParse(_rawAsset)!;

/// Colombo wall-clock time on 18 Dec 2026, as a UTC instant.
DateTime _lk(int h, int m) => DateTime.utc(2026, 12, 18, h, m).subtract(kSriLankaOffset);

class _FakeServer implements HttpClientAdapter {
  _FakeServer(this.mode);

  /// 'ok' answers 200 with [body], 'not-modified' 304, 'offline' fails.
  String mode;
  Map<String, dynamic>? body;
  final paths = <String>[];
  final ifNoneMatch = <String?>[];

  @override
  Future<ResponseBody> fetch(RequestOptions options, Stream<Uint8List>? requestStream, Future<void>? cancelFuture) async {
    paths.add(options.path);
    ifNoneMatch.add(options.headers['If-None-Match'] as String?);
    if (mode == 'offline') throw DioException.connectionError(requestOptions: options, reason: 'offline (test)');
    if (mode == 'not-modified') return ResponseBody.fromString('', 304);
    return ResponseBody.fromString(jsonEncode(body), 200, headers: {
      Headers.contentTypeHeader: [Headers.jsonContentType],
      'etag': ['"v2etag"'],
    });
  }

  @override
  void close({bool force = false}) {}
}

Future<(ProviderContainer, LocalStore)> _container(_FakeServer server, [Map<String, Object> prefs = const {}]) async {
  SharedPreferences.setMockInitialValues(prefs);
  TestDefaultBinaryMessengerBinding.instance.defaultBinaryMessenger.setMockMethodCallHandler(
    const MethodChannel('plugins.it_nomads.com/flutter_secure_storage'),
    (call) async => null,
  );
  final store = await LocalStore.init();
  final c = ProviderContainer(
    retry: (_, _) => null,
    overrides: [
      localStoreProvider.overrideWithValue(store),
      apiProvider.overrideWithValue(ApiClient(store, adapter: server)),
      bundledTaxonomyLoaderProvider.overrideWithValue(() async => SpottoTaxonomy.tryParse(_rawAsset)!),
    ],
  );
  addTearDown(c.dispose);
  return (c, store);
}

Future<void> _settle() => Future<void>.delayed(const Duration(milliseconds: 50));

/// Waits (up to 5 s, the suite runs tests in parallel) for the background
/// refresh to reach [done].
Future<void> _until(bool Function() done) async {
  final deadline = DateTime.now().add(const Duration(seconds: 5));
  while (!done() && DateTime.now().isBefore(deadline)) {
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('bundled copy', () {
    test('parses with every phase-1 list from spec section 3', () {
      expect(tx.version, isNotEmpty);
      expect(tx.timeBlocks.map((b) => b.id),
          ['tb_early', 'tb_morning', 'tb_midday', 'tb_afternoon', 'tb_sunset', 'tb_evening', 'tb_late']);
      expect(tx.occasions, hasLength(30)); // 19 local + 11 visitor
      expect(tx.company.map((c) => c.id), [
        'comp_solo', 'comp_couple', 'comp_friends', 'comp_family_kids', 'comp_colleagues', 'comp_large_group', //
      ]);
      expect(tx.vibeTags, hasLength(6));
      expect(tx.facts, hasLength(22));
      expect(tx.cuisines, hasLength(12));
      expect(tx.dietary, hasLength(6));
      expect(tx.values.map((v) => v.id), ['val_organic', 'val_eco', 'val_local_owned', 'val_healthy']);
      expect(tx.tripFocus, hasLength(8));
      expect(tx.budgetTiers.map((t) => t.label), ['Budget', 'Mid-range', 'Premium', 'Luxury']);
      expect(tx.areas, hasLength(29));
      expect(tx.photoTiles, hasLength(12));
      expect(tx.interestChips, hasLength(28)); // 17 local + 11 visitor
      expect(tx.interestChips.where((c) => c.isForVisitors), hasLength(11));
      expect(tx.sliders.map((s) => s.id), ['energy', 'style', 'crowd']);
    });

    test('every referenced ID exists', () {
      for (final o in tx.occasions) {
        for (final id in [...o.allowedTimeBlocks, ...o.adjacent]) {
          expect(tx.has(id), isTrue, reason: '${o.id} -> $id');
        }
      }
      for (final ids in [
        ...tx.photoTiles.map((p) => p.tags),
        ...tx.interestChips.map((c) => c.tags),
        ...tx.tripFocus.map((f) => f.boostedTags),
      ]) {
        for (final id in ids) {
          expect(tx.has(id), isTrue, reason: id);
        }
      }
    });

    test('loads through the asset bundle (registered in pubspec)', () async {
      final t = await SpottoTaxonomy.loadBundled();
      expect(t.version, tx.version);
    });
  });

  group('lookups mirror the Go helpers', () {
    test('has and kind', () {
      expect(tx.has('occ_sunset'), isTrue);
      expect(tx.has('area_colombo_07'), isTrue);
      expect(tx.has('occ_karaoke'), isFalse);
      expect(tx.kind('occ_karaoke'), TaxonomyKind.occasion);
      expect(tx.kind('feat_byob'), TaxonomyKind.fact);
      expect(tx.kind('tb_late'), TaxonomyKind.timeBlock);
      expect(tx.kind('trip_food'), TaxonomyKind.tripFocus);
      expect(tx.kind('karaoke'), isNull);
      expect(tx.label('occ_work_cafe'), 'Work café');
      expect(tx.label('nope'), isNull);
    });

    test('filterKnown drops unknown IDs and duplicates, keeps order', () {
      expect(tx.filterKnown(['feat_live_music', 'feat_karaoke', ' occ_drinks ', 'feat_live_music', 'comp_friends']),
          ['feat_live_music', 'occ_drinks', 'comp_friends']);
    });

    test('fact levels', () {
      expect(tx.factLevel('feat_alcohol'), FactLevel.mode);
      expect(tx.factLevel('feat_live_music'), FactLevel.mode);
      expect(tx.factLevel('feat_wifi'), FactLevel.place);
      expect(tx.factLevel('occ_coffee'), isNull);
      expect(tx.fact('feat_happy_hour')!.auto, isTrue);
      expect(tx.fact('feat_dj')!.eventTag, isTrue);
    });

    test('budget tier boundaries at 1,500 / 4,000 / 9,000', () {
      const cases = {0: 1, 1499: 1, 1500: 2, 3999: 2, 4000: 3, 8999: 3, 9000: 4, 50000: 4, -1: 1};
      cases.forEach((lkr, tier) => expect(tx.budgetTierForSpend(lkr), tier, reason: '$lkr'));
      expect(tx.budgetTier(2)!.rangeLabel, 'Rs 1,500–4,000');
    });

    test('time blocks in Sri Lanka time, 03:00–05:00 is tb_late', () {
      const cases = {
        (5, 0): 'tb_early', (7, 59): 'tb_early', (8, 0): 'tb_morning', (11, 29): 'tb_morning',
        (11, 30): 'tb_midday', (14, 30): 'tb_afternoon', (17, 0): 'tb_sunset', (18, 59): 'tb_sunset',
        (19, 0): 'tb_evening', (22, 29): 'tb_evening', (22, 30): 'tb_late', (0, 0): 'tb_late',
        (2, 59): 'tb_late', (3, 0): 'tb_late', (4, 59): 'tb_late',
      };
      cases.forEach((hm, id) => expect(tx.timeBlockAt(_lk(hm.$1, hm.$2)), id, reason: '${hm.$1}:${hm.$2}'));
      // 13:00 UTC is 18:30 in Colombo.
      expect(tx.timeBlockAt(DateTime.utc(2026, 12, 18, 13)), 'tb_sunset');
    });

    test('areas and nearest area', () {
      expect(tx.area('area_colombo_07')!.name, 'Colombo 7 (Cinnamon Gardens)');
      expect(tx.area('area_atlantis'), isNull);
      expect(tx.nearestArea(6.9271, 79.8451)!.id, 'area_colombo_01'); // Galle Face Green
      expect(tx.nearestArea(7.2936, 80.6413)!.id, 'area_kandy'); // Temple of the Tooth
      expect(tx.nearestArea(6.8768, 81.0608)!.id, 'area_ella'); // Nine Arch Bridge
    });

    test('adjacent occasions and vendor-side allowed occasions', () {
      expect(tx.adjacentOccasions('occ_dinner'), ['occ_date_night', 'occ_group_dinner', 'occ_family_meal']);
      expect(tx.adjacentOccasions('occ_activity'), isEmpty);
      expect(tx.adjacentOccasions('occ_nope'), isEmpty);
      expect(tx.occasionsAllowedIn(['tb_late']).map((o) => o.id),
          ['occ_dessert', 'occ_drinks', 'occ_live_music', 'occ_party', 'occ_late_bite']);
    });

    test('U8 slider words (spec example: 2.9 / 1.6 / 1.8)', () {
      expect(tx.sliderWord('energy', 2.9), 'Easy buzz');
      expect(tx.sliderWord('style', 1.6), 'Casual');
      expect(tx.sliderWord('crowd', 1.8), 'Local favourites');
      expect(tx.sliderWord('energy', 3.6), 'Lively');
      expect(tx.sliderWord('nope', 3), '');
      expect(tx.slider('crowd')!.vendorLabels['1'], 'Mostly locals');
    });

    test('rejects documents that are not a taxonomy', () {
      expect(SpottoTaxonomy.tryParse(null), isNull);
      expect(SpottoTaxonomy.tryParse('{'), isNull);
      expect(SpottoTaxonomy.tryParse({'version': 'x'}), isNull);
      expect(SpottoTaxonomy.tryParse([1, 2]), isNull);
    });
  });

  group('spottoTaxonomyProvider', () {
    test('offline: serves the bundled copy', () async {
      final server = _FakeServer('offline');
      final (c, _) = await _container(server);
      final t = await c.read(spottoTaxonomyProvider.future);
      expect(t.version, tx.version);
      await _until(() => server.paths.isNotEmpty);
      await _settle();
      expect(server.paths, [kTaxonomyPath]);
      expect(c.read(spottoTaxonomyProvider).value!.version, tx.version);
    });

    test('online: swaps in the server copy and saves it with its ETag', () async {
      final doc = (jsonDecode(_rawAsset) as Map).cast<String, dynamic>()..['version'] = 'server-v2';
      final server = _FakeServer('ok')..body = doc;
      final (c, store) = await _container(server);
      await c.read(spottoTaxonomyProvider.future);
      await _until(() => store.getString(StoreKeys.taxonomyEtag) != null);
      expect(c.read(spottoTaxonomyProvider).value!.version, 'server-v2');
      expect(store.getString(StoreKeys.taxonomyEtag), '"v2etag"');
      expect(store.getJson(StoreKeys.taxonomy)!['version'], 'server-v2');
    });

    test('stale device copy: sends If-None-Match and keeps it on 304', () async {
      final doc = (jsonDecode(_rawAsset) as Map).cast<String, dynamic>()..['version'] = 'device-v1';
      final server = _FakeServer('not-modified');
      final (c, store) = await _container(server, {
        StoreKeys.taxonomy: jsonEncode(doc),
        StoreKeys.taxonomyEtag: '"v1etag"',
        StoreKeys.taxonomyAt: '${DateTime.now().subtract(const Duration(days: 1)).millisecondsSinceEpoch}',
      });
      final t = await c.read(spottoTaxonomyProvider.future);
      expect(t.version, 'device-v1');
      final before = store.getString(StoreKeys.taxonomyAt);
      await _until(() => store.getString(StoreKeys.taxonomyAt) != before);
      expect(server.ifNoneMatch, ['"v1etag"']);
      expect(c.read(spottoTaxonomyProvider).value!.version, 'device-v1');
      expect(int.parse(store.getString(StoreKeys.taxonomyAt)!), greaterThan(DateTime.now().millisecondsSinceEpoch - 5000));
    });

    test('fresh device copy: no request', () async {
      final server = _FakeServer('ok');
      final (c, _) = await _container(server, {
        StoreKeys.taxonomy: _rawAsset,
        StoreKeys.taxonomyAt: '${DateTime.now().millisecondsSinceEpoch}',
      });
      await c.read(spottoTaxonomyProvider.future);
      await _settle();
      expect(server.paths, isEmpty);
    });

    test('a malformed server answer keeps the current copy', () async {
      final server = _FakeServer('ok')..body = {'version': 'broken'};
      final (c, store) = await _container(server);
      await c.read(spottoTaxonomyProvider.future);
      await _until(() => server.paths.isNotEmpty);
      await _settle();
      expect(c.read(spottoTaxonomyProvider).value!.version, tx.version);
      expect(store.getJson(StoreKeys.taxonomy), isNull);
    });
  });
}
