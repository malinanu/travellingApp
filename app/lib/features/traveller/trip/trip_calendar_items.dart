// What the trip calendar shows besides stops: the traveller's reservations
// (from bookingsProvider) placed on the trip days they fall on, and the
// audio guide stories added to a day. Pure helpers + the small widgets the
// month and day views use for them.

import 'package:flutter/material.dart';
import 'package:go_router/go_router.dart';
import 'package:intl/intl.dart';

import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../data/catalog/trip_catalog.dart';
import '../../../data/models/models.dart';
import 'package:spotto/core/widgets/sheet_scaffold.dart';

/// Booking statuses that never show on the calendar: cancelled ones, and
/// holds that lapsed without payment.
const _hiddenBookingStatuses = {'cancelled', 'expired'};

bool bookingShowsOnCalendar(Booking b) =>
    !_hiddenBookingStatuses.contains(b.status) && DateTime.tryParse(b.startAt) != null;

DateTime _dateOnly(DateTime d) => DateTime.utc(d.year, d.month, d.day);

/// The traveller's reservations by 0-based trip day index. A booking lands
/// on the day its start falls on (in the phone's local time); a stay shows
/// on every day from check-in to check-out. Bookings outside the trip's
/// dates, cancelled ones and lapsed holds are left out. Each day's list is
/// sorted by start time.
Map<int, List<Booking>> tripBookingsByDay(Trip trip, List<Booking> bookings) {
  final out = <int, List<Booking>>{};
  if (trip.days.isEmpty) return out;
  final tripStart = DateTime.tryParse(trip.startDate);
  if (tripStart == null) return out;
  final first = _dateOnly(tripStart);

  for (final b in bookings) {
    if (!bookingShowsOnCalendar(b)) continue;
    final start = DateTime.parse(b.startAt).toLocal();
    final end = DateTime.tryParse(b.endAt)?.toLocal();
    final firstIx = _dateOnly(start).difference(first).inDays;
    var lastIx = firstIx;
    if (b.type == 'stay' && end != null && end.isAfter(start)) {
      lastIx = _dateOnly(end).difference(first).inDays;
    }
    for (var i = firstIx; i <= lastIx; i++) {
      if (i < 0 || i >= trip.days.length) continue;
      (out[i] ??= []).add(b);
    }
  }
  for (final list in out.values) {
    list.sort((a, b) => DateTime.parse(a.startAt).compareTo(DateTime.parse(b.startAt)));
  }
  return out;
}

/// Every reservation inside the trip's dates, once each, soonest first.
List<Booking> tripBookings(Trip trip, List<Booking> bookings) {
  final seen = <String>{};
  final out = <Booking>[];
  final byDay = tripBookingsByDay(trip, bookings);
  for (final ix in byDay.keys.toList()..sort()) {
    for (final b in byDay[ix]!) {
      if (seen.add(b.id)) out.add(b);
    }
  }
  return out;
}

int audioGuideCount(TripDay day) => day.stops.where((s) => s.isAudioGuide).length;

String tripBookingTitle(Booking b) =>
    b.serviceName.isNotEmpty ? b.serviceName : (b.vendorName.isNotEmpty ? b.vendorName : 'Reservation');

String tripBookingWhen(Booking b) {
  final start = DateTime.tryParse(b.startAt)?.toLocal();
  if (start == null) return '';
  final end = DateTime.tryParse(b.endAt)?.toLocal();
  if (b.type == 'stay' && end != null) {
    return '${DateFormat('MMM d').format(start)} → ${DateFormat('MMM d').format(end)}';
  }
  return '${DateFormat('EEE, MMM d').format(start)} · ${tripFmtTime(start.hour * 60 + start.minute)}';
}

String tripBookingStatusLabel(String status) => switch (status) {
  'awaiting_payment' => 'Awaiting payment',
  'confirmed' => 'Confirmed',
  'completed' => 'Completed',
  'no_show' => 'No-show',
  _ => status,
};

