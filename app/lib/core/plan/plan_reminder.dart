// The evening nudge for today's plan: if the traveller hasn't said what
// they're up to, one local notification around 4:30 pm asks "Plans
// tonight?". Tapping it opens Discover with the question.
//
// Reminders are one-off notifications for today (when still unanswered and
// before 4:30 pm) and the next two days, re-planned each time the app starts
// or comes back, so a traveller who stops opening the app stops getting
// them after a couple of days.

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:timezone/data/latest.dart' as tzdata;
import 'package:timezone/timezone.dart' as tz;

import '../../core_engine/todays_plan.dart';
import '../../data/repositories/repositories.dart';
import '../l10n/l10n_provider.dart';
import 'package:spotto/core/api/api_error.dart';

const kPlanReminderOffKey = 'spotto_plan_reminder_off';
const kPlanReminderPayload = 'todays_plan';
const _reminderHour = 16, _reminderMinute = 30;
const _baseId = 4630;
const _days = 3;

/// When to remind, in local time: 4:30 pm today unless the plan is already
/// answered (or skipped) or it's past 4:30, then 4:30 pm on the next days.
List<DateTime> planReminderTimes(DateTime now, {required bool answeredToday}) {
  final out = <DateTime>[];
  for (var i = 0; i < _days; i++) {
    final at = DateTime(now.year, now.month, now.day + i, _reminderHour, _reminderMinute);
    if (i == 0 && (answeredToday || !at.isAfter(now))) continue;
    out.add(at);
  }
  return out;
}

const _channel = AndroidNotificationDetails(
  'daily_plan',
  'Daily plan',
  channelDescription: "An evening nudge to say what you're up to, so we can find spots near you.",
  importance: Importance.defaultImportance,
);

bool _tzReady = false;

/// Whether the evening reminder is on (it is unless turned off).
class PlanReminderNotifier extends Notifier<bool> {
  Timer? _debounce;

  @override
  bool build() {
    final on = !ref.read(localStoreProvider).getBool(kPlanReminderOffKey);
    ref.listen(todaysPlanProvider, (_, _) => _schedule());
    final lifecycle = AppLifecycleListener(onResume: () {
      ref.read(todaysPlanProvider.notifier).refreshDay();
      _schedule();
    });
    ref.onDispose(() {
      _debounce?.cancel();
      lifecycle.dispose();
    });
    _schedule();
    return on;
  }

  Future<void> setEnabled(bool on) async {
    state = on;
    await ref.read(localStoreProvider).setBool(kPlanReminderOffKey, !on);
    _schedule();
  }

  void _schedule() {
    _debounce?.cancel();
    _debounce = Timer(const Duration(seconds: 1), () {
      if (ref.mounted) unawaited(sync());
    });
  }

  /// Replaces the scheduled reminders with the ones due now.
  Future<void> sync() async {
    try {
      final plugin = FlutterLocalNotificationsPlugin();
      for (var i = 0; i < _days; i++) {
        await plugin.cancel(id: _baseId + i);
      }
      if (!ref.mounted || !state) return;
      if (!_tzReady) {
        tzdata.initializeTimeZones();
        _tzReady = true;
      }
      final l10n = ref.read(l10nProvider);
      final plan = ref.read(todaysPlanProvider);
      final times = planReminderTimes(ref.read(planClockProvider)(), answeredToday: plan != null);
      for (var i = 0; i < times.length; i++) {
        // The local time converted to an instant; Sri Lanka has no daylight
        // saving, and elsewhere a shift only moves one reminder by an hour.
        await plugin.zonedSchedule(
          id: _baseId + i,
          title: l10n.planReminderTitle,
          body: l10n.planReminderBody,
          scheduledDate: tz.TZDateTime.from(times[i], tz.UTC),
          notificationDetails: const NotificationDetails(android: _channel, iOS: DarwinNotificationDetails()),
          androidScheduleMode: AndroidScheduleMode.inexactAllowWhileIdle,
          payload: jsonEncode({'type': kPlanReminderPayload}),
        );
      }
    } catch (e) {
      // Notifications not set up (tests, or permission refused): no reminder.
      debugPrint('plan reminder: ${describeError(e)}');
    }
  }
}

final planReminderProvider = NotifierProvider<PlanReminderNotifier, bool>(PlanReminderNotifier.new);
