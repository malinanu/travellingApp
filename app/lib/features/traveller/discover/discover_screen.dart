// Discover tab: interactive map with spot popup banners, user-interest & trip
// calendar prioritization, Google Places search, and auto-centering on launch.

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show Clipboard, ClipboardData, SystemUiOverlayStyle, rootBundle;
import 'package:flutter_compass/flutter_compass.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:geolocator/geolocator.dart';
import 'package:go_router/go_router.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core_engine/core_engine.dart';
import '../../../core_engine/todays_plan.dart';
import 'todays_plan_ui.dart';
import 'voice_search_sheet.dart';
import 'events_sheet.dart';
import '../../../core/utils/required_fields.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/l10n/app_language.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/maps/maps_bundle_check.dart';
import '../../../core/theme/palette.dart';
import '../../../core/utils/place_time.dart';
import '../../../core/widgets/category_icons.dart';
import '../../../core/widgets/map_marker.dart';
import '../../../core/widgets/marker_bitmap.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../core/widgets/spotto_icons.dart';
import '../../../data/catalog/app_options.dart' as data;
import '../../../data/catalog/sri_lanka_locations.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/map_tiles.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/vendor_categories.dart';
import '../../../data/models/ads.dart';
import '../../../data/repositories/ads_repository.dart';
import '../ads/ad_tile.dart';
import '../group/group_sheet.dart';
import 'for_you_card.dart';
import '../vibe/finish_vibe.dart';
import '../group/group_ws_provider.dart';
import 'categories_sheet.dart';
import 'quest_sheet.dart';
import '../place_detail/business_drawer.dart';
import 'package:spotto/core/api/api_error.dart';
import 'package:spotto/core/widgets/sheet_scaffold.dart';

enum _LocationMode { idle, following, heading }

/// Default initial fallback map center (the centre of Sri Lanka) used before device GPS resolves.
/// Shown at island zoom ([_kDefaultMapZoom]) so the whole country fits.
const _kDefaultMapCenter = LatLng(kFallbackLat, kFallbackLng);
const _kDefaultMapZoom = 14.5;

const _kPinSlotSize = Size(64, 64);
// Room for a spotlight pin's halo at its widest frame.
const _kSpotlightPinSlotSize = Size(88, 88);
const _kBannerSlotSize = Size(184, 68);
const _kAvatarSlotSize = Size(48, 48);
const _kLocationDotSlotSize = Size(34, 34);

String _colorKey(Color c) {
  try {
    return c.toARGB32().toString();
  } catch (_) {
    return '${(c.a * 255).round()}_${(c.r * 255).round()}_${(c.g * 255).round()}_${(c.b * 255).round()}';
  }
}

String _myInitial(WidgetRef ref) {
  final name = ref.watch(meProvider)?['name'];
  return name is String && name.isNotEmpty ? name[0].toUpperCase() : '?';
}

class DiscoverScreen extends ConsumerStatefulWidget {
  const DiscoverScreen({super.key});

  @override
  ConsumerState<DiscoverScreen> createState() => _DiscoverScreenState();
}

/// Widest the search bar and the bottom card get on a tablet.
const double _kPanelMaxWidth = 600;

class _DiscoverScreenState extends ConsumerState<DiscoverScreen> with SingleTickerProviderStateMixin {
  // Drives the deal / music spotlight halos: three bitmap frames per loop.
  // A ticker, so it pauses by itself while another tab is showing.
  late final AnimationController _spotlight =
      AnimationController(vsync: this, duration: const Duration(milliseconds: 1500))..addListener(_onSpotlightTick);
  int _spotFrame = 1;
  bool _hasSpotlight = false;

  void _onSpotlightTick() {
    final frame = (_spotlight.value * 3).floor().clamp(0, 2);
    if (frame == _spotFrame) return;
    _spotFrame = frame;
    if (_hasSpotlight && mounted) setState(() {});
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Reduced-motion setting: keep the halos, drop the pulse.
    if (MediaQuery.disableAnimationsOf(context)) {
      _spotlight.stop();
      _spotFrame = 1;
    } else if (!_spotlight.isAnimating) {
      _spotlight.repeat();
    }
  }

  GoogleMapController? _mapController;
  String? _mapStyle;

  /// Place pins drawn on the last build, by place id. When the camera
  /// settles, the ones inside the visible region count as map impressions
  /// for the vendor's analytics.
  final Map<String, LatLng> _drawnPins = {};
  bool _bundleNoticeDismissed = false;

  LatLngAt? _resolvedPosition;
  bool _centeredOnDevice = false;

  // Today's plan: the circle the camera last fitted, whether today's
  // question was already put this time, and where the camera is looking.
  String? _fittedCircleKey;
  bool _planAsked = false;
  LatLng? _cameraTarget;

