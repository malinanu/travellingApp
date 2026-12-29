// When the post-visit card shows (spec section 10): on app open — launch or
// coming back to the foreground — at least an hour after a redeemed deal QR
// code or a reservation. The server lists those visits
// (GET /me/visit-feedback/pending: 1 hour to 14 days old, not yet answered
// or dismissed). The app shows one card per open, for the newest visit, and
// remembers on the device which visits it already asked about, so a visit
// is asked about at most once even if the answer can't reach the server.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/remote_config/remote_app_config.dart';
import '../data/repositories/repositories.dart';
import 'deal_used_prompt.dart';
import 'engine_events.dart';
import '../features/traveller/vibe/ask_again_prompts.dart';
import 'post_visit_feedback.dart';
import 'package:spotto/core/api/api_error.dart';

/// A visit the server says can be asked about.
class PendingVisit {
  final VisitKind kind;
  final String ref;
  final String placeId;
  final String name;
  final List<String> tags;
  final DateTime? visitTime;

  /// Set when the card also asks "Did you use this deal?" (Deals 4/8):
  /// the visit's coupon, and the deal's name.
  final String? dealClaimId;
  final String? dealLabel;

  const PendingVisit({
    required this.kind,
    required this.ref,
    required this.placeId,
    required this.name,
    this.tags = const [],
    this.visitTime,
    this.dealClaimId,
    this.dealLabel,
  });

  /// Identifies the visit across app opens.
  String get key => '${kind.wireName}:$ref';

  static PendingVisit? fromJson(Object? raw) {
    if (raw is! Map) return null;
    final kind = VisitKind.fromWire(raw['visitKind']);
    final ref = raw['visitRef'];
    final placeId = raw['placeId'];
    if (kind == null || ref is! String || ref.isEmpty || placeId is! String || placeId.isEmpty) return null;
    final hasDeal = raw['dealClaimId'] is String && (raw['dealClaimId'] as String).isNotEmpty;
    return PendingVisit(
      kind: kind,
      ref: ref,
      placeId: placeId,
      name: (raw['name'] as String?)?.trim().isNotEmpty == true ? (raw['name'] as String).trim() : 'your visit',
      tags: [for (final t in (raw['tags'] as List? ?? const [])) if (t is String) t],
      visitTime: raw['visitTime'] is String ? DateTime.tryParse(raw['visitTime'] as String) : null,
      dealClaimId: hasDeal ? raw['dealClaimId'] as String : null,
      dealLabel: hasDeal ? (raw['dealLabel'] is String ? raw['dealLabel'] as String : '') : null,
    );
  }
}

/// The post-visit feedback endpoints.
abstract class VisitFeedbackApi {
  Future<List<PendingVisit>> pending();
  Future<void> answer(PostVisitFeedback feedback);
  Future<void> dismiss(PendingVisit visit);
}

class DioVisitFeedbackApi implements VisitFeedbackApi {
  final Dio dio;
  DioVisitFeedbackApi(this.dio);

  @override
  Future<List<PendingVisit>> pending() async {
    final res = await dio.get('/me/visit-feedback/pending');
    final data = res.data;
    if (data is! List) return const [];
    return data.map(PendingVisit.fromJson).whereType<PendingVisit>().toList();
  }

  @override
  Future<void> answer(PostVisitFeedback feedback) =>
      dio.post('/me/visit-feedback', data: feedback.toJson());

  @override
  Future<void> dismiss(PendingVisit visit) =>
      dio.post('/me/visit-feedback/dismiss', data: {'visitKind': visit.kind.wireName, 'visitRef': visit.ref});
}

final visitFeedbackApiProvider =
    Provider<VisitFeedbackApi>((ref) => DioVisitFeedbackApi(ref.read(apiProvider).dio));

/// Whether to ask: signed in, and the admin switch is on.
final postVisitFeedbackActiveProvider = Provider<bool>((ref) =>
    ref.watch(authProvider) && ref.watch(remoteAppConfigProvider).flagOn(AppFlags.postVisitFeedback));

/// A visit whose "How was …?" push was tapped (`claim:ID` or `booking:ID`):
/// the prompt shows that visit's card first.
class PostVisitRequest extends Notifier<String?> {
  @override
  String? build() => null;

  void request(String visitKey) => state = visitKey;

  void clear() => state = null;
}

final postVisitRequestProvider = NotifierProvider<PostVisitRequest, String?>(PostVisitRequest.new);

/// The visit key a tapped "How was …?" push names, or null.
String? visitKeyFromPush(Map<String, dynamic> data) {
  if (data['type'] != 'visit_feedback') return null;
  final kind = VisitKind.fromWire(data['visitKind']);
  final ref = data['visitRef'];
  if (kind == null || ref is! String || !RegExp(r'^[A-Za-z0-9_-]{1,64}$').hasMatch(ref)) return null;
  return '${kind.wireName}:$ref';
}

/// Visits already asked about on this device, as `claim:ID` or `booking:ID`.
const kAskedVisitsKey = 'spotto_feedback_asked_visits';
const _maxAskedVisits = 200;

/// Wraps the traveller shell and shows the post-visit card on app open.
class PostVisitFeedbackPrompt extends ConsumerStatefulWidget {
  final Widget child;
  const PostVisitFeedbackPrompt({super.key, required this.child});

  @override
  ConsumerState<PostVisitFeedbackPrompt> createState() => _PostVisitFeedbackPromptState();
}