/// Reservation colour on the calendar — distinct from stops (accent) and
/// unplanned days (orange).
const tripBookingColor = Color(0xFF6D4AFF);
const tripBookingTint = Color(0xFFEEE9FF);

/// One reservation row in the trip calendar / day view. Tapping opens it.
class TripBookingTile extends StatelessWidget {
  final Booking booking;
  final String? placeName;
  final VoidCallback onTap;
  const TripBookingTile({super.key, required this.booking, this.placeName, required this.onTap});

  @override
  Widget build(BuildContext context) {
    final b = booking;
    final sub = [
      if ((placeName ?? '').isNotEmpty) placeName! else if (b.vendorName.isNotEmpty) b.vendorName,
      tripBookingWhen(b),
    ].where((s) => s.isNotEmpty).join(' · ');
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: PressScale(
        scale: 0.98,
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(18),
            border: Border.all(color: tripBookingColor.withValues(alpha: 0.35), width: 1.2),
          ),
          child: Row(
            children: [
              Container(
                width: 40,
                height: 40,
                decoration: BoxDecoration(color: tripBookingTint, borderRadius: BorderRadius.circular(14)),
                child: const Icon(Icons.confirmation_number_outlined, size: 20, color: tripBookingColor),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      tripBookingTitle(b),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                    ),
                    if (sub.isNotEmpty)
                      Text(
                        sub,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w600, color: SpottoColors.muted),
                      ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                decoration: BoxDecoration(color: tripBookingTint, borderRadius: BorderRadius.circular(999)),
                child: Text(
                  tripBookingStatusLabel(b.status),
                  style: const TextStyle(fontSize: 10.5, fontWeight: FontWeight.w800, color: tripBookingColor),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// A reservation's details, opened from the trip calendar, with a way into
/// My Bookings to pay, show the QR or cancel it.
Future<void> showTripBookingSheet(BuildContext context, Booking b, {String? placeName}) {
  return showModalBottomSheet<void>(
    context: context,
    backgroundColor: Colors.transparent,
    builder: (ctx) {
      Widget row(IconData icon, String label) => Padding(
        padding: const EdgeInsets.only(top: 8),
        child: Row(
          children: [
            Icon(icon, size: 16, color: SpottoColors.muted),
            const SizedBox(width: 8),
            Expanded(
              child: Text(label, style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w600)),
            ),
          ],
        ),
      );
      return Container(
        decoration: const BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
        ),
        padding: const EdgeInsets.fromLTRB(20, 10, 20, 28),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const SheetHandle(margin: EdgeInsets.only(bottom: 14)),
            Row(
              children: [
                const Icon(Icons.confirmation_number_outlined, color: tripBookingColor),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    tripBookingTitle(b),
                    style: const TextStyle(fontSize: 17, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                  ),
                ),
              ],
            ),
            if ((placeName ?? '').isNotEmpty || b.vendorName.isNotEmpty)
              row(Icons.place_outlined, (placeName ?? '').isNotEmpty ? placeName! : b.vendorName),
            row(Icons.calendar_today_outlined, tripBookingWhen(b)),
            row(Icons.info_outline, tripBookingStatusLabel(b.status)),
            row(Icons.people_outline, '${b.partySize} ${b.partySize == 1 ? 'person' : 'people'}'),
            if (b.code.isNotEmpty && b.status == 'confirmed') row(Icons.qr_code_2, b.code),
            const SizedBox(height: 16),
            SizedBox(
              width: double.infinity,
              child: FilledButton.icon(
                style: FilledButton.styleFrom(backgroundColor: tripBookingColor),
                onPressed: () {
                  Navigator.of(ctx).pop();
                  context.push('/t/bookings');
                },
                icon: const Icon(Icons.open_in_new_rounded, size: 16),
                label: const Text('Open in My Bookings'),
              ),
            ),
          ],
        ),
      );
    },
  );
}
