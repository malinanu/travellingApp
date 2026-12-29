// Email preferences on the Privacy page: which optional emails the
// traveller gets. The server sends the list (GET /me/email-prefs), with
// labels, so a new switch needs no app release. Turning one off here is
// the same as the "Unsubscribe" link at the bottom of those emails.
// Security, booking and payment emails always come and have no switch.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/api/api_client.dart';
import '../../../core/theme/palette.dart';
import '../../../data/repositories/repositories.dart';
import 'profile_screen.dart';

/// One email switch as the server describes it.
class EmailPref {
  final String key;
  final String label;
  final String about;
  final bool on;
  const EmailPref({required this.key, required this.label, required this.about, required this.on});

  /// Parses GET/PUT /me/email-prefs. Entries without a key are skipped.
  static List<EmailPref> listFrom(Object? data) {
    final topics = data is Map ? data['topics'] : null;
    if (topics is! List) return const [];
    return [
      for (final t in topics)
        if (t is Map && t['key'] is String && (t['key'] as String).isNotEmpty)
          EmailPref(
            key: t['key'] as String,
            label: t['label'] as String? ?? t['key'] as String,
            about: t['about'] as String? ?? '',
            on: t['on'] as bool? ?? true,
          ),
    ];
  }
}

class EmailPrefsSection extends ConsumerStatefulWidget {
  const EmailPrefsSection({super.key});

  @override
  ConsumerState<EmailPrefsSection> createState() => _EmailPrefsSectionState();
}

class _EmailPrefsSectionState extends ConsumerState<EmailPrefsSection> {
  List<EmailPref>? _prefs;
  String? _busyKey;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final res = await ref.read(apiProvider).dio.get('/me/email-prefs');
      if (mounted) setState(() => _prefs = EmailPref.listFrom(res.data));
    } catch (e) {
      // Leave the section out rather than show a broken one.
      logFailure('profile: load email preferences', e);
      if (mounted) setState(() => _prefs = const []);
    }
  }

  Future<void> _set(String key, bool on) async {
    setState(() => _busyKey = key);
    try {
      final res = await ref.read(apiProvider).dio.put('/me/email-prefs', data: {'key': key, 'on': on});
      if (mounted) setState(() => _prefs = EmailPref.listFrom(res.data));
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
      }
    } finally {
      if (mounted) setState(() => _busyKey = null);
    }
  }

  @override
  Widget build(BuildContext context) {
    final prefs = _prefs;
    if (prefs == null || prefs.isEmpty) return const SizedBox.shrink();
    final text = Theme.of(context).textTheme;
    final rows = <Widget>[];
    for (final p in prefs) {
      if (rows.isNotEmpty) rows.add(const Divider(height: 1));
      rows.add(Padding(
        padding: const EdgeInsets.symmetric(vertical: 10),
        child: Row(
          children: [
            iconTile(p.key == 'marketing' ? Icons.campaign_outlined : Icons.mail_outline),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(p.label, style: text.titleSmall),
                  if (p.about.isNotEmpty)
                    Text(p.about, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                ],
              ),
            ),
            _busyKey == p.key
                ? const SizedBox(width: 24, height: 24, child: CircularProgressIndicator(strokeWidth: 2.5))
                : Switch(
                    value: p.on,
                    activeTrackColor: SpottoColors.accent,
                    onChanged: _busyKey == null ? (v) => _set(p.key, v) : null,
                  ),
          ],
        ),
      ));
    }
    return Padding(
      padding: const EdgeInsets.only(bottom: 22),
      child: sectionCard(context, 'Email', rows),
    );
  }
}
