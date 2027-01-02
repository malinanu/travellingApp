// Trip tab — port of TripPlanner.jsx: month calendar → single-day timeline
// with times, budgets, walk/tuk-tuk legs and Google Maps deep-links.

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:intl/intl.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../data/catalog/travellers.dart' as data;
import '../../../data/catalog/trip_catalog.dart';
import '../../../data/repositories/inspiration_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/models/trip_plan_models.dart';
import '../../../data/repositories/trip_planner_repository.dart';
import '../../../data/repositories/trips_sync.dart' show isoDate;
import '../place_detail/business_drawer.dart';
import 'trip_calendar_items.dart';
import 'trip_ics.dart';
import 'widgets/add_stop_sheet.dart';
import 'widgets/calendar_month.dart';
import 'widgets/confirm_delete_dialog.dart';
import '../../../core/api/api_client.dart';
import '../../../core/widgets/progressive_image.dart';
import '../../../data/models/models.dart';
import 'widgets/location_picker_sheet.dart';
import 'widgets/my_trips_sheet.dart';
import 'widgets/stop_card.dart';
import 'widgets/stop_drag.dart';
import 'widgets/trip_common.dart';
import 'widgets/trip_map_view.dart';
import 'widgets/trip_share_sheet.dart';
import 'package:spotto/core/widgets/sheet_scaffold.dart';

class TripScreen extends ConsumerStatefulWidget {
  const TripScreen({super.key});

  @override
  ConsumerState<TripScreen> createState() => _TripScreenState();
}

class _TripScreenState extends ConsumerState<TripScreen> {
  int _dayIx = 0;
  bool _dayView = false;
  bool _mapView = false;
  late DateTime _calMonth;

  /// Which pick each day-plan slot shows ('date|slot' -> index), after Swap.
  final Map<String, int> _slotPick = {};

  /// Day-plan picks swiped away ('date|slot|placeId').
  final Set<String> _dismissedPicks = {};

  /// The last day plan shown, kept on screen while the next one loads.
  DayPlanResult? _lastPlan;
  String? _lastPlanKey;

  @override
  void initState() {
    super.initState();
    final start = DateTime.parse(ref.read(tripProvider).startDate);
    _calMonth = DateTime(start.year, start.month, 1);
    final focus = ref.read(tripFocusDayProvider);
    if (focus != null) {
      _dayIx = focus;
      _dayView = true;
      Future.microtask(() => ref.read(tripFocusDayProvider.notifier).clear());
    }
  }

  void _goDay(int dir) {
    final days = ref.read(tripProvider).days.length;
    setState(() => _dayIx = (_dayIx + dir).clamp(0, days - 1));
  }



  Future<void> _removeStop(TripStop stop, String name) async {
    final ok = await showConfirmDeleteDialog(context, name, tripWho(stop.by));
    if (ok) ref.read(tripProvider.notifier).removeStop(_dayIx, stop.id);
  }

  /// A stop dragged onto the previous/next-day arrow. Still on its own day:
  /// it moves to the end of the day that arrow leads to, the same as "Move
  /// to day". Carried to another day (holding it over an arrow turns the
  /// page): it lands at the end of the day shown.
  void _dropStopOnArrow(String stopId, int dir) {
    final target = _arrowDropDay(stopId, dir);
    if (target != null) _dropStopOnDay(stopId, target);
  }

  /// The day a stop dropped on the [dir] arrow goes to, or null for none.
  int? _arrowDropDay(String stopId, int dir) {
    final trip = ref.read(tripProvider);
    final at = tripStopLocation(trip, stopId);
    if (at == null) return null;
    final target = at.day == _dayIx ? _dayIx + dir : _dayIx;
    return target < 0 || target >= trip.days.length || target == at.day ? null : target;
  }

