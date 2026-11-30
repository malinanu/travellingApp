// Payment Methods Management Screen
// Allows travellers and vendors to manage saved payment cards (Visa, Mastercard, AMEX),
// set default card, and add new payment cards cleanly.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/utils/required_fields.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/spotto_card.dart';
import '../../../data/repositories/repositories.dart';

class PaymentMethodsScreen extends ConsumerWidget {
  const PaymentMethodsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final asyncCards = ref.watch(paymentMethodsProvider);

    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        title: const Text('Payment Methods', style: TextStyle(fontWeight: FontWeight.bold)),
        backgroundColor: Colors.transparent,
        elevation: 0,
      ),
      floatingActionButton: FloatingActionButton.extended(
        backgroundColor: SpottoColors.accent,
        icon: const Icon(Icons.add_card, color: Colors.white),
        label: const Text('Add Card', style: TextStyle(color: Colors.white, fontWeight: FontWeight.bold)),
        onPressed: () => _showAddCardSheet(context, ref),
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
                      Text('No Saved Payment Cards', style: text.titleMedium?.copyWith(fontWeight: FontWeight.bold)),
                      const SizedBox(height: 8),
                      Text('Add a Visa, Mastercard, or AMEX to easily pay for vendor bookings & experiences.',
                          textAlign: TextAlign.center, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                      const SizedBox(height: 24),
                      FilledButton.icon(
                        icon: const Icon(Icons.add_card, size: 18),
                        label: const Text('Add Payment Card'),
                        style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent),
                        onPressed: () => _showAddCardSheet(context, ref),
                      ),
                    ],
                  ),
                ),
              );
            }

            return ListView.separated(
              padding: const EdgeInsets.fromLTRB(16, 16, 16, 80),
              itemCount: cards.length,
              separatorBuilder: (_, _) => const SizedBox(height: 12),
              itemBuilder: (context, i) {
                final card = cards[i];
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
                        Text('${card.brand} •••• ${card.last4}',
                            style: const TextStyle(fontWeight: FontWeight.bold, fontSize: 16)),
                        if (card.isDefault) ...[
                          const SizedBox(width: 8),
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
                            decoration: BoxDecoration(
                              color: SpottoColors.sun.withValues(alpha: 0.2),
                              borderRadius: BorderRadius.circular(8),
                            ),
                            child: const Text('DEFAULT',
                                style: TextStyle(fontSize: 10, fontWeight: FontWeight.bold, color: SpottoColors.ink)),
                          ),
                        ],
                      ],
                    ),
                    subtitle: Padding(
                      padding: const EdgeInsets.only(top: 4),
                      child: Text('Expires ${card.expMonth.toString().padLeft(2, '0')}/${card.expYear} • ${card.holderName}',
                          style: const TextStyle(fontSize: 12, color: SpottoColors.muted)),
                    ),
                    trailing: PopupMenuButton<String>(
                      onSelected: (val) async {
                        if (val == 'default') {
                          await ref.read(apiProvider).dio.post('/me/payment-methods/${card.id}/default');
                          ref.invalidate(paymentMethodsProvider);
                        } else if (val == 'delete') {
                          await ref.read(apiProvider).dio.delete('/me/payment-methods/${card.id}');
                          ref.invalidate(paymentMethodsProvider);
                        }
                      },
                      itemBuilder: (context) => [
                        if (!card.isDefault)
                          const PopupMenuItem(value: 'default', child: Text('Set as Default')),
                        const PopupMenuItem(value: 'delete', child: Text('Remove Card', style: TextStyle(color: Colors.red))),
                      ],
                    ),
                  ),
                );
              },
            );
          },
          loading: () => const Center(child: CircularProgressIndicator(color: SpottoColors.accent)),
          error: (err, _) => Center(child: Text('Error loading payment methods: $err')),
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

  static void _showAddCardSheet(BuildContext context, WidgetRef ref) {
    showModalBottomSheet(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.white,
      shape: const RoundedRectangleBorder(borderRadius: BorderRadius.vertical(top: Radius.circular(20))),
      builder: (context) => _AddCardSheet(ref: ref),
    );
  }
}

class _AddCardSheet extends StatefulWidget {
  const _AddCardSheet({required this.ref});
  final WidgetRef ref;

  @override
  State<_AddCardSheet> createState() => _AddCardSheetState();
}

class _AddCardSheetState extends State<_AddCardSheet> with RequiredFields {
  final _numberCtrl = TextEditingController();
  final _holderCtrl = TextEditingController();
  final _expCtrl = TextEditingController();
  final _cvvCtrl = TextEditingController();
  bool _isDefault = false;
  bool _isSaving = false;

  @override
  void dispose() {
    _numberCtrl.dispose();
    _holderCtrl.dispose();
    _expCtrl.dispose();
    _cvvCtrl.dispose();
    super.dispose();
  }

