// Core Engine 8/9: Event logging + post-visit feedback.
//
// Provides PostVisitFeedbackLogger (wired to PlaceEventTracker) and
// PostVisitFeedbackSheet for capturing quick post-visit sentiment and tags.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/analytics/place_events.dart';
import '../core/theme/palette.dart';
import '../core/widgets/press_scale.dart';
import '../core/widgets/sheet_scaffold.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import 'package:spotto/core/brand.g.dart';

/// Overall traveller sentiment after visiting a place.
enum PostVisitSentiment {
  lovedIt('loved_it', 'Loved it', Icons.favorite_rounded),
  good('good', 'Good', Icons.thumb_up_alt_rounded),
  notForMe('not_for_me', 'Not for me', Icons.thumb_down_alt_rounded);

  final String wireName;
  final String label;
  final IconData icon;

  const PostVisitSentiment(this.wireName, this.label, this.icon);
}

/// Structured post-visit feedback payload.
class PostVisitFeedback {
  final String placeId;
  final PostVisitSentiment sentiment;
  final List<String> selectedTags;
  final String? comment;
  final int? matchPercentAtVisit;
  final String? momentId;
  final DateTime submittedAt;

  PostVisitFeedback({
    required this.placeId,
    required this.sentiment,
    List<String> selectedTags = const [],
    this.comment,
    this.matchPercentAtVisit,
    this.momentId,
    DateTime? submittedAt,
  })  : selectedTags = List<String>.unmodifiable(selectedTags),
        submittedAt = submittedAt ?? DateTime.now();

  Map<String, dynamic> toJson() => {
        'placeId': placeId,
        'sentiment': sentiment.wireName,
        'selectedTags': selectedTags,
        if (comment != null && comment!.isNotEmpty) 'comment': comment,
        if (matchPercentAtVisit != null) 'matchPercentAtVisit': matchPercentAtVisit,
        if (momentId != null) 'momentId': momentId,
        'submittedAt': submittedAt.toUtc().toIso8601String(),
      };
}

/// Logs Core Engine place interactions and post-visit feedback through
/// [PlaceEventTracker], and computes adaptive [UserProfile.tagWeights] updates.
class PostVisitFeedbackLogger {
  final PlaceEventTracker _tracker;
  final void Function(PostVisitFeedback feedback)? _onFeedback;

  PostVisitFeedbackLogger({
    required PlaceEventTracker tracker,
    void Function(PostVisitFeedback feedback)? onFeedback,
  })  : _tracker = tracker,
        _onFeedback = onFeedback;

  /// Forwards a place interaction event to [PlaceEventTracker].
  void logInteraction(
    String placeId,
    PlaceEventKind kind, {
    PlaceEventSource source = PlaceEventSource.list,
  }) {
    _tracker.log(placeId, kind, source);
  }

  /// Logs post-visit feedback via [PlaceEventTracker] and optional callback.
  void logFeedback(
    PostVisitFeedback feedback, {
    PlaceEventSource source = PlaceEventSource.drawer,
  }) {
    if (feedback.placeId.isEmpty) return;
    _tracker.log(feedback.placeId, PlaceEventKind.profileView, source);
    _onFeedback?.call(feedback);
  }