  /// Moves a dragged stop to the end of [targetDay].
  void _dropStopOnDay(String stopId, int targetDay) {
    final trip = ref.read(tripProvider);
    final at = tripStopLocation(trip, stopId);
    if (at == null || targetDay < 0 || targetDay >= trip.days.length || targetDay == at.day) return;
    ref.read(tripProvider.notifier).moveStopBetweenDays(at.day, at.index, targetDay, trip.days[targetDay].stops.length);
    ScaffoldMessenger.maybeOf(context)
      ?..hideCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text('Moved to Day ${targetDay + 1}')));
  }

  /// A dragged stop dropped on the stop at [index] of the day shown: it
  /// takes that place, from this day or from another one.
  void _dropStopAt(String stopId, int index) {
    final at = tripStopLocation(ref.read(tripProvider), stopId);
    if (at == null) return;
    final notifier = ref.read(tripProvider.notifier);
    if (at.day == _dayIx) {
      notifier.reorderStop(_dayIx, at.index, index);
    } else {
      notifier.moveStopBetweenDays(at.day, at.index, _dayIx, index);
    }
  }

  /// A dragged stop dropped on "Add a stop": the end of the day shown.
  void _dropStopAtEnd(String stopId) {
    final trip = ref.read(tripProvider);
    final at = tripStopLocation(trip, stopId);
    if (at == null) return;
    if (at.day == _dayIx) {
      ref.read(tripProvider.notifier).reorderStop(_dayIx, at.index, trip.days[_dayIx].stops.length - 1);
    } else {
      _dropStopOnDay(stopId, _dayIx);
    }
  }

  Future<void> _removeDay(int dayIx) async {
    final trip = ref.read(tripProvider);
    if (trip.days.length <= 1) return;
    final n = trip.days[dayIx].stops.length;
    if (n > 0) {
      final ok = await showDialog<bool>(
        context: context,
        builder: (ctx) => AlertDialog(
          title: Text('Remove Day ${dayIx + 1}?'),
          content: Text(n == 1
              ? 'Its stop is removed too. The days after it move up one.'
              : 'Its $n stops are removed too. The days after it move up one.'),
          actions: [
            TextButton(onPressed: () => Navigator.pop(ctx, false), child: const Text('Cancel')),
            TextButton(
              key: const ValueKey('trip-remove-day-confirm'),
              onPressed: () => Navigator.pop(ctx, true),
              child: const Text('Remove', style: TextStyle(color: SpottoColors.coral)),
            ),
          ],
        ),
      );
      if (ok != true || !mounted) return;
    }
    ref.read(tripProvider.notifier).removeDay(dayIx);
    final days = ref.read(tripProvider).days.length;
    setState(() => _dayIx = _dayIx.clamp(0, days - 1));
  }

  void _showMoveToDaySheet(int stopIx) {
    final trip = ref.read(tripProvider);
    showModalBottomSheet(
      context: context,
      backgroundColor: Colors.transparent,
      builder: (_) => Container(
        decoration: const BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
        ),
        padding: const EdgeInsets.fromLTRB(20, 10, 20, 32),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const SheetHandle(margin: EdgeInsets.only(bottom: 14)),
            const Text('Move to day',
                style: TextStyle(fontSize: 16, fontWeight: FontWeight.w800, color: SpottoColors.ink)),
            const SizedBox(height: 8),
            for (int d = 0; d < trip.days.length; d++)
              if (d != _dayIx)
                PressScale(
                  scale: 0.98,
                  onTap: () {
                    Navigator.pop(context);
                    ref.read(tripProvider.notifier).moveStopBetweenDays(
                        _dayIx, stopIx, d, trip.days[d].stops.length);
                  },
                  child: Padding(
                    padding: const EdgeInsets.symmetric(vertical: 12),
                    child: Row(
                      children: [
                        const Icon(Icons.calendar_today_rounded, size: 16, color: SpottoColors.accent),
                        const SizedBox(width: 10),
                        Text('Day ${d + 1} — ${DateFormat('MMM d').format(tripDayDate(trip.startDate, d))}',
                            style: const TextStyle(fontSize: 14.5, fontWeight: FontWeight.w700)),
                      ],
                    ),
                  ),
                ),
          ],
        ),
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final trip = ref.watch(tripProvider);
    if (_dayIx >= trip.days.length) _dayIx = 0;
    final stops = trip.days[_dayIx].stops;

    // Opened from "Added to Day 2 · Open": show that day.
    ref.listen<int?>(tripFocusDayProvider, (_, day) {
      if (day == null) return;
      setState(() {
        _dayIx = day.clamp(0, ref.read(tripProvider).days.length - 1);
        _dayView = true;
      });
      Future.microtask(() => ref.read(tripFocusDayProvider.notifier).clear());
    });

    ref.listen<Trip>(tripProvider, (prev, next) {
      if (prev?.startDate != next.startDate || prev?.code != next.code) {
        try {
          final start = DateTime.parse(next.startDate);
          setState(() {
            _dayIx = 0;
            _dayView = false;
            _calMonth = DateTime(start.year, start.month, 1);
          });
        } catch (_) {}
      }
    });

    return PopScope(
      canPop: !_dayView,
      onPopInvokedWithResult: (didPop, result) {
        if (didPop) return;
        if (_dayView) {
          setState(() => _dayView = false);
        }
      },
      child: SafeArea(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(20, 12, 20, 0),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  // On a small phone the four buttons leave the trip's name
                  // no room, so they go on a line of their own under it.
                  LayoutBuilder(builder: (context, box) {
                    final title = Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text('TRIP PLANNER',
                            style: text.labelSmall?.copyWith(color: SpottoColors.accent, letterSpacing: 1)),
                        Text(trip.name,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: text.headlineSmall?.copyWith(fontSize: 21)),
                      ],
                    );
                    final actions = [
                      _myTripsButton(ref),
                      const SizedBox(width: 8),
                      _mapToggleButton(),
                      const SizedBox(width: 8),
                      _inspirationButton(trip),
                      const SizedBox(width: 8),
                      _collabButton(trip),
                    ];
                    if (box.maxWidth < 420) {
                      return Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          title,
                          const SizedBox(height: 8),
                          SingleChildScrollView(scrollDirection: Axis.horizontal, child: Row(children: actions)),
                        ],
                      );
                    }
                    return Row(children: [Expanded(child: title), ...actions]);
                  }),
                  if (_dayView && !_mapView) ...[
                    _daySubHeader(text, trip),
                    _dayLocationChip(text, trip, trip.days[_dayIx]),
                  ],
                ],
              ),
            ),
            Expanded(
              child: _mapView
                  ? TripMapView(trip: trip, initialDayIndex: _dayView ? _dayIx : null)
                  : (_dayView
                      ? _dayBody(trip, stops, trip.days[_dayIx])
                      : _calendarBody(trip)),
            ),
            if (_dayView && !_mapView && stops.isNotEmpty) _daySummary(text, stops),
          ],
        ),
      ),
    );
  }

  Widget _myTripsButton(WidgetRef ref) {
    final allTrips = ref.watch(savedTripsProvider);
    return PressScale(
      scale: 0.95,
      onTap: () => showMyTripsSheet(
        context,
        ref,
        onTripOpened: () => setState(() {
          _dayIx = 0;
          _dayView = true;
        }),
      ),
      child: Container(
        height: 40,
        padding: const EdgeInsets.symmetric(horizontal: 10),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(16),
          boxShadow: const [
            BoxShadow(color: Color(0x1A103D3A), blurRadius: 10, offset: Offset(0, 2))
          ],
        ),
        child: Row(
          children: [
            const Icon(Icons.flight_takeoff_rounded, size: 16, color: SpottoColors.accent),
            const SizedBox(width: 6),
            Text(
              'My Trips (${allTrips.length})',
              style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: SpottoColors.ink),
            ),
          ],
        ),
      ),
    );
  }

  Widget _inspirationButton(Trip trip) {
    final count = ref.watch(boardLinksProvider).length;
    return PressScale(
      scale: 0.92,
      onTap: () => context.push('/t/inspiration'),
      child: Stack(
        clipBehavior: Clip.none,
        children: [
          Container(
            width: 40,
            height: 40,
            decoration: BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.circular(16),
              boxShadow: const [
                BoxShadow(color: Color(0x1A103D3A), blurRadius: 10, offset: Offset(0, 2))
              ],
            ),
            child: const Icon(Icons.bookmark_add_rounded, size: 18, color: SpottoColors.accent),
          ),
          if (count > 0)
            Positioned(
              right: -3,
              top: -3,
              child: Container(
                width: 17,
                height: 17,
                decoration: const BoxDecoration(
                  color: SpottoColors.accent,
                  shape: BoxShape.circle,
                ),
                child: Center(
                  child: Text(
                    count > 9 ? '9+' : '$count',
                    style: const TextStyle(
                        fontSize: 9, color: Colors.white, fontWeight: FontWeight.w900),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _collabButton(Trip trip) {
    final members = [data.me, ...trip.collaborators.map(tripWho).nonNulls].take(3).toList();
    return PressScale(
      scale: 0.95,
      onTap: () => showTripShareSheet(context),
      child: Container(
        height: 40,
        padding: const EdgeInsets.fromLTRB(6, 0, 10, 0),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(16),
          boxShadow: const [
            BoxShadow(color: Color(0x1A103D3A), blurRadius: 10, offset: Offset(0, 2))
          ],
        ),
        child: Row(
          children: [
            SizedBox(
              width: 24.0 + (members.length - 1) * 16.0,
              height: 24,
              child: Stack(
                children: [
                  for (final (i, m) in members.indexed)
                    Positioned(
                      left: i * 16.0,
                      child: AvatarBubble(
                          initial: m.initial, color: Color(m.color), size: 24, borderWidth: 2),
                    ),
                ],
              ),
            ),
            const SizedBox(width: 6),
            const Icon(Icons.person_add_outlined, size: 15, color: SpottoColors.accent),
          ],
        ),
      ),
    );
  }



  Widget _daySubHeader(TextTheme text, Trip trip) {
    final dt = tripDayDate(trip.startDate, _dayIx);
    Widget nav(IconData icon, bool disabled, VoidCallback onTap) => PressScale(
          scale: 0.9,
          onTap: disabled ? null : onTap,
          child: Container(
            width: 36,
            height: 36,
            decoration: BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.circular(12),
              boxShadow: const [
                BoxShadow(color: Color(0x1A103D3A), blurRadius: 8, offset: Offset(0, 2))
              ],
            ),
            child: Icon(icon,
                size: 18,
                color: disabled ? SpottoColors.ink.withValues(alpha: 0.25) : SpottoColors.ink),
          ),
        );

    final day = trip.days[_dayIx];
    return Padding(
      padding: const EdgeInsets.only(top: 12),
      child: Row(
        children: [
          nav(Icons.chevron_left, false, () => setState(() => _dayView = false)),
          const SizedBox(width: 10),
          Expanded(
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.baseline,
              textBaseline: TextBaseline.alphabetic,
              children: [
                Flexible(
                  child: Text(DateFormat('EEEE, MMM d').format(dt),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: text.titleMedium?.copyWith(
                        fontSize: 16,
                        color: day.skipped ? SpottoColors.muted : null,
                        decoration: day.skipped ? TextDecoration.lineThrough : null,
                      )),
                ),
                const SizedBox(width: 8),
                Text(day.skipped ? 'Day ${_dayIx + 1} · Skipped' : 'Day ${_dayIx + 1}',
                    style: text.labelMedium?.copyWith(
                      color: day.skipped ? SpottoColors.muted : SpottoColors.accent,
                      decoration: day.skipped ? TextDecoration.lineThrough : null,
                    )),
              ],
            ),
          ),
          // One menu for the day: skip (or restore) it, or remove it.
          PopupMenuButton<String>(
            key: const ValueKey('trip-day-menu'),
            tooltip: 'Day options',
            padding: EdgeInsets.zero,
            onSelected: (v) {
              if (v == 'skip') ref.read(tripProvider.notifier).toggleSkipDay(_dayIx);
              if (v == 'remove') _removeDay(_dayIx);
            },
            itemBuilder: (_) => [
              PopupMenuItem(
                value: 'skip',
                child: Text(day.skipped ? 'Restore day' : 'Skip day'),
              ),
              if (trip.days.length > 1)
                const PopupMenuItem(
                  key: ValueKey('trip-remove-day'),
                  value: 'remove',
                  child: Text('Remove day'),
                ),
            ],
            child: IgnorePointer(
              child: nav(day.skipped ? Icons.undo_rounded : Icons.event_busy_outlined, false, () {}),
            ),
          ),
          const SizedBox(width: 6),
          // Always a drop target: a stop carried here from another day can
          // be dropped on either arrow, even at the first or last day.
          StopDayDropTarget(
            key: const ValueKey('trip-prev-day'),
            willAccept: (id) => _arrowDropDay(id, -1) != null,
            onDrop: (id) => _dropStopOnArrow(id, -1),
            onSpring: _dayIx > 0 ? () => _goDay(-1) : null,
            child: nav(Icons.chevron_left, _dayIx == 0, () => _goDay(-1)),
          ),
          const SizedBox(width: 6),
          StopDayDropTarget(
            key: const ValueKey('trip-next-day'),
            willAccept: (id) => _arrowDropDay(id, 1) != null,
            onDrop: (id) => _dropStopOnArrow(id, 1),
            onSpring: _dayIx < trip.days.length - 1 ? () => _goDay(1) : null,
            child: nav(Icons.chevron_right, _dayIx == ref.read(tripProvider).days.length - 1,
                () => _goDay(1)),
          ),
        ],
      ),
    );
  }

  Widget _mapToggleButton() => PressScale(
        onTap: () => setState(() => _mapView = !_mapView),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
          decoration: BoxDecoration(
            color: _mapView ? SpottoColors.accent : Colors.white,
            borderRadius: BorderRadius.circular(14),
            border: Border.all(
              color: _mapView ? SpottoColors.accent : SpottoColors.line,
            ),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                _mapView ? Icons.view_agenda_outlined : Icons.map_outlined,
                size: 15,
                color: _mapView ? Colors.white : SpottoColors.ink,
              ),
              const SizedBox(width: 4),
              Text(
                _mapView ? 'List' : 'Map',
                style: TextStyle(
                  fontSize: 12,
                  fontWeight: FontWeight.w700,
                  color: _mapView ? Colors.white : SpottoColors.ink,
                ),
              ),
            ],
          ),
        ),
      );

  Widget _dayLocationChip(TextTheme text, Trip trip, TripDay day) {
    final effLoc = trip.effectiveLocation(_dayIx);
    final seg = trip.segmentForDay(_dayIx);
    final hasLoc = effLoc != null && effLoc.trim().isNotEmpty;
    final segHint = seg != null && seg.endDay > seg.startDay
        ? ' (Days ${seg.startDay}–${seg.endDay})'
        : '';
    return Padding(
      padding: const EdgeInsets.only(top: 10),
      child: PressScale(
        scale: 0.98,
        onTap: () async {
          final choice = await showLocationPickerSheet(context, currentLocation: day.location);
          if (choice != null) {
            final isCleared = choice.name.isEmpty;
            ref.read(tripProvider.notifier).setDayLocation(
                  _dayIx,
                  location: isCleared ? null : choice.name,
                  regionId: isCleared ? null : choice.regionId,
                );
          }
        },
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
          decoration: BoxDecoration(
            color: hasLoc ? SpottoColors.accentTint : Colors.white,
            borderRadius: BorderRadius.circular(14),
            border: Border.all(
              color: hasLoc ? SpottoColors.accent.withValues(alpha: 0.35) : SpottoColors.line,
              width: 1.2,
            ),
            boxShadow: const [
              BoxShadow(color: Color(0x0D103D3A), blurRadius: 6, offset: Offset(0, 2))
            ],
          ),
          child: Row(
            children: [
              Icon(
                hasLoc ? Icons.location_on : Icons.add_location_alt_outlined,
                size: 16,
                color: SpottoColors.accent,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  hasLoc ? 'Visiting $effLoc$segHint' : 'Set location (e.g. Ella, Mirissa) to get suggestions…',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 13,
                    fontWeight: hasLoc ? FontWeight.w800 : FontWeight.w600,
                    color: hasLoc ? SpottoColors.ink : SpottoColors.muted,
                  ),
                ),
              ),
              const SizedBox(width: 6),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3.5),
                decoration: BoxDecoration(
                  color: hasLoc ? SpottoColors.accent.withValues(alpha: 0.12) : SpottoColors.sand,
                  borderRadius: BorderRadius.circular(8),
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      hasLoc ? 'Change' : 'Pick town',
                      style: const TextStyle(
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        color: SpottoColors.accent,
                      ),
                    ),
                    const Icon(Icons.arrow_drop_down, size: 14, color: SpottoColors.accent),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _segmentsSection(TextTheme text, Trip trip) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Icon(Icons.route_rounded, size: 16, color: SpottoColors.accent),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'Area segments',
                  style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800),
                ),
              ),
              PressScale(
                onTap: () => _openSegmentSheet(trip),
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                  decoration: BoxDecoration(
                    color: SpottoColors.accentTint,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: const Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.add_rounded, size: 14, color: SpottoColors.accent),
                      SizedBox(width: 3),
                      Text(
                        'Add area',
                        style: TextStyle(
                          fontSize: 11.5,
                          fontWeight: FontWeight.w800,
                          color: SpottoColors.accent,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          if (trip.segments.isEmpty)
            Text(
              'Group days by destination (e.g. Days 1–3 Colombo, Days 4–7 Galle) to drive suggestions and your island route.',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted, fontSize: 11.5),
            )
          else
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final seg in trip.segments)
                  GestureDetector(
                    onTap: () => _openSegmentSheet(trip, existing: seg),
                    child: Container(
                      // No right padding: the remove x owns the chip's right
                      // end, so its tap area is the full chip height and 30pt
                      // wide. The chip looks the same as before.
                      padding: const EdgeInsets.only(left: 10),
                      decoration: BoxDecoration(
                        color: SpottoColors.sand,
                        borderRadius: BorderRadius.circular(12),
                        border: Border.all(color: SpottoColors.line),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            seg.startDay == seg.endDay
                                ? 'Day ${seg.startDay}'
                                : 'Days ${seg.startDay}–${seg.endDay}',
                            style: const TextStyle(
                              fontSize: 11,
                              fontWeight: FontWeight.w800,
                              color: SpottoColors.accent,
                            ),
                          ),
                          const SizedBox(width: 6),
                          Text(
                            seg.location,
                            style: const TextStyle(
                              fontSize: 12,
                              fontWeight: FontWeight.w700,
                              color: SpottoColors.ink,
                            ),
                          ),
                          Tooltip(
                            message: 'Remove ${seg.location}',
                            child: GestureDetector(
                              key: ValueKey('trip-segment-remove-${seg.id}'),
                              behavior: HitTestBehavior.opaque,
                              onTap: () => ref
                                  .read(tripProvider.notifier)
                                  .removeAreaSegment(seg.id),
                              child: const Padding(
                                padding: EdgeInsets.fromLTRB(6, 7, 10, 7),
                                child: Icon(Icons.close_rounded, size: 14, color: SpottoColors.muted),
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
        ],
      ),
    );
  }

  Future<void> _openSegmentSheet(Trip trip, {TripSegment? existing}) async {
    final maxDay = trip.days.length;
    if (maxDay == 0) return;
    var startDay = existing?.startDay ?? 1;
    var endDay = existing?.endDay ?? math.min(3, maxDay);
    var location = existing?.location ?? '';
    String? regionId = existing?.regionId;

    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (ctx) => StatefulBuilder(
        builder: (ctx, setSheetState) {
          return Container(
            padding: EdgeInsets.fromLTRB(
              20,
              10,
              20,
              MediaQuery.of(ctx).viewInsets.bottom + 20,
            ),
            decoration: const BoxDecoration(
              color: Colors.white,
              borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
            ),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const SheetHandle(margin: EdgeInsets.only(bottom: 10)),
                Text(
                  existing == null ? 'Add area segment' : 'Edit area segment',
                  style: Theme.of(ctx).textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 12),
                PressScale(
                  onTap: () async {
                    final choice = await showLocationPickerSheet(
                      ctx,
                      currentLocation: location.isEmpty ? null : location,
                    );
                    if (choice != null && choice.name.isNotEmpty) {
                      setSheetState(() {
                        location = choice.name;
                        regionId = choice.regionId;
                      });
                    }
                  },
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
                    decoration: BoxDecoration(
                      color: SpottoColors.sand,
                      borderRadius: BorderRadius.circular(14),
                      border: Border.all(color: SpottoColors.line),
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.location_on_outlined, size: 18, color: SpottoColors.accent),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            location.isEmpty ? 'Choose destination (e.g. Colombo, Galle)' : location,
                            style: TextStyle(
                              fontWeight: FontWeight.w700,
                              color: location.isEmpty ? SpottoColors.muted : SpottoColors.ink,
                            ),
                          ),
                        ),
                        const Icon(Icons.chevron_right_rounded, size: 18),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 14),
                Row(
                  children: [
                    Expanded(
                      child: _dayStepper(
                        ctx,
                        label: 'Start day',
                        value: startDay,
                        min: 1,
                        max: endDay,
                        onChanged: (v) => setSheetState(() => startDay = v),
                      ),
                    ),
                    const SizedBox(width: 12),
                    Expanded(
                      child: _dayStepper(
                        ctx,
                        label: 'End day',
                        value: endDay,
                        min: startDay,
                        max: maxDay,
                        onChanged: (v) => setSheetState(() => endDay = v),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 16),
                SizedBox(
                  width: double.infinity,
                  child: FilledButton(
                    onPressed: location.trim().isEmpty
                        ? null
                        : () {
                            ref.read(tripProvider.notifier).upsertAreaSegment(
                                  id: existing?.id,
                                  location: location.trim(),
                                  regionId: regionId,
                                  startDay: startDay,
                                  endDay: endDay,
                                );
                            Navigator.of(ctx).pop();
                          },
                    style: FilledButton.styleFrom(
                      backgroundColor: SpottoColors.accent,
                      foregroundColor: Colors.white,
                      padding: const EdgeInsets.symmetric(vertical: 14),
                      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14)),
                    ),
                    child: const Text('Save area segment', style: TextStyle(fontWeight: FontWeight.w800)),
                  ),
                ),
              ],
            ),
          );
        },
      ),
    );
  }

  Widget _dayStepper(
    BuildContext context, {
    required String label,
    required int value,
    required int min,
    required int max,
    required ValueChanged<int> onChanged,
  }) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
      decoration: BoxDecoration(
        color: SpottoColors.sand,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(label, style: const TextStyle(fontSize: 11, color: SpottoColors.muted)),
                Text('Day $value', style: const TextStyle(fontWeight: FontWeight.w800)),
              ],
            ),
          ),
          IconButton(
            tooltip: 'Day before',
            onPressed: value > min ? () => onChanged(value - 1) : null,
            icon: const Icon(Icons.remove_circle_outline, size: 18),
            visualDensity: VisualDensity.compact,
          ),
          IconButton(
            tooltip: 'Day after',
            onPressed: value < max ? () => onChanged(value + 1) : null,
            icon: const Icon(Icons.add_circle_outline, size: 18),
            visualDensity: VisualDensity.compact,
          ),
        ],
      ),
    );
  }

  Widget _calendarBody(Trip trip) {
    final text = Theme.of(context).textTheme;
    final bookingsByDay = tripBookingsByDay(trip, ref.watch(bookingsProvider));
    final planned = <String, PlannedDay>{};
    for (final (i, d) in trip.days.indexed) {
      planned[CalendarMonth.keyOf(tripDayDate(trip.startDate, i))] = PlannedDay(
        index: i,
        stops: d.stops.length,
        bookings: bookingsByDay[i]?.length ?? 0,
        audioGuides: audioGuideCount(d),
      );
    }
    final reservations = tripBookings(trip, ref.read(bookingsProvider));
    final first = tripDayDate(trip.startDate, 0);
    final last = tripDayDate(trip.startDate, trip.days.length - 1);
    final rangeLabel =
        '${DateFormat('MMM d').format(first)} – ${DateFormat('MMM d').format(last)}';

    return ListView(
      padding: const EdgeInsets.fromLTRB(20, 16, 20, 16),
      children: [
        Row(
          children: [
            Expanded(
              child: Align(
                alignment: Alignment.centerLeft,
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                  decoration: BoxDecoration(
                    color: SpottoColors.accentTint,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      const Icon(Icons.calendar_month, size: 13, color: SpottoColors.accent),
                      const SizedBox(width: 5),
                      Flexible(
                        child: Text('${trip.days.length}-day trip · $rangeLabel',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(
                                fontSize: 11.5,
                                fontWeight: FontWeight.w800,
                                color: SpottoColors.accent)),
                      ),
                    ],
                  ),
                ),
              ),
            ),
            const SizedBox(width: 8),
            if (tripHasCalendarItems(trip))
              Builder(
                builder: (ctx) => PressScale(
                  scale: 0.95,
                  onTap: () => shareTripCalendar(ctx, trip),
                  child: const Padding(
                    padding: EdgeInsets.symmetric(horizontal: 4, vertical: 5),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(Icons.event_available_outlined, size: 14, color: SpottoColors.accent),
                        SizedBox(width: 4),
                        Text('Add to calendar',
                            style: TextStyle(
                                fontSize: 11.5,
                                fontWeight: FontWeight.w800,
                                color: SpottoColors.accent)),
                      ],
                    ),
                  ),
                ),
              ),
          ],
        ),
        const SizedBox(height: 12),
        _segmentsSection(text, trip),
        const SizedBox(height: 12),
        CalendarMonth(
          month: _calMonth,
          planned: planned,
          onPickDay: (i) => setState(() {
            _dayIx = i;
            _dayView = true;
          }),
          onPrevMonth: () =>
              setState(() => _calMonth = DateTime(_calMonth.year, _calMonth.month - 1, 1)),
          onNextMonth: () =>
              setState(() => _calMonth = DateTime(_calMonth.year, _calMonth.month + 1, 1)),
        ),
        const SizedBox(height: 10),
        Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Row(
              children: [
                Container(
                  width: 10,
                  height: 10,
                  decoration: const BoxDecoration(color: SpottoColors.accent, shape: BoxShape.circle),
                ),
                const SizedBox(width: 5),
                const Text('Planned Day', style: TextStyle(fontSize: 11.5, color: SpottoColors.ink, fontWeight: FontWeight.w700)),
              ],
            ),
            const SizedBox(width: 18),
            Row(
              children: [
                Container(
                  width: 10,
                  height: 10,
                  decoration: const BoxDecoration(color: Color(0xFFFF9800), shape: BoxShape.circle),
                ),
                const SizedBox(width: 5),
                const Text('Unplanned Day', style: TextStyle(fontSize: 11.5, color: SpottoColors.ink, fontWeight: FontWeight.w700)),
              ],
            ),
          ],
        ),
        const SizedBox(height: 6),
        const Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(Icons.confirmation_number, size: 12, color: tripBookingColor),
            SizedBox(width: 4),
            Text('Reservation', style: TextStyle(fontSize: 11.5, color: SpottoColors.ink, fontWeight: FontWeight.w700)),
            SizedBox(width: 18),
            Icon(Icons.headphones, size: 12, color: SpottoColors.accent),
            SizedBox(width: 4),
            Text('Audio guide', style: TextStyle(fontSize: 11.5, color: SpottoColors.ink, fontWeight: FontWeight.w700)),
          ],
        ),
        const SizedBox(height: 8),
        Text('Tap a highlighted day to open its plan.',
            textAlign: TextAlign.center,
            style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
        if (reservations.isNotEmpty) ...[
          const SizedBox(height: 16),
          _reservationsHeader('Reservations during this trip'),
          for (final b in reservations) _bookingTile(b),
        ],
        ...[
          const SizedBox(height: 12),
          PressScale(
            scale: 0.98,
            onTap: () => ref.read(tripProvider.notifier).addDay(),
            child: Container(
              padding: const EdgeInsets.symmetric(vertical: 12),
              decoration: BoxDecoration(
                borderRadius: BorderRadius.circular(16),
                border: Border.all(color: SpottoColors.accent, width: 1.5),
              ),
              child: const Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(Icons.add, size: 15, color: SpottoColors.accent),
                  SizedBox(width: 6),
                  Text('Add another day',
                      style: TextStyle(
                          fontSize: 13.5,
                          fontWeight: FontWeight.w800,
                          color: SpottoColors.accent)),
                ],
              ),
            ),
          ),
        ],
      ],
    );
  }

  Widget _dayBody(Trip trip, List<TripStop> stops, TripDay currentDay) {
    final text = Theme.of(context).textTheme;
    final legs = <Leg?>[
      for (var i = 1; i < stops.length; i++)
        () {
          final from = tripPlace(stops[i - 1]);
          final to = tripPlace(stops[i]);
          return from != null && to != null ? tripLeg(from, to) : null;
        }(),
    ];

    final allPlaces = ref.watch(placesProvider);
    final prefs = ref.watch(prefsProvider);
    final userStyles = prefs?.styles ?? const <String>[];
    final usedPlaceIds = stops.map((s) => s.placeId).toSet();

    final dayLoc = (trip.effectiveLocation(_dayIx) ?? '').trim().toLowerCase();
    final dayReg = (trip.effectiveRegionId(_dayIx) ?? '').trim().toLowerCase();

    final suggestedSpots = allPlaces.where((p) {
      if (usedPlaceIds.contains(p.id)) return false;
      final pr = p.region.toLowerCase();
      final prid = p.regionId.toLowerCase();
      if (dayReg.isNotEmpty && prid == dayReg) return true;
      if (dayLoc.isNotEmpty) return pr.contains(dayLoc) || prid.contains(dayLoc);
      return false;
    }).toList();

    suggestedSpots.sort((a, b) {
      final aStyle = a.styles.any(userStyles.contains) ? 1 : 0;
      final bStyle = b.styles.any(userStyles.contains) ? 1 : 0;
      if (aStyle != bStyle) return bStyle.compareTo(aStyle);
      return b.vibe.sampleSize.compareTo(a.vibe.sampleSize);
    });

    final hasLocation = currentDay.location != null && currentDay.location!.isNotEmpty;
    final dayBookings = tripBookingsByDay(trip, ref.watch(bookingsProvider))[_dayIx] ?? const <Booking>[];

    // The day planner's slots for this day (server, else the saved copy).
    // Null means it couldn't answer: the region suggestions above show.
    final dayDate = isoDate(tripDayDate(trip.startDate, _dayIx));
    final planQuery = tripDayQueryFor(trip, _dayIx);
    final planAsync = planQuery == null ? null : ref.watch(tripDayPlanProvider(planQuery));
    final planKey = '${trip.code}|$dayDate';
    final freshPlan = planAsync?.value;
    if (freshPlan != null) {
      _lastPlan = freshPlan;
      _lastPlanKey = planKey;
    }
    final loadingPlan = planAsync?.isLoading == true;
    final shownPlan = freshPlan ?? (loadingPlan && _lastPlanKey == planKey ? _lastPlan : null);
    final planSlots = shownPlan != null && shownPlan.plan.hasPicks ? shownPlan.plan.slots : null;
    final planPending = loadingPlan && shownPlan == null;
    final serverTripId = trip.serverId;
    final dayEvents = serverTripId == null
        ? const <ExperienceListing>[]
        : ref.watch(tripDayEventsProvider((tripId: serverTripId, date: dayDate))).value ?? const <ExperienceListing>[];

    return GestureDetector(
      onHorizontalDragEnd: (d) {
        final v = d.primaryVelocity ?? 0;
        if (v.abs() > 250) _goDay(v < 0 ? 1 : -1);
      },
      child: ListView(
        padding: const EdgeInsets.fromLTRB(20, 12, 20, 16),
        children: [
          if (dayBookings.isNotEmpty) ...[
            _reservationsHeader('Reservations'),
            for (final b in dayBookings) _bookingTile(b),
            const SizedBox(height: 6),
          ],
          if (dayEvents.isNotEmpty) ...[
            _sectionHeader(Icons.celebration_outlined, 'Happening on this day'),
            for (final e in dayEvents.take(3)) _tripEventRow(e),
            const SizedBox(height: 6),
          ],
          if (stops.isEmpty) ...[
            if (hasLocation) ...[
              // Destination chosen: show smart suggestions for that town
              Padding(
                padding: const EdgeInsets.fromLTRB(4, 12, 4, 14),
                child: Row(
                  children: [
                    Container(
                      padding: const EdgeInsets.all(6),
                      decoration: BoxDecoration(
                        color: SpottoColors.accentTint,
                        borderRadius: BorderRadius.circular(8),
                      ),
                      child: const Icon(Icons.auto_awesome, size: 16, color: SpottoColors.accent),
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Text(
                            planSlots != null || planPending
                                ? 'Your day in ${currentDay.location}'
                                : 'Suggested for you in ${currentDay.location}',
                            style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                          ),
                          Text(
                            planSlots != null
                                ? (shownPlan!.fromCache
                                    ? 'Saved plan (offline) · tap Add, or Swap for another'
                                    : 'Planned for your trip · tap Add, or Swap for another')
                                : planPending
                                    ? 'Planning your day…'
                                    : 'Based on your travel style — tap to add or inspect details',
                            style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                          ),
                        ],
                      ),
                    ),
                  ],
                ),
              ),
              if (planSlots != null) ...[
                for (final slot in planSlots) _planSlot(trip, slot, dayDate, stops, usedPlaceIds),
              ] else if (planPending) ...[
                const Padding(
                  padding: EdgeInsets.symmetric(vertical: 12),
                  child: LinearProgressIndicator(minHeight: 2, color: SpottoColors.accent),
                ),
              ] else if (suggestedSpots.isNotEmpty) ...[
                for (final place in suggestedSpots.take(5))
                  _spotSuggestionCard(place, currentDay),
              ] else ...[
                Container(
                  padding: const EdgeInsets.all(16),
                  margin: const EdgeInsets.only(bottom: 12),
                  decoration: BoxDecoration(
                    color: Colors.white,
                    borderRadius: BorderRadius.circular(16),
                    border: Border.all(color: SpottoColors.line),
                  ),
                  child: Column(
                    children: [
                      const Icon(Icons.explore_outlined, size: 32, color: SpottoColors.muted),
                      const SizedBox(height: 8),
                      Text(
                        'No local spots indexed for ${currentDay.location} yet',
                        style: const TextStyle(fontSize: 14, fontWeight: FontWeight.bold, color: SpottoColors.ink),
                      ),
                      const SizedBox(height: 4),
                      Text(
                        'Tap "+ Add a stop" below to search any hotel, beach, cafe, or Google Maps place in ${currentDay.location}.',
                        textAlign: TextAlign.center,
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                      ),
                    ],
                  ),
                ),
              ],
            ] else ...[
              // No destination chosen yet: show default empty + quick town picker
              Padding(
                padding: const EdgeInsets.fromLTRB(24, 28, 24, 16),
                child: Column(
                  children: [
                    Container(
                      width: 58,
                      height: 58,
                      decoration: const BoxDecoration(
                        color: SpottoColors.accentTint,
                        shape: BoxShape.circle,
                      ),
                      child: const Icon(Icons.route, size: 26, color: SpottoColors.accent),
                    ),
                    const SizedBox(height: 14),
                    Text('Nothing planned yet', style: text.titleMedium?.copyWith(fontSize: 18)),
                    const SizedBox(height: 4),
                    Text(
                      'Select where you are visiting on Day ${_dayIx + 1} to get personalized spot recommendations:',
                      textAlign: TextAlign.center,
                      style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                    ),
                    const SizedBox(height: 14),
                    Wrap(
                      spacing: 8,
                      runSpacing: 8,
                      alignment: WrapAlignment.center,
                      children: [
                        _quickTownPill('Ella', 'ella'),
                        _quickTownPill('Galle', 'galle'),
                        _quickTownPill('Mirissa', 'mirissa'),
                        _quickTownPill('Weligama', 'weligama'),
                        _quickTownPill('Kandy', 'kandy'),
                        _quickTownPill('Colombo', 'colombo'),
                        _quickTownPill('Sigiriya', 'sigiriya'),
                        PressScale(
                          scale: 0.94,
                          onTap: () async {
                            final choice = await showLocationPickerSheet(context, currentLocation: null);
                            if (choice != null && choice.name.isNotEmpty) {
                              ref.read(tripProvider.notifier).setDayLocation(
                                    _dayIx,
                                    location: choice.name,
                                    regionId: choice.regionId,
                                  );
                            }
                          },
                          child: Container(
                            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                            decoration: BoxDecoration(
                              color: SpottoColors.sand,
                              borderRadius: BorderRadius.circular(16),
                              border: Border.all(color: SpottoColors.line),
                            ),
                            child: const Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Text('More towns…', style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.bold, color: SpottoColors.accent)),
                                Icon(Icons.arrow_drop_down, size: 14, color: SpottoColors.accent),
                              ],
                            ),
                          ),
                        ),
                      ],
                    ),
                  ],
                ),
              ),
            ],
          ] else ...[
            for (final (i, s) in stops.indexed) ...[
              if (i > 0 && legs[i - 1] != null) LegRow(leg: legs[i - 1]!),
              if (i > 0 && legs[i - 1] == null) const SizedBox(height: 10),
              Builder(builder: (context) {
                final place = tripPlace(s);
                if (place == null) return const SizedBox.shrink();
                return DraggableStop(
                  key: ValueKey('drag_${s.id}'),
                  stopId: s.id,
                  onDropHere: (draggedId) => _dropStopAt(draggedId, i),
                  child: StopCard(
                    stop: s,
                    place: place,
                    first: i == 0,
                    last: i == stops.length - 1,
                    by: tripWho(s.by),
                    onTime: (t) => ref.read(tripProvider.notifier).setStopTime(_dayIx, s.id, t),
                    onUp: () => ref.read(tripProvider.notifier).moveStop(_dayIx, i, -1),
                    onDown: () => ref.read(tripProvider.notifier).moveStop(_dayIx, i, 1),
                    onRemove: () => _removeStop(s, place.name),
                    onToggleSkip: () => ref.read(tripProvider.notifier).toggleSkipStop(_dayIx, s.id),
                    onMoveToDay: ref.read(tripProvider).days.length > 1
                        ? () => _showMoveToDaySheet(i)
                        : null,
                    onOpen: s.isAudioGuide
                        ? () => context.push('/story/${Uri.encodeComponent(s.contentId!)}')
                        : place.spottoId == null
                        ? null
                        : () {
                            final p = ref
                                .read(placesProvider)
                                .where((x) => x.id == place.spottoId)
                                .firstOrNull;
                            if (p != null) showBusinessDrawer(context, p, source: PlaceEventSource.trip);
                          },
                  ),
                );
              }),
            ],
          ],

          const SizedBox(height: 12),
          StopEndDropZone(
            key: const ValueKey('trip-add-stop'),
            onDrop: _dropStopAtEnd,
            child: PressScale(
              scale: 0.98,
              onTap: () => showAddStopSheet(context, ref, _dayIx),
              child: Container(
                padding: const EdgeInsets.symmetric(vertical: 14),
                decoration: BoxDecoration(
                  borderRadius: BorderRadius.circular(24),
                  border: Border.all(color: SpottoColors.accent, width: 2),
                ),
                child: const Row(
                  mainAxisAlignment: MainAxisAlignment.center,
                  children: [
                    Icon(Icons.add, size: 17, color: SpottoColors.accent),
                    SizedBox(width: 6),
                    Text('Add a stop',
                        style: TextStyle(
                            fontSize: 14.5,
                            fontWeight: FontWeight.w800,
                            color: SpottoColors.accent)),
                  ],
                ),
              ),
            ),
          ),

          // Stops already planned: the rest of the day planner's slots.
          if (stops.isNotEmpty && hasLocation && planSlots != null) ...[
            const SizedBox(height: 20),
            _sectionHeader(Icons.auto_awesome, 'More for your day in ${currentDay.location}'),
            for (final slot in planSlots) _planSlot(trip, slot, dayDate, stops, usedPlaceIds),
          ]
          // If stops already exist and there are more spots in this town:
          else if (stops.isNotEmpty && hasLocation && !planPending && suggestedSpots.isNotEmpty) ...[
            const SizedBox(height: 20),
            Row(
              children: [
                const Icon(Icons.explore_outlined, size: 15, color: SpottoColors.accent),
                const SizedBox(width: 6),
                Text(
                  'More in ${currentDay.location} you might like',
                  style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                ),
              ],
            ),
            const SizedBox(height: 8),
            for (final place in suggestedSpots.take(3))
              _spotSuggestionCard(place, currentDay),
          ],
        ],
      ),
    );
  }

  Widget _sectionHeader(IconData icon, String label) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Row(
          children: [
            Icon(icon, size: 15, color: SpottoColors.accent),
            const SizedBox(width: 6),
            Flexible(
              child: Text(label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w800, color: SpottoColors.ink)),
            ),
          ],
        ),
      );

  /// An event running at the day's stop (GET /me/trips/{id}/events).
  Widget _tripEventRow(ExperienceListing e) {
    final when = e.nextOccurrence?.start;
    final place = e.placeId.isEmpty ? null : ref.read(placesProvider).where((p) => p.id == e.placeId).firstOrNull;
    final sub = [
      if (when != null) DateFormat('h:mm a').format(when),
      if (e.vendorName.isNotEmpty) e.vendorName,
    ].join(' · ');
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(14),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          borderRadius: BorderRadius.circular(14),
          onTap: place == null ? null : () => showBusinessDrawer(context, place, source: PlaceEventSource.trip),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
            child: Row(
              children: [
                const Icon(Icons.event_rounded, size: 18, color: SpottoColors.accent),
                const SizedBox(width: 10),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(e.service.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w800, color: SpottoColors.ink)),
                      if (sub.isNotEmpty)
                        Text(sub,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: const TextStyle(fontSize: 11.5, color: SpottoColors.muted)),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  /// One day-planner slot: its time, the pick it shows (Add puts it on the
  /// day at the slot's time), Swap for the next pick, and a swipe to the
  /// left to say "not for me". Hidden once the slot's time is taken or no
  /// pick is left.
  Widget _planSlot(Trip trip, DayPlanSlot slot, String date, List<TripStop> stops, Set<String> usedPlaceIds) {
    final key = '$date|${slot.slot}';
    final filled = stops.any((s) => !s.skipped && (s.time - slot.minutes).abs() <= 45);
    final picks = [
      for (final p in slot.picks)
        if (!usedPlaceIds.contains(p.place.id) && !_dismissedPicks.contains('$key|${p.place.id}')) p,
    ];
    if (filled || picks.isEmpty) return const SizedBox.shrink();
    final ix = (_slotPick[key] ?? 0) % picks.length;
    final pick = picks[ix];
    final reason = pick.reasons.firstOrNull;

    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(4, 4, 0, 6),
            child: Row(
              children: [
                Text(
                  '${tripFmtTime(slot.minutes)} · ${slotLabel(slot.slot)}',
                  style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w800, color: SpottoColors.accent),
                ),
                const Spacer(),
                if (picks.length > 1)
                  PressScale(
                    scale: 0.94,
                    onTap: () {
                      setState(() => _slotPick[key] = ix + 1);
                      unawaited(sendTripFeedback(ref,
                          trip: trip, placeId: pick.place.id, action: 'swap', slot: slot.slot, date: date));
                    },
                    child: const Padding(
                      padding: EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(Icons.swap_horiz_rounded, size: 15, color: SpottoColors.accent),
                          SizedBox(width: 3),
                          Text('Swap',
                              style: TextStyle(fontSize: 11.5, fontWeight: FontWeight.w800, color: SpottoColors.accent)),
                        ],
                      ),
                    ),
                  ),
              ],
            ),
          ),
          Dismissible(
            key: ValueKey('trip-plan-$key-${pick.place.id}'),
            direction: DismissDirection.endToStart,
            background: Container(
              alignment: Alignment.centerRight,
              padding: const EdgeInsets.only(right: 18),
              margin: const EdgeInsets.only(bottom: 8),
              decoration: BoxDecoration(
                color: SpottoColors.sand,
                borderRadius: BorderRadius.circular(16),
              ),
              child: const Text('Not for me',
                  style: TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: SpottoColors.muted)),
            ),
            onDismissed: (_) {
              setState(() => _dismissedPicks.add('$key|${pick.place.id}'));
              unawaited(sendTripFeedback(ref,
                  trip: trip, placeId: pick.place.id, action: 'skip', slot: slot.slot, date: date));
            },
            child: _spotSuggestionCard(
              pick.place,
              trip.days[_dayIx],
              note: reason,
              onAdd: () {
                ref.read(tripProvider.notifier).addPlaceStop(_dayIx, pick.place, at: slot.minutes);
                unawaited(sendTripFeedback(ref,
                    trip: trip, placeId: pick.place.id, action: 'pick', slot: slot.slot, date: date));
              },
            ),
          ),
        ],
      ),
    );
  }

  Widget _reservationsHeader(String label) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: Row(
          children: [
            const Icon(Icons.confirmation_number_outlined, size: 15, color: tripBookingColor),
            const SizedBox(width: 6),
            Flexible(
              child: Text(label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w800, color: SpottoColors.ink)),
            ),
          ],
        ),
      );

  Widget _bookingTile(Booking b) {
    final placeName = b.placeId.isEmpty
        ? null
        : ref.read(placesProvider).where((p) => p.id == b.placeId).firstOrNull?.name;
    return TripBookingTile(
      key: ValueKey('trip-booking-${b.id}'),
      booking: b,
      placeName: placeName,
      onTap: () => showTripBookingSheet(context, b, placeName: placeName),
    );
  }

  Widget _quickTownPill(String name, String regionId) {
    return PressScale(
      scale: 0.94,
      onTap: () => ref.read(tripProvider.notifier).setDayLocation(_dayIx, location: name, regionId: regionId),
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 5),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(16),
          border: Border.all(color: SpottoColors.line),
          boxShadow: const [
            BoxShadow(color: Color(0x0A103D3A), blurRadius: 4, offset: Offset(0, 1))
          ],
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            const Icon(Icons.place, size: 12, color: SpottoColors.accent),
            const SizedBox(width: 4),
            Text(name, style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w700, color: SpottoColors.ink)),
          ],
        ),
      ),
    );
  }

  Widget _spotSuggestionCard(Place place, TripDay currentDay, {String? note, VoidCallback? onAdd}) {
    final text = Theme.of(context).textTheme;
    final imgUrl = place.coverThumb.isNotEmpty ? place.coverThumb : place.cover;

    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: SpottoColors.line, width: 1.2),
        boxShadow: const [
          BoxShadow(color: Color(0x0D103D3A), blurRadius: 8, offset: Offset(0, 2))
        ],
      ),
      child: Material(
        color: Colors.transparent,
        child: InkWell(
          borderRadius: BorderRadius.circular(16),
          onTap: () => showBusinessDrawer(context, place, source: PlaceEventSource.trip),
          child: Padding(
            padding: const EdgeInsets.all(10),
            child: Row(
              children: [
                ClipRRect(
                  borderRadius: BorderRadius.circular(12),
                  child: SizedBox(
                    width: 58,
                    height: 58,
                    child: imgUrl.isNotEmpty
                        ? ProgressiveImage(
                            url: resolveMediaUrl(imgUrl),
                            width: 58,
                            height: 58,
                            fit: BoxFit.cover,
                          )
                        : Container(
                            color: SpottoColors.accentTint,
                            child: const Icon(Icons.place, color: SpottoColors.accent),
                          ),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(
                        place.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: SpottoColors.ink),
                      ),
                      const SizedBox(height: 2),
                      Row(
                        children: [
                          Flexible(
                            child: Text(
                              [place.type, if (note != null && note.isNotEmpty) note else if (place.region.isNotEmpty) place.region]
                                  .join(' · '),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: text.bodySmall?.copyWith(color: SpottoColors.muted, fontSize: 11.5),
                            ),
                          ),
                          if (place.rating > 0) ...[
                            const SizedBox(width: 6),
                            Container(
                              padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
                              decoration: BoxDecoration(
                                color: SpottoColors.accentTint,
                                borderRadius: BorderRadius.circular(4),
                              ),
                              child: Row(
                                mainAxisSize: MainAxisSize.min,
                                children: [
                                  const Icon(Icons.star_rounded, size: 10, color: SpottoColors.accent),
                                  const SizedBox(width: 2),
                                  Text(
                                    place.rating.toStringAsFixed(1),
                                    style: const TextStyle(fontSize: 9.5, fontWeight: FontWeight.bold, color: SpottoColors.accent),
                                  ),
                                ],
                              ),
                            ),
                          ],
                        ],
                      ),
                    ],
                  ),
                ),
                const SizedBox(width: 8),
                PressScale(
                  scale: 0.94,
                  onTap: onAdd ??
                      () {
                        ref.read(tripProvider.notifier).addPlaceStop(_dayIx, place);
                      },
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 7),
                    decoration: BoxDecoration(
                      color: SpottoColors.accent,
                      borderRadius: BorderRadius.circular(10),
                    ),
                    child: const Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Icon(Icons.add, size: 14, color: Colors.white),
                        SizedBox(width: 3),
                        Text(
                          'Add',
                          style: TextStyle(fontSize: 12, fontWeight: FontWeight.w800, color: Colors.white),
                        ),
                      ],
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _daySummary(TextTheme text, List<TripStop> stops) {
    final activeStops = stops.where((s) => !s.skipped).toList();
    final places = activeStops.map(tripPlace).nonNulls.toList();
    final legs = <Leg>[
      for (var i = 1; i < places.length; i++) tripLeg(places[i - 1], places[i]),
    ];
    final totalCost = places.fold(0, (a, p) => a + p.cost);
    final totalTravel = legs.fold(0, (a, l) => a + l.mins);
    final dayRoute = tripDayGmaps(activeStops);

    Widget stat(IconData icon, String label) => Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(icon, size: 14, color: SpottoColors.accent),
            const SizedBox(width: 5),
            Text(label,
                style: const TextStyle(
                    fontSize: 12.5, fontWeight: FontWeight.w800, color: SpottoColors.ink)),
          ],
        );

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(20, 12, 20, 12),
      decoration: const BoxDecoration(
        color: Colors.white,
        boxShadow: [
          BoxShadow(color: Color(0x4D103D3A), blurRadius: 20, offset: Offset(0, -4), spreadRadius: -12)
        ],
      ),
      child: Column(
        children: [
          Row(
            mainAxisAlignment: MainAxisAlignment.spaceBetween,
            children: [
              stat(Icons.place, '${stops.length} stops'),
              stat(Icons.timer_outlined, '${tripDuration(totalTravel)} travel'),
              stat(Icons.account_balance_wallet_outlined, tripFmtRs(totalCost)),
            ],
          ),
          if (dayRoute != null) ...[
            const SizedBox(height: 10),
            SizedBox(
              width: double.infinity,
              child: FilledButton.icon(
                onPressed: () =>
                    launchUrl(Uri.parse(dayRoute), mode: LaunchMode.externalApplication),
                icon: const Icon(Icons.near_me, size: 16),
                label: const Text('Open day route in Google Maps'),
              ),
            ),
          ],
        ],
      ),
    );
  }
}
