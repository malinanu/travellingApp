// "Learn my taste" (server taste.go): the switch on the Privacy page and
// the sheet that shows what Spotto has learned, with a reset.
//
// The switch lives on the server (GET/PUT/DELETE /me/taste-profile) and is
// mirrored into SharedPreferences so the background geofence isolate knows
// whether to time stays at saved places (core/location/dwell.dart).

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../../../core/api/api_client.dart';
import '../../../core/brand.g.dart';
import '../../../core/location/dwell.dart';
import '../../../core/theme/palette.dart';
import '../../../data/repositories/nearby_alerts_repository.dart';
import '../../../data/repositories/repositories.dart';

const kTasteProfilePath = '/me/taste-profile';

/// One tag in the profile, with a 0..1 strength.
class TasteTag {
  const TasteTag(this.slug, this.label, this.score);
  final String slug;
  final String label;
  final double score;

  static List<TasteTag> listFrom(Object? raw) => [
    if (raw is List)
      for (final t in raw)
        if (t is Map && t['slug'] is String)
          TasteTag(
            t['slug'] as String,
            (t['label'] as String?)?.trim().isNotEmpty == true ? t['label'] as String : t['slug'] as String,
            (t['score'] as num?)?.toDouble() ?? 0,
          ),
  ];
}

/// What GET /me/taste-profile returns.
class TasteProfile {
  const TasteProfile({
    required this.on,
    this.active = false,
    this.usual = const [],
    this.mood = const [],
    this.type,
  });

  /// The traveller's "Learn my taste" switch.
  final bool on;

  /// Whether the admin has the feature on. With it off nothing is learned
  /// even with the switch on.
  final bool active;
  final List<TasteTag> usual;
  final List<TasteTag> mood;

  /// The traveller type they are in, e.g. "Surf, hiking & seafood lovers".
  final String? type;

  bool get isEmpty => usual.isEmpty && mood.isEmpty && type == null;

  static TasteProfile? fromJson(Object? raw) {
    if (raw is! Map) return null;
    final type = raw['type'];
    return TasteProfile(
      on: raw['on'] == true,
      active: raw['active'] == true,
      usual: TasteTag.listFrom(raw['usual']),
      mood: TasteTag.listFrom(raw['mood']),
      type: type is String && type.trim().isNotEmpty ? type : null,
    );
  }
}

/// Mirrors the switch for the background isolate, forgets any stays the
/// phone still holds when it goes off, and re-registers the nearby regions
/// so the phone is (or stops being) told when the traveller leaves.
Future<void> mirrorTasteLearning(WidgetRef ref, bool on) async {
  final prefs = await SharedPreferences.getInstance();
  final was = prefs.getBool(kTasteLearningKey) ?? false;
  await prefs.setBool(kTasteLearningKey, on);
  if (!on) await clearDwell(prefs);
  if (was != on) {
    try {
      await ref.read(nearbyAlertsProvider.notifier).sync();
    } catch (_) {}
  }
}

Future<TasteProfile?> fetchTasteProfile(WidgetRef ref) async {
  final res = await ref.read(apiProvider).dio.get(kTasteProfilePath);
  return TasteProfile.fromJson(res.data);
}

Future<TasteProfile?> setTasteLearning(WidgetRef ref, bool on) async {
  final res = await ref.read(apiProvider).dio.put(kTasteProfilePath, data: {'on': on});
  return TasteProfile.fromJson(res.data);
}

/// Shows what has been learned, with a Reset that wipes it and starts over.
Future<TasteProfile?> showTasteProfileSheet(BuildContext context, WidgetRef ref, TasteProfile profile) =>
    showModalBottomSheet<TasteProfile>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (context) => _TasteSheet(profile: profile),
    );

class _TasteSheet extends ConsumerStatefulWidget {
  const _TasteSheet({required this.profile});
  final TasteProfile profile;

  @override
  ConsumerState<_TasteSheet> createState() => _TasteSheetState();
}

class _TasteSheetState extends ConsumerState<_TasteSheet> {
  bool _resetting = false;

  Future<void> _reset() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Start over?'),
        content: const Text('This clears what $kBrandName has learned about your taste. Your saved interests stay.'),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Cancel')),
          TextButton(onPressed: () => Navigator.pop(context, true), child: const Text('Clear')),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    setState(() => _resetting = true);
    try {
      final res = await ref.read(apiProvider).dio.delete(kTasteProfilePath);
      final prefs = await SharedPreferences.getInstance();
      await clearDwell(prefs);
      if (mounted) Navigator.pop(context, TasteProfile.fromJson(res.data));
    } catch (e) {
      if (mounted) {
        setState(() => _resetting = false);
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final p = widget.profile;
    Widget tags(String title, List<TasteTag> list) => Padding(
      padding: const EdgeInsets.only(top: 14),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(title, style: text.titleSmall),
          const SizedBox(height: 6),
          Wrap(
            spacing: 6,
            runSpacing: 6,
            children: [for (final t in list.take(8)) Chip(label: Text(t.label), visualDensity: VisualDensity.compact)],
          ),
        ],
      ),
    );
    return SafeArea(
      child: Padding(
        padding: const EdgeInsets.fromLTRB(20, 0, 20, 16),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('What $kBrandName has learned', style: text.titleLarge),
            const SizedBox(height: 4),
            Text(
              'From your interests and the places you open, save, visit and rate. Only how long you stayed at a saved place, or that you passed it, leaves your phone, never where you went. Businesses only see how many travellers passed, never who.',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            if (p.isEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 14),
                child: Text('Nothing yet. Use the app for a while and check back.', style: text.bodyMedium),
              ),
            if (p.usual.isNotEmpty) tags('Usually into', p.usual),
            if (p.mood.isNotEmpty) tags('Lately', p.mood),
            if (p.type != null)
              Padding(
                padding: const EdgeInsets.only(top: 14),
                child: Text('You travel like: ${p.type}', style: text.titleSmall),
              ),
            const SizedBox(height: 18),
            Align(
              alignment: Alignment.centerLeft,
              child: TextButton(
                onPressed: _resetting || p.isEmpty ? null : _reset,
                child: Text(_resetting ? 'Clearing…' : 'Start over'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
