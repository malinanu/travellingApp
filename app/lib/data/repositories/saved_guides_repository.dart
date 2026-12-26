// "Save to read later" for audio guides and stories (GET/PUT/DELETE
// /me/saved-guides). Each save keeps the language and depth the traveller
// had picked, so the guide reopens on the same track. Shown on the
// Inspiration Board's Saved tab. A local copy makes the board open
// instantly; the server copy wins on every pull.

import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/api_client.dart';
import '../models/content.dart';
import 'repositories.dart';

/// Local copy of the last /me/saved-guides response.
const savedGuidesStoreKey = 'spotto_saved_guides';

/// The depth the traveller last picked on any guide, used as the default
/// for the next one.
const lastGuideDepthStoreKey = 'spotto_guide_depth';

class SavedGuide {
  final ContentItem guide;
  final String language;
  final String depth;
  final DateTime? savedAt;
  const SavedGuide({required this.guide, this.language = '', this.depth = '', this.savedAt});

  factory SavedGuide.fromJson(Map<String, dynamic> json) => SavedGuide(
        guide: ContentItem.fromJson(Map<String, dynamic>.from(json['guide'] as Map? ?? const {})),
        language: json['language'] as String? ?? '',
        depth: json['depth'] as String? ?? '',
        savedAt: DateTime.tryParse(json['savedAt'] as String? ?? ''),
      );

  /// The story route, opening on the saved language and depth.
  String get route {
    final q = <String, String>{
      if (language.isNotEmpty) 'lang': language,
      if (depth.isNotEmpty) 'depth': depth,
    };
    final path = '/story/${Uri.encodeComponent(guide.id)}';
    return q.isEmpty ? path : Uri(path: path, queryParameters: q).toString();
  }
}

class SavedGuidesNotifier extends Notifier<List<SavedGuide>> {
  List<dynamic> _raw = const [];

  @override
  List<SavedGuide> build() {
    Future.microtask(refresh);
    final cached = ref.read(localStoreProvider).getJsonList(savedGuidesStoreKey);
    _raw = cached ?? const [];
    return _parse(_raw);
  }

  static List<SavedGuide> _parse(List<dynamic> raw) => [
        for (final v in raw)
          if (v is Map) SavedGuide.fromJson(v.cast<String, dynamic>()),
      ];

  bool isSaved(String id) => state.any((g) => g.guide.id == id);

  Future<void> refresh() async {
    if (!ref.read(authProvider)) return;
    try {
      final res = await ref.read(apiProvider).dio.get('/me/saved-guides');
      if (!ref.mounted) return;
      final items = (res.data as Map)['items'] as List? ?? const [];
      await _set(items);
    } catch (e) {
      debugPrint('saved guides refresh failed: ${ApiClient.errorMessage(e)}');
    }
  }

  Future<void> _set(List<dynamic> raw) async {
    _raw = raw;
    state = _parse(raw);
    await ref.read(localStoreProvider).setJsonList(savedGuidesStoreKey, raw);
  }

  /// Saves [id] with the track picked now. Throws on a server refusal (for
  /// example, the saved-guides cap), leaving the list as it was.
  Future<void> save(String id, {String language = '', String depth = ''}) async {
    await ref.read(apiProvider).dio.put(
      '/me/saved-guides/${Uri.encodeComponent(id)}',
      data: {'language': language, 'depth': depth},
    );
    await refresh();
  }

  /// Removes [id] straight away (the board's swipe), then tells the server.
  Future<void> remove(String id) async {
    final before = _raw;
    await _set([
      for (final v in _raw)
        if (!(v is Map && (v['guide'] as Map?)?['id'] == id)) v,
    ]);
    try {
      await ref.read(apiProvider).dio.delete('/me/saved-guides/${Uri.encodeComponent(id)}');
    } catch (e) {
      if (ref.mounted) await _set(before);
      rethrow;
    }
  }
}

final savedGuidesProvider = NotifierProvider<SavedGuidesNotifier, List<SavedGuide>>(SavedGuidesNotifier.new);
