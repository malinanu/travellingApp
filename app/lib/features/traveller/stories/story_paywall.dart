// A paid guide or story the traveller hasn't unlocked: its free preview
// and an Unlock button. Paying happens on the gateway's hosted page in the
// in-app browser; only the gateway's signed notification to the server
// unlocks the post, so this polls the purchase until it's paid.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/api/api_client.dart';
import '../../../core/theme/palette.dart';
import '../../../core/utils/money.dart';
import '../../../data/models/content.dart';
import '../../../data/repositories/content_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../bookings/booking_payment.dart' show checkoutLauncherProvider, paymentPollIntervalProvider;
import 'story_player.dart';
import 'story_widgets.dart';

/// "LKR 1,500 (~US$5)".
String storyPriceLabel(ContentItem item) {
  final lkr = formatMoney(item.priceMinor, item.currency);
  final usd = item.approxUsdMinor;
  if (usd <= 0) return lkr;
  final whole = (usd / 100).round();
  final usdText = whole < 1 ? (usd / 100).toStringAsFixed(2) : '$whole';
  return '$lkr (~US\$$usdText)';
}

/// A small "LKR 1,500" / "Owned" / "Free" tag for lists.
class StoryPriceTag extends StatelessWidget {
  const StoryPriceTag({super.key, required this.item});
  final ContentItem item;

  @override
  Widget build(BuildContext context) {
    final paidLocked = item.isPaid && !item.owned;
    final label = !item.isPaid ? 'Free' : (item.owned ? 'Owned' : formatMoney(item.priceMinor, item.currency));
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: paidLocked ? SpottoColors.sun.withValues(alpha: 0.18) : SpottoColors.accentTint,
        borderRadius: BorderRadius.circular(999),
      ),
      child: Row(mainAxisSize: MainAxisSize.min, children: [
        if (paidLocked) ...[
          const Icon(Icons.lock_rounded, size: 11, color: SpottoColors.ink),
          const SizedBox(width: 3),
        ],
        Text(
          label,
          style: TextStyle(
            fontSize: 11,
            fontWeight: FontWeight.w800,
            color: paidLocked ? SpottoColors.ink : SpottoColors.accent,
          ),
        ),
      ]),
    );
  }
}

class StoryPaywall extends ConsumerStatefulWidget {
  const StoryPaywall({super.key, required this.item});
  final ContentItem item;

  @override
  ConsumerState<StoryPaywall> createState() => _StoryPaywallState();
}

