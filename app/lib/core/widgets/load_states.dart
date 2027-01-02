// Shared loading and error views, so every list waits and fails the same way.
//
// PlaceholderList shows grey rows in the shape of the results while they
// load (no spinner, no animation, so nothing to slow a low-end phone).
// LoadErrorView says plainly that something couldn't load and offers one
// Try again button.

import 'package:flutter/material.dart';

import '../theme/palette.dart';

const _placeholderTone = Color(0xFFE9E3D6);

class PlaceholderList extends StatelessWidget {
  const PlaceholderList({super.key, this.rows = 6, this.padding = const EdgeInsets.symmetric(vertical: 8)});

  final int rows;
  final EdgeInsetsGeometry padding;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      label: 'Loading',
      child: ListView.builder(
        key: const Key('placeholder-list'),
        physics: const NeverScrollableScrollPhysics(),
        padding: padding,
        itemCount: rows,
        itemBuilder: (_, _) => const PlaceholderRow(),
      ),
    );
  }
}

class PlaceholderRow extends StatelessWidget {
  const PlaceholderRow({super.key});

  @override
  Widget build(BuildContext context) {
    Widget bar(double widthFactor, double h) => FractionallySizedBox(
          alignment: Alignment.centerLeft,
          widthFactor: widthFactor,
          child: Container(
            height: h,
            decoration: BoxDecoration(color: _placeholderTone, borderRadius: BorderRadius.circular(h / 2)),
          ),
        );
    return ExcludeSemantics(
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 9),
        child: Row(children: [
          Container(
            width: 58,
            height: 58,
            decoration: BoxDecoration(color: _placeholderTone, borderRadius: BorderRadius.circular(14)),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              bar(0.8, 12),
              const SizedBox(height: 8),
              bar(0.5, 10),
              const SizedBox(height: 8),
              bar(0.3, 10),
            ]),
          ),
        ]),
      ),
    );
  }
}

class LoadErrorView extends StatelessWidget {
  const LoadErrorView({
    super.key,
    required this.title,
    this.message = 'Check your connection and try again.',
    required this.onRetry,
  });

  final String title;
  final String message;
  final VoidCallback onRetry;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Center(
      child: SingleChildScrollView(
        padding: const EdgeInsets.all(24),
        child: Column(mainAxisSize: MainAxisSize.min, children: [
          const Icon(Icons.cloud_off_rounded, size: 40, color: SpottoColors.muted),
          const SizedBox(height: 12),
          Text(title, style: text.titleMedium, textAlign: TextAlign.center),
          const SizedBox(height: 4),
          Text(message, style: text.bodyMedium?.copyWith(color: SpottoColors.muted), textAlign: TextAlign.center),
          const SizedBox(height: 14),
          FilledButton(key: const Key('load-error-retry'), onPressed: onRetry, child: const Text('Try again')),
        ]),
      ),
    );
  }
}