  /// Returns a new [UserProfile] with [tagWeights] updated from [feedback].
  UserProfile applyFeedbackToProfile(
    UserProfile profile,
    PostVisitFeedback feedback, {
    List<String> placeTags = const [],
  }) {
    final delta = switch (feedback.sentiment) {
      PostVisitSentiment.lovedIt => 0.25,
      PostVisitSentiment.good => 0.10,
      PostVisitSentiment.notForMe => -0.20,
    };

    final affectedTags = TagTaxonomyConfig.normalizeAll([
      ...placeTags,
      ...feedback.selectedTags,
    ]);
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

const List<({String id, String label})> _kFeedbackTagOptions = [
  (id: 'coworking', label: 'Great Wi-Fi'),
  (id: 'quiet', label: 'Quiet'),
  (id: 'social', label: 'Lively'),
  (id: 'local-food', label: 'Great Food'),
  (id: 'sunset', label: 'Great View'),
  (id: 'budget', label: 'Good Value'),
];

/// Modal bottom sheet for collecting quick post-visit feedback on a place.
class PostVisitFeedbackSheet extends StatefulWidget {
  final String placeId;
  final String placeName;
  final int? matchPercent;
  final String? momentId;
  final PostVisitFeedbackLogger? logger;
  final PlaceEventSource source;

  const PostVisitFeedbackSheet({
    super.key,
    required this.placeId,
    required this.placeName,
    this.matchPercent,
    this.momentId,
    this.logger,
    this.source = PlaceEventSource.drawer,
  });

  @override
  State<PostVisitFeedbackSheet> createState() => _PostVisitFeedbackSheetState();
}

class _PostVisitFeedbackSheetState extends State<PostVisitFeedbackSheet> {
  PostVisitSentiment? _sentiment;
  final Set<String> _selectedTags = {};
  final TextEditingController _commentController = TextEditingController();

  @override
  void dispose() {
    _commentController.dispose();
    super.dispose();
  }

  void _submit() {
    final sentiment = _sentiment;
    if (sentiment == null) return;

    final feedback = PostVisitFeedback(
      placeId: widget.placeId,
      sentiment: sentiment,
      selectedTags: _selectedTags.toList(growable: false),
      comment: _commentController.text.trim().isEmpty ? null : _commentController.text.trim(),
      matchPercentAtVisit: widget.matchPercent,
      momentId: widget.momentId,
    );
    widget.logger?.logFeedback(feedback, source: widget.source);
    Navigator.of(context).pop(feedback);
  }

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
                if (widget.matchPercent != null)
                  Container(
                    padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 4),
                    decoration: BoxDecoration(
                      color: SpottoColors.accentTint,
                      borderRadius: BorderRadius.circular(999),
                    ),
                    child: Text(
                      '${widget.matchPercent}% match',
                      style: text.labelSmall?.copyWith(
                        color: SpottoColors.accent,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              'Your quick check-in tunes future $kBrandName recommendations.',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            const SizedBox(height: 16),
            Row(
              children: [
                for (final s in PostVisitSentiment.values)
                  Expanded(
                    child: Padding(
                      padding: EdgeInsets.only(
                        right: s == PostVisitSentiment.values.last ? 0 : 8,
                      ),
                      child: PressScale(
                        key: Key('feedback_sentiment_${s.wireName}'),
                        scale: 0.96,
                        onTap: () => setState(() => _sentiment = s),
                        child: Container(
                          padding: const EdgeInsets.symmetric(vertical: 12, horizontal: 6),
                          decoration: BoxDecoration(
                            color: _sentiment == s ? SpottoColors.accentTint : Colors.white,
                            borderRadius: BorderRadius.circular(14),
                            border: Border.all(
                              color: _sentiment == s ? SpottoColors.accent : SpottoColors.line,
                              width: _sentiment == s ? 1.5 : 1.0,
                            ),
                          ),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(
                                s.icon,
                                size: 22,
                                color: _sentiment == s ? SpottoColors.accent : SpottoColors.muted,
                              ),
                              const SizedBox(height: 6),
                              Text(
                                s.label,
                                textAlign: TextAlign.center,
                                style: text.labelSmall?.copyWith(
                                  color: _sentiment == s ? SpottoColors.ink : SpottoColors.inkSoft,
                                  fontWeight: FontWeight.w700,
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
              ],
            ),
            const SizedBox(height: 16),
            Text(
              'WHAT STOOD OUT?',
              style: text.labelSmall?.copyWith(
                color: SpottoColors.muted,
                fontWeight: FontWeight.w700,
                letterSpacing: 0.8,
              ),
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final opt in _kFeedbackTagOptions)
                  FilterChip(
                    key: Key('feedback_tag_${opt.id}'),
                    label: Text(opt.label),
                    selected: _selectedTags.contains(opt.id),
                    selectedColor: SpottoColors.accentTint,
                    checkmarkColor: SpottoColors.accent,
                    backgroundColor: Colors.white,
                    side: BorderSide(
                      color: _selectedTags.contains(opt.id) ? SpottoColors.accent : SpottoColors.line,
                    ),
                    onSelected: (selected) {
                      setState(() {
                        if (selected) {
                          _selectedTags.add(opt.id);
                        } else {
                          _selectedTags.remove(opt.id);
                        }
                      });
                    },
                  ),
              ],
            ),
            const SizedBox(height: 14),
            TextField(
              key: const Key('feedback_comment_field'),
              controller: _commentController,
              maxLines: 2,
              decoration: InputDecoration(
                hintText: 'Optional note (e.g. best sunset table upstairs)',
                filled: true,
                fillColor: Colors.white,
                border: OutlineInputBorder(
                  borderRadius: BorderRadius.circular(14),
                  borderSide: const BorderSide(color: SpottoColors.line),
                ),
                enabledBorder: OutlineInputBorder(
                  borderRadius: BorderRadius.circular(14),
                  borderSide: const BorderSide(color: SpottoColors.line),
                ),
              ),
            ),
            const SizedBox(height: 16),
            SizedBox(
              width: double.infinity,
              child: FilledButton(
                key: const Key('feedback_submit_button'),
                onPressed: _sentiment == null ? null : _submit,
                style: FilledButton.styleFrom(
                  backgroundColor: SpottoColors.accent,
                  padding: const EdgeInsets.symmetric(vertical: 14),
                  shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
                ),
                child: const Text('Save feedback'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Opens [PostVisitFeedbackSheet] and returns the submitted [PostVisitFeedback],
/// or `null` if dismissed.
Future<PostVisitFeedback?> showPostVisitFeedbackSheet(
  BuildContext context, {
  required String placeId,
  required String placeName,
  int? matchPercent,
  String? momentId,
  PostVisitFeedbackLogger? logger,
  PlaceEventSource source = PlaceEventSource.drawer,
}) {
  return showModalBottomSheet<PostVisitFeedback>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (_) => PostVisitFeedbackSheet(
      placeId: placeId,
      placeName: placeName,
      matchPercent: matchPercent,
      momentId: momentId,
      logger: logger,
      source: source,
    ),
  );
}