class _PostVisitFeedbackPromptState extends ConsumerState<PostVisitFeedbackPrompt> {
  AppLifecycleListener? _lifecycle;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _lifecycle = AppLifecycleListener(onResume: () => unawaited(_check()));
    WidgetsBinding.instance.addPostFrameCallback((_) => unawaited(_check()));
  }

  @override
  void dispose() {
    _lifecycle?.dispose();
    super.dispose();
  }

  Future<void> _check() async {
    if (_busy || !mounted) return;
    final feedbackOn = ref.read(postVisitFeedbackActiveProvider);
    final dealsOn = ref.read(dealUsedQuestionActiveProvider);
    if (!feedbackOn && !dealsOn) return;
    _busy = true;
    try {
      // One prompt per open: the card (which may carry the deal question),
      // or else a deal question on its own.
      if (feedbackOn && await _askFeedback(dealsOn)) return;
      if (dealsOn && mounted) await _askDealUsed();
    } catch (e) {
      debugPrint('post-visit prompt: ${describeError(e)}');
    } finally {
      _busy = false;
    }
  }

  /// Asks "Did you use this deal?" on its own for the newest coupon not
  /// asked about yet. Returns whether it showed.
  Future<bool> _askDealUsed() async {
    final api = ref.read(dealCheckApiProvider);
    final List<PendingDealCheck> checks;
    try {
      checks = await api.pending();
    } catch (_) {
      return false; // offline: ask on a later open
    }
    if (!mounted) return false;
    final asked = _asked();
    PendingDealCheck? next;
    for (final c in checks) {
      if (!asked.contains(c.key)) {
        next = c;
        break;
      }
    }
    if (next == null) return false;
    // Remembered before showing, so it never shows twice for a coupon.
    await _remember(asked, next.key);
    if (!mounted) return true;
    final prompt = {'prompt': EnginePrompts.dealUsed};
    logEngineEventW(ref, EngineEventKind.promptShown, placeId: next.placeId, data: prompt);
    final used = await showDealUsedSheet(context, next);
    if (mounted) {
      logEngineEventW(ref, used == null ? EngineEventKind.promptDismissed : EngineEventKind.promptAccepted,
          placeId: next.placeId, data: prompt);
    }
    try {
      await api.answer(next.claimId, used);
    } catch (_) {
      // Not sent (offline, or already answered); not asked again here.
    }
    return true;
  }

  List<String> _asked() =>
      [for (final k in ref.read(localStoreProvider).getJsonList(kAskedVisitsKey) ?? const []) if (k is String) k];

  Future<void> _remember(List<String> asked, String key) async {
    final updated = [...asked, key];
    await ref.read(localStoreProvider).setJsonList(
          kAskedVisitsKey,
          updated.length > _maxAskedVisits ? updated.sublist(updated.length - _maxAskedVisits) : updated,
        );
  }

  /// Shows the post-visit card for the newest visit not asked about yet.
  /// Returns whether it showed.
  Future<bool> _askFeedback(bool dealsOn) async {
    final api = ref.read(visitFeedbackApiProvider);
    final List<PendingVisit> visits;
    try {
      visits = await api.pending();
    } catch (_) {
      return false; // offline: ask on a later open
    }
    if (!mounted) return false;
    final asked = _asked();
    // A tapped push's visit first, then the newest not asked about yet.
    final requested = ref.read(postVisitRequestProvider);
    if (requested != null) ref.read(postVisitRequestProvider.notifier).clear();
    PendingVisit? next;
    for (final v in visits) {
      if (v.key == requested && !asked.contains(v.key)) next = v;
    }
    for (final v in visits) {
      if (next != null) break;
      if (!asked.contains(v.key)) next = v;
    }
    if (next == null) return false;
    // Remembered before showing, so the card never shows twice for a visit.
    await _remember(asked, next.key);
    if (!mounted) return true;
    final prompt = {'prompt': EnginePrompts.postVisitFeedback, 'visitKind': next.kind.wireName};
    logEngineEventW(ref, EngineEventKind.promptShown, placeId: next.placeId, data: prompt);
    final result = await showPostVisitFeedbackSheet(
      context,
      placeId: next.placeId,
      placeName: next.name,
      visitKind: next.kind,
      visitRef: next.ref,
      logger: ref.read(postVisitFeedbackLoggerProvider),
      dealLabel: dealsOn && next.dealClaimId != null ? next.dealLabel ?? '' : null,
    );
    if (mounted) {
      logEngineEventW(ref, result == null ? EngineEventKind.promptDismissed : EngineEventKind.promptAccepted,
          placeId: next.placeId, data: prompt);
    }
    try {
      if (result == null) {
        await api.dismiss(next);
      } else {
        await api.answer(result);
      }
    } catch (_) {
      // Not sent (offline, or already answered elsewhere); not asked again.
    }
    if (result != null && mounted) await ref.read(learnedTagWeightsProvider.notifier).learn(result, next.tags);
    // Ask-again P3: the skipped this-or-that pairs, right after an answer.
    if (result != null && mounted) await maybeAskThisOrThat(context, ref);
    return true;
  }

  @override
  Widget build(BuildContext context) {
    // A tapped "How was …?" push: ask now (the app may already be open).
    ref.listen<String?>(postVisitRequestProvider, (_, next) {
      if (next != null) unawaited(_check());
    });
    return widget.child;
  }
}
