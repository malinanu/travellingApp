// Live Google phone and website for a spot whose vendor hasn't entered
// their own.
//
// Google's Places terms don't let Spotto keep a place's phone number or
// website, so the app asks the server for them only when the traveller
// taps Call or Website, uses the answer straight away and keeps it in the
// open card's memory only (see _ContactLinks in business_drawer.dart).
// Nothing is written to disk, and nothing is prefetched: most travellers
// never tap, and every lookup is a paid Google call.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../data/repositories/repositories.dart';

class GooglePlaceContact {
  final String phone;
  final String website;
  const GooglePlaceContact({required this.phone, required this.website});

  factory GooglePlaceContact.fromJson(Map<String, dynamic> j) {
    final website = ((j['website'] as String?) ?? '').trim();
    final uri = Uri.tryParse(website);
    final webOk = uri != null && (uri.scheme == 'https' || uri.scheme == 'http') && uri.host.isNotEmpty;
    return GooglePlaceContact(
      phone: ((j['phone'] as String?) ?? '').trim(),
      website: webOk ? website : '',
    );
  }
}

/// One live lookup for [placeId]. Null when it failed (no connection, the
/// day's limit is reached, Google error), so the caller can let the
/// traveller try again.
Future<GooglePlaceContact?> fetchGooglePlaceContact(WidgetRef ref, String placeId) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/places/$placeId/google-contact');
    return GooglePlaceContact.fromJson((res.data as Map).cast<String, dynamic>());
  } catch (_) {
    return null;
  }
}
