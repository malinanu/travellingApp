// Thin dio wrapper for the Spotto Go API.
//
// Base URL comes from --dart-define=API_URL, defaulting to the Android
// emulator's host loopback. The JWT is kept in LocalStore's secure storage
// and attached as a Bearer header. Access tokens last an hour: a 401 first
// trades the session's refresh token for a new pair and retries once; only
// when the server rejects the refresh does onUnauthorized fire (wired to
// sign-out in repositories.dart).

import 'package:device_info_plus/device_info_plus.dart';
import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show TargetPlatform, debugPrint, defaultTargetPlatform, kReleaseMode, visibleForTesting;

import '../storage/local_store.dart';
import '../utils/analytics_service.dart';
import 'api_error.dart';
import 'package:spotto/core/brand.g.dart';

export 'api_error.dart' show ApiErrorDetails, ErrorMessages, Failure, FailureKind, describeError, logFailure, userMessage;

const apiBaseUrl = String.fromEnvironment('API_URL', defaultValue: 'https://spottoapi.threelogiq.com');

/// The R2 bucket behind media uploads is private — the server hands back
/// app-relative paths like `/media/raw/<key>?token=...` (see
/// handleMediaRaw/signMediaPath server-side) rather than an absolute R2/CDN
/// URL, so every render site needs to resolve against our own API host
/// before handing the URL to Image.network/VideoPlayerController. Anything
/// already absolute (http/https) passes through unchanged.
String resolveMediaUrl(String url) {
  if (url.startsWith('/')) {
    final base = apiBaseUrl.endsWith('/') ? apiBaseUrl.substring(0, apiBaseUrl.length - 1) : apiBaseUrl;
    return '$base$url';
  }
  return url;
}

// Guards against shipping a release build that still points at the plaintext
// emulator default (or any http:// URL) — the bearer token would go out
// over cleartext. Uses kReleaseMode + a thrown error rather than assert()
// because asserts are stripped from release binaries and wouldn't fire here.
String _validatedBaseUrl() {
  if (kReleaseMode && !apiBaseUrl.startsWith('https://')) {
    throw StateError(
      'Release builds must set --dart-define=API_URL=https://... '
      '(got "$apiBaseUrl") — refusing to send auth tokens over plaintext HTTP.',
    );
  }
  return apiBaseUrl;
}

/// Sent with every request so the server can tell sessions apart (the app's
/// idle limit is longer than the web apps') and label the device for admins.
final Map<String, String> _clientHeaders = {
  'X-Spotto-Client': 'app',
  'X-Spotto-Device': '$kBrandName app (${defaultTargetPlatform.name})',
};

enum _Refresh { refreshed, rejected, failed }

class ApiClient {
  final Dio dio;
  final LocalStore store;
  void Function()? onUnauthorized;

  static Future<void> detectDevice() async {
    try {
      final info = DeviceInfoPlugin();
      String? deviceName;
      if (defaultTargetPlatform == TargetPlatform.android) {
        final a = await info.androidInfo;
        final mfg = a.manufacturer.trim();
        final model = a.model.trim();
        if (model.toLowerCase().startsWith(mfg.toLowerCase())) {
          deviceName = model;
        } else {
          deviceName = '$mfg $model'.trim();
        }
      } else if (defaultTargetPlatform == TargetPlatform.iOS) {
        final i = await info.iosInfo;
        deviceName = i.utsname.machine.trim();
        if (deviceName.isEmpty) deviceName = i.model.trim();
      }
      if (deviceName != null && deviceName.isNotEmpty) {
        _clientHeaders['X-Spotto-Device'] = deviceName;
      }
    } catch (e) {
      // The generic platform label stays in the header; nothing else changes.
      debugPrint('api: device name lookup failed: ${describeError(e)}');
    }
  }

  // No interceptors, so a failing refresh can't trigger another refresh.
  final Dio _refreshDio;
  // Single-flight: several requests hitting 401 together share one refresh.
  Future<_Refresh>? _refreshing;

