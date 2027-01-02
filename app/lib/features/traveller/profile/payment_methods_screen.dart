// Saved payment cards, for paying for bookings in the app.
//
// Spotto never sees card numbers. "Add card" asks our API for a PayHere
// preapproval order, then opens PayHere's own card sheet (the
// payhere_mobilesdk_flutter SDK). PayHere tokenises the card and tells our
// server directly (notify callback); the server stores only that token,
// encrypted, plus brand / last 4 / expiry for this list. So after the sheet
// closes we poll the list until the new card shows up.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:payhere_mobilesdk_flutter/payhere_mobilesdk_flutter.dart';

import '../../../core/api/api_error.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/spotto_card.dart';
import '../../../data/repositories/repositories.dart';
import 'package:spotto/core/brand.g.dart';
import 'package:spotto/core/widgets/load_states.dart';

class PaymentMethodsScreen extends ConsumerStatefulWidget {
  const PaymentMethodsScreen({super.key});

  @override
  ConsumerState<PaymentMethodsScreen> createState() => _PaymentMethodsScreenState();
}

class _PaymentMethodsScreenState extends ConsumerState<PaymentMethodsScreen> {
  bool _adding = false;
  bool _waitingForCard = false;

  void _snack(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(message)));
  }

  Future<void> _addCard() async {
    if (_adding) return;
    setState(() => _adding = true);
    final before = (await ref.read(paymentMethodsProvider.future)).length;
    Map<String, dynamic> params;
    try {
      final res = await ref.read(apiProvider).dio.post('/me/payment-methods/preapprove');
      params = (res.data as Map).cast<String, dynamic>();
    } catch (e, st) {
      logFailure('payments: start adding a card', e, stack: st);
      if (mounted) setState(() => _adding = false);
      _snack("Couldn't start adding a card. ${userMessage(e)}");
      return;
    }

    PayHere.startPayment(
      params,
      (_) {
        if (mounted) setState(() => _adding = false);
        _waitForNewCard(before);
      },
      (error) {
        // PayHere's own text is for developers; it never holds card details.
        debugPrint('payments: PayHere add-card failed: $error');
        if (mounted) setState(() => _adding = false);
        _snack("Couldn't save the card. Please try again.");
      },
      () {
        if (mounted) setState(() => _adding = false);
      },
    );
  }

  /// PayHere confirms the card to our server separately from the app, so
  /// check the list for up to ~30 seconds.
  Future<void> _waitForNewCard(int before) async {
    setState(() => _waitingForCard = true);
    for (var i = 0; i < 10 && mounted; i++) {
      await Future<void>.delayed(const Duration(seconds: 3));
      if (!mounted) return;
      ref.invalidate(paymentMethodsProvider);
      final cards = await ref.read(paymentMethodsProvider.future);
      if (cards.length > before) {
        if (mounted) setState(() => _waitingForCard = false);
        _snack('Card saved.');
        return;
      }
    }
    if (mounted) setState(() => _waitingForCard = false);
    _snack('PayHere is still confirming your card. It will appear here shortly.');
  }

  Future<void> _setDefault(String id) async {
    try {
      await ref.read(apiProvider).dio.post('/me/payment-methods/$id/default');
    } catch (e, st) {
      logFailure('payments: set default card (id=$id)', e, stack: st);
      _snack("Couldn't change the default card. ${userMessage(e)}");
    }
    ref.invalidate(paymentMethodsProvider);
  }

  Future<void> _remove(String id, String label) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove $label?'),
        content: const Text("You'll need to add it again to pay with it."),
        actions: [
          TextButton(onPressed: () => Navigator.pop(context, false), child: const Text('Keep card')),
          TextButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove card', style: TextStyle(color: Colors.red)),
          ),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await ref.read(apiProvider).dio.delete('/me/payment-methods/$id');
    } catch (e, st) {
      logFailure('payments: remove card (id=$id)', e, stack: st);
      _snack("Couldn't remove the card. ${userMessage(e)}");
    }
    ref.invalidate(paymentMethodsProvider);
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final asyncCards = ref.watch(paymentMethodsProvider);
    final busy = _adding || _waitingForCard;

    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: const Text('Payment Methods', style: TextStyle(fontWeight: FontWeight.bold)),
        backgroundColor: Colors.transparent,
        elevation: 0,
      ),
      floatingActionButton: FloatingActionButton.extended(
        backgroundColor: SpottoColors.accent,
        icon: busy
            ? const SizedBox(width: 18, height: 18, child: CircularProgressIndicator(color: Colors.white, strokeWidth: 2))
            : const Icon(Icons.add_card, color: Colors.white),
        label: Text(
          _waitingForCard ? 'Confirming…' : 'Add Card',
          style: const TextStyle(color: Colors.white, fontWeight: FontWeight.bold),
        ),
        onPressed: busy ? null : _addCard,
      ),
      body: SafeArea(
        child: asyncCards.when(
          data: (cards) {
            if (cards.isEmpty) {
              return Center(
                child: Padding(
                  padding: const EdgeInsets.all(32),
                  child: Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      const Icon(Icons.credit_card_off_outlined, size: 64, color: SpottoColors.muted),
                      const SizedBox(height: 16),
                      Text('No saved cards', style: text.titleMedium?.copyWith(fontWeight: FontWeight.bold)),
                      const SizedBox(height: 8),
                      Text(
                        'Save a card to pay for bookings and experiences in a tap. '
                        'Your card is entered on PayHere\'s secure screen and never stored by $kBrandName.',
                        textAlign: TextAlign.center,
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                      ),
                      const SizedBox(height: 24),
                      FilledButton.icon(
                        icon: const Icon(Icons.add_card, size: 18),
                        label: const Text('Add a card'),
                        style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent),
                        onPressed: busy ? null : _addCard,
                      ),
                    ],
                  ),
                ),
              );
            }

            return ListView.separated(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 80),
              itemCount: cards.length + 1,
              separatorBuilder: (_, _) => const SizedBox(height: 12),
              itemBuilder: (context, i) {
                if (i == cards.length) {
                  return Row(
                    children: [
                      const Icon(Icons.lock_outline, size: 14, color: SpottoColors.muted),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(
                          'Cards are stored by PayHere. $kBrandName keeps only a payment token.',
                          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                        ),
                      ),
                    ],
                  );
                }
                final card = cards[i];
                final label = '${card.brand} •••• ${card.last4}';
                final expiry = card.expMonth > 0
                    ? 'Expires ${card.expMonth.toString().padLeft(2, '0')}/${card.expYear}'
                    : 'Saved card';
                return SpottoCard(
                  child: ListTile(
                    contentPadding: const EdgeInsets.all(12),
                    leading: Container(
                      padding: const EdgeInsets.all(10),
                      decoration: BoxDecoration(
                        color: SpottoColors.accentTint,
                        borderRadius: BorderRadius.circular(12),
                      ),
                      child: Icon(_cardBrandIcon(card.brand), color: SpottoColors.accent),
                    ),
                    title: Row(
                      children: [
                        Flexible(
                          child: Text(label, style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 16)),
                        ),
                        if (card.isDefault) ...[
                          const SizedBox(width: 8),
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                            decoration: BoxDecoration(
                              color: SpottoColors.sun.withValues(alpha: 0.2),
                              borderRadius: BorderRadius.circular(8),
                            ),
                            child: const Text(
                              'DEFAULT',
                              style: TextStyle(fontSize: 10, fontWeight: FontWeight.bold, color: SpottoColors.ink),
                            ),
                          ),
                        ],
                      ],
                    ),
                    subtitle: Padding(
                      padding: const EdgeInsets.only(top: 4),
                      child: Text(
                        card.holderName.isEmpty ? expiry : '$expiry • ${card.holderName}',
                        style: const TextStyle(fontSize: 12, color: SpottoColors.muted),
                      ),
                    ),
                    trailing: PopupMenuButton<String>(
                      tooltip: 'Card options',
                      onSelected: (val) {
                        if (val == 'default') _setDefault(card.id);
                        if (val == 'delete') _remove(card.id, label);
                      },
                      itemBuilder: (context) => [
                        if (!card.isDefault) const PopupMenuItem(value: 'default', child: Text('Set as default')),
                        const PopupMenuItem(
                          value: 'delete',
                          child: Text('Remove card', style: TextStyle(color: Colors.red)),
                        ),
                      ],
                    ),
                  ),
                );
              },
            );
          },
          loading: () => const Center(child: CircularProgressIndicator(color: SpottoColors.accent)),
          error: (err, _) => LoadErrorView(
            title: "Couldn't load your cards",
            onRetry: () => ref.invalidate(paymentMethodsProvider),
          ),
        ),
      ),
    );
  }

  static IconData _cardBrandIcon(String brand) {
    switch (brand.toLowerCase()) {
      case 'visa':
        return Icons.credit_card;
      case 'mastercard':
        return Icons.payment;
      case 'american express':
        return Icons.credit_score;
      default:
        return Icons.credit_card_outlined;
    }
  }
}
