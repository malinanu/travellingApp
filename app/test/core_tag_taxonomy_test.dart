// Core Engine tags from the server (core_tag_taxonomy_repository.dart and
// TagTaxonomyConfig.apply): the compiled list is the offline fallback, the
// server's list (with admin-edited synonyms) replaces it, and free-text
// matching follows the new synonyms without an app release.

import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:spotto/core/api/api_client.dart';
import 'package:spotto/core/storage/local_store.dart';
import 'package:spotto/core_engine/moment_override.dart';
import 'package:spotto/data/catalog/tag_taxonomy.dart';
import 'package:spotto/data/repositories/core_tag_taxonomy_repository.dart';
import 'package:spotto/data/repositories/repositories.dart';

/// A server document: every compiled tag, with "board riding" added to surf
/// and a tag the compiled list doesn't have.
Map<String, dynamic> _serverDoc() => {
      'version': 'v2',
      'tags': [
        for (final t in TagTaxonomyConfig.canonicalTags)
          {
            ...t.toJson(),
            if (t.id == 'surf') 'aliases': [...t.aliases, 'board riding'],
          },
        {'id': 'sky-deck', 'label': 'Sky deck', 'category': 'vibe', 'aliases': ['roof top bar'], 'relatedTags': <String>[]},
      ],
    };

class _FakeServer implements HttpClientAdapter {
  _FakeServer(this.mode);

  /// 'ok' answers 200 with [body], 'not-modified' 304, 'offline' fails.
  String mode;
  Object? body;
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
      'etag': ['"tags-v2"'],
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
    ],
  );
  addTearDown(c.dispose);
  return (c, store);
}

Future<void> _until(bool Function() done) async {
  final deadline = DateTime.now().add(const Duration(seconds: 5));
  while (!done() && DateTime.now().isBefore(deadline)) {
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
}

Future<void> _settle() => Future<void>.delayed(const Duration(milliseconds: 50));

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  tearDown(TagTaxonomyConfig.resetToBundled);

  group('TagTaxonomyConfig', () {
    test('starts on the compiled list', () {
      expect(TagTaxonomyConfig.tags, same(TagTaxonomyConfig.canonicalTags));
      expect(TagTaxonomyConfig.normalizeId('Surfing'), 'surf');
      expect(TagTaxonomyConfig.normalizeId('board riding'), isNull);
    });

    test('apply switches every lookup; reset goes back', () {
      TagTaxonomyConfig.apply(TagTaxonomyConfig.parseDocument(_serverDoc())!);
      expect(TagTaxonomyConfig.normalizeId('Board  Riding'), 'surf');
      expect(TagTaxonomyConfig.normalizeId('roof_top_bar'), 'sky-deck');
      expect(TagTaxonomyConfig.isValidTag('sky-deck'), isTrue);
      expect(TagTaxonomyConfig.byCategory(TagCategory.vibe).map((t) => t.id), contains('sky-deck'));
      expect(parseIntentTagsFromText('somewhere for board riding'), contains('surf'));

      TagTaxonomyConfig.resetToBundled();
      expect(TagTaxonomyConfig.normalizeId('board riding'), isNull);
      expect(TagTaxonomyConfig.isValidTag('sky-deck'), isFalse);
    });

    test('apply ignores an empty list', () {
      TagTaxonomyConfig.apply(const []);
      expect(TagTaxonomyConfig.normalizeId('surfing'), 'surf');
    });

    test('parseDocument rejects what is not a tag list', () {
      expect(TagTaxonomyConfig.parseDocument(null), isNull);
      expect(TagTaxonomyConfig.parseDocument('x'), isNull);
      expect(TagTaxonomyConfig.parseDocument({'tags': []}), isNull);
      expect(TagTaxonomyConfig.parseDocument({'tags': ['surf']}), isNull);
      expect(TagTaxonomyConfig.parseDocument({'tags': [{'id': '', 'label': 'X'}]}), isNull);
      expect(TagTaxonomyConfig.parseDocument({'tags': [{'id': 'x', 'label': 'X', 'aliases': 3}]}), isNull);
      expect(TagTaxonomyConfig.parseDocument(_serverDoc()), hasLength(TagTaxonomyConfig.canonicalTags.length + 1));
    });
  });

  group('coreTagTaxonomyProvider', () {
    test('offline: keeps the compiled list', () async {
      final server = _FakeServer('offline');
      final (c, _) = await _container(server);
      expect(c.read(coreTagTaxonomyProvider), kCoreTagsBundledVersion);
      await _until(() => server.paths.isNotEmpty);
      await _settle();
      expect(server.paths, [kCoreTagsPath]);
      expect(TagTaxonomyConfig.normalizeId('board riding'), isNull);
    });

    test('online: swaps in the server list and saves it with its ETag', () async {
      final server = _FakeServer('ok')..body = _serverDoc();
      final (c, store) = await _container(server);
      c.read(coreTagTaxonomyProvider);
      await _until(() => c.read(coreTagTaxonomyProvider) == 'v2');
      expect(c.read(coreTagTaxonomyProvider), 'v2');
      expect(TagTaxonomyConfig.normalizeId('board riding'), 'surf');
      await _until(() => store.getString(StoreKeys.coreTagsEtag) != null);
      expect(store.getString(StoreKeys.coreTagsEtag), '"tags-v2"');
      expect(store.getJson(StoreKeys.coreTags)?['version'], 'v2');
    });

    test('device copy applies at start; stale copy re-checks with If-None-Match', () async {
      final server = _FakeServer('not-modified');
      final old = DateTime.now().subtract(const Duration(hours: 2)).millisecondsSinceEpoch;
      final (c, store) = await _container(server, {
        StoreKeys.coreTags: jsonEncode(_serverDoc()),
        StoreKeys.coreTagsEtag: '"tags-v2"',
        StoreKeys.coreTagsAt: '$old',
      });
      expect(c.read(coreTagTaxonomyProvider), 'v2');
      expect(TagTaxonomyConfig.normalizeId('board riding'), 'surf');
      await _until(() => server.paths.isNotEmpty);
      await _settle();
      expect(server.ifNoneMatch, ['"tags-v2"']);
      expect(int.parse(store.getString(StoreKeys.coreTagsAt)!), greaterThan(old));
      expect(TagTaxonomyConfig.normalizeId('board riding'), 'surf');
    });

    test('fresh device copy: no request', () async {
      final server = _FakeServer('ok')..body = _serverDoc();
      final (c, _) = await _container(server, {
        StoreKeys.coreTags: jsonEncode(_serverDoc()),
        StoreKeys.coreTagsAt: '${DateTime.now().millisecondsSinceEpoch}',
      });
      c.read(coreTagTaxonomyProvider);
      await _settle();
      expect(server.paths, isEmpty);
    });

    test('a malformed server answer keeps the current list', () async {
      final server = _FakeServer('ok')..body = {'tags': 'nope'};
      final (c, store) = await _container(server);
      c.read(coreTagTaxonomyProvider);
      await _until(() => server.paths.isNotEmpty);
      await _settle();
      expect(c.read(coreTagTaxonomyProvider), kCoreTagsBundledVersion);
      expect(TagTaxonomyConfig.tags, same(TagTaxonomyConfig.canonicalTags));
      expect(store.getJson(StoreKeys.coreTags), isNull);
    });
  });
}
