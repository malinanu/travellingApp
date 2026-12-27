// Core Engine 8/9: Event logging + post-visit feedback.
//
// After a redeemed deal QR code or a reservation, the app asks once (spec
// section 10): "How was [Vendor name]?" — the vibe compared to what was
// expected, whether they'd go back, and an optional star rating. The answer
// goes to the server (it corrects the place's vibe and feeds its rating)
// and tunes this user's UserProfile.tagWeights on the device.
//
// PostVisitFeedbackSheet is the card; post_visit_prompt.dart decides when
// it shows.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/analytics/place_events.dart';
import '../core/storage/local_store.dart';
import '../core/theme/palette.dart';
import '../core/utils/analytics_service.dart';
import '../core/widgets/press_scale.dart';
import '../core/widgets/sheet_scaffold.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import '../data/repositories/repositories.dart';

/// "The vibe was…" — worth -1 / 0 / +1 on the place's energy slider.
enum VibeAnswer {
  quieter('quieter', 'Quieter than expected'),
  asExpected('as_expected', 'As expected'),
  livelier('livelier', 'Livelier than expected');

  final String wireName;
  final String label;

  const VibeAnswer(this.wireName, this.label);
}

/// Which kind of visit the card is about.
enum VisitKind {
  claim('claim'),
  booking('booking');

  final String wireName;
  const VisitKind(this.wireName);

  static VisitKind? fromWire(Object? v) {
    for (final k in values) {
      if (k.wireName == v) return k;
    }
    return null;
  }
}

/// One answered card.
class PostVisitFeedback {
  final String placeId;
  final VisitKind visitKind;
  final String visitRef;
  final VibeAnswer vibe;
  final bool wouldReturn;

  /// Optional 1-5 stars.
  final int? rating;

  /// "Did you use this deal?" when the card asked it (Deals 4/8): null
  /// when it wasn't asked.
  final bool? dealUsed;
  final DateTime submittedAt;

  PostVisitFeedback({
    required this.placeId,
    required this.visitKind,
    required this.visitRef,
    required this.vibe,
    required this.wouldReturn,
    this.rating,
    this.dealUsed,
    DateTime? submittedAt,
  }) : submittedAt = submittedAt ?? DateTime.now();

  /// Body for POST /me/visit-feedback.
  Map<String, dynamic> toJson() => {
        'visitKind': visitKind.wireName,
        'visitRef': visitRef,
        'vibeAnswer': vibe.wireName,
        'wouldReturn': wouldReturn,
        if (rating != null) 'rating': rating,
        if (dealUsed != null) 'dealUsed': dealUsed,
      };
}

/// Logs place interactions through [PlaceEventTracker], logs the
/// feedback_submitted event, and computes adaptive [UserProfile.tagWeights]
/// updates from an answered card.
class PostVisitFeedbackLogger {
  final PlaceEventTracker _tracker;
  final void Function(PostVisitFeedback feedback)? _onFeedback;
  final AnalyticsService _analytics;

  PostVisitFeedbackLogger({
    required PlaceEventTracker tracker,
    void Function(PostVisitFeedback feedback)? onFeedback,
    AnalyticsService? analytics,
  })  : _tracker = tracker,
        _onFeedback = onFeedback,
        _analytics = analytics ?? AnalyticsService.instance;

  /// Forwards a place interaction event to [PlaceEventTracker].
  void logInteraction(
    String placeId,
    PlaceEventKind kind, {
    PlaceEventSource source = PlaceEventSource.list,
  }) {
    _tracker.log(placeId, kind, source);
  }

  /// Logs feedback_submitted and calls the optional callback.
  void logFeedback(PostVisitFeedback feedback) {
    if (feedback.placeId.isEmpty) return;
    _analytics.logEvent(AnalyticsEvent.feedbackSubmitted, properties: {
      'name': 'feedback_submitted',
      'placeId': feedback.placeId,
      'visitKind': feedback.visitKind.wireName,
      'vibe': feedback.vibe.wireName,
      'wouldReturn': feedback.wouldReturn,
      if (feedback.rating != null) 'rating': feedback.rating,
    });
    _onFeedback?.call(feedback);
  }

  /// How much an answer moves the place's tags: "would go back" with 4-5
  /// stars counts as loving it, "would go back" otherwise as good, and
  /// "wouldn't go back" as not for them.
  static double tagDelta(PostVisitFeedback feedback) {
    if (!feedback.wouldReturn) return -0.20;
    final r = feedback.rating;
    return r != null && r >= 4 ? 0.25 : 0.10;
  }