  String? _rule(String field) {
    switch (field) {
      case 'number':
        final n = _numberCtrl.text.replaceAll(RegExp(r'[\s-]'), '');
        if (n.isEmpty) return 'Enter the card number';
        if (n.length < 13 || n.length > 19 || int.tryParse(n) == null) return 'Check the card number';
        return null;
      case 'expiry':
        final e = _parseExpiry(_expCtrl.text);
        if (_expCtrl.text.trim().isEmpty) return 'Enter the expiry (MM/YY)';
        if (e == null) return 'Use MM/YY';
        final now = DateTime.now();
        if (e.year < now.year || (e.year == now.year && e.month < now.month)) return 'This card has expired';
        return null;
      case 'cvv':
        final c = _cvvCtrl.text.trim();
        if (c.isEmpty) return 'Enter the CVV';
        if (!RegExp(r'^\d{3,4}$').hasMatch(c)) return 'CVV is 3 or 4 digits';
        return null;
    }
    return null;
  }

  static ({int month, int year})? _parseExpiry(String raw) {
    final m = RegExp(r'^\s*(\d{1,2})\s*/\s*(\d{2}|\d{4})\s*$').firstMatch(raw);
    if (m == null) return null;
    final month = int.parse(m.group(1)!);
    var year = int.parse(m.group(2)!);
    if (month < 1 || month > 12) return null;
    if (year < 100) year += 2000;
    return (month: month, year: year);
  }

  Widget _glow(String field, Widget child) => FieldGlow(
        key: fieldKey(field),
        error: hasFieldError(field),
        message: fieldError(field),
        child: child,
      );

  Future<void> _saveCard() async {
    if (_isSaving) return;
    if (!checkRequired({for (final f in ['number', 'expiry', 'cvv']) f: _rule(f)})) return;
    final numStr = _numberCtrl.text.replaceAll(RegExp(r'[\s-]'), '');
    final exp = _parseExpiry(_expCtrl.text)!;
    final m = exp.month;
    final y = exp.year;

    setState(() => _isSaving = true);
    try {
      await widget.ref.read(apiProvider).dio.post('/me/payment-methods', data: {
        'cardNumber': numStr,
        'expMonth': m,
        'expYear': y,
        'holderName': _holderCtrl.text.trim().isEmpty ? 'Card Holder' : _holderCtrl.text.trim(),
        'isDefault': _isDefault,
      });
      widget.ref.invalidate(paymentMethodsProvider);
      if (mounted) Navigator.pop(context);
    } catch (err) {
      if (mounted) {
        setState(() => _isSaving = false);
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('Error saving card: $err')),
        );
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: EdgeInsets.only(
        top: 20,
        left: 20,
        right: 20,
        bottom: MediaQuery.of(context).viewInsets.bottom + 20,
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              const Text('Add Payment Card', style: TextStyle(fontSize: 18, fontWeight: FontWeight.bold)),
              IconButton(onPressed: () => Navigator.pop(context), icon: const Icon(Icons.close)),
            ],
          ),
          const SizedBox(height: 16),
          _glow('number', TextField(
            controller: _numberCtrl,
            keyboardType: TextInputType.number,
            onChanged: (_) => recheckField('number', _rule('number')),
            decoration: InputDecoration(
              labelText: 'Card Number',
              hintText: '4532 •••• •••• 8910',
              prefixIcon: const Icon(Icons.credit_card),
              error: inputError(hasFieldError('number')),
            ),
          )),
          const SizedBox(height: 12),
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: _glow('expiry', TextField(
                  controller: _expCtrl,
                  keyboardType: TextInputType.datetime,
                  onChanged: (_) => recheckField('expiry', _rule('expiry')),
                  decoration: InputDecoration(
                    labelText: 'Expiry',
                    hintText: 'MM/YY',
                    error: inputError(hasFieldError('expiry')),
                  ),
                )),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: _glow('cvv', TextField(
                  controller: _cvvCtrl,
                  keyboardType: TextInputType.number,
                  obscureText: true,
                  onChanged: (_) => recheckField('cvv', _rule('cvv')),
                  decoration: InputDecoration(
                    labelText: 'CVV',
                    hintText: '123',
                    error: inputError(hasFieldError('cvv')),
                  ),
                )),
              ),
            ],
          ),
          const SizedBox(height: 12),
          TextField(
            controller: _holderCtrl,
            decoration: const InputDecoration(
              labelText: 'Cardholder Name',
              hintText: 'e.g. Alex Morgan',
            ),
          ),
          const SizedBox(height: 12),
          SwitchListTile(
            title: const Text('Set as Default Payment Method'),
            value: _isDefault,
            activeThumbColor: SpottoColors.accent,
            onChanged: (v) => setState(() => _isDefault = v),
          ),
          const SizedBox(height: 16),
          SizedBox(
            width: double.infinity,
            height: 48,
            child: FilledButton(
              onPressed: _isSaving ? null : _saveCard,
              style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent),
              child: _isSaving
                  ? const SizedBox(width: 20, height: 20, child: CircularProgressIndicator(color: Colors.white, strokeWidth: 2))
                  : const Text('Save Card', style: TextStyle(fontWeight: FontWeight.bold, fontSize: 16)),
            ),
          ),
        ],
      ),
    );
  }
}
