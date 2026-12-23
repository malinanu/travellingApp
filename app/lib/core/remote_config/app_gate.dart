// Sits above the router (MaterialApp.router's builder) and decides whether
// the traveller sees the app, a maintenance screen, or an update screen.
// A newer optional version shows a small card the traveller can dismiss;
// it comes back only when an even newer version is published.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../data/repositories/repositories.dart';
import '../brand.g.dart';
import '../theme/palette.dart';
import 'remote_app_config.dart';

const _dismissedUpdateKey = 'spotto_update_dismissed'; // latestVersion the traveller said "Later" to

class AppGate extends ConsumerStatefulWidget {
  const AppGate({super.key, required this.child});
  final Widget child;

  @override
  ConsumerState<AppGate> createState() => _AppGateState();
}

class _AppGateState extends ConsumerState<AppGate> {
  String? _dismissed;

  @override
  void initState() {
    super.initState();
    _dismissed = ref.read(localStoreProvider).getString(_dismissedUpdateKey);
  }

  @override
  Widget build(BuildContext context) {
    final cfg = ref.watch(remoteAppConfigProvider);
    final version = ref.watch(appVersionProvider).value;

    if (cfg.maintenance) {
      return _GateScreen(
        icon: Icons.construction_rounded,
        title: "We'll be right back",
        message: cfg.maintenanceMessage.isNotEmpty
            ? cfg.maintenanceMessage
            : '$kBrandName is having some upkeep. Please check back soon.',
        detail: cfg.maintenanceEndsAt == null ? null : 'Expected back ${_when(context, cfg.maintenanceEndsAt!)}',
        actionLabel: 'Try again',
        onAction: () => ref.read(remoteAppConfigProvider.notifier).refresh(),
      );
    }

    final store = cfg.forThisPlatform;
    if (store != null && version != null) {
      if (store.minVersion.isNotEmpty && compareAppVersions(version, store.minVersion) < 0) {
        return _GateScreen(
          icon: Icons.system_update_rounded,
          title: 'Update $kBrandName to continue',
          message: cfg.updateMessage.isNotEmpty
              ? cfg.updateMessage
              : 'This version of $kBrandName is no longer supported. The update takes a minute and keeps your saved spots and plans.',
          detail: 'You have version $version.',
          actionLabel: 'Update now',
          onAction: store.storeUrl.isEmpty ? null : () => _openStore(store.storeUrl),
        );
      }
      final optional = store.latestVersion.isNotEmpty &&
          compareAppVersions(version, store.latestVersion) < 0 &&
          _dismissed != store.latestVersion &&
          store.storeUrl.isNotEmpty;
      if (optional) {
        return Stack(children: [
          widget.child,
          Positioned(
            left: 12,
            right: 12,
            bottom: MediaQuery.paddingOf(context).bottom + 84,
            child: _UpdateCard(
              message: cfg.updateMessage.isNotEmpty ? cfg.updateMessage : 'A new version of $kBrandName is ready.',
              onUpdate: () => _openStore(store.storeUrl),
              onLater: () {
                ref.read(localStoreProvider).setString(_dismissedUpdateKey, store.latestVersion);
                setState(() => _dismissed = store.latestVersion);
              },
            ),
          ),
        ]);
      }
    }
    return widget.child;
  }

  static String _when(BuildContext context, DateTime t) {
    final now = DateTime.now();
    final time = TimeOfDay.fromDateTime(t).format(context);
    final sameDay = t.year == now.year && t.month == now.month && t.day == now.day;
    return sameDay ? 'at $time' : 'on ${t.day}/${t.month} at $time';
  }

  static Future<void> _openStore(String url) async {
    final uri = Uri.tryParse(url);
    if (uri == null) return;
    await launchUrl(uri, mode: LaunchMode.externalApplication);
  }
}

class _GateScreen extends StatelessWidget {
  const _GateScreen({
    required this.icon,
    required this.title,
    required this.message,
    required this.actionLabel,
    required this.onAction,
    this.detail,
  });

  final IconData icon;
  final String title;
  final String message;
  final String? detail;
  final String actionLabel;
  final VoidCallback? onAction;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Material(
      color: SpottoColors.sand,
      child: SafeArea(
        child: Center(
          child: SingleChildScrollView(
            padding: const EdgeInsets.all(28),
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 420),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    width: 72,
                    height: 72,
                    decoration: const BoxDecoration(color: SpottoColors.accentTint, shape: BoxShape.circle),
                    child: Icon(icon, size: 36, color: SpottoColors.accent),
                  ),
                  const SizedBox(height: 20),
                  Text(title, textAlign: TextAlign.center, style: text.headlineSmall?.copyWith(color: SpottoColors.ink)),
                  const SizedBox(height: 10),
                  Text(message, textAlign: TextAlign.center, style: text.bodyLarge?.copyWith(color: SpottoColors.inkSoft)),
                  if (detail != null) ...[
                    const SizedBox(height: 8),
                    Text(detail!, textAlign: TextAlign.center, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                  ],
                  if (onAction != null) ...[
                    const SizedBox(height: 24),
                    SizedBox(
                      width: double.infinity,
                      child: FilledButton(onPressed: onAction, child: Text(actionLabel)),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}

class _UpdateCard extends StatelessWidget {
  const _UpdateCard({required this.message, required this.onUpdate, required this.onLater});
  final String message;
  final VoidCallback onUpdate;
  final VoidCallback onLater;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Material(
      elevation: 6,
      shadowColor: SpottoColors.inkShadow,
      borderRadius: BorderRadius.circular(16),
      color: Colors.white,
      child: Padding(
        padding: const EdgeInsets.fromLTRB(14, 10, 8, 10),
        child: Row(
          children: [
            const Icon(Icons.system_update_rounded, color: SpottoColors.accent),
            const SizedBox(width: 10),
            Expanded(child: Text(message, style: text.bodyMedium?.copyWith(color: SpottoColors.ink))),
            TextButton(onPressed: onLater, child: const Text('Later')),
            FilledButton(onPressed: onUpdate, child: const Text('Update')),
          ],
        ),
      ),
    );
  }
}
