import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'app/router.dart';
import 'core/api/push_notification_service.dart';
import 'core/audio/story_audio.dart';
import 'core/share/incoming_links.dart';
import 'core/storage/local_store.dart';
import 'core/theme/theme.dart';
import 'core/utils/analytics_service.dart';
import 'core/widgets/build_error_fallback.dart';
import 'data/repositories/inspiration_repository.dart';
import 'data/repositories/nearby_alerts_repository.dart';
import 'core/api/api_client.dart';
import 'data/repositories/repositories.dart';
import 'package:spotto/core/brand.g.dart';

Future<void> main() async {
  WidgetsFlutterBinding.ensureInitialized();
  await ApiClient.detectDevice();
  // initialize() also routes FlutterError.onError to logCrash.
  AnalyticsService.instance.initialize();
  // A widget that throws while building shows the error (with a copy
  // button) instead of release mode's blank grey box.
  ErrorWidget.builder = buildErrorFallback;
  final LocalStore store;
  try {
    store = await LocalStore.init();
  } catch (e, st) {
    // Show the failure instead of leaving a blank launch screen.
    AnalyticsService.instance.logCrash(e, st, context: 'LocalStore.init');
    runApp(_StartupErrorApp(error: e));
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
  // After the first frame is scheduled, never before: push setup can fail or
  // hang on iOS builds without the push entitlement and must not block the UI.
  unawaited(PushNotificationService.instance.initialize(
    container.read(apiProvider),
    onOpen: (data) => IncomingLinks.openNotification(container, data),
    onForeground: (data) {
      if (data['type'] == 'inspiration_ready') container.read(boardLinksProvider.notifier).refresh();
    },
  ));
  IncomingLinks.start(container);
  unawaited(IncomingLinks.startNearbyAlerts(container));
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
    );
  }
}

/// Minimal fallback shown when startup fails before the real app can build.
class _StartupErrorApp extends StatelessWidget {
  const _StartupErrorApp({required this.error});
  final Object error;

  @override
  Widget build(BuildContext context) {
    return MaterialApp(
      debugShowCheckedModeBanner: false,
      home: Scaffold(
        body: Center(
          child: Padding(
            padding: const EdgeInsets.all(24),
            child: Text("$kBrandName couldn't start.\n\n$error", textAlign: TextAlign.center),
          ),
        ),
      ),
    );
  }
}
