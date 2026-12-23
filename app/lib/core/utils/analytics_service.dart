// Analytics & Crash Reporting service for Spotto.
// Standardized logger for errors, user flow events, screen views, and diagnostic telemetry.
// Integrates with FlutterError.onError and PlatformDispatcher.instance.onError for
// zero-leak crash capturing across native & Dart runtime.

import 'dart:developer' as developer;
import 'package:flutter/foundation.dart';

enum AnalyticsEvent {
  screenView,
  tripCreated,
  inspirationAdded,
  checkInCompleted,
  offlineTilesDownloaded,
  searchPerformed,
  errorOccurred,
  onboardingStep, // locals onboarding: {step: U0..U8, action: shown/answered/skipped/back}
  // Post-visit "How was …?" card answered (spec event feedback_submitted).
  feedbackSubmitted,
}

/// Where crashes go once a reporter (Crashlytics) is attached.
typedef CrashSink = void Function(Object error, StackTrace? stack, {String? context, bool fatal});

class AnalyticsService {
  static final AnalyticsService instance = AnalyticsService._();
  AnalyticsService._();

  bool _initialized = false;
  final List<Map<String, dynamic>> _bufferedEvents = [];
  CrashSink? _crashSink;
  // Crashes caught before a sink is attached, replayed when it is.
  final List<({Object error, StackTrace? stack, String? context, bool fatal})> _pendingCrashes = [];

  /// Sends crashes to [sink] from now on, starting with any caught earlier.
  void attachCrashSink(CrashSink sink) {
    _crashSink = sink;
    final pending = List.of(_pendingCrashes);
    _pendingCrashes.clear();
    for (final c in pending) {
      sink(c.error, c.stack, context: c.context, fatal: c.fatal);
    }
  }

  /// Initializes global crash reporting hooks for Dart and Flutter errors.
  void initialize() {
    if (_initialized) return;
    _initialized = true;

    // Capture uncaught Flutter framework errors (widget build, layout failures)
    final originalOnError = FlutterError.onError;
    FlutterError.onError = (FlutterErrorDetails details) {
      logCrash(details.exception, details.stack, context: details.context?.toString());
      originalOnError?.call(details);
    };

    // Capture asynchronous uncaught Dart errors outside Flutter's build scope
    PlatformDispatcher.instance.onError = (Object error, StackTrace stack) {
      logCrash(error, stack, context: 'PlatformDispatcher.onError', fatal: true);
      return true;
    };

    developer.log('[AnalyticsService] Crash reporting & telemetry initialized');
  }

  /// Logs a structured analytics event.
  void logEvent(AnalyticsEvent event, {Map<String, dynamic>? properties}) {
    final payload = {
      'event': event.name,
      'timestamp': DateTime.now().toIso8601String(),
      ...?properties,
    };

    _bufferedEvents.add(payload);
    if (_bufferedEvents.length > 100) {
      _bufferedEvents.removeAt(0); // Bounded ring buffer for memory safety
    }

    if (kDebugMode) {
      developer.log('[Analytics] ${event.name}: $properties');
    }
  }

  /// Logs a crash or error with stack trace.
  void logCrash(Object exception, StackTrace? stackTrace, {String? context, bool fatal = false}) {
    final errorRecord = {
      'type': 'crash',
      'context': context ?? 'general',
      'exception': exception.toString(),
      'stack': stackTrace?.toString(),
      'timestamp': DateTime.now().toIso8601String(),
    };

    _bufferedEvents.add(errorRecord);
    if (_bufferedEvents.length > 100) _bufferedEvents.removeAt(0);

    final sink = _crashSink;
    if (sink != null) {
      sink(exception, stackTrace, context: context, fatal: fatal);
    } else if (_pendingCrashes.length < 20) {
      _pendingCrashes.add((error: exception, stack: stackTrace, context: context, fatal: fatal));
    }

    if (kDebugMode) {
      developer.log(
        '[CrashReport] ($context) ${exception.toString()}',
        error: exception,
        stackTrace: stackTrace,
      );
    }
  }

  /// Returns recent in-memory telemetry buffer for diagnostics.
  List<Map<String, dynamic>> getRecentEvents() => List.unmodifiable(_bufferedEvents);
}