  @override
  void initState() {
    super.initState();
    rootBundle.loadString('assets/map/map_style.json').then((style) {
      if (mounted) setState(() => _mapStyle = style);
    });
    // Auto-center on user's current location on app launch as soon as GPS resolves
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _autoCenterOnUserLocation();
      // Once a day, ask what the plan is (after the map has had a moment).
      Future.delayed(const Duration(milliseconds: 1200), _maybeAskTodaysPlan);
    });
  }

  /// Puts today's question, unless it's answered or skipped already today,
  /// or another screen or sheet is on top.
  Future<void> _maybeAskTodaysPlan() async {
    if (!mounted || _planAsked) return;
    ref.read(todaysPlanProvider.notifier).refreshDay();
    if (ref.read(todaysPlanProvider) != null) return;
    if (ModalRoute.of(context)?.isCurrent == false) return;
    _planAsked = true;
    await showTodaysPlanSheet(context);
  }

  Future<void> _openPlanSheet() => showTodaysPlanSheet(context);

  /// Frames the vibe circle when the plan, radius or centre changes.
  void _fitVibeCircle(VibeMatches vibe) {
    final c = vibe.center;
    if (c == null) return;
    // The server may widen past the circle to find enough places; those
    // still get framed (not ones further than 3 circles out).
    final spots = [
      for (final m in [...vibe.matches, ?vibe.sponsored])
        if (SriLankaAreas.distanceKm(c.lat, c.lng, m.place.lat, m.place.lng) <= vibe.radiusKm * 3) m.place,
    ];
    final key = '${ref.read(todaysPlanProvider)?.occasionId}|${ref.read(todaysPlanProvider)?.customQuery}|'
        '${vibe.radiusKm}|${c.lat.toStringAsFixed(2)},${c.lng.toStringAsFixed(2)}|'
        '${spots.map((p) => p.id).join(',')}';
    if (key == _fittedCircleKey || _mapController == null) return;
    _fittedCircleKey = key;
    // ~111 km per degree of latitude; longitude degrees shrink with latitude.
    final dLat = vibe.radiusKm / 111.0;
    final dLng = vibe.radiusKm / (111.0 * math.cos(c.lat * math.pi / 180).abs().clamp(0.2, 1.0));
    var south = c.lat - dLat, north = c.lat + dLat, west = c.lng - dLng, east = c.lng + dLng;
    for (final p in spots) {
      south = math.min(south, p.lat);
      north = math.max(north, p.lat);
      west = math.min(west, p.lng);
      east = math.max(east, p.lng);
    }
    if (_locationMode != _LocationMode.idle) {
      _positionSub?.cancel();
      _positionSub = null;
      _locationMode = _LocationMode.idle;
    }
    _animateCamera(CameraUpdate.newLatLngBounds(
      LatLngBounds(southwest: LatLng(south, west), northeast: LatLng(north, east)),
      24,
    ));
  }

  Future<void> _autoCenterOnUserLocation() async {
    final (pos, _) = await bestEffortPosition();
    if (!mounted || pos == null) return;
    final userPos = LatLng(pos.latitude, pos.longitude);
    if (ref.read(todaysPlanProvider)?.isActive == true) {
      // The plan's circle frames the map; following would zoom past it.
      setState(() {
        _lastKnownLatLng = userPos;
        _centeredOnDevice = true;
      });
      _fitVibeCircle(ref.read(vibeMatchesProvider));
      return;
    }
    setState(() {
      _lastKnownLatLng = userPos;
      _centeredOnDevice = true;
      _locationMode = _LocationMode.following;
    });
    _animateCamera(CameraUpdate.newLatLngZoom(userPos, 16.0));
    _startPositionStream();
  }

  void _maybeCenterOnDevice() {
    if (_resolvedPosition == null) return;
    final userPos = LatLng(_resolvedPosition!.lat, _resolvedPosition!.lng);
    if (!_centeredOnDevice) {
      _centeredOnDevice = true;
      _animateCamera(CameraUpdate.newLatLngZoom(userPos, 16.0));
    }
  }

  _LocationMode _locationMode = _LocationMode.idle;
  StreamSubscription<Position>? _positionSub;
  StreamSubscription<CompassEvent>? _compassSub;
  LatLng? _lastKnownLatLng;
  double _currentBearing = 0;
  DateTime _lastHeadingApply = DateTime.fromMillisecondsSinceEpoch(0);

  // google_maps_flutter's onCameraMoveStarted fires for programmatic camera
  // moves too (unlike flutter_map's hasGesture flag), so this flag lets us
  // tell "we just called animateCamera" apart from an actual user drag —
  // without it, every auto-follow/heading update would immediately cancel
  // itself via _onCameraMoveStarted.
  bool _isProgrammaticCamera = false;

  void _animateCamera(CameraUpdate update) {
    _isProgrammaticCamera = true;
    _mapController?.animateCamera(update);
  }

  void _updateCamera() {
    if (_lastKnownLatLng == null) return;
    final bearing = _locationMode == _LocationMode.heading ? _currentBearing : 0.0;
    _animateCamera(
      CameraUpdate.newCameraPosition(CameraPosition(target: _lastKnownLatLng!, zoom: 16, bearing: bearing)),
    );
  }

  void _startPositionStream() {
    _positionSub?.cancel();
    final defaultLoc = serverDefaultLocation;
    if (defaultLoc != null) {
      _lastKnownLatLng = LatLng(defaultLoc.lat, defaultLoc.lng);
      return;
    }
    _positionSub =
        Geolocator.getPositionStream(
          locationSettings: const LocationSettings(accuracy: LocationAccuracy.high, distanceFilter: 5),
        ).listen((pos) {
          _lastKnownLatLng = LatLng(pos.latitude, pos.longitude);
          if (_locationMode != _LocationMode.idle) _updateCamera();
        });
  }

  void _startCompassStream() {
    _compassSub?.cancel();
    _compassSub = FlutterCompass.events?.listen((event) {
      final heading = event.heading;
      if (heading == null) return;
      final now = DateTime.now();
      if (now.difference(_lastHeadingApply) < const Duration(milliseconds: 150) &&
          (heading - _currentBearing).abs() < 3) {
        return;
      }
      _lastHeadingApply = now;
      _currentBearing = heading;
      if (_locationMode == _LocationMode.heading) _updateCamera();
    });
  }

  Future<void> _onLocationButtonTap() async {
    if (_locationMode == _LocationMode.idle) {
      final (pos, result) = await bestEffortPosition();
      if (!mounted) return;
      if (pos == null) {
        if (result == DeviceLocationResult.deniedForever) {
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Location is off — enable it in Settings to center the map on you.')),
          );
        }
        return;
      }
      ref.invalidate(locationPermissionProvider);
      _lastKnownLatLng = LatLng(pos.latitude, pos.longitude);
      setState(() => _locationMode = _LocationMode.following);
      _updateCamera();
      _startPositionStream();
    } else if (_locationMode == _LocationMode.following) {
      setState(() => _locationMode = _LocationMode.heading);
      _updateCamera();
      _startCompassStream();
    } else {
      _compassSub?.cancel();
      _compassSub = null;
      setState(() => _locationMode = _LocationMode.following);
      _updateCamera();
    }
  }

  void _openLocationPickerSheet([LatLng? initialPin]) {
    showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      backgroundColor: Colors.transparent,
      builder: (ctx) => _DeveloperLocationSheet(
        initialPin: initialPin,
        currentLocationName: serverDefaultLocation?.name ?? 'Real Device Location',
        currentLat: serverDefaultLocation?.lat ?? _lastKnownLatLng?.latitude ?? kFallbackLat,
        currentLng: serverDefaultLocation?.lng ?? _lastKnownLatLng?.longitude ?? kFallbackLng,
        isOverrideActive: serverDefaultLocation != null,
        onResetGPS: () async {
          Navigator.of(ctx).pop();
          setServerDefaultLocation(null);
          ref.invalidate(devicePositionProvider);
          ref.invalidate(locationPermissionProvider);
          ref.invalidate(weatherLocationProvider);
          ref.invalidate(currentWeatherProvider);
          ref.invalidate(placesProvider);
          _startPositionStream();
          if (!mounted) return;
          ScaffoldMessenger.of(context).showSnackBar(
            const SnackBar(content: Text('Reset to real device GPS')),
          );
        },
        onSelectLocation: (name, lat, lng) async {
          Navigator.of(ctx).pop();
          final err = await ref.read(meProvider.notifier).updateDemoLocation(
            name: name,
            lat: lat,
            lng: lng,
          );
          if (!mounted) return;
          if (err != null) {
            ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text("Couldn't update the location. $err")));
          } else {
            final target = LatLng(lat, lng);
            setState(() {
              _lastKnownLatLng = target;
            });
            _animateCamera(CameraUpdate.newLatLngZoom(target, 14.5));
            ScaffoldMessenger.of(context).showSnackBar(
              SnackBar(
                content: Text('Simulated location set to $name (${lat.toStringAsFixed(4)}, ${lng.toStringAsFixed(4)})'),
                backgroundColor: SpottoColors.accent,
              ),
            );
          }
        },
      ),
    );
  }

  void _onCameraMoveStarted() {
    _positionSub?.cancel();
    _positionSub = null;
    _compassSub?.cancel();
    _compassSub = null;
    if (_locationMode != _LocationMode.idle && mounted) {
      setState(() => _locationMode = _LocationMode.idle);
    }
  }

  Set<String> _selectedCategories = {'All'};
  double _currentZoom = 15.0;
  String? _selectedPlaceId;

  List<Place> _filterPlaces(List<Place> places, Set<String> favoriteIds) {
    if (_selectedCategories.contains('All')) return places;

    return places.where((p) {
      if (_selectedCategories.contains('Deals') && p.deal.active) return true;
      if (_selectedCategories.contains('Favorites') && favoriteIds.contains(p.id)) return true;

      final cat = categoryById(p.categoryId);
      if (cat != null && _selectedCategories.contains(cat.label)) return true;

      return false;
    }).toList();
  }

  /// Map-pin vibe badge icon for [p] — the category's primary relevant
  /// dimension (see relevantVibeDimensions), or null if there's no real
  /// vibe sample yet (an unrated place shows no badge, never a guess).
  IconData? _vibeBadgeIcon(Place p) {
    if (p.vibe.sampleSize <= 0) return null;
    final dims = relevantVibeDimensions(p.categoryId);
    if (dims.isEmpty) return null;
    for (final v in data.vibes) {
      if (v.id == dims.first) return spottoIcon(v.icon);
    }
    return null;
  }

  /// The moment bar's "Something else": a preset, typed or spoken moment.
  Future<void> _somethingElse(MomentOverrideState overrideState, String time) async {
    final speech = ref.read(speechRecognizerProvider);
    final sinhala = ref.read(appLanguageProvider) == AppLanguage.si;
    final result = await showSomethingElseSheet(
      context,
      currentOverride: overrideState,
      timeSlot: time,
      speechRecognizer: speech,
      appInSinhala: sinhala,
      voiceConversation: ref.read(voiceConversationAvailableProvider),
      textSearch: ref.read(typedVibeSearchProvider),
    );
    if (!mounted || result == null) return;
    final notifier = ref.read(momentOverrideProvider.notifier);
    final plan = ref.read(todaysPlanProvider.notifier);
    if (result.startsConversation) {
      // Voice search: the places it found go on the map as numbered pins;
      // when it couldn't run, its words go to the plain search instead.
      final outcome = await showVoiceSearchSheet(
        context,
        firstUtterance: result.query ?? '',
        recognizer: speech,
        appInSinhala: sinhala,
      );
      if (!mounted || outcome == null || outcome.query.isEmpty) return;
      if (outcome.hasResults) {
        plan.chooseVoiceResults(outcome.query, outcome.matches, label: outcome.label, area: outcome.area);
      } else {
        plan.chooseCustom(outcome.query, label: outcome.label, area: outcome.area);
      }
      return;
    }
    if (result.isCleared) {
      notifier.clear();
      return;
    }
    final moment = result.moment;
    final source = result.source;
    if (moment == null || source == null) return;
    switch (source) {
      case MomentOverrideSource.preset:
        notifier.applyPreset(moment);
      // A typed or spoken request shows its matches on the map (today's
      // plan), not only as the moment card's words.
      case MomentOverrideSource.text:
      case MomentOverrideSource.voice:
        plan.chooseSearch(result.query ?? moment.title, result.searchReply);
    }
  }

  @override
  void dispose() {
    _spotlight.dispose();
    _positionSub?.cancel();
    _compassSub?.cancel();
    _mapController?.dispose();
    super.dispose();
  }

  /// Resolves a cached marker bitmap for [key], kicking off an off-screen
  /// render (via [MarkerBitmapCache]) if it isn't cached yet. Returns a
  /// same-hue placeholder for the first frame or two while the real bitmap
  /// renders, so markers never wait on a blank/missing icon.
  BitmapDescriptor _resolveBitmap({
    required String key,
    required Widget Function() build,
    required Size slotSize,
    required double placeholderHue,
    String? fallbackKey,
  }) {
    final cached = MarkerBitmapCache.instance.get(key);
    if (cached != null) return cached;
    MarkerBitmapCache.instance.render(
      context: context,
      key: key,
      widget: Center(child: build()),
      size: slotSize,
      onReady: () {
        if (mounted) setState(() {});
      },
    );
    // An animation frame that isn't rendered yet shows the frame we do have,
    // not a stock Google pin flashing in mid-pulse.
    final fallback = fallbackKey == null ? null : MarkerBitmapCache.instance.get(fallbackKey);
    return fallback ?? BitmapDescriptor.defaultMarkerWithHue(placeholderHue);
  }

  /// Asks for the map tiles of the settled view, so the map shows the
  /// spots around where it is looking at any zoom, not only the spot
  /// list's loaded pages.
  Future<void> _loadMapTiles() async {
    final controller = _mapController;
    if (controller == null) return;
    try {
      final b = await controller.getVisibleRegion();
      final zoom = await controller.getZoomLevel();
      if (!mounted) return;
      await ref.read(mapTilePlacesProvider.notifier).showView(
            south: b.southwest.latitude,
            west: b.southwest.longitude,
            north: b.northeast.latitude,
            east: b.northeast.longitude,
            zoom: zoom,
          );
    } catch (e) {
      // The list's spots still show; the next settle tries again.
      logFailure('discover: map tiles', e);
    }
  }

  /// Counts the pins inside the settled viewport as impressions. The
  /// tracker dedupes per place, so panning back and forth isn't inflated.
  Future<void> _logVisiblePins() async {
    final controller = _mapController;
    if (controller == null || _drawnPins.isEmpty) return;
    try {
      final bounds = await controller.getVisibleRegion();
      final visible = _drawnPins.entries.where((e) => bounds.contains(e.value)).map((e) => e.key).toList();
      if (!mounted) return;
      ref.read(placeEventsProvider).impressions(visible, PlaceEventSource.map);
    } catch (_) {
      // Analytics never interferes with the map.
    }
  }

  Set<Marker> _buildMapMarkers({
    required List<Place> places,
    required String time,
    required bool groupMode,
    required List<Traveler> members,
    required Set<String> favoriteIds,
    required Set<String> tripCalendarPlaceNames,
    required List<String> userInterests,
    required Map<String, LatLng> liveLocations,
    Map<String, VibeMatch> vibe = const {},
    bool vibeOnly = false,
    String bestDealLabel = 'Best deal',
  }) {
    final markers = <Marker>{};

    final filteredPlaces = _filterPlaces(places, favoriteIds);
    _drawnPins.clear();

    // 1. Places markers: a compact pin, or the name banner for the tapped place
    var hasSpotlight = false;
    for (final p in filteredPlaces) {
      if (!p.lat.isFinite || !p.lng.isFinite || (p.lat == 0 && p.lng == 0)) continue;
      // Today's plan: only the spots in the circle that fit, as % pills.
      final match = vibe[p.id];
      if (vibeOnly && match == null && _selectedPlaceId != p.id) continue;
      if (match != null) {
        _drawnPins[p.id] = LatLng(p.lat, p.lng);
        // The ranked matches never hold a sponsored spot; one that is here
        // is the plan's separate sponsored slot and carries its label.
        final sponsoredSlot = p.isSponsored;
        final key = 'vibe|${match.percent}|${match.isBestDeal}|$sponsoredSlot|$bestDealLabel';
        markers.add(Marker(
          markerId: MarkerId('place_${p.id}'),
          position: LatLng(p.lat, p.lng),
          icon: _resolveBitmap(
            key: key,
            slotSize: match.isBestDeal || sponsoredSlot ? const Size(190, 46) : const Size(76, 46),
            placeholderHue: match.isBestDeal || sponsoredSlot ? BitmapDescriptor.hueYellow : BitmapDescriptor.hueAzure,
            build: () => VibePinMarker(
              percent: match.percent,
              bestDeal: match.isBestDeal,
              bestDealLabel: bestDealLabel,
              sponsored: sponsoredSlot,
            ),
          ),
          anchor: const Offset(0.5, 1.0),
          zIndexInt: match.isBestDeal ? 120 : (sponsoredSlot ? 110 : 60 + match.percent ~/ 10),
          onTap: () {
            prefetchBusinessDrawer(ref, p.id);
            showBusinessDrawer(context, p);
          },
        ));
        continue;
      }
      // Morning / Afternoon / Evening: only places open in that slot.
      if (_selectedPlaceId != p.id && !placeShownAt(p, time)) continue;
      _drawnPins[p.id] = LatLng(p.lat, p.lng);
      final emphasized = p.bestTimes.contains(time);
      final isFavorite = favoriteIds.contains(p.id);
      final inTripCalendar =
          tripCalendarPlaceNames.contains(p.id) || tripCalendarPlaceNames.contains(p.name.toLowerCase());
      final matchesInterest = userInterests.any((style) => p.styles.contains(style));
      final isSponsoredMatch = p.isSponsored && matchesInterest;

      final color = SpottoColors.pinTones[p.color] ?? SpottoColors.accent;
      var icon = categoryIcon(p.categoryId);
      if (icon == Icons.place && categoryById(p.type) != null) {
        icon = categoryIcon(p.type);
      }
      if (icon == Icons.place && p.icon.isNotEmpty) {
        icon = spottoIcon(p.icon);
      }

      final isSelected = _selectedPlaceId == p.id;
      // The name banner opens on tap only (sponsored matches keep theirs);
      // offers and music are flagged on the pin itself instead.
      final showBanner = isSelected || isSponsoredMatch;
      final music = time == 'evening' && placeHasMusic(p);
      final spotlight = p.deal.active || music;
      final pinEmphasized = emphasized || isFavorite || matchesInterest || isSponsoredMatch;

      final BitmapDescriptor icon_;
      if (showBanner) {
        final key =
            'banner|${p.id}|${_colorKey(color)}|${icon.codePoint}|${p.name}|'
            '${p.deal.active}|$isFavorite|$inTripCalendar|$matchesInterest|$emphasized|$isSponsoredMatch';
        icon_ = _resolveBitmap(
          key: key,
          slotSize: isSponsoredMatch ? const Size(204, 80) : _kBannerSlotSize,
          placeholderHue: isSponsoredMatch ? BitmapDescriptor.hueYellow : BitmapDescriptor.hueAzure,
          build: () => SpotBannerMarker(
            name: p.name,
            color: color,
            icon: icon,
            hasDeal: p.deal.active,
            isFavorite: isFavorite,
            inTripCalendar: inTripCalendar,
            matchesInterest: matchesInterest,
            emphasized: emphasized,
            isSponsoredMatch: isSponsoredMatch,
          ),
        );
      } else {
        final vibeIcon = _vibeBadgeIcon(p);
        if (spotlight) hasSpotlight = true;
        final frame = spotlight ? _spotFrame : 1;
        String keyFor(int f) =>
            'pin|${_colorKey(color)}|${icon.codePoint}|${p.deal.active}|'
            '$pinEmphasized|${vibeIcon?.codePoint}|$music|${p.isSponsored}|$f';
        icon_ = _resolveBitmap(
          key: keyFor(frame),
          fallbackKey: spotlight ? keyFor(1) : null,
          slotSize: spotlight ? _kSpotlightPinSlotSize : _kPinSlotSize,
          placeholderHue: BitmapDescriptor.hueAzure,
          build: () => PlacePinMarker(
            color: color,
            icon: icon,
            hasDeal: p.deal.active,
            emphasized: pinEmphasized,
            vibeIcon: vibeIcon,
            isSponsored: p.isSponsored,
            music: music,
            frame: frame,
          ),
        );
      }

      markers.add(
        Marker(
          markerId: MarkerId('place_${p.id}'),
          position: LatLng(p.lat, p.lng),
          icon: icon_,
          zIndexInt: isSponsoredMatch ? 100 : (isSelected ? 50 : (spotlight ? 10 : 1)),
          anchor: const Offset(0.5, 0.5),
          onTap: () {
            prefetchBusinessDrawer(ref, p.id);
            setState(() => _selectedPlaceId = p.id);
            // The banner goes away again with the drawer.
            showBusinessDrawer(context, p).whenComplete(() {
              if (mounted && _selectedPlaceId == p.id) setState(() => _selectedPlaceId = null);
            });
          },
        ),
      );
    }
    _hasSpotlight = hasSpotlight;

    // 2. Group members markers
    if (groupMode) {
      for (final m in members) {
        final livePos = liveLocations[m.id];
        final lat = livePos?.latitude ?? m.lat;
        final lng = livePos?.longitude ?? m.lng;
        if (!lat.isFinite || !lng.isFinite || (lat == 0 && lng == 0)) continue;

        final key = 'avatar|${m.initial}|${m.color}';
        final icon = _resolveBitmap(
          key: key,
          slotSize: _kAvatarSlotSize,
          placeholderHue: BitmapDescriptor.hueViolet,
          build: () => AvatarPinMarker(initial: m.initial, color: Color(m.color)),
        );
        markers.add(
          Marker(
            markerId: MarkerId('member_${m.id}'),
            position: LatLng(lat, lng),
            icon: icon,
            anchor: const Offset(0.5, 0.5),
            onTap: () {
              ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('${m.name} · ${m.sub}')));
            },
          ),
        );
      }
    }

    // 3. User location dot marker
    if (_lastKnownLatLng != null) {
      const key = 'location_dot';
      final icon = _resolveBitmap(
        key: key,
        slotSize: _kLocationDotSlotSize,
        placeholderHue: BitmapDescriptor.hueBlue,
        build: () => const CurrentLocationDot(),
      );
      markers.add(
        Marker(
          markerId: const MarkerId('current_location'),
          position: _lastKnownLatLng!,
          icon: icon,
          anchor: const Offset(0.5, 0.5),
          zIndexInt: 1,
        ),
      );
    }

    return markers;
  }

  @override
  Widget build(BuildContext context) {
    final time = ref.watch(timeFilterProvider);
    final weatherAsync = ref.watch(currentWeatherProvider);
    // Last saved snapshot while the live one loads (or if it fails).
    final weather = weatherAsync.value ?? ref.watch(cachedWeatherProvider);
    final prefs = ref.watch(prefsProvider);
    final text = Theme.of(context).textTheme;
    final groupMode = ref.watch(groupModeProvider);
    final group = ref.watch(groupProvider);
    final members = group.members.map(Traveler.fromGroupMember).toList();
    final places = ref.watch(placesProvider);
    final favorites = ref.watch(favoritesProvider);
    final trip = ref.watch(tripProvider);
    final liveLocations = ref.watch(groupLiveLocationsProvider);
    final categories = ref.watch(categoriesProvider);

    final favoriteIds = favorites;
    final Set<String> tripCalendarPlaceNames = trip.days
        .expand((d) => d.stops)
        .map((s) => s.placeId.isNotEmpty ? s.placeId : (s.custom?.name.toLowerCase() ?? ''))
        .where((id) => id.isNotEmpty)
        .toSet();
    final userInterests = prefs?.styles ?? const <String>[];
    final me = ref.watch(meProvider);
    final isDemoEligible = (me?['demoPrivilege'] == true) ||
        (me?['role'] == 'admin') ||
        (serverDefaultLocation != null);

    ref.watch(nearbyTravellersProvider);
    ref.listen<AsyncValue<(LatLngAt, DeviceLocationResult)>>(devicePositionProvider, (_, next) {
      // Without permission this resolves to the fallback point, which isn't
      // where the user is — don't zoom in on it or share it with the group.
      final resolved = next.value;
      _resolvedPosition = resolved != null && resolved.$2 == DeviceLocationResult.granted ? resolved.$1 : null;
      if (_resolvedPosition != null) {
        if (_lastKnownLatLng == null || serverDefaultLocation != null) {
          _lastKnownLatLng = LatLng(_resolvedPosition!.lat, _resolvedPosition!.lng);
        }
      }
      if (_lastKnownLatLng != null) {
        ref.read(groupLiveLocationsProvider.notifier).sendLocation(_lastKnownLatLng!);
      }
      _maybeCenterOnDevice();
      if (next.hasValue) ref.invalidate(locationPermissionProvider);
    });

    ref.listen<Map<String, dynamic>?>(meProvider, (prev, next) {
      final wasDemo = prev?['demoPrivilege'] as bool? ?? false;
      final isDemo = next?['demoPrivilege'] as bool? ?? false;
      final prevLoc = prev?['demoLocation'] as String?;
      final nextLoc = next?['demoLocation'] as String?;
      final prevLat = prev?['demoLat'];
      final nextLat = next?['demoLat'];
      final prevLng = prev?['demoLng'];
      final nextLng = next?['demoLng'];
      final locChanged = prevLoc != nextLoc || prevLat != nextLat || prevLng != nextLng;
      if (isDemo && (!wasDemo || locChanged)) {
        final loc = serverDefaultLocation;
        if (loc != null) {
          final target = LatLng(loc.lat, loc.lng);
          _lastKnownLatLng = target;
          _animateCamera(CameraUpdate.newLatLngZoom(target, loc.zoom));
        }
      } else if (wasDemo && !isDemo) {
        _startPositionStream();
      }
    });

    final plan = ref.watch(todaysPlanProvider);
    final planActive = plan != null && plan.isActive;
    final vibe = ref.watch(vibeMatchesProvider);
    ref.listen<int>(planSheetRequestProvider, (_, _) {
      _planAsked = true;
      _openPlanSheet();
    });
    ref.listen<VibeMatches>(vibeMatchesProvider, (_, next) {
      final plan = ref.read(todaysPlanProvider);
      if (plan?.isActive != true) return;
      _fitVibeCircle(next);
      // Event log: each match shown, with its match % (deduped per place).
      final occasion = plan!.occasionId;
      for (final m in [...next.matches, ?next.sponsored]) {
        logEngineEventW(ref, EngineEventKind.impression, placeId: m.place.id, matchPercent: m.percent, data: {
          'occasion': ?occasion,
          if (identical(m, next.sponsored)) 'sponsored': true,
        });
      }
    });
    final l10n = ref.watch(l10nProvider);
    final timeLabel =
        data.timeSlots.firstWhere((t) => t.id == time, orElse: () => data.timeSlots.first).label.toLowerCase();

    // A voice search can rank places the map hasn't loaded yet; they still
    // get their numbered pin.
    final tiledPlaces = mergeMapPlaces(places, ref.watch(mapTilePlacesProvider));
    final loadedIds = {for (final p in tiledPlaces) p.id};
    final mapPlaces = planActive
        ? [
            ...tiledPlaces,
            for (final m in [...vibe.matches, ?vibe.sponsored])
              if (!loadedIds.contains(m.place.id)) m.place,
          ]
        : tiledPlaces;
    final markers = _buildMapMarkers(
      places: mapPlaces,
      time: time,
      groupMode: groupMode,
      members: members,
      favoriteIds: favoriteIds,
      tripCalendarPlaceNames: tripCalendarPlaceNames,
      userInterests: userInterests,
      liveLocations: liveLocations,
      vibe: planActive
          ? {
              for (final m in vibe.matches) m.place.id: m,
              for (final s in [?vibe.sponsored]) s.place.id: s,
            }
          : const {},
      vibeOnly: planActive && !ref.watch(vibeShowAllProvider),
      bestDealLabel: l10n.vibeBestDeal,
    );
    final showSpots = planActive && (vibe.matches.isNotEmpty || vibe.sponsored != null);
    final vibeCenter = vibe.center;
    final circles = <Circle>{
      if (planActive && vibeCenter != null)
        Circle(
          circleId: const CircleId('vibe_radius'),
          center: LatLng(vibeCenter.lat, vibeCenter.lng),
          radius: vibe.radiusKm * 1000,
          strokeWidth: 2,
          strokeColor: SpottoColors.accent.withValues(alpha: 0.7),
          fillColor: SpottoColors.accent.withValues(alpha: 0.06),
        ),
    };


    final resignedBundleId = ref.watch(resignedBundleIdProvider).value;

    // At most one sponsored slide in "For you now".
    final hiddenAds = ref.watch(hiddenAdsProvider);
    final discoverAd = (ref.watch(adsProvider(_kDiscoverAdRequest)).value ?? const <Ad>[])
        .where((a) => !hiddenAds.contains(a.campaignId))
        .firstOrNull;

    final topInset = MediaQuery.paddingOf(context).top;
    final scrimStop = (topInset / (topInset + 28)).clamp(0.01, 0.99);

    // Dark status bar icons: the scrim below keeps the clock and battery on a
    // light surface whatever the map is showing underneath.
    return AnnotatedRegion<SystemUiOverlayStyle>(
      value: SystemUiOverlayStyle.dark,
      child: Stack(
      fit: StackFit.expand,
      children: [
        // Styled map background while native tiles initialize
        const ColoredBox(color: Color(0xFFF5F1E8)),

        // Interactive Google Maps engine
        GoogleMap(
          initialCameraPosition: const CameraPosition(target: _kDefaultMapCenter, zoom: _kDefaultMapZoom),
          minMaxZoomPreference: const MinMaxZoomPreference(3, 19),
          style: _mapStyle,
          markers: markers,
          circles: circles,
          myLocationEnabled: false,
          myLocationButtonEnabled: false,
          zoomControlsEnabled: false,
          mapToolbarEnabled: false,
          compassEnabled: false,
          onMapCreated: (controller) {
            _mapController = controller;
            _loadMapTiles();
          },
          onCameraMoveStarted: () {
            if (_isProgrammaticCamera) return;
            _onCameraMoveStarted();
          },
          onCameraMove: (position) {
            _cameraTarget = position.target;
            if ((position.zoom - _currentZoom).abs() > 0.3) {
              setState(() => _currentZoom = position.zoom);
            }
          },
          onCameraIdle: () {
            _isProgrammaticCamera = false;
            _logVisiblePins();
            _loadMapTiles();
            // Without the device's location, the plan's circle sits where
            // the map is looking.
            final t = _cameraTarget;
            if (t != null) ref.read(mapCenterProvider.notifier).set((lat: t.latitude, lng: t.longitude));
          },
          onLongPress: isDemoEligible ? (latLng) => _openLocationPickerSheet(latLng) : null,
        ),

        // time-of-day lighting overlay
        IgnorePointer(
          child: AnimatedContainer(
            duration: const Duration(milliseconds: 700),
            decoration: BoxDecoration(gradient: _lighting(time)),
          ),
        ),

        // Status bar scrim: the map stays full-bleed behind the notch /
        // Dynamic Island, but fades into the paper colour there so markers
        // don't collide with the clock.
        Positioned(
          top: 0,
          left: 0,
          right: 0,
          height: topInset + 28,
          child: IgnorePointer(
            child: DecoratedBox(
              decoration: BoxDecoration(
                gradient: LinearGradient(
                  begin: Alignment.topCenter,
                  end: Alignment.bottomCenter,
                  stops: [0, scrimStop, 1],
                  colors: const [Color(0xFFF5F1E8), Color(0xE6F5F1E8), Color(0x00F5F1E8)],
                ),
              ),
            ),
          ),
        ),

        // top: one search pill and the avatar, then the weather chip and the
        // map tools (filter, crew)
        SafeArea(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
            // On a tablet the controls keep their phone width at the left,
            // so the map stays in view rather than under a stretched bar.
            child: Align(
              alignment: Alignment.topLeft,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: _kPanelMaxWidth),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Expanded(
                          child: PressScale(
                            key: const Key('discover_search_pill'),
                            scale: 0.98,
                            onTap: () => context.push('/t/search'),
                            child: Container(
                              height: 48,
                              padding: const EdgeInsets.symmetric(horizontal: 16),
                              decoration: BoxDecoration(
                                color: Colors.white,
                                borderRadius: BorderRadius.circular(999),
                                boxShadow: const [
                                  BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4)),
                                ],
                              ),
                              child: Row(
                                children: [
                                  const Icon(Icons.search_rounded, size: 20, color: SpottoColors.muted),
                                  const SizedBox(width: 10),
                                  Expanded(
                                    child: Text(
                                      'Search places, guides, stories…',
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: text.bodyMedium?.copyWith(color: SpottoColors.muted),
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                        ),
                        const SizedBox(width: 10),
                        PressScale(
                          scale: 0.95,
                          onTap: () => context.push('/t/profile'),
                          child: Container(
                            width: 44,
                            height: 44,
                            alignment: Alignment.center,
                            decoration: BoxDecoration(
                              gradient: const LinearGradient(
                                begin: Alignment.topLeft,
                                end: Alignment.bottomRight,
                                colors: [SpottoColors.accent, SpottoColors.accent2],
                              ),
                              shape: BoxShape.circle,
                              border: Border.all(color: Colors.white, width: 2.5),
                              boxShadow: const [
                                BoxShadow(color: SpottoColors.inkShadow, blurRadius: 10, offset: Offset(0, 3)),
                              ],
                            ),
                            child: Text(
                              _myInitial(ref),
                              style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: Colors.white),
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 8 - kMapChipTapPadding),
                    Row(
                      children: [
                        _MapChip(
                          key: const Key('discover_weather_chip'),
                          onTap: () => context.push('/t/weather'),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(spottoIcon(weather?.now.icon ?? 'Sun'), size: 16, color: SpottoColors.sun),
                              // Current weather only. It used to add the selected
                              // Morning/Afternoon/Evening slot, so the chip changed
                              // when the map filter below was tapped. With no
                              // reading yet (loading, or retrying after a failed
                              // call) it shows the icon alone, not "--°".
                              if (weather != null) ...[
                                const SizedBox(width: 6),
                                Text(
                                  '${weather.now.temp.round()}°',
                                  key: const Key('discover_weather_temp'),
                                  style: text.labelMedium?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w700),
                                ),
                              ],
                            ],
                          ),
                        ),
                        const Spacer(),
                        _MapChip(
                          key: const Key('discover_filter_button'),
                          tooltip: 'Filter the map',
                          active: !_selectedCategories.contains('All'),
                          onTap: () async {
                            final newSelection = await showCategoriesSheet(
                              context,
                              selectedCategories: _selectedCategories,
                              availableCategories: categories,
                            );
                            if (newSelection != null && mounted) {
                              setState(() => _selectedCategories = newSelection);
                            }
                          },
                          child: Icon(
                            Icons.tune_rounded,
                            size: 18,
                            color: _selectedCategories.contains('All') ? SpottoColors.accent : Colors.white,
                          ),
                        ),
                        const SizedBox(width: 8 - 2 * kMapChipTapPadding),
                        _MapChip(
                          key: const Key('discover_crew_button'),
                          tooltip: groupMode ? 'Crew: ${group.name}' : 'Explore with your crew',
                          active: groupMode,
                          onTap: () {
                            if (!groupMode) {
                              ref.read(groupModeProvider.notifier).state = true;
                            }
                            showGroupSheet(context);
                          },
                          onLongPress: groupMode ? () => ref.read(groupModeProvider.notifier).state = false : null,
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(Icons.group_outlined, size: 18, color: groupMode ? Colors.white : SpottoColors.accent),
                              if (groupMode) ...[
                                const SizedBox(width: 4),
                                Text(
                                  '${members.length + 1}',
                                  style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w800, color: Colors.white),
                                ),
                              ],
                            ],
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 8),
                    PlanChipsRow(onOpenSheet: _openPlanSheet),
                    if (isDemoEligible) ...[
                      const SizedBox(height: 8),
                      _DeveloperLocationBanner(
                        locationName: serverDefaultLocation?.name ?? 'Real Device Location',
                        lat: serverDefaultLocation?.lat ?? _lastKnownLatLng?.latitude ?? kFallbackLat,
                        lng: serverDefaultLocation?.lng ?? _lastKnownLatLng?.longitude ?? kFallbackLng,
                        isOverrideActive: serverDefaultLocation != null,
                        onTap: () => _openLocationPickerSheet(),
                      ),
                    ],
                    if (resignedBundleId != null && !_bundleNoticeDismissed) ...[
                      const SizedBox(height: 8),
                      _ResignedBundleNotice(
                        bundleId: resignedBundleId,
                        onDismiss: () => setState(() => _bundleNoticeDismissed = true),
                      ),
                    ],
                  ],
                ),
              ),
            ),
          ),
        ),

        // Location / compass button
        Positioned(
          right: 16,
          bottom: 172 + (showSpots ? VibeSpotStrip.height + 10 : 0),
          child: _LocationCompassButton(mode: _locationMode, onTap: _onLocationButtonTap),
        ),

        // bottom: one swipeable "For you now" card and the time switch
        Positioned(
          left: 16,
          right: 16,
          bottom: 16,
          child: Align(
            alignment: Alignment.bottomLeft,
            child: ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: _kPanelMaxWidth),
              child: Column(
                children: [
                  // Today's matches, side by side with their match %.
                  if (showSpots) ...[
                    VibeSpotStrip(
                      onOpenPlace: (p) {
                        prefetchBusinessDrawer(ref, p.id);
                        showBusinessDrawer(context, p);
                      },
                    ),
                    const SizedBox(height: 10),
                  ],
                  ForYouCard(
                    slides: [
                      // With today's plan on, its matches take the first slide;
                      // the rest of the card (events, quests, ads...) stays.
                      if (planActive)
                        VibeSummarySlide(
                          key: const Key('discover_vibe_slide'),
                          timeLabel: timeLabel,
                          onTap: () => showVibeMatchesSheet(
                            context,
                            timeLabel: timeLabel,
                            onChangePlan: _openPlanSheet,
                            onOpenPlace: (p) {
                              prefetchBusinessDrawer(ref, p.id);
                              showBusinessDrawer(context, p);
                            },
                          ),
                        )
                      else
                      Builder(
                        builder: (context) {
                          final predictedMoments = ref.watch(predictedMomentsProvider);
                          final overrideState = ref.watch(momentOverrideProvider);
                          final activeMoment = overrideState.activeMoment ??
                              (predictedMoments.isNotEmpty
                                  ? predictedMoments.first
                                  : Moment(
                                      id: 'explore_nearby',
                                      title: 'Explore Nearby',
                                      subtitle: 'Curated spots nearby',
                                      areaId: '',
                                      bestTimeSlots: [time],
                                      relevanceScore: 0.5,
                                    ));
                          return Column(
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              MomentBar(
                                activeMoment: activeMoment,
                                alternatives: const [],
                                isOverridden: overrideState.hasOverride,
                                onSelectMoment: (m) => ref.read(momentOverrideProvider.notifier).applyPreset(m),
                                onClearOverride: () => ref.read(momentOverrideProvider.notifier).clear(),
                                onSomethingElse: () => _somethingElse(overrideState, time),
                              ),
                              // Just-now chips (3 hours, ✕ to cancel) and the
                              // "make it your usual?" banner (override_memory.dart).
                              const JustNowOverrideChips(),
                              const OverrideSuggestionBanner(),
                            ],
                          );
                        },
                      ),
                      // Skipped onboarding questions: second, so results
                      // always come first (spec principle 1).
                      if (ref.watch(finishVibeCardVisibleProvider)) const FinishVibeSlide(key: Key('discover_finish_vibe')),
                      if (discoverAd != null) AdTile(key: ValueKey('discover_ad_${discoverAd.campaignId}'), ad: discoverAd, compact: true),
                      // Hidden until a real event exists nearby; no placeholder.
                      if (ref.watch(nearbyEventsAvailableProvider))
                      ForYouSlide(
                        key: const Key('discover_events_entry'),
                        icon: Icons.celebration_outlined,
                        title: 'Events nearby',
                        subtitle: 'Live nights, pop-ups & cultural gatherings',
                        onTap: () => EventsSheet.show(context, (p) => showBusinessDrawer(context, p)),
                      ),
                      const _QuestChip(),
                      ForYouSlide(
                        key: const Key('discover_experiences_entry'),
                        icon: Icons.explore_outlined,
                        title: ref.watch(l10nProvider).experiencesTitle,
                        subtitle: ref.watch(l10nProvider).experiencesEntrySubtitle,
                        onTap: () => context.push('/t/experiences'),
                      ),
                    ],
                  ),
                  const SizedBox(height: 8),
                  Container(
                    padding: const EdgeInsets.all(4),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(999),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: Row(
                      children: [
                        for (final t in data.timeSlots)
                          Expanded(
                            child: PressScale(
                              onTap: () => ref.read(timeFilterProvider.notifier).state = t.id,
                              child: AnimatedContainer(
                                duration: const Duration(milliseconds: 200),
                                padding: const EdgeInsets.symmetric(vertical: 7),
                                decoration: BoxDecoration(
                                  color: time == t.id ? SpottoColors.accent : Colors.transparent,
                                  borderRadius: BorderRadius.circular(999),
                                ),
                                child: Row(
                                  mainAxisAlignment: MainAxisAlignment.center,
                                  children: [
                                    Icon(
                                      spottoIcon(t.icon),
                                      size: 15,
                                      color: time == t.id ? Colors.white : SpottoColors.muted,
                                    ),
                                    const SizedBox(width: 5),
                                    Text(
                                      t.label,
                                      style: text.labelSmall?.copyWith(
                                        color: time == t.id ? Colors.white : SpottoColors.muted,
                                        fontWeight: FontWeight.w700,
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ],
      ),
    );
  }

  LinearGradient _lighting(String time) => switch (time) {
    'morning' => LinearGradient(
      begin: Alignment.topRight,
      end: Alignment.bottomLeft,
      colors: [
        const Color(0xFFFFE0A6).withValues(alpha: 0.35),
        const Color(0xFFFFEECD).withValues(alpha: 0.08),
        Colors.transparent,
      ],
    ),
    'evening' => LinearGradient(
      begin: Alignment.topCenter,
      end: Alignment.bottomCenter,
      colors: [
        const Color(0xFFFF9646).withValues(alpha: 0.42),
        const Color(0xFFFF5E78).withValues(alpha: 0.22),
        const Color(0xFF46285A).withValues(alpha: 0.34),
        const Color(0xFF231637).withValues(alpha: 0.45),
      ],
    ),
    _ => LinearGradient(
      begin: Alignment.topCenter,
      end: Alignment.bottomCenter,
      colors: [Colors.white.withValues(alpha: 0.16), Colors.transparent],
    ),
  };

}

const AdRequest _kDiscoverAdRequest = (placement: AdPlacement.discover, q: '', limit: 1);

/// A small round-ended button floating on the map.
class _MapChip extends StatelessWidget {
  const _MapChip({super.key, required this.child, required this.onTap, this.onLongPress, this.tooltip, this.active = false});
  final Widget child;
  final VoidCallback onTap;
  final VoidCallback? onLongPress;
  final String? tooltip;
  final bool active;

  @override
  Widget build(BuildContext context) {
    final chip = GestureDetector(
      onLongPress: onLongPress,
      child: PressScale(
        scale: 0.95,
        onTap: onTap,
        // The chip stays 38pt, but the 3pt of padding around it is tappable
        // too, so the finger target is 44pt (iPhone and Android guidance).
        child: Padding(
          padding: const EdgeInsets.all(kMapChipTapPadding),
          child: Container(
            height: 38,
            constraints: const BoxConstraints(minWidth: 38),
            padding: const EdgeInsets.symmetric(horizontal: 11),
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: active ? SpottoColors.accent : Colors.white,
              borderRadius: BorderRadius.circular(999),
              boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 10, offset: Offset(0, 3))],
            ),
            child: child,
          ),
        ),
      ),
    );
    final t = tooltip;
    return t == null ? chip : Tooltip(message: t, child: chip);
  }
}

class _LocationCompassButton extends StatelessWidget {
  const _LocationCompassButton({required this.mode, required this.onTap});

  final _LocationMode mode;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final active = mode != _LocationMode.idle;
    final icon = switch (mode) {
      _LocationMode.idle => Icons.near_me_outlined,
      _LocationMode.following => Icons.my_location,
      _LocationMode.heading => Icons.explore,
    };
    final label = switch (mode) {
      _LocationMode.idle => kLocationButtonIdle,
      _LocationMode.following => kLocationButtonFollowing,
      _LocationMode.heading => kLocationButtonHeading,
    };
    return Tooltip(
      message: label,
      child: Semantics(
        button: true,
        child: PressScale(
          scale: 0.9,
          onTap: onTap,
          child: Container(
            width: 46,
            height: 46,
            alignment: Alignment.center,
            decoration: BoxDecoration(
              color: active ? SpottoColors.accent : Colors.white,
              shape: BoxShape.circle,
              boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
            ),
            child: Icon(icon, size: 22, color: active ? Colors.white : SpottoColors.ink),
          ),
        ),
      ),
    );
  }
}

/// What the location button does next, shown on long press and read out by
/// screen readers, so its three icons explain themselves.
/// Tappable padding around each 38pt map chip, making a 44pt target.
const double kMapChipTapPadding = 3;

const kLocationButtonIdle = 'Show where I am';
const kLocationButtonFollowing = 'Following you. Tap for compass';
const kLocationButtonHeading = 'Compass on. Tap to stop';

class _QuestChip extends ConsumerWidget {
  const _QuestChip();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final questAsync = ref.watch(dailyQuestProvider);
    final quest = questAsync.value ?? ref.watch(cachedQuestProvider) ?? kDefaultQuest;

    final done = quest.progress.clamp(0, quest.goal < 0 ? 0 : quest.goal);
    final complete = quest.isComplete;
    final goal = quest.goal;

    return PressScale(
      scale: 0.98,
      onTap: () => showQuestSheet(context),
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
        decoration: BoxDecoration(
          color: complete ? SpottoColors.ink : Colors.white,
          borderRadius: BorderRadius.circular(18),
          boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
        ),
        child: Row(
          children: [
            Icon(complete ? Icons.emoji_events : Icons.explore, size: 18, color: SpottoColors.sun),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    complete ? '${quest.rewardDescription} unlocked!' : 'Daily quest · visit $goal spots',
                    style: TextStyle(
                      fontSize: 12.5,
                      fontWeight: FontWeight.w800,
                      color: complete ? Colors.white : SpottoColors.ink,
                    ),
                  ),
                  const SizedBox(height: 4),
                  ClipRRect(
                    borderRadius: BorderRadius.circular(999),
                    child: Container(
                      height: 5,
                      color: complete ? Colors.white.withValues(alpha: 0.25) : SpottoColors.ink.withValues(alpha: 0.08),
                      child: AnimatedFractionallySizedBox(
                        duration: const Duration(milliseconds: 400),
                        alignment: Alignment.centerLeft,
                        widthFactor: goal > 0 ? done / goal : 0,
                        child: Container(color: SpottoColors.sun),
                      ),
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(width: 10),
            Text(
              '$done/$goal',
              style: TextStyle(
                fontSize: 12.5,
                fontWeight: FontWeight.w800,
                color: complete ? SpottoColors.sun : SpottoColors.muted,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Shown on iOS installs that were re-signed under a different bundle ID,
/// where the Maps key restriction blocks tiles. See maps_bundle_check.dart.
class _ResignedBundleNotice extends StatelessWidget {
  const _ResignedBundleNotice({required this.bundleId, required this.onDismiss});

  final String bundleId;
  final VoidCallback onDismiss;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.fromLTRB(14, 10, 4, 10),
      decoration: BoxDecoration(
        color: const Color(0xFFFFF4D6),
        borderRadius: BorderRadius.circular(16),
        boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Padding(
            padding: EdgeInsets.only(top: 2),
            child: Icon(Icons.map_outlined, size: 18, color: Color(0xFF8A6410)),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text('Sideloaded build', style: text.labelLarge),
                const SizedBox(height: 2),
                Text(
                  "This install runs as $bundleId. If the map is blank, add that bundle ID to the Maps key's iOS restriction. Dismiss this once the map loads.",
                  style: text.bodySmall,
                ),
                TextButton(
                  style: TextButton.styleFrom(padding: EdgeInsets.zero, minimumSize: const Size(0, 32)),
                  onPressed: () async {
                    await Clipboard.setData(ClipboardData(text: bundleId));
                    if (!context.mounted) return;
                    ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Bundle ID copied')));
                  },
                  child: const Text('Copy bundle ID', style: TextStyle(fontWeight: FontWeight.w800)),
                ),
              ],
            ),
          ),
          IconButton(
            tooltip: 'Dismiss',
            icon: const Icon(Icons.close, size: 18, color: SpottoColors.muted),
            onPressed: onDismiss,
          ),
        ],
      ),
    );
  }
}

class _DeveloperLocationBanner extends StatelessWidget {
  const _DeveloperLocationBanner({
    required this.locationName,
    required this.lat,
    required this.lng,
    required this.isOverrideActive,
    required this.onTap,
  });

  final String locationName;
  final double lat;
  final double lng;
  final bool isOverrideActive;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return PressScale(
      scale: 0.98,
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
        decoration: BoxDecoration(
          color: const Color(0xFF0F3D38),
          borderRadius: BorderRadius.circular(14),
          boxShadow: const [
            BoxShadow(
              color: SpottoColors.inkShadow,
              blurRadius: 10,
              offset: Offset(0, 3),
            ),
          ],
        ),
        child: Row(
          children: [
            Container(
              width: 8,
              height: 8,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: isOverrideActive ? const Color(0xFF4ADE80) : Colors.amberAccent,
              ),
            ),
            const SizedBox(width: 8),
            const Icon(Icons.gps_fixed, size: 16, color: Colors.white70),
            const SizedBox(width: 8),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Row(
                    children: [
                      Text(
                        isOverrideActive ? 'SIMULATED LOCATION' : 'REAL GPS (DEV MODE)',
                        style: const TextStyle(
                          fontSize: 10,
                          fontWeight: FontWeight.w700,
                          letterSpacing: 0.6,
                          color: Color(0xFF94D2BD),
                        ),
                      ),
                    ],
                  ),
                  Text(
                    '$locationName (${lat.toStringAsFixed(3)}, ${lng.toStringAsFixed(3)})',
                    style: const TextStyle(
                      fontSize: 13,
                      fontWeight: FontWeight.w600,
                      color: Colors.white,
                    ),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                  ),
                ],
              ),
            ),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
              decoration: BoxDecoration(
                color: Colors.white.withValues(alpha: 0.15),
                borderRadius: BorderRadius.circular(12),
              ),
              child: const Text(
                'Change ▾',
                style: TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w600,
                  color: Colors.white,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _DeveloperLocationSheet extends StatefulWidget {
  const _DeveloperLocationSheet({
    this.initialPin,
    required this.currentLocationName,
    required this.currentLat,
    required this.currentLng,
    required this.isOverrideActive,
    required this.onSelectLocation,
    required this.onResetGPS,
  });

  final LatLng? initialPin;
  final String currentLocationName;
  final double currentLat;
  final double currentLng;
  final bool isOverrideActive;
  final void Function(String name, double lat, double lng) onSelectLocation;
  final VoidCallback onResetGPS;

  @override
  State<_DeveloperLocationSheet> createState() => _DeveloperLocationSheetState();
}

class _DeveloperLocationSheetState extends State<_DeveloperLocationSheet> with RequiredFields {
  late final TextEditingController _latController;
  late final TextEditingController _lngController;
  late final TextEditingController _nameController;

  @override
  void initState() {
    super.initState();
    final initLat = widget.initialPin?.latitude ?? widget.currentLat;
    final initLng = widget.initialPin?.longitude ?? widget.currentLng;
    final initName = widget.initialPin != null
        ? 'Map Pin (${initLat.toStringAsFixed(3)}, ${initLng.toStringAsFixed(3)})'
        : widget.currentLocationName;
    _latController = TextEditingController(text: initLat.toStringAsFixed(4));
    _lngController = TextEditingController(text: initLng.toStringAsFixed(4));
    _nameController = TextEditingController(text: initName);
  }

  @override
  void dispose() {
    _latController.dispose();
    _lngController.dispose();
    _nameController.dispose();
    super.dispose();
  }

  String? _coordRule(String field) {
    final isLat = field == 'lat';
    final raw = (isLat ? _latController : _lngController).text.trim();
    final v = double.tryParse(raw);
    final max = isLat ? 90 : 180;
    if (raw.isEmpty) return isLat ? 'Enter a latitude' : 'Enter a longitude';
    if (v == null || v < -max || v > max) return '${isLat ? 'Latitude' : 'Longitude'} must be between -$max and $max';
    return null;
  }

  void _applyCustomCoords() {
    if (!checkRequired({'lat': _coordRule('lat'), 'lng': _coordRule('lng')})) return;
    final lat = double.parse(_latController.text.trim());
    final lng = double.parse(_lngController.text.trim());
    final name = _nameController.text.trim().isNotEmpty
        ? _nameController.text.trim()
        : 'Custom (${lat.toStringAsFixed(3)}, ${lng.toStringAsFixed(3)})';
    widget.onSelectLocation(name, lat, lng);
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;

    return Container(
      constraints: BoxConstraints(maxHeight: MediaQuery.of(context).size.height * 0.85),
      decoration: const BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          const SheetHandle(margin: EdgeInsets.only(top: 10, bottom: 8)),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 8),
            child: Row(
              children: [
                Container(
                  padding: const EdgeInsets.all(8),
                  decoration: BoxDecoration(
                    color: SpottoColors.accent.withValues(alpha: 0.1),
                    borderRadius: BorderRadius.circular(10),
                  ),
                  child: const Icon(Icons.developer_mode, color: SpottoColors.accent, size: 22),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Text('Location Simulator', style: text.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
                          const SizedBox(width: 8),
                          Container(
                            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                            decoration: BoxDecoration(
                              color: const Color(0xFF0F3D38),
                              borderRadius: BorderRadius.circular(6),
                            ),
                            child: const Text(
                              'DEV MODE',
                              style: TextStyle(color: Color(0xFF4ADE80), fontSize: 9, fontWeight: FontWeight.w800),
                            ),
                          ),
                        ],
                      ),
                      Text(
                        'Simulate any location without GPS spoofing',
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                      ),
                    ],
                  ),
                ),
                IconButton(
                  tooltip: 'Close',
                  icon: const Icon(Icons.close, color: SpottoColors.muted),
                  onPressed: () => Navigator.of(context).pop(),
                ),
              ],
            ),
          ),
          const Divider(height: 1),
          Expanded(
            child: ListView(
              padding: const EdgeInsets.fromLTRB(20, 12, 20, 24),
              children: [
                if (widget.initialPin != null) ...[
                  Container(
                    padding: const EdgeInsets.all(14),
                    decoration: BoxDecoration(
                      color: const Color(0xFFE8F5E9),
                      border: Border.all(color: const Color(0xFF81C784)),
                      borderRadius: BorderRadius.circular(14),
                    ),
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Row(
                          children: const [
                            Icon(Icons.touch_app, size: 18, color: Color(0xFF2E7D32)),
                            SizedBox(width: 8),
                            Text(
                              'Point Selected on Map',
                              style: TextStyle(fontWeight: FontWeight.w800, color: Color(0xFF2E7D32), fontSize: 13),
                            ),
                          ],
                        ),
                        const SizedBox(height: 6),
                        Text(
                          '${widget.initialPin!.latitude.toStringAsFixed(5)}, ${widget.initialPin!.longitude.toStringAsFixed(5)}',
                          style: const TextStyle(fontWeight: FontWeight.w600, fontSize: 14),
                        ),
                        const SizedBox(height: 10),
                        ElevatedButton.icon(
                          style: ElevatedButton.styleFrom(
                            backgroundColor: const Color(0xFF2E7D32),
                            foregroundColor: Colors.white,
                            shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
                            minimumSize: const Size.fromHeight(40),
                          ),
                          onPressed: () => widget.onSelectLocation(
                            'Map Pin (${widget.initialPin!.latitude.toStringAsFixed(3)}, ${widget.initialPin!.longitude.toStringAsFixed(3)})',
                            widget.initialPin!.latitude,
                            widget.initialPin!.longitude,
                          ),
                          icon: const Icon(Icons.check, size: 16),
                          label: const Text('Move Location to this Point', style: TextStyle(fontWeight: FontWeight.bold)),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(height: 16),
                ],

                Text('Sri Lanka Presets', style: text.labelLarge?.copyWith(fontWeight: FontWeight.w800)),
                const SizedBox(height: 6),
                Text(
                  'Tap any hub to instantly teleport your app session there:',
                  style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                ),
                const SizedBox(height: 10),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    for (final loc in sriLankaWeatherLocations())
                      ActionChip(
                        avatar: loc.name.toLowerCase() == widget.currentLocationName.toLowerCase()
                            ? const Icon(Icons.check_circle, size: 16, color: SpottoColors.accent)
                            : const Icon(Icons.location_on_outlined, size: 16, color: SpottoColors.muted),
                        backgroundColor: loc.name.toLowerCase() == widget.currentLocationName.toLowerCase()
                            ? SpottoColors.accent.withValues(alpha: 0.12)
                            : const Color(0xFFF3F4F6),
                        label: Text(
                          loc.name,
                          style: TextStyle(
                            fontWeight: loc.name.toLowerCase() == widget.currentLocationName.toLowerCase()
                                ? FontWeight.w800
                                : FontWeight.w600,
                            color: loc.name.toLowerCase() == widget.currentLocationName.toLowerCase()
                                ? SpottoColors.accent
                                : Colors.black87,
                            fontSize: 12,
                          ),
                        ),
                        onPressed: () => widget.onSelectLocation(loc.name, loc.lat, loc.lng),
                      ),
                  ],
                ),
                const SizedBox(height: 24),

                Text('Custom Coordinates', style: text.labelLarge?.copyWith(fontWeight: FontWeight.w800)),
                const SizedBox(height: 6),
                Text('Or enter exact latitude & longitude anywhere on Earth:',
                    style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                const SizedBox(height: 10),
                Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Expanded(
                      child: FieldGlow(
                        key: fieldKey('lat'),
                        error: hasFieldError('lat'),
                        message: fieldError('lat'),
                        radius: 10,
                        child: TextField(
                        controller: _latController,
                        keyboardType: const TextInputType.numberWithOptions(decimal: true, signed: true),
                        onChanged: (_) => recheckField('lat', _coordRule('lat')),
                        decoration: InputDecoration(
                          error: inputError(hasFieldError('lat')),
                          labelText: 'Latitude',
                          hintText: 'e.g. 6.6828',
                          isDense: true,
                          border: OutlineInputBorder(borderRadius: BorderRadius.circular(10)),
                        ),
                      ),
                      ),
                    ),
                    const SizedBox(width: 10),
                    Expanded(
                      child: FieldGlow(
                        key: fieldKey('lng'),
                        error: hasFieldError('lng'),
                        message: fieldError('lng'),
                        radius: 10,
                        child: TextField(
                        controller: _lngController,
                        keyboardType: const TextInputType.numberWithOptions(decimal: true, signed: true),
                        onChanged: (_) => recheckField('lng', _coordRule('lng')),
                        decoration: InputDecoration(
                          error: inputError(hasFieldError('lng')),
                          labelText: 'Longitude',
                          hintText: 'e.g. 80.3992',
                          isDense: true,
                          border: OutlineInputBorder(borderRadius: BorderRadius.circular(10)),
                        ),
                      ),
                      ),
                    ),
                  ],
                ),
                const SizedBox(height: 10),
                TextField(
                  controller: _nameController,
                  decoration: InputDecoration(
                    labelText: 'Label Name (Optional)',
                    hintText: 'e.g. Ratnapura Gem Market',
                    isDense: true,
                    border: OutlineInputBorder(borderRadius: BorderRadius.circular(10)),
                  ),
                ),
                const SizedBox(height: 12),
                ElevatedButton.icon(
                  style: ElevatedButton.styleFrom(
                    backgroundColor: SpottoColors.accent,
                    foregroundColor: Colors.white,
                    shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
                    minimumSize: const Size.fromHeight(42),
                  ),
                  onPressed: _applyCustomCoords,
                  icon: const Icon(Icons.send_rounded, size: 16),
                  label: const Text('Apply Custom Coordinates', style: TextStyle(fontWeight: FontWeight.bold)),
                ),
                const SizedBox(height: 20),

                if (widget.isOverrideActive) ...[
                  OutlinedButton.icon(
                    style: OutlinedButton.styleFrom(
                      foregroundColor: Colors.red.shade700,
                      side: BorderSide(color: Colors.red.shade300),
                      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(10)),
                      minimumSize: const Size.fromHeight(42),
                    ),
                    onPressed: widget.onResetGPS,
                    icon: const Icon(Icons.refresh, size: 16),
                    label: const Text('Reset to Real Device GPS', style: TextStyle(fontWeight: FontWeight.bold)),
                  ),
                  const SizedBox(height: 16),
                ],

                Container(
                  padding: const EdgeInsets.all(12),
                  decoration: BoxDecoration(
                    color: const Color(0xFFF9FAFB),
                    borderRadius: BorderRadius.circular(10),
                    border: Border.all(color: const Color(0xFFE5E7EB)),
                  ),
                  child: Row(
                    children: [
                      const Icon(Icons.tips_and_updates_outlined, size: 18, color: Colors.amber),
                      const SizedBox(width: 8),
                      Expanded(
                        child: Text(
                          'Tip: Long-press anywhere on the map to jump your simulated position directly to that spot.',
                          style: text.bodySmall?.copyWith(color: Colors.black87),
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
