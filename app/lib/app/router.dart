import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../core/l10n/l10n_provider.dart';
import '../core/l10n/language_selection_screen.dart';
import '../core/remote_config/remote_app_config.dart';
import '../core/storage/local_store.dart';
import '../core/widgets/readable_width.dart';
import '../data/repositories/match_profile_repository.dart';
import '../data/repositories/repositories.dart';
import '../features/traveller/auth/auth_screen.dart';
import '../features/traveller/bookings/my_bookings_screen.dart';
import '../features/traveller/experiences/experiences_screen.dart';
import '../features/traveller/guide/guide_screen.dart';
import '../features/traveller/inspiration/inspiration_board_screen.dart';
import '../features/traveller/inspiration/inspiration_link_screen.dart';
import '../features/traveller/profile/support_screen.dart';
import '../features/traveller/onboarding/locals_onboarding_screen.dart';
import '../features/traveller/vibe/finish_vibe.dart';
import '../features/traveller/profile/profile_screen.dart';
import '../features/traveller/shell/traveller_shell.dart';
import '../features/traveller/discover/discover_screen.dart';
import '../features/traveller/spots/spots_screen.dart';
import '../features/traveller/search/library_screen.dart';
import '../features/traveller/search/search_screen.dart';
import '../features/traveller/stories/story_screen.dart';
import '../features/traveller/trip/trip_screen.dart';
import '../features/traveller/weather/weather_screen.dart';

final rootNavigatorKey = GlobalKey<NavigatorState>();

/// Where the app's main screens send someone who isn't ready for them yet, or
/// null to let them in. One order on every platform: the onboarding questions
/// (with the language chip) on first launch, then sign-in, then the app.
/// Someone who has been through onboarding on this device and signed out goes
/// straight to sign-in. [profileReady] is onboardingDoneProvider: the locals
/// onboarding is done, or the account has the older traveller preferences.
String? startRedirect({required bool signedIn, required bool profileReady, required bool onboarded}) {
  if (!signedIn) return (profileReady || onboarded) ? '/t/auth' : '/t/onboarding';
  if (!profileReady) return '/t/onboarding';
  return null;
}