  /// Returns a new [UserProfile] with [tagWeights] updated from [feedback]
  /// for each of the visited place's tags.
  UserProfile applyFeedbackToProfile(
    UserProfile profile,
    PostVisitFeedback feedback, {
    List<String> placeTags = const [],
  }) {
    final delta = tagDelta(feedback);
    final affectedTags = TagTaxonomyConfig.normalizeAll(placeTags);
    if (affectedTags.isEmpty) return profile;

    final updatedWeights = Map<String, double>.from(profile.tagWeights);
    for (final tag in affectedTags) {
      final current = updatedWeights[tag] ?? 0.0;
      updatedWeights[tag] = double.parse((current + delta).clamp(-1.0, 1.0).toStringAsFixed(3));
    }

    return profile.copyWith(
      tagWeights: updatedWeights,
      updatedAt: feedback.submittedAt,
    );
  }
}

final postVisitFeedbackLoggerProvider = Provider<PostVisitFeedbackLogger>((ref) {
  final tracker = ref.watch(placeEventsProvider);
  return PostVisitFeedbackLogger(tracker: tracker);
});

/// Taste weights learned from answered cards, kept with the Core Engine
/// [UserProfile] on the device (StoreKeys.userProfile) and read by moment
/// prediction and matching.
class LearnedTagWeightsNotifier extends Notifier<Map<String, double>> {
  @override
  Map<String, double> build() {
    try {
      final raw = ref.read(localStoreProvider).getJson(StoreKeys.userProfile);
      return raw == null ? const {} : UserProfile.fromJson(raw).tagWeights;
    } catch (_) {
      return const {}; // no local store (tests, or startup failed)
    }
  }

  /// Applies [feedback] to the stored profile for the visited place's
  /// [placeTags] and saves it.
  Future<void> learn(PostVisitFeedback feedback, List<String> placeTags) async {
    final store = ref.read(localStoreProvider);
    final raw = store.getJson(StoreKeys.userProfile);
    final profile = raw == null
        ? UserProfile(id: 'local_user', displayName: 'Traveller')
        : UserProfile.fromJson(raw);
    final updated = ref
        .read(postVisitFeedbackLoggerProvider)
        .applyFeedbackToProfile(profile, feedback, placeTags: placeTags);
    await store.setJson(StoreKeys.userProfile, updated.toJson());
    state = updated.tagWeights;
  }
}

final learnedTagWeightsProvider =
    NotifierProvider<LearnedTagWeightsNotifier, Map<String, double>>(LearnedTagWeightsNotifier.new);

/// The "How was [Vendor name]?" card. Pops with the answered
/// [PostVisitFeedback], or null when closed.
class PostVisitFeedbackSheet extends StatefulWidget {
  final String placeId;
  final String placeName;
  final VisitKind visitKind;
  final String visitRef;
  final PostVisitFeedbackLogger? logger;

  /// When set, the visit came with this deal and the card also asks "Did
  /// you use this deal?" (Deals 4/8), so the customer gets one prompt.
  final String? dealLabel;

  const PostVisitFeedbackSheet({
    super.key,
    required this.placeId,
    required this.placeName,
    required this.visitKind,
    required this.visitRef,
    this.logger,
    this.dealLabel,
  });

  @override
  State<PostVisitFeedbackSheet> createState() => _PostVisitFeedbackSheetState();
}

class _PostVisitFeedbackSheetState extends State<PostVisitFeedbackSheet> {
  VibeAnswer? _vibe;
  bool? _wouldReturn;
  int? _rating;
  bool? _dealUsed;

  bool get _asksDeal => widget.dealLabel != null;

  bool get _complete => _vibe != null && _wouldReturn != null && (!_asksDeal || _dealUsed != null);

  void _submit() {
    if (!_complete) return;
    final feedback = PostVisitFeedback(
      placeId: widget.placeId,
      visitKind: widget.visitKind,
      visitRef: widget.visitRef,
      vibe: _vibe!,
      wouldReturn: _wouldReturn!,
      rating: _rating,
      dealUsed: _asksDeal ? _dealUsed : null,
    );
    widget.logger?.logFeedback(feedback);
    Navigator.of(context).pop(feedback);
  }

  Widget _option({
    required Key key,
    required String label,
    required bool selected,
    required VoidCallback onTap,
  }) {
    final text = Theme.of(context).textTheme;
    return Semantics(
      button: true,
      selected: selected,
      child: PressScale(
        key: key,
        scale: 0.96,
        onTap: onTap,
        child: Container(
          constraints: const BoxConstraints(minHeight: 48),
          padding: const EdgeInsets.symmetric(vertical: 12, horizontal: 6),
          alignment: Alignment.center,
          decoration: BoxDecoration(
            color: selected ? SpottoColors.accentTint : Colors.white,
            borderRadius: BorderRadius.circular(14),
            border: Border.all(
              color: selected ? SpottoColors.accent : SpottoColors.line,
              width: selected ? 1.5 : 1.0,
            ),
          ),
          child: Text(
            label,
            textAlign: TextAlign.center,
            style: text.labelMedium?.copyWith(
              color: selected ? SpottoColors.ink : SpottoColors.inkSoft,
              fontWeight: FontWeight.w700,
            ),
          ),
        ),
      ),
    );
  }

