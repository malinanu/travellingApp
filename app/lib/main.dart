import 'dart:async';

import 'package:flutter/foundation.dart' show debugPrint, kDebugMode, kReleaseMode;
import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show Clipboard, ClipboardData;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'app/router.dart';
import 'core/api/push_notification_service.dart';
import 'core/audio/story_audio.dart';
import 'core/share/incoming_links.dart';
import 'core/storage/local_store.dart';
import 'core/theme/theme.dart';
import 'core/plan/plan_reminder.dart';
import 'core/remote_config/app_gate.dart';
import 'core/utils/analytics_service.dart';
import 'core/utils/crash_reporting.dart';
import 'data/repositories/core_tag_taxonomy_repository.dart';
import 'data/repositories/destinations_repository.dart';
import 'data/repositories/inspiration_repository.dart';
import 'data/repositories/nearby_alerts_repository.dart';
import 'core/api/api_client.dart';
import 'data/repositories/repositories.dart';
import 'data/repositories/support_repository.dart';
import 'package:spotto/core/brand.g.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  // Developer log lines are for debug and profile builds. In a store build
  // they would only reach the phone's system log, where other apps and
  // anyone with a cable can read them; Crashlytics gets what matters.
  if (kReleaseMode) debugPrint = (String? message, {int? wrapWidth}) {};
  await ApiClient.detectDevice();
  AnalyticsService.instance.initialize();
  ErrorWidget.builder = buildErrorFallback;
  final LocalStore store;
  try {
    store = await LocalStore.init();
  } catch (e, st) {
    // Show the failure instead of leaving a blank launch screen.
    AnalyticsService.instance.logCrash(e, st, context: 'LocalStore.init');
    debugPrint('startup: local storage failed to open: ${describeError(e)}');
    runApp(const _StartupErrorApp());
    return;
  }
  // Stories audio keeps playing in the background, so its service starts
  // with the app (it falls back to in-app playback rather than failing).
  final audio = await initStoryAudio();
  // Built outside the widget tree so push setup below can share the app's
  // ApiClient — the one whose 401 handler signs the user out.
  final container = ProviderContainer(
    // Riverpod 3 auto-retries a failing provider by default. This app
    // already has its own hand-rolled cache/retry patterns (manual
    // Timer + ref.invalidateSelf TTLs on the .family FutureProviders) —
    // stacking Riverpod's own retry on top risks double-retrying and
    // delaying/masking error surfacing that existing UI wasn't designed
    // for. Disabled to keep pre-3.0 behavior: fail once, surface it.
    retry: (retryCount, error) => null,
    overrides: [
      localStoreProvider.overrideWithValue(store),
      audioHandlerProvider.overrideWithValue(audio),
    ],
  );
  countStoryListens(audio, container.read(apiProvider));
  runApp(UncontrolledProviderScope(container: container, child: const SpottoApp()));
  // Trip destinations: cached or bundled now, refreshed from the server.
  container.read(destinationsProvider);
  // Core Engine tags and synonyms: device copy or bundled now, refreshed from the server.
  container.read(coreTagTaxonomyProvider);
  // Crash reporting starts after the first frame too; errors caught before
  // it's up are held and sent once it is.
  unawaited(CrashReporting.start());
  // After the first frame is scheduled, never before: push setup can fail or
  // hang on iOS builds without the push entitlement and must not block the UI.
  unawaited(PushNotificationService.instance.initialize(
    container.read(apiProvider),
    onOpen: (data) => IncomingLinks.openNotification(container, data),
    onForeground: (data) {
      if (data['type'] == 'inspiration_ready') container.read(boardLinksProvider.notifier).refresh();
      if (data['type'] == 'support_reply' && data['ticketId'] is String) {
        container.invalidate(supportThreadProvider(data['ticketId'] as String));
        container.invalidate(supportTicketsProvider);
      }
    },
  ));
  IncomingLinks.start(container);
  // The evening "Plans tonight?" nudge starts once notifications (and their
  // tap handling) are set up, so it never initialises the plugin first.
  unawaited(IncomingLinks.startNearbyAlerts(container).then((_) => container.read(planReminderProvider)));
  container.read(nearbyAlertsProvider); // keeps watched regions in step with saved places
}

