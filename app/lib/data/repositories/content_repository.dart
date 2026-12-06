// Stories: live travel posts from the public /content API (written and
// approved in the Command Center — see server/internal/http/content.go).

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/api_client.dart';
import '../models/content.dart';
import 'repositories.dart';

/// The newest live posts (the API's page limit, 50), unfiltered: what the
/// nearby-audio-guide prompt picks from. Finding posts is search's job.
final storiesFeedProvider = FutureProvider<List<ContentItem>>((ref) async {
  final res = await ref.read(apiProvider).dio.get('/content', queryParameters: {'limit': 50});
  final data = res.data;
  final items = data is Map ? data['items'] : null;
  return [
    for (final v in items is List ? items : const [])
      if (v is Map<String, dynamic>) ContentItem.fromJson(v),
  ];
});

/// One live post by id or slug, with its linked places. Not kept once
/// nothing shows it, so reopening a post fetches fresh media links (they
/// expire after a day).
final storyProvider = FutureProvider.autoDispose.family<ContentItem, String>((ref, id) async {
  final res = await ref.read(apiProvider).dio.get('/content/${Uri.encodeComponent(id)}');
  return ContentItem.fromJson(Map<String, dynamic>.from(res.data as Map));
});

/// Counts one listen of an audio post (best effort).
Future<void> countStoryPlay(ApiClient api, String id) async {
  try {
    await api.dio.post('/content/${Uri.encodeComponent(id)}/play');
  } catch (_) {
    // A missed count never matters to the listener.
  }
}

/// Live posts linked to one place (its "Audio guides & stories").
final placeStoriesProvider = FutureProvider.autoDispose.family<List<ContentItem>, String>((ref, placeId) async {
  final res = await ref.read(apiProvider).dio.get('/content', queryParameters: {'place': placeId, 'limit': 20});
  final data = res.data;
  final items = data is Map ? data['items'] : null;
  return [
    for (final v in items is List ? items : const [])
      if (v is Map<String, dynamic>) ContentItem.fromJson(v),
  ];
});

/// The guides and stories this traveller has bought ("My guides").
final libraryProvider = FutureProvider.autoDispose<List<ContentItem>>((ref) async {
  final res = await ref.read(apiProvider).dio.get('/me/library');
  final data = res.data;
  final items = data is Map ? data['items'] : null;
  return [
    for (final v in items is List ? items : const [])
      if (v is Map<String, dynamic>) ContentItem.fromJson(v),
  ];
});

/// A started purchase: the hosted checkout page to open.
class PurchaseCheckout {
  final String purchaseId;
  final String url;
  final int amountMinor;
  final String currency;
  const PurchaseCheckout({required this.purchaseId, required this.url, required this.amountMinor, required this.currency});

  factory PurchaseCheckout.fromJson(Map<String, dynamic> j) => PurchaseCheckout(
        purchaseId: j['purchaseId'] as String? ?? '',
        url: j['url'] as String? ?? '',
        amountMinor: (j['amountMinor'] as num?)?.toInt() ?? 0,
        currency: j['currency'] as String? ?? 'LKR',
      );
}

/// POST /content/{id}/purchase.
Future<PurchaseCheckout> startStoryPurchase(ApiClient api, String id) async {
  final res = await api.dio.post('/content/${Uri.encodeComponent(id)}/purchase');
  return PurchaseCheckout.fromJson(Map<String, dynamic>.from(res.data as Map));
}

/// A purchase's status: created, paid, failed or refunded.
Future<String> purchaseStatus(ApiClient api, String purchaseId) async {
  final res = await api.dio.get('/me/purchases/${Uri.encodeComponent(purchaseId)}');
  return (res.data as Map)['status'] as String? ?? 'created';
}
