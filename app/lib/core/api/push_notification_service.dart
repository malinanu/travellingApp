// Device push notification service for Spotto.
// Handles FCM device token registration, unregistration on logout, and
// local notification alerts for offer claims, vibe updates, and trip reminders.

import 'dart:async';
import 'dart:developer' as developer;
import 'package:flutter/foundation.dart';
import 'package:firebase_messaging/firebase_messaging.dart';

import '../utils/crash_reporting.dart';
import 'api_client.dart';
import 'package:spotto/core/brand.g.dart';

class PushNotificationService {
  static final PushNotificationService instance = PushNotificationService._();
  PushNotificationService._();

  String? _deviceToken;
  bool _initialized = false;
  StreamSubscription<String>? _tokenRefreshSub;
  static const _stepTimeout = Duration(seconds: 10);

  /// Initializes device push notification hooks.
  ///
  /// Must never throw or block app startup: on iOS builds without the push
  /// entitlement (e.g. an unsigned sideloaded .ipa) no APNs token can be
  /// issued, so these calls can fail or hang. Push is best-effort — the app
  /// works without it — so any failure here is logged and swallowed.
  ///
  /// [onOpen] gets the data of a notification the traveller tapped (also
  /// one that launched the app); [onForeground] gets data arriving while the
  /// app is open, e.g. to refresh what's on screen.
  Future<void> initialize(
    ApiClient api, {
    void Function(Map<String, dynamic> data)? onOpen,
    void Function(Map<String, dynamic> data)? onForeground,
  }) async {
    if (_initialized) return;
    _initialized = true;

    try {
      // Shared with crash reporting, which may have started Firebase first.
      await ensureFirebase();

      final messaging = FirebaseMessaging.instance;
      await messaging.requestPermission().timeout(_stepTimeout);
      // FCM rotates tokens (app restore, data cleared, periodic refresh; on
      // iOS also when the APNs token arrives late). Re-register each new
      // one so pushes keep reaching this phone. Set up before getToken so a
      // token issued after a slow first call is not missed.
      await _tokenRefreshSub?.cancel();
      _tokenRefreshSub = messaging.onTokenRefresh.listen((token) {
        if (token.isEmpty || token == _deviceToken) return;
        _deviceToken = token;
        unawaited(_registerToken(api, token));
      }, onError: (Object e) {
        developer.log('[PushNotifications] Token refresh error: ${describeError(e)}');
      });
      _deviceToken = await messaging.getToken().timeout(_stepTimeout);

      if (_deviceToken != null) {
        await _registerToken(api, _deviceToken!);
      }

      FirebaseMessaging.onMessage.listen((RemoteMessage message) {
        // The title and body can be personal (a support reply), so only the type is logged.
        developer.log('[PushNotifications] received in foreground: type=${message.data['type'] ?? '-'}');
        onForeground?.call(message.data);
      });
      if (onOpen != null) {
        FirebaseMessaging.onMessageOpenedApp.listen((m) => onOpen(m.data));
        final launch = await messaging.getInitialMessage().timeout(_stepTimeout, onTimeout: () => null);
        if (launch != null) onOpen(launch.data);
      }

      if (kDebugMode) {
        developer.log('[PushNotifications] device push token ready (value not logged)');
      }
    } catch (e, st) {
      // Allow a later retry (e.g. after the user grants permission).
      _initialized = false;
      developer.log('[PushNotifications] Push unavailable, continuing without it: ${describeError(e)}',
          stackTrace: st);
    }
  }

  /// Saves this phone's token with the API. Best-effort: a failure is
  /// logged, and the next launch or token refresh registers again.
  Future<void> _registerToken(ApiClient api, String token) async {
    try {
      await api.dio.post('/me/push-token', data: {
        'deviceToken': token,
        'platform': pushPlatformName(defaultTargetPlatform),
      });
    } catch (e) {
      developer.log('[PushNotifications] Failed to register token: ${describeError(e)}');
    }
  }

  /// Active device push token.
  String? get deviceToken => _deviceToken;

  /// Formats push payload for local presentation.
  void handleIncomingPayload(Map<String, dynamic> payload) {
    final title = payload['title'] as String? ?? '$kBrandName Alert';
    final body = payload['body'] as String? ?? '';
    developer.log('[PushNotifications] payload received: title ${title.length} chars, body ${body.length} chars');
  }
}

/// The platform name the API stores with a push token.
String pushPlatformName(TargetPlatform platform) =>
    platform == TargetPlatform.iOS ? 'ios' : 'android';