  Widget _question(String label) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Text(
          label,
          style: Theme.of(context).textTheme.titleSmall?.copyWith(
                color: SpottoColors.ink,
                fontWeight: FontWeight.w700,
              ),
        ),
      );

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final bottomInset = MediaQuery.viewInsetsOf(context).bottom;

    return SheetScaffold(
      padding: EdgeInsets.fromLTRB(20, 8, 20, 20 + bottomInset),
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    'How was ${widget.placeName}?',
                    style: text.titleMedium?.copyWith(
                      color: SpottoColors.ink,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ),
                IconButton(
                  key: const Key('feedback_close_button'),
                  tooltip: 'Not now',
                  icon: const Icon(Icons.close_rounded, color: SpottoColors.muted),
                  onPressed: () => Navigator.of(context).pop(),
                ),
              ],
            ),
            const SizedBox(height: 12),
            _question('The vibe was…'),
            Row(
              children: [
                for (final v in VibeAnswer.values)
                  Expanded(
                    child: Padding(
                      padding: EdgeInsets.only(right: v == VibeAnswer.values.last ? 0 : 8),
                      child: _option(
                        key: Key('feedback_vibe_${v.wireName}'),
                        label: v.label,
                        selected: _vibe == v,
                        onTap: () => setState(() => _vibe = v),
                      ),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 18),
            _question('Would you go back?'),
            Row(
              children: [
                for (final yes in const [true, false])
                  Expanded(
                    child: Padding(
                      padding: EdgeInsets.only(right: yes ? 8 : 0),
                      child: _option(
                        key: Key('feedback_return_${yes ? 'yes' : 'no'}'),
                        label: yes ? 'Yes' : 'No',
                        selected: _wouldReturn == yes,
                        onTap: () => setState(() => _wouldReturn = yes),
                      ),
                    ),
                  ),
              ],
            ),
            if (_asksDeal) ...[
              const SizedBox(height: 18),
              _question(dealUsedQuestion(widget.dealLabel!)),
              Row(
                children: [
                  for (final yes in const [true, false])
                    Expanded(
                      child: Padding(
                        padding: EdgeInsets.only(right: yes ? 8 : 0),
                        child: _option(
                          key: Key('feedback_deal_${yes ? 'yes' : 'no'}'),
                          label: yes ? 'Yes' : 'No',
                          selected: _dealUsed == yes,
                          onTap: () => setState(() => _dealUsed = yes),
                        ),
                      ),
                    ),
                ],
              ),
            ],
            const SizedBox(height: 18),
            Text(
              'Rate it (optional)',
              style: text.labelMedium?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w700),
            ),
            const SizedBox(height: 4),
            Row(
              children: [
                for (var star = 1; star <= 5; star++)
                  IconButton(
                    key: Key('feedback_star_$star'),
                    tooltip: '$star star${star == 1 ? '' : 's'}',
                    onPressed: () => setState(() => _rating = _rating == star ? null : star),
                    icon: Icon(
                      (_rating ?? 0) >= star ? Icons.star_rounded : Icons.star_outline_rounded,
                      color: (_rating ?? 0) >= star ? SpottoColors.sun : SpottoColors.muted,
                      size: 30,
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 16),
            SizedBox(
              width: double.infinity,
              child: FilledButton(
                key: const Key('feedback_submit_button'),
                onPressed: _complete ? _submit : null,
                style: FilledButton.styleFrom(
                  backgroundColor: SpottoColors.accent,
                  padding: const EdgeInsets.symmetric(vertical: 14),
                  shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
                ),
                child: const Text('Send'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Opens [PostVisitFeedbackSheet] and returns the answered
/// [PostVisitFeedback], or `null` if it was closed.
Future<PostVisitFeedback?> showPostVisitFeedbackSheet(
  BuildContext context, {
  required String placeId,
  required String placeName,
  required VisitKind visitKind,
  required String visitRef,
  PostVisitFeedbackLogger? logger,
  String? dealLabel,
}) {
  return showModalBottomSheet<PostVisitFeedback>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (_) => PostVisitFeedbackSheet(
      placeId: placeId,
      placeName: placeName,
      visitKind: visitKind,
      visitRef: visitRef,
      logger: logger,
      dealLabel: dealLabel,
    ),
  );
}

/// The deal question's wording: "Did you use this deal?" with the deal's
/// name when it has one.
String dealUsedQuestion(String dealLabel) {
  final label = dealLabel.trim();
  return label.isEmpty ? 'Did you use this deal?' : 'Did you use this deal? ($label)';
}
