// Routes things that arrive from outside the app: a reel link shared from
// Instagram/TikTok (Share → Spotto, Android), and a tapped push notification.

import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:receive_sharing_intent/receive_sharing_intent.dart';

import '../analytics/place_events.dart';
import '../../app/router.dart';
import '../../data/models/inspiration.dart';
import '../../data/models/models.dart' show Place;
import '../../data/repositories/repositories.dart';
import '../../features/traveller/place_detail/business_drawer.dart';
import '../location/nearby_alerts.dart';
import '../plan/plan_reminder.dart';
import '../../core_engine/post_visit_prompt.dart';
import '../../core_engine/todays_plan.dart';
import 'package:spotto/core/api/api_error.dart';

class IncomingLinks {
  IncomingLinks._();

  /// Starts listening. Call once, after runApp.
  static void start(ProviderContainer container) {
    if (defaultTargetPlatform != TargetPlatform.android && defaultTargetPlatform != TargetPlatform.iOS) return;
    void handle(List<SharedMediaFile> files) {
      final text = files.map((f) => '${f.path} ${f.message ?? ''}').join(' ');
      final link = findSupportedLink(text);
      if (link == null) return;
      // After the first frame, so the router has settled its initial route.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        container.read(routerProvider).push('/t/inspiration?add=${Uri.encodeQueryComponent(link)}');
      });
      ReceiveSharingIntent.instance.reset();
    }

    ReceiveSharingIntent.instance.getInitialMedia().then(handle).catchError((Object e) {
      logFailure('shared link (launch)', e);
    });
    ReceiveSharingIntent.instance.getMediaStream().listen(handle, onError: (Object e) {
      logFailure('shared link', e);
    });
  }

  /// Handles taps on "you're near a saved place" alerts, including one
  /// that launched the app.
  static Future<void> startNearbyAlerts(ProviderContainer container) async {
    try {
      await initNearbyNotifications(onTap: (payload) => _openNearby(container, payload));
      final launch = await nearbyLaunchPayload();
      if (launch != null) _openNearby(container, launch);
    } catch (e) {
      logFailure('nearby alerts setup', e);
    }
  }

  /// Opens the place an alert was about: the Spotto drawer for catalog
  /// places, otherwise the board's Saved tab.
  static void _openNearby(ProviderContainer container, String? payload) {
    final data = payload == null ? null : jsonDecode(payload);
    // The evening "Plans tonight?" reminder: Discover, with the question.
    if (data is Map && data['type'] == kPlanReminderPayload) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        container.read(routerProvider).go('/t');
        container.read(planSheetRequestProvider.notifier).request();
      });
      return;
    }
    // An audio guide the traveller reached: open it.
    final storyId = data is Map ? data['storyId'] as String? : null;
    if (storyId != null && storyId.isNotEmpty) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        container.read(routerProvider).push('/story/${Uri.encodeComponent(storyId)}');
      });
      return;
    }
    final placeId = data is Map ? data['placeId'] as String? : null;
    WidgetsBinding.instance.addPostFrameCallback((_) async {
      if (placeId != null) {
        try {
          final Place place = container.read(placesProvider).where((p) => p.id == placeId).firstOrNull ??
              await container.read(placeDetailsProvider(placeId).future);
          final ctx = rootNavigatorKey.currentContext;
          if (ctx != null && ctx.mounted) {
            await showBusinessDrawer(ctx, place, source: PlaceEventSource.link);
            return;
          }
        } catch (e) {
          debugPrint('nearby alert: open place $placeId failed: ${describeError(e)}');
        }
      }
      container.read(routerProvider).push('/t/inspiration?tab=saved');
    });
  }

  /// Opens the screen a push notification points at.
  static void openNotification(ProviderContainer container, Map<String, dynamic> data) {
    // Admin campaigns (the push composer) carry an in-app screen to open.
    // Go there rather than stacking it, since it is often a tab like /t.
    if (data['type'] == 'campaign') {
      final target = campaignRoute(data);
      if (target == null) return;
      WidgetsBinding.instance.addPostFrameCallback((_) => container.read(routerProvider).go(target));
      return;
    }
    // "How was …?" after a visit: open that visit's card.
    final visit = visitKeyFromPush(data);
    if (visit != null) {
      container.read(postVisitRequestProvider.notifier).request(visit);
      return;
    }
    final route = notificationRoute(data);
    if (route == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) => container.read(routerProvider).push(route));
  }

  /// The screen a non-campaign push opens (pushed on top), or null.
  static String? notificationRoute(Map<String, dynamic> data) => switch (data['type']) {
        'inspiration_ready' when data['linkId'] is String => '/t/inspiration/${data['linkId']}',
        'support_reply' when data['ticketId'] is String && _idPattern.hasMatch(data['ticketId'] as String) =>
          '/t/support/${data['ticketId']}',
        _ => null,
      };

  /// The screen a campaign push opens, or null to just open the app. Only
  /// in-app paths under /t or /v pass; the server checks the same pattern.
  static String? campaignRoute(Map<String, dynamic> data) {
    final route = data['route'];
    if (route is! String || route.length > 200 || !_campaignRoutePattern.hasMatch(route)) return null;
    if (route.contains('..')) return null;
    return route;
  }

  static final _idPattern = RegExp(r'^[A-Za-z0-9_-]{1,64}$');

  static final _campaignRoutePattern = RegExp(r'^/(t|v)(/[A-Za-z0-9_\-./]*)?(\?[A-Za-z0-9_\-=&.%]*)?$');
}
