// Trip → .ics (iCalendar, RFC 5545) so a traveller can put the whole trip in
// their phone's calendar. Pure Dart for the text (testable); the share step
// writes the file and hands it to the system share sheet (Android + iOS).

import 'dart:convert';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:path_provider/path_provider.dart';
import 'package:share_plus/share_plus.dart';
import 'package:spotto/core/brand.g.dart';

import '../../../data/catalog/trip_catalog.dart';
import 'package:spotto/core/api/api_error.dart';

/// Stop times in a trip are Sri Lanka wall-clock times, so the calendar file
/// pins them to Colombo time: the events land at the right hour whatever zone
/// the phone is set to (a tourist's phone is often still on home time).
const tripIcsTimeZone = 'Asia/Colombo';

/// How long a stop lasts in the calendar when nothing follows it that day.
const tripIcsDefaultStopMinutes = 60;

/// The longest a stop runs in the calendar when the next stop is much later.
const tripIcsMaxStopMinutes = 120;

/// True when the trip has anything worth exporting: a stop that isn't
/// skipped (on a day that isn't skipped) or an area segment.
bool tripHasCalendarItems(Trip trip) =>
    trip.segments.isNotEmpty ||
    trip.days.any((d) => !d.skipped && d.stops.any((s) => !s.skipped));

/// The trip as an iCalendar document (CRLF line endings, folded lines).
///
/// - Each area segment ("Days 1-3 Colombo") becomes an all-day event.
/// - Each stop becomes a timed event in Colombo time; it ends at the next
///   stop that day (capped at [tripIcsMaxStopMinutes]) or after
///   [tripIcsDefaultStopMinutes].
/// - Skipped stops and every stop on a skipped day are left out.
/// - UIDs are stable (trip code + stop/segment id), so importing again
///   updates events instead of duplicating them in most calendar apps.
///
/// [placeOf] resolves a stop to its place (defaults to [tripPlace]).
String tripToIcs(
  Trip trip, {
  DateTime? now,
  TripCatalogItem? Function(TripStop stop)? placeOf,
}) {
  final resolve = placeOf ?? tripPlace;
  final stamp = _utcStamp((now ?? DateTime.now()).toUtc());
  final uidBase = _uidPart(trip.code.isNotEmpty ? trip.code : (trip.serverId ?? trip.name));
  final lines = <String>[
    'BEGIN:VCALENDAR',
    'VERSION:2.0',
    'PRODID:-//$kBrandName//Trip planner//EN',
    'CALSCALE:GREGORIAN',
    'METHOD:PUBLISH',
    'X-WR-CALNAME:${_esc(trip.name)}',
    'X-WR-TIMEZONE:$tripIcsTimeZone',
    'BEGIN:VTIMEZONE',
    'TZID:$tripIcsTimeZone',
    'BEGIN:STANDARD',
    'DTSTART:19700101T000000',
    'TZOFFSETFROM:+0530',
    'TZOFFSETTO:+0530',
    'TZNAME:+0530',
    'END:STANDARD',
    'END:VTIMEZONE',
  ];

  final dayCount = trip.days.length;
  for (final seg in trip.segments) {
    final start = seg.startDay.clamp(1, dayCount == 0 ? 1 : dayCount);
    final end = seg.endDay.clamp(start, dayCount == 0 ? start : dayCount);
    final first = _dayDate(trip.startDate, start - 1);
    final afterLast = _dayDate(trip.startDate, end); // DTEND is exclusive
    final daysLabel = start == end ? 'Day $start' : 'Days $start-$end';
    lines.addAll([
      'BEGIN:VEVENT',
      'UID:$uidBase-${_uidPart(seg.id)}@$kBrandDomain',
      'DTSTAMP:$stamp',
      'DTSTART;VALUE=DATE:${_date(first)}',
      'DTEND;VALUE=DATE:${_date(afterLast)}',
      'SUMMARY:${_esc('${seg.location} · ${trip.name}')}',
      'DESCRIPTION:${_esc('$daysLabel of your $kBrandName trip "${trip.name}".')}',
      'LOCATION:${_esc(seg.location)}',
      'TRANSP:TRANSPARENT',
      'END:VEVENT',
    ]);
  }

  for (final (dayIx, day) in trip.days.indexed) {
    if (day.skipped) continue;
    final active = day.stops.where((s) => !s.skipped).toList()
      ..sort((a, b) => a.time.compareTo(b.time));
    final date = _dayDate(trip.startDate, dayIx);
    final area = trip.effectiveLocation(dayIx);
    for (final (i, stop) in active.indexed) {
      final place = resolve(stop);
      final name = place?.name ?? stop.custom?.name ?? (stop.isAudioGuide ? 'Audio guide' : 'Trip stop');
      final next = i + 1 < active.length ? active[i + 1].time : null;
      final mins = next != null && next > stop.time
          ? (next - stop.time).clamp(1, tripIcsMaxStopMinutes)
          : tripIcsDefaultStopMinutes;
      final startAt = date.add(Duration(minutes: stop.time));
      final endAt = startAt.add(Duration(minutes: mins));
      final desc = StringBuffer('Day ${dayIx + 1}${(area ?? '').isNotEmpty ? ' · $area' : ''}');
      if (place != null && place.type.isNotEmpty) desc.write('\n${place.type}');
      if (place != null) {
        desc.write('\nhttps://www.google.com/maps/search/?api=1&query=${place.lat}%2C${place.lng}');
      }
      lines.addAll([
        'BEGIN:VEVENT',
        'UID:$uidBase-${_uidPart(stop.id)}@$kBrandDomain',
        'DTSTAMP:$stamp',
        'DTSTART;TZID=$tripIcsTimeZone:${_local(startAt)}',
        'DTEND;TZID=$tripIcsTimeZone:${_local(endAt)}',
        'SUMMARY:${_esc(name)}',
        'DESCRIPTION:${_esc(desc.toString())}',
        'LOCATION:${_esc(name)}',
        if (place != null) 'GEO:${place.lat.toStringAsFixed(6)};${place.lng.toStringAsFixed(6)}',
        'END:VEVENT',
      ]);
    }
  }

  lines.add('END:VCALENDAR');
  return '${lines.map(_fold).join('\r\n')}\r\n';
}

