// Deals 4/8: "Did you use this deal?"
//
// Later the same day a coupon is claimed the app asks the customer once
// whether they used it, even if staff scanned it. When the visit also gets
// the post-visit card, the question is inside that card
// (PendingVisit.dealLabel), so there is one prompt. Otherwise the server
// lists the coupon here (GET /me/deal-checks/pending) and this small sheet
// asks it on its own, on an app open with no card to show.
//
// The answer is the customer's word only: it never blocks or gives the
// discount, and it never counts as a visit scanned by staff.

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/remote_config/remote_app_config.dart';
import '../core/theme/palette.dart';
import '../core/widgets/sheet_scaffold.dart';
import '../data/repositories/repositories.dart';
import 'post_visit_feedback.dart';

/// A coupon the server says can be asked about on its own.
class PendingDealCheck {
  final String claimId;
  final String placeId;
  final String name;
  final String dealLabel;

  const PendingDealCheck({required this.claimId, required this.placeId, required this.name, this.dealLabel = ''});

  /// Identifies the coupon across app opens.
  String get key => 'deal:$claimId';

  static PendingDealCheck? fromJson(Object? raw) {
    if (raw is! Map) return null;
    final id = raw['claimId'];
    if (id is! String || id.isEmpty) return null;
    final name = raw['name'];
    return PendingDealCheck(
      claimId: id,
      placeId: raw['placeId'] is String ? raw['placeId'] as String : '',
      name: name is String && name.trim().isNotEmpty ? name.trim() : 'your visit',
      dealLabel: raw['dealLabel'] is String ? (raw['dealLabel'] as String).trim() : '',
    );
  }
}

/// The "Did you use this deal?" endpoints.
abstract class DealCheckApi {
  Future<List<PendingDealCheck>> pending();

  /// [used] is the answer; null closes the question without one.
  Future<void> answer(String claimId, bool? used);
}

class DioDealCheckApi implements DealCheckApi {
  final Dio dio;
  DioDealCheckApi(this.dio);

  @override
  Future<List<PendingDealCheck>> pending() async {
    final res = await dio.get('/me/deal-checks/pending');
    final data = res.data;
    if (data is! List) return const [];
    return data.map(PendingDealCheck.fromJson).whereType<PendingDealCheck>().toList();
  }

  @override
  Future<void> answer(String claimId, bool? used) => used == null
      ? dio.post('/me/deal-checks/dismiss', data: {'claimId': claimId})
      : dio.post('/me/deal-checks', data: {'claimId': claimId, 'used': used});
}

final dealCheckApiProvider = Provider<DealCheckApi>((ref) => DioDealCheckApi(ref.read(apiProvider).dio));

/// Whether to ask: signed in, and the admin switch is on.
final dealUsedQuestionActiveProvider = Provider<bool>(
  (ref) => ref.watch(authProvider) && ref.watch(remoteAppConfigProvider).flagOn(AppFlags.dealUsedQuestion),
);

/// The standalone question. Pops with true / false, or null when closed.
class DealUsedSheet extends StatelessWidget {
  final String placeName;
  final String dealLabel;

  const DealUsedSheet({super.key, required this.placeName, this.dealLabel = ''});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    Widget answer(bool yes) => Expanded(
      child: Padding(
        padding: EdgeInsets.only(right: yes ? 8 : 0),
        child: OutlinedButton(
          key: Key('deal_used_${yes ? 'yes' : 'no'}'),
          onPressed: () => Navigator.of(context).pop(yes),
          style: OutlinedButton.styleFrom(
            minimumSize: const Size.fromHeight(48),
            backgroundColor: Colors.white,
            side: const BorderSide(color: SpottoColors.line),
            shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
          ),
          child: Text(
            yes ? 'Yes' : 'No',
            style: text.labelLarge?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w700),
          ),
        ),
      ),
    );
    return SheetScaffold(
      padding: const EdgeInsets.fromLTRB(20, 8, 20, 20),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  dealUsedQuestion(dealLabel),
                  style: text.titleMedium?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w700),
                ),
              ),
              IconButton(
                key: const Key('deal_used_close'),
                tooltip: 'Not now',
                icon: const Icon(Icons.close_rounded, color: SpottoColors.muted),
                onPressed: () => Navigator.of(context).pop(),
              ),
            ],
          ),
          Text(placeName, style: text.bodyMedium?.copyWith(color: SpottoColors.muted)),
          const SizedBox(height: 16),
          Row(children: [answer(true), answer(false)]),
        ],
      ),
    );
  }
}

Future<bool?> showDealUsedSheet(BuildContext context, PendingDealCheck check) {
  return showModalBottomSheet<bool>(
    context: context,
    backgroundColor: Colors.transparent,
    builder: (_) => DealUsedSheet(placeName: check.name, dealLabel: check.dealLabel),
  );
}