  /// [adapter] replaces the HTTP transport for both clients (tests only).
  ApiClient(this.store, {@visibleForTesting HttpClientAdapter? adapter})
      : dio = Dio(BaseOptions(
          baseUrl: _validatedBaseUrl(),
          connectTimeout: const Duration(seconds: 5),
          receiveTimeout: const Duration(seconds: 10),
          headers: _clientHeaders,
        )),
        _refreshDio = Dio(BaseOptions(
          baseUrl: _validatedBaseUrl(),
          connectTimeout: const Duration(seconds: 5),
          receiveTimeout: const Duration(seconds: 10),
          headers: _clientHeaders,
        )) {
    if (adapter != null) {
      dio.httpClientAdapter = adapter;
      _refreshDio.httpClientAdapter = adapter;
    }
    dio.interceptors.add(InterceptorsWrapper(
      onRequest: (options, handler) {
        options.headers['X-Spotto-Device'] = _clientHeaders['X-Spotto-Device'];
        final token = store.getToken();
        if (token != null && token.isNotEmpty) {
          options.headers['Authorization'] = 'Bearer $token';
        }
        handler.next(options);
      },
      onError: (e, handler) async {
        final opts = e.requestOptions;
        final retryable =
            e.response?.statusCode == 401 && !opts.path.startsWith('/auth/') && opts.extra['retried'] != true;
        if (retryable) {
          final sent = (opts.headers['Authorization'] as String?)?.replaceFirst('Bearer ', '');
          final result = await _refreshSession(sent);
          if (result == _Refresh.refreshed) {
            opts.extra['retried'] = true;
            try {
              return handler.resolve(await dio.fetch(opts));
            } on DioException catch (retryError) {
              // A second 401 already went through onUnauthorized inside fetch.
              return handler.next(retryError);
            }
          }
          // Couldn't reach the server to refresh: keep the session and let
          // this request fail like any other network error.
          if (result == _Refresh.failed) {
            _logRequestFailure(e);
            return handler.next(e);
          }
        }
        if (e.response?.statusCode == 401) onUnauthorized?.call();
        _logRequestFailure(e);
        handler.next(e);
      },
    ));
  }

  /// One developer line per failed request (method, path without query,
  /// status, server code, request id), and a non-fatal Crashlytics report
  /// when the server itself failed (5xx), so every server error a person
  /// hits can be matched to the server log by its request id. Callers log
  /// what they were doing with [logFailure], which doesn't report 5xx again.
  static void _logRequestFailure(DioException e) {
    final failure = Failure.from(e);
    if (failure.kind == FailureKind.cancelled) return;
    debugPrint('api: request failed: ${failure.describe()}');
    if (failure.kind == FailureKind.server) {
      AnalyticsService.instance.logCrash(failure, e.stackTrace, context: 'api: server error');
    }
  }

  Future<_Refresh> _refreshSession(String? sentToken) {
    // Another request refreshed while this one was in flight.
    final current = store.getToken();
    if (sentToken != null && current != null && current != sentToken) return Future.value(_Refresh.refreshed);
    return _refreshing ??= _refresh().whenComplete(() => _refreshing = null);
  }

  Future<_Refresh> _refresh() async {
    final refresh = store.getRefreshToken();
    if (refresh == null || refresh.isEmpty) return _Refresh.rejected;
    try {
      final res = await _refreshDio.post('/auth/refresh', data: {'refreshToken': refresh});
      final data = res.data as Map;
      await store.setToken(data['token'] as String, refreshToken: data['refreshToken'] as String?);
      return _Refresh.refreshed;
    } on DioException catch (e) {
      final status = e.response?.statusCode;
      // 403: the account was suspended or banned; sign out like a dead token.
      if (status == 401 || status == 400 || status == 403) {
        debugPrint('api: session refresh rejected, signing out: ${describeError(e)}');
        return _Refresh.rejected;
      }
      debugPrint('api: session refresh failed, keeping the session: ${describeError(e)}');
      return _Refresh.failed;
    } catch (e, st) {
      // A 200 without the token fields: a server/app mismatch, not the network.
      logFailure('api: session refresh (unexpected response)', e, stack: st);
      return _Refresh.failed;
    }
  }

  /// Gives a token from before server sessions existed a refresh token, so
  /// updating the app doesn't sign anyone out. No-op once it has one.
  Future<void> upgradeLegacySession() async {
    if (store.getToken() == null || store.getRefreshToken() != null) return;
    try {
      final res = await dio.post('/auth/session/upgrade');
      final data = res.data as Map;
      await store.setToken(data['token'] as String, refreshToken: data['refreshToken'] as String?);
    } catch (e, st) {
      // Harmless: the old token keeps working until it expires.
      logFailure('api: legacy session upgrade', e, stack: st);
    }
  }

  /// Ends this device's server session (best effort: signing out locally
  /// must never wait on, or fail because of, the network).
  void logout() {
    final refresh = store.getRefreshToken();
    if (refresh == null) return;
    _refreshDio.post('/auth/logout', data: {'refreshToken': refresh}).then<void>(
          (_) {},
          onError: (Object e) =>
              debugPrint('api: server sign-out failed (signed out on this device anyway): ${describeError(e)}'),
        );
  }

  /// The sentence to show for a failure: the server's own text for a
  /// 4xx, otherwise a plain message for being offline, a timeout, a server
  /// error and so on. Never Dio text, URLs or exception names. Same as
  /// [userMessage], plus a log line when the failure didn't come from a
  /// request (those are already logged above with their request id), so a
  /// bad cast or parse error behind a screen's message is still traceable.
  static String errorMessage(Object e) {
    if (e is! DioException) logFailure('screen action (not a request)', e, report: false);
    return userMessage(e);
  }
}