/// A safe file name for the trip's calendar file, e.g. `Galle_week.ics`.
String tripIcsFileName(Trip trip) {
  final base = trip.name.trim().replaceAll(RegExp(r'[^A-Za-z0-9]+'), '_').replaceAll(RegExp(r'^_+|_+$'), '');
  return '${base.isEmpty ? 'trip' : base}.ics';
}

/// Writes the trip's .ics to the temp folder and opens the share sheet, from
/// which the traveller opens it in their calendar, saves it or sends it.
Future<void> shareTripCalendar(BuildContext context, Trip trip) async {
  final messenger = ScaffoldMessenger.maybeOf(context);
  final box = context.findRenderObject() as RenderBox?;
  final origin = box != null && box.hasSize ? box.localToGlobal(Offset.zero) & box.size : null;
  try {
    final dir = await getTemporaryDirectory();
    final file = File('${dir.path}/${tripIcsFileName(trip)}');
    await file.writeAsString(tripToIcs(trip), encoding: utf8, flush: true);
    await SharePlus.instance.share(ShareParams(
      files: [XFile(file.path, mimeType: 'text/calendar')],
      subject: trip.name,
      sharePositionOrigin: origin,
    ));
  } catch (e, st) {
    logFailure('trip: share calendar file', e, stack: st);
    messenger?.showSnackBar(const SnackBar(content: Text("Couldn't create the calendar file. Try again.")));
  }
}

/// Day [i] of a trip starting [startDate] (yyyy-MM-dd), in UTC so the
/// phone's own daylight-saving changes can't shift the date or hour.
DateTime _dayDate(String startDate, int i) {
  final d = DateTime.parse(startDate);
  return DateTime.utc(d.year, d.month, d.day + i);
}

String _two(int n) => n.toString().padLeft(2, '0');

String _date(DateTime d) => '${d.year.toString().padLeft(4, '0')}${_two(d.month)}${_two(d.day)}';

String _local(DateTime d) => '${_date(d)}T${_two(d.hour)}${_two(d.minute)}00';

String _utcStamp(DateTime d) => '${_date(d)}T${_two(d.hour)}${_two(d.minute)}${_two(d.second)}Z';

String _uidPart(String s) => s.replaceAll(RegExp(r'[^A-Za-z0-9_-]+'), '-');

/// TEXT value escaping (RFC 5545 §3.3.11).
String _esc(String s) => s
    .replaceAll('\\', '\\\\')
    .replaceAll(';', '\\;')
    .replaceAll(',', '\\,')
    .replaceAll('\r\n', '\\n')
    .replaceAll('\n', '\\n')
    .replaceAll('\r', '\\n');

/// Folds a content line to at most 75 octets per physical line (RFC 5545
/// §3.1), never splitting a UTF-8 character.
String _fold(String line) {
  if (utf8.encode(line).length <= 75) return line;
  final out = StringBuffer();
  var count = 0;
  var limit = 75;
  for (final rune in line.runes) {
    final ch = String.fromCharCode(rune);
    final n = utf8.encode(ch).length;
    if (count + n > limit) {
      out.write('\r\n ');
      count = 0;
      limit = 74; // the leading space counts toward the 75
    }
    out.write(ch);
    count += n;
  }
  return out.toString();
}