class _StoryPaywallState extends ConsumerState<StoryPaywall> with WidgetsBindingObserver {
  bool _opening = false;
  String? _purchaseId;
  Timer? _poll;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
  }

  @override
  void dispose() {
    _poll?.cancel();
    WidgetsBinding.instance.removeObserver(this);
    super.dispose();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    // Back from the browser: check straight away rather than on the next tick.
    if (state == AppLifecycleState.resumed && _purchaseId != null) _check();
  }

  Future<void> _unlock() async {
    final messenger = ScaffoldMessenger.maybeOf(context);
    setState(() => _opening = true);
    try {
      final co = await startStoryPurchase(ref.read(apiProvider), widget.item.id);
      final opened = await ref.read(checkoutLauncherProvider)(Uri.parse(co.url));
      if (!opened) throw StateError('not opened');
      if (!mounted) return;
      setState(() => _purchaseId = co.purchaseId);
      _poll?.cancel();
      _poll = Timer.periodic(ref.read(paymentPollIntervalProvider), (_) => _check());
    } catch (e, st) {
      if (e is StateError) {
        debugPrint('stories: payment page did not open (item=${widget.item.id})');
      } else {
        logFailure('stories: start purchase (item=${widget.item.id})', e, stack: st);
      }
      messenger?.showSnackBar(SnackBar(
        content: Text(e is StateError ? "Couldn't open the payment page." : userMessage(e)),
      ));
    } finally {
      if (mounted) setState(() => _opening = false);
    }
  }

  Future<void> _check() async {
    final id = _purchaseId;
    if (id == null) return;
    try {
      final status = await purchaseStatus(ref.read(apiProvider), id);
      if (!mounted) return;
      if (status == 'paid') {
        _poll?.cancel();
        setState(() => _purchaseId = null);
        ref.invalidate(libraryProvider);
        ScaffoldMessenger.maybeOf(context)?.showSnackBar(
          const SnackBar(content: Text('Unlocked. You can find it under My guides in your profile.')),
        );
        ref.invalidate(storyProvider(widget.item.id));
      } else if (status == 'failed') {
        _poll?.cancel();
        setState(() => _purchaseId = null);
        ScaffoldMessenger.maybeOf(context)?.showSnackBar(
          const SnackBar(content: Text("The payment didn't go through, so you weren't charged.")),
        );
      }
    } catch (e) {
      // Offline for a moment: keep polling. Requests are logged by
      // ApiClient; anything else is a bug worth seeing.
      if (Failure.from(e).isBug) logFailure('stories: purchase status check (item=${widget.item.id})', e);
    }
  }

  @override
  Widget build(BuildContext context) {
    final item = widget.item;
    final text = Theme.of(context).textTheme;
    final previewItem = item.previewUrl.isEmpty
        ? null
        : item.withVariant(AudioVariant(
            id: 'preview',
            language: item.language,
            audioUrl: item.previewUrl,
            audioSeconds: item.previewSeconds,
          ));
    final secs = item.previewSeconds;
    final previewLength = secs >= 60 ? '${secs ~/ 60} min' : '$secs s';
    final waiting = _purchaseId != null;
    final isAudio = item.kind == ContentKind.audio;
    return Column(
      key: const Key('story_paywall'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (previewItem != null) ...[
          Text('Free preview · $previewLength',
              style: text.labelMedium?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w700)),
          const SizedBox(height: 8),
          StoryPlayerCard(item: previewItem),
          const SizedBox(height: 14),
        ],
        Container(
          padding: const EdgeInsets.all(16),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(18),
            border: Border.all(color: SpottoColors.line),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Row(children: [
                const Icon(Icons.lock_open_rounded, color: SpottoColors.accent),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    isAudio ? 'Unlock the full audio guide' : 'Unlock the full story',
                    style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800),
                  ),
                ),
              ]),
              const SizedBox(height: 6),
              Text(
                isAudio
                    ? 'Listen to all of it, with every language and chapter. Yours to keep.'
                    : 'Read all of it, any time. Yours to keep.',
                style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft),
              ),
              const SizedBox(height: 12),
              FilledButton(
                key: const Key('story_unlock'),
                style: FilledButton.styleFrom(
                  backgroundColor: SpottoColors.accent,
                  padding: const EdgeInsets.symmetric(vertical: 14),
                  shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
                ),
                onPressed: _opening || waiting ? null : _unlock,
                child: _opening || waiting
                    ? Row(mainAxisAlignment: MainAxisAlignment.center, children: [
                        const SizedBox(
                          width: 16,
                          height: 16,
                          child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                        ),
                        const SizedBox(width: 10),
                        Text(waiting ? 'Waiting for the payment…' : 'Opening…'),
                      ])
                    : Text('Unlock · ${storyPriceLabel(item)}'),
              ),
              if (waiting) TextButton(onPressed: _check, child: const Text('I’ve paid, check again')),
            ],
          ),
        ),
      ],
    );
  }
}

/// One guide or story in search results, My guides and a place's drawer.
class StoryResultRow extends StatelessWidget {
  const StoryResultRow({super.key, required this.item, required this.onTap});
  final ContentItem item;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final meta = storyMetaLine(item);
    return InkWell(
      borderRadius: BorderRadius.circular(14),
      onTap: onTap,
      child: Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          SizedBox(
            width: 72,
            height: 72,
            child: StoryCover(item: item, height: 72, borderRadius: BorderRadius.circular(12)),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(storyKindLine(item),
                  style: text.labelSmall?.copyWith(color: SpottoColors.accent, fontWeight: FontWeight.w700)),
              const SizedBox(height: 2),
              Text(item.title, style: text.titleSmall, maxLines: 2, overflow: TextOverflow.ellipsis),
              const SizedBox(height: 6),
              Row(children: [
                StoryPriceTag(item: item),
                if (meta.isNotEmpty) ...[
                  const SizedBox(width: 8),
                  Flexible(
                    child: Text(meta,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
                  ),
                ],
              ]),
            ]),
          ),
        ]),
      ),
    );
  }
}
