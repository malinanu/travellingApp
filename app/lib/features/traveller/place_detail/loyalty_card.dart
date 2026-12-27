// Deals 8/8: a place's digital loyalty card, under its deal card.
//
// The traveller taps "Show card" to show a personal QR; staff scan it with
// the same Validate screen as coupons and the card gets a stamp. The QR is
// a single-use token that runs out within minutes (the server sets how
// long), so the card fetches a new one before it does and after each scan;
// a screenshot can't be reused. While the QR is up the card checks every
// few seconds, so a stamp shows moments after the scan, then the reward
// once the card is full. Staff scan the same QR again when they give the
// reward.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:qr_flutter/qr_flutter.dart';

import '../../../core/api/api_client.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/theme/palette.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/repositories.dart';

class LoyaltyCardSection extends ConsumerStatefulWidget {
  final String placeId;
  const LoyaltyCardSection({super.key, required this.placeId});

  @override
  ConsumerState<LoyaltyCardSection> createState() => _LoyaltyCardSectionState();
}

class _LoyaltyCardSectionState extends ConsumerState<LoyaltyCardSection> {
  PlaceLoyalty _info = PlaceLoyalty.none;
  String? _token;
  bool _showing = false;
  bool _busy = false;
  Timer? _pollTimer;
  Timer? _refreshTimer;

  @override
  void initState() {
    super.initState();
    _load();
  }

  @override
  void dispose() {
    _stopTimers();
    super.dispose();
  }

  void _stopTimers() {
    _pollTimer?.cancel();
    _refreshTimer?.cancel();
    _pollTimer = null;
    _refreshTimer = null;
  }

  Future<PlaceLoyalty?> _fetch() async {
    try {
      final res = await ref.read(apiProvider).dio.get('/places/${widget.placeId}/loyalty');
      return PlaceLoyalty.fromJson(Map<String, dynamic>.from(res.data as Map));
    } catch (_) {
      return null; // no card shown; a later poll tries again
    }
  }

  Future<void> _load() async {
    final info = await _fetch();
    if (!mounted || info == null) return;
    setState(() => _info = info);
  }

