// Sends crashes and uncaught errors to Firebase Crashlytics.
//
// AnalyticsService already catches Flutter and Dart errors; this attaches
// Crashlytics as the place they go, once Firebase is up, and replays any
// caught before that. Off in debug builds, and in any build made with
// --dart-define=CRASH_REPORTING=false.

import 'dart:async';
import 'dart:developer' as developer;

import 'package:firebase_core/firebase_core.dart';
import 'package:firebase_crashlytics/firebase_crashlytics.dart';
import 'package:flutter/foundation.dart';

import '../../firebase_options.dart';
import 'analytics_service.dart';
import 'package:spotto/core/api/api_error.dart';

const bool kCrashReportingFlag = bool.fromEnvironment('CRASH_REPORTING', defaultValue: true);

Future<FirebaseApp>? _firebase;

/// Initialises the default Firebase app once, however many callers ask.
Future<FirebaseApp> ensureFirebase() {
  return _firebase ??= Firebase.apps.isNotEmpty
      ? Future.value(Firebase.app())
      : Firebase.initializeApp(options: DefaultFirebaseOptions.currentPlatform);
}

class CrashReporting {
  CrashReporting._();

  /// Whether this build sends crash reports.
  static bool get enabled => !kDebugMode && kCrashReportingFlag;

  /// Starts Crashlytics. Never throws: crash reporting must not stop the app.
  static Future<void> start() async {
    if (defaultTargetPlatform != TargetPlatform.android && defaultTargetPlatform != TargetPlatform.iOS) return;
    try {
      await ensureFirebase();
      final crashlytics = FirebaseCrashlytics.instance;
      await crashlytics.setCrashlyticsCollectionEnabled(enabled);
      if (!enabled) return;
      AnalyticsService.instance.attachCrashSink((error, stack, {String? context, bool fatal = false}) {
        unawaited(crashlytics.recordError(error, stack, reason: context, fatal: fatal, printDetails: false));
      });
    } catch (e) {
      developer.log('[CrashReporting] Crashlytics unavailable: ${describeError(e)}');
    }
  }
}
