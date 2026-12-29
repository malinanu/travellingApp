// Help centre FAQ and versioned legal documents, edited by admins in the
// admin panel (Help centre & legal) and served by GET /help, GET
// /legal/{type}, GET /me/legal and POST /me/legal/accept
// (server/internal/http/help_legal.go).

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/l10n/l10n_provider.dart';
import '../../core/api/api_client.dart';
import 'repositories.dart';

class HelpArticle {
  final String id;
  final String category;
  final String question;

  /// Markdown.
  final String answer;
  const HelpArticle({required this.id, this.category = '', required this.question, required this.answer});

  static HelpArticle? tryParse(Object? json) {
    if (json is! Map) return null;
    final q = json['question'], a = json['answer'];
    if (q is! String || a is! String || q.isEmpty || a.isEmpty) return null;
    return HelpArticle(
      id: '${json['id'] ?? q}',
      category: json['category'] is String ? json['category'] as String : '',
      question: q,
      answer: a,
    );
  }

  /// Parses a GET /help body; null when it isn't one or has no entries,
  /// so callers keep their built-in list.
  static List<HelpArticle>? parseList(Object? body) {
    if (body is! Map || body['articles'] is! List) return null;
    final out = [for (final j in body['articles'] as List) ?HelpArticle.tryParse(j)];
    return out.isEmpty ? null : out;
  }
}

class LegalDoc {
  final String type;
  final int version;
  final String title;

  /// Markdown.
  final String body;
  final String changeNote;
  final DateTime? publishedAt;
  const LegalDoc({
    required this.type,
    required this.version,
    required this.title,
    required this.body,
    this.changeNote = '',
    this.publishedAt,
  });

  static LegalDoc? tryParse(Object? json) {
    if (json is! Map) return null;
    final v = json['version'], body = json['body'];
    if (v is! num || v < 1 || body is! String) return null;
    return LegalDoc(
      type: '${json['type'] ?? ''}',
      version: v.toInt(),
      title: '${json['title'] ?? ''}',
      body: body,
      changeNote: '${json['changeNote'] ?? ''}',
      publishedAt: DateTime.tryParse('${json['publishedAt'] ?? ''}')?.toLocal(),
    );
  }
}

/// Whether the signed-in user must accept a newer Terms version.
class LegalStatus {
  final String type;
  final bool required;
  final int currentVersion;
  final String title;
  final String changeNote;
  const LegalStatus({
    this.type = '',
    this.required = false,
    this.currentVersion = 0,
    this.title = '',
    this.changeNote = '',
  });

  static LegalStatus tryParse(Object? json) {
    if (json is! Map) return const LegalStatus();
    final v = json['currentVersion'];
    return LegalStatus(
      type: '${json['type'] ?? ''}',
      required: json['required'] == true,
      currentVersion: v is num ? v.toInt() : 0,
      title: '${json['title'] ?? ''}',
      changeNote: '${json['changeNote'] ?? ''}',
    );
  }
}

/// The traveller FAQ in the app's language, or null when it can't be
/// loaded (offline, or none published): the Help page then shows its
/// built-in questions. Fetched each time the Help page opens, so an edit
/// in the admin panel shows without an app release.
final helpArticlesProvider = FutureProvider.autoDispose<List<HelpArticle>?>((ref) async {
  final lang = ref.watch(appLanguageProvider).code;
  try {
    final res = await ref.read(apiProvider).dio.get(
          '/help',
          queryParameters: {'audience': 'traveller', 'lang': lang},
        );
    return HelpArticle.parseList(res.data);
  } catch (e) {
    debugPrint('helpArticlesProvider: ${describeError(e)}');
    return null;
  }
});

/// The newest published version of a legal document (terms, privacy), or
/// null when none is published yet or it can't be loaded; callers then open
/// the website copy.
final legalDocProvider = FutureProvider.autoDispose.family<LegalDoc?, String>((ref, type) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/legal/$type');
    return LegalDoc.tryParse(res.data);
  } on DioException catch (e) {
    if (e.response?.statusCode != 404) debugPrint('legalDocProvider($type): ${describeError(e)}');
    return null;
  } catch (e) {
    debugPrint('legalDocProvider($type): ${describeError(e)}');
    return null;
  }
});

class LegalApi {
  final Ref ref;
  LegalApi(this.ref);

  /// GET /me/legal. Throws when offline, so callers can ask again later.
  Future<LegalStatus> status() async {
    final res = await ref.read(apiProvider).dio.get('/me/legal');
    return LegalStatus.tryParse(res.data);
  }

  /// Records that the user accepted [version]. Returns an error message,
  /// or null on success.
  Future<String?> accept(String type, int version) async {
    try {
      await ref.read(apiProvider).dio.post('/me/legal/accept', data: {'type': type, 'version': version});
      return null;
    } catch (e) {
      return ApiClient.errorMessage(e);
    }
  }
}

final legalApiProvider = Provider<LegalApi>(LegalApi.new);