  Future<void> _show() async {
    if (!ref.read(authProvider)) {
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ref.read(l10nProvider).loyaltySignIn)));
      return;
    }
    HapticFeedback.selectionClick();
    setState(() => _showing = true);
    await _newToken();
    _pollTimer = Timer.periodic(const Duration(seconds: 3), (_) => _poll());
  }

  void _hide() {
    _stopTimers();
    setState(() {
      _showing = false;
      _token = null;
    });
  }

  /// A fresh QR, and a timer to fetch the next one before it runs out.
  Future<void> _newToken() async {
    try {
      final res = await ref.read(apiProvider).dio.post('/me/loyalty/${widget.placeId}/qr');
      final data = Map<String, dynamic>.from(res.data as Map);
      if (!mounted || !_showing) return;
      final info = PlaceLoyalty.fromJson(data);
      setState(() {
        _token = data['token'] as String?;
        _info = info;
      });
      _refreshTimer?.cancel();
      final secs = (info.qrSeconds - 15).clamp(15, 900);
      _refreshTimer = Timer(Duration(seconds: secs), _newToken);
    } catch (e) {
      if (!mounted) return;
      _hide();
      ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
    }
  }

  /// Sees a scan: a new stamp, a full card or the reward given.
  Future<void> _poll() async {
    if (_busy || !_showing) return;
    _busy = true;
    try {
      final next = await _fetch();
      if (!mounted || next == null || !_showing) return;
      final before = _info.card;
      final after = next.card;
      final changed = before?.id != after?.id || before?.stamps != after?.stamps || before?.status != after?.status;
      if (!changed) return;
      final l10n = ref.read(l10nProvider);
      String note;
      if (before?.status == 'reward_ready' && after?.id != before?.id) {
        note = '🎉 ${l10n.loyaltyRewardGiven}';
      } else if (after?.status == 'reward_ready') {
        note = '🎉 ${l10n.loyaltyRewardReady(after!.reward)}';
      } else {
        note = l10n.loyaltyStampAdded;
      }
      HapticFeedback.mediumImpact();
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(note), behavior: SnackBarBehavior.floating, duration: const Duration(seconds: 3)),
      );
      setState(() => _info = next);
      if (!next.visible || note.endsWith(l10n.loyaltyRewardGiven)) {
        _hide();
      } else {
        // The scanned QR is used up: show the next one.
        await _newToken();
      }
    } finally {
      _busy = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final info = _info;
    if (!info.visible) return const SizedBox.shrink();
    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    final ready = info.rewardReady;

    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Container(
        key: const Key('loyalty_card'),
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: _showing ? SpottoColors.ink : SpottoColors.accentTint,
          borderRadius: BorderRadius.circular(18),
          border: Border.all(color: _showing ? SpottoColors.ink : SpottoColors.paleTeal, width: 1.5),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                Icon(Icons.loyalty_rounded, size: 20, color: _showing ? SpottoColors.sun : SpottoColors.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Text(
                        '${l10n.loyaltyCardTitle} · ${l10n.loyaltyStamps(info.stamps, info.needed)}',
                        key: const Key('loyalty_card_count'),
                        style: text.titleSmall?.copyWith(
                          color: _showing ? Colors.white : SpottoColors.ink,
                          fontWeight: FontWeight.w800,
                        ),
                      ),
                      const SizedBox(height: 2),
                      Text(
                        ready ? l10n.loyaltyRewardReady(info.rewardText) : l10n.loyaltyReward(info.rewardText),
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: text.bodySmall?.copyWith(
                          color: _showing ? SpottoColors.paleTeal : SpottoColors.inkSoft,
                          fontWeight: ready ? FontWeight.w800 : FontWeight.w500,
                        ),
                      ),
                    ],
                  ),
                ),
                TextButton(
                  key: const Key('loyalty_card_toggle'),
                  onPressed: _showing ? _hide : _show,
                  style: TextButton.styleFrom(visualDensity: VisualDensity.compact),
                  child: Text(
                    _showing ? l10n.hideQrCode : l10n.loyaltyShowCard,
                    style: text.labelMedium?.copyWith(
                      color: _showing ? SpottoColors.paleTeal : SpottoColors.accent,
                      fontWeight: FontWeight.w800,
                    ),
                  ),
                ),
              ],
            ),
            if (info.needed > 0 && info.needed <= 30) ...[
              const SizedBox(height: 10),
              _StampRow(stamps: info.stamps, needed: info.needed, dark: _showing),
            ],
            if (_showing) ...[
              const SizedBox(height: 12),
              Center(
                child: Container(
                  key: const Key('loyalty_card_qr'),
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(color: Colors.white, borderRadius: BorderRadius.circular(12)),
                  child: _token == null
                      ? const SizedBox(
                          width: 150,
                          height: 150,
                          child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
                        )
                      : QrImageView(data: _token!, size: 150, gapless: false),
                ),
              ),
              const SizedBox(height: 10),
              Text(
                ready ? l10n.loyaltyRewardHint : l10n.loyaltyScanHint,
                textAlign: TextAlign.center,
                style: text.bodySmall?.copyWith(color: SpottoColors.sun, fontWeight: FontWeight.w700),
              ),
            ],
          ],
        ),
      ),
    );
  }
}

/// One dot per stamp the card needs, filled for those collected.
class _StampRow extends StatelessWidget {
  final int stamps;
  final int needed;
  final bool dark;
  const _StampRow({required this.stamps, required this.needed, required this.dark});

  @override
  Widget build(BuildContext context) {
    return Wrap(
      spacing: 6,
      runSpacing: 6,
      children: [
        for (var i = 0; i < needed; i++)
          Container(
            width: 22,
            height: 22,
            decoration: BoxDecoration(
              shape: BoxShape.circle,
              color: i < stamps ? SpottoColors.sun : (dark ? Colors.white12 : Colors.white),
              border: Border.all(color: i < stamps ? SpottoColors.sun : SpottoColors.paleTeal, width: 1.5),
            ),
            child: i < stamps ? const Icon(Icons.check_rounded, size: 14, color: SpottoColors.ink) : null,
          ),
      ],
    );
  }
}