class SpottoApp extends ConsumerWidget {
  const SpottoApp({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return MaterialApp.router(
      title: kBrandName,
      debugShowCheckedModeBanner: false,
      theme: spottoTheme(),
      routerConfig: ref.watch(routerProvider),
      // Maintenance and force-update screens sit above every route.
      builder: (context, child) => AppGate(child: child ?? const SizedBox.shrink()),
    );
  }
}

/// Minimal fallback shown when startup fails before the real app can build.
class _StartupErrorApp extends StatelessWidget {
  const _StartupErrorApp();

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      debugShowCheckedModeBanner: false,
      home: Scaffold(
        body: Center(
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Text(
              "$kBrandName couldn't start. Please close the app and open it again.",
              textAlign: TextAlign.center,
            ),
          ),
        ),
      ),
    );
  }
}

/// Replaces Flutter's silent release-mode grey box with a plain card. Debug
/// builds show the error and stack on it; every build can copy them for a
/// support message with Copy details.
Widget buildErrorFallback(FlutterErrorDetails details) => _BuildErrorFallback(details: details);

class _BuildErrorFallback extends StatefulWidget {
  const _BuildErrorFallback({required this.details});
  final FlutterErrorDetails details;

  @override
  State<_BuildErrorFallback> createState() => _BuildErrorFallbackState();
}

class _BuildErrorFallbackState extends State<_BuildErrorFallback> {
  bool _copied = false;

  String get _summary {
    final exc = widget.details.exceptionAsString();
    final stackLines = (widget.details.stack?.toString() ?? '')
        .split('\n')
        .where((l) => l.trim().isNotEmpty)
        .take(8)
        .join('\n');
    return stackLines.isEmpty ? exc : '$exc\n\n$stackLines';
  }

  Future<void> _copy() async {
    await Clipboard.setData(ClipboardData(text: _summary));
    if (mounted) setState(() => _copied = true);
  }

  @override
  Widget build(BuildContext context) {
    return Directionality(
      textDirection: TextDirection.ltr,
      child: Material(
        color: const Color(0xFFFAF8F4),
        child: SafeArea(
          child: Center(
            child: SingleChildScrollView(
              padding: const EdgeInsets.all(20),
              child: Container(
                constraints: const BoxConstraints(maxWidth: 420),
                padding: const EdgeInsets.all(18),
                decoration: BoxDecoration(
                  color: Colors.white,
                  borderRadius: BorderRadius.circular(18),
                  border: Border.all(color: const Color(0xFFE5DED2)),
                ),
                child: Column(
                  mainAxisSize: MainAxisSize.min,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    const Row(
                      children: [
                        Icon(Icons.error_outline_rounded, color: Color(0xFFB45309), size: 22),
                        SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            'Something went wrong',
                            style: TextStyle(fontSize: 16, fontWeight: FontWeight.w700, color: Color(0xFF1F2421)),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 10),
                    // The exception and stack are for developers: shown in
                    // debug builds, and in any build only via Copy details
                    // (for a support message). Crashlytics has them too.
                    if (kDebugMode)
                      SelectableText(
                        _summary,
                        style: const TextStyle(fontSize: 12, height: 1.4, color: Color(0xFF4B5563)),
                      )
                    else
                      const Text(
                        "This part of the screen couldn't be shown. Please go back and try again.",
                        style: TextStyle(fontSize: 13, height: 1.4, color: Color(0xFF4B5563)),
                      ),
                    const SizedBox(height: 14),
                    TextButton.icon(
                      onPressed: _copy,
                      icon: Icon(_copied ? Icons.check_rounded : Icons.copy_rounded, size: 16),
                      label: Text(_copied ? 'Copied' : 'Copy details'),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