final routerProvider = Provider<GoRouter>((ref) {
  // The app trusts the stored token at launch and never waits on the server
  // to confirm the session (see AuthNotifier.build). The other half of that
  // deal: when a request later comes back 401 and signs the user out, the
  // router has to re-run its redirects right away rather than leaving them
  // on a signed-in screen with a dead token until their next navigation.
  final authChanges = ValueNotifier<bool>(ref.read(authProvider));
  ref.listen(authProvider, (_, signedIn) => authChanges.value = signedIn);
  final prefsChanges = ValueNotifier<bool>(ref.read(onboardingDoneProvider));
  ref.listen(onboardingDoneProvider, (_, done) => prefsChanges.value = done);
  final langChanges = ValueNotifier<bool>(ref.read(hasSelectedLanguageProvider));
  ref.listen(hasSelectedLanguageProvider, (_, selected) => langChanges.value = selected);
  final refreshListenable = Listenable.merge([authChanges, prefsChanges, langChanges]);
  ref.onDispose(() {
    authChanges.dispose();
    prefsChanges.dispose();
    langChanges.dispose();
  });

  return GoRouter(
    navigatorKey: rootNavigatorKey,
    initialLocation: '/t',
    refreshListenable: refreshListenable,
    redirect: (context, state) {
      final profileReady = ref.read(onboardingDoneProvider);
      final loc = state.matchedLocation;
      final isOnboarding = loc == '/t/onboarding';
      final isAuth = loc == '/t/auth';
      final isLang = loc == '/t/language';

      if (!profileReady && !isOnboarding && !isAuth && !isLang) {
        return '/t/onboarding';
      }
      return null;
    },
    routes: [
      GoRoute(
        path: '/t/language',
        builder: (context, state) => const ReadableWidth(child: LanguageSelectionScreen()),
      ),
      GoRoute(
        path: '/t/auth',
        builder: (context, state) => const ReadableWidth(child: AuthScreen()),
      ),
      GoRoute(
        path: '/t/onboarding',
        builder: (context, state) => const ReadableWidth(child: LocalsOnboardingScreen()),
      ),
      // Profile → "Edit your vibe": the same questions, opened with the
      // user's answers.
      GoRoute(
        path: '/t/vibe',
        builder: (context, state) => const ReadableWidth(child: LocalsOnboardingScreen(editing: true)),
      ),
      // Home → "Finish your vibe" (or a skipped question asked later): just
      // the skipped screens, or the ones in ?steps=5,7. ?pick=int_live_music
      // pre-picks U7 chips (ask-again P2).
      GoRoute(
        path: '/t/vibe/finish',
        builder: (context, state) {
          final q = state.uri.queryParameters;
          final asked = [for (final s in (q['steps'] ?? '').split(',')) ?int.tryParse(s.trim())];
          final profile = ref.read(matchProfileProvider);
          final steps = asked.isNotEmpty
              ? asked
              : stepsForSkipped(profile.skippedQuestions, visitor: profile.isVisitor);
          final pick = [
            for (final id in (q['pick'] ?? '').split(','))
              if (id.trim().isNotEmpty) id.trim(),
          ];
          return ReadableWidth(
            child: LocalsOnboardingScreen(
              onlySteps: steps.isEmpty ? null : steps,
              editing: steps.isEmpty,
              pickInterests: pick,
            ),
          );
        },
      ),
      GoRoute(
        path: '/t/guide',
        // Admins can switch the Local Guide off (App config); the API refuses
        // chats too, this just keeps travellers off a screen that can't work.
        redirect: (context, state) => ref.read(remoteAppConfigProvider).flagOn(AppFlags.localGuide) ? null : '/t',
        builder: (context, state) => const ReadableWidth(child: GuideScreen()),
      ),
      GoRoute(
        path: '/t/profile',
        builder: (context, state) => const ReadableWidth(child: ProfileScreen()),
      ),
      GoRoute(
        path: '/t/weather',
        builder: (context, state) => const ReadableWidth(child: WeatherScreen()),
      ),
      GoRoute(
        path: '/t/bookings',
        builder: (context, state) => const ReadableWidth(child: MyBookingsScreen()),
      ),
      GoRoute(
        path: '/t/experiences',
        builder: (context, state) => const ReadableWidth(child: ExperiencesScreen()),
      ),
      // Search is how travellers find places, audio guides and stories
      // (there's no Stories tab). A story opens full screen over the tabs.
      GoRoute(
        path: '/t/search',
        builder: (context, state) =>
            ReadableWidth(child: SearchScreen(initialQuery: state.uri.queryParameters['q'] ?? '')),
      ),
      GoRoute(
        path: '/t/library',
        builder: (context, state) => const ReadableWidth(child: LibraryScreen()),
      ),
      GoRoute(
        path: '/story/:id',
        builder: (context, state) => StoryScreen(
          storyId: state.pathParameters['id']!,
          language: state.uri.queryParameters['lang'],
          depth: state.uri.queryParameters['depth'],
        ),
      ),
      // Old links from before the Stories tab was removed.
      GoRoute(path: '/t/stories', redirect: (context, state) => '/t/search'),
      GoRoute(
        path: '/t/stories/:id',
        redirect: (context, state) => '/story/${Uri.encodeComponent(state.pathParameters['id']!)}',
      ),
      GoRoute(
        path: '/t/inspiration',
        redirect: (context, state) => ref.read(authProvider) ? null : '/t/auth',
        builder: (context, state) => ReadableWidth(
          maxWidth: kWideContentMaxWidth,
          child: InspirationBoardScreen(
            sharedUrl: state.uri.queryParameters['add'],
            savedTab: state.uri.queryParameters['tab'] == 'saved',
          ),
        ),
      ),
      GoRoute(
        path: '/t/support',
        redirect: (context, state) => ref.read(authProvider) ? null : '/t/auth',
        builder: (context, state) => const ReadableWidth(child: SupportScreen()),
      ),
      GoRoute(
        path: '/t/support/:id',
        redirect: (context, state) => ref.read(authProvider) ? null : '/t/auth',
        builder: (context, state) => ReadableWidth(child: SupportThreadScreen(ticketId: state.pathParameters['id']!)),
      ),
      GoRoute(
        path: '/t/inspiration/:id',
        redirect: (context, state) => ref.read(authProvider) ? null : '/t/auth',
        builder: (context, state) => ReadableWidth(child: InspirationLinkScreen(linkId: state.pathParameters['id']!)),
      ),
      StatefulShellRoute.indexedStack(
        builder: (context, state, shell) => TravellerShell(shell: shell, location: state.uri.path),
        redirect: (context, state) => startRedirect(
          signedIn: ref.read(authProvider),
          profileReady: ref.read(onboardingDoneProvider),
          onboarded: ref.read(localStoreProvider).getBool(StoreKeys.onboarded),
        ),
        branches: [
          StatefulShellBranch(
            routes: [GoRoute(path: '/t', builder: (context, state) => const DiscoverScreen())],
          ),
          StatefulShellBranch(
            routes: [GoRoute(path: '/t/spots', builder: (context, state) => const SpotsScreen())],
          ),
          StatefulShellBranch(
            // Trip's calendar and day list read better in a column on tablets.
            routes: [
              GoRoute(
                path: '/t/trip',
                builder: (context, state) => const ReadableWidth(maxWidth: kWideContentMaxWidth, child: TripScreen()),
              ),
            ],
          ),
        ],
      ),
    ],
  );
});
