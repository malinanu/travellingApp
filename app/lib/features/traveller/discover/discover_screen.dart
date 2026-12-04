// Discover tab: interactive map with spot popup banners, user-interest & trip
// calendar prioritization, Google Places search, and auto-centering on launch.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show Clipboard, ClipboardData, SystemUiOverlayStyle, rootBundle;
import 'package:flutter_compass/flutter_compass.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:geolocator/geolocator.dart';
import 'package:go_router/go_router.dart';
import 'package:google_maps_flutter/google_maps_flutter.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core_engine/core_engine.dart';
import 'events_sheet.dart';
import '../../../core/utils/required_fields.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/api/google_places_service.dart';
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
import '../../../data/repositories/repositories.dart';
import '../../../data/vendor_categories.dart';
import '../group/group_sheet.dart';
import '../group/group_ws_provider.dart';
import 'categories_sheet.dart';
import 'quest_sheet.dart';
import '../place_detail/business_drawer.dart';
import '../weather/activity_rules.dart';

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
  final name = ref.watch(meProvider)?['name'] as String?;
  return name != null && name.isNotEmpty ? name[0].toUpperCase() : '?';
}

class DiscoverScreen extends ConsumerStatefulWidget {
  const DiscoverScreen({super.key});

  @override
  ConsumerState<DiscoverScreen> createState() => _DiscoverScreenState();
}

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

  @override
  void initState() {
    super.initState();
    rootBundle.loadString('assets/map/map_style.json').then((style) {
      if (mounted) setState(() => _mapStyle = style);
    });
    // Auto-center on user's current location on app launch as soon as GPS resolves
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _autoCenterOnUserLocation();
    });
  }

  Future<void> _autoCenterOnUserLocation() async {
    final (pos, _) = await bestEffortPosition();
    if (!mounted || pos == null) return;
    final userPos = LatLng(pos.latitude, pos.longitude);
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
            ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text('Failed to update location: $err')));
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

  final _searchController = TextEditingController();
  String _searchQuery = '';
  List<GooglePlacesSearchResult> _googleResults = [];
  bool _isSearchingGoogle = false;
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

  void _onSearchQueryChanged(String query) async {
    setState(() => _searchQuery = query);
    if (query.trim().length >= 2) {
      setState(() => _isSearchingGoogle = true);
      final placesService = ref.read(googlePlacesServiceProvider);
      final results = await placesService.search(
        query,
        lat: _lastKnownLatLng?.latitude ?? kFallbackLat,
        lng: _lastKnownLatLng?.longitude ?? kFallbackLng,
      );
      if (mounted && _searchQuery == query) {
        setState(() {
          _googleResults = results;
          _isSearchingGoogle = false;
        });
      }
    } else {
      setState(() => _googleResults = []);
    }
  }

  @override
  void dispose() {
    _spotlight.dispose();
    _searchController.dispose();
    _positionSub?.cancel();
    _compassSub?.cancel();
    _mapController?.dispose();
    super.dispose();
  }

  List<Place> _searchResults(List<Place> localPlaces) {
    final q = _searchQuery.trim().toLowerCase();
    if (q.isEmpty) return const [];
    return localPlaces
        .where(
          (p) =>
              p.name.toLowerCase().contains(q) ||
              p.type.toLowerCase().contains(q) ||
              p.region.toLowerCase().contains(q),
        )
        .take(5)
        .toList();
  }

  void _selectSearchResult(Place p) {
    FocusScope.of(context).unfocus();
    setState(() {
      _searchQuery = '';
      _searchController.clear();
      _googleResults = [];
      // Selected, so its pin shows even if the time filter would hide it.
      _selectedPlaceId = p.id;
    });
    if (p.lat != 0 || p.lng != 0) {
      _animateCamera(CameraUpdate.newLatLngZoom(LatLng(p.lat, p.lng), 16.5));
    }
    showBusinessDrawer(context, p, source: PlaceEventSource.search).whenComplete(() {
      if (mounted && _selectedPlaceId == p.id) setState(() => _selectedPlaceId = null);
    });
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
  }) {
    final markers = <Marker>{};

    final filteredPlaces = _filterPlaces(places, favoriteIds);
    _drawnPins.clear();

    // 1. Places markers: a compact pin, or the name banner for the tapped place
    var hasSpotlight = false;
    for (final p in filteredPlaces) {
      if (p.lat == 0 && p.lng == 0) continue;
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
            '${p.deal.active}|$isFavorite|$inTripCalendar|$matchesInterest|$emphasized';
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
            '$pinEmphasized|${vibeIcon?.codePoint}|$music|$f';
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
        if (lat == 0 && lng == 0) continue;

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
    final category = resolveCategory(prefs);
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
    final isDemoEligible = (me?['demoPrivilege'] as bool? ?? false) ||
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

    final markers = _buildMapMarkers(
      places: places,
      time: time,
      groupMode: groupMode,
      members: members,
      favoriteIds: favoriteIds,
      tripCalendarPlaceNames: tripCalendarPlaceNames,
      userInterests: userInterests,
      liveLocations: liveLocations,
    );

    final localResults = _searchResults(places);
    final showSearchResults = localResults.isNotEmpty || _googleResults.isNotEmpty || _isSearchingGoogle;

    final resignedBundleId = ref.watch(resignedBundleIdProvider).value;

    final topInset = MediaQuery.paddingOf(context).top;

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
          myLocationEnabled: false,
          myLocationButtonEnabled: false,
          zoomControlsEnabled: false,
          mapToolbarEnabled: false,
          compassEnabled: false,
          onMapCreated: (controller) => _mapController = controller,
          onCameraMoveStarted: () {
            if (_isProgrammaticCamera) return;
            _onCameraMoveStarted();
          },
          onCameraMove: (position) {
            if ((position.zoom - _currentZoom).abs() > 0.3) {
              setState(() => _currentZoom = position.zoom);
            }
          },
          onCameraIdle: () {
            _isProgrammaticCamera = false;
            _logVisiblePins();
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
                  stops: [0, topInset / (topInset + 28), 1],
                  colors: const [Color(0xFFF5F1E8), Color(0xE6F5F1E8), Color(0x00F5F1E8)],
                ),
              ),
            ),
          ),
        ),

        // top: weather bar & Google Places search bar
        SafeArea(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
            child: Column(
              children: [
                PressScale(
                  scale: 0.98,
                  onTap: () => context.push('/t/weather'),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(18),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: Row(
                      children: [
                        Icon(spottoIcon(weather?.now.icon ?? 'Sun'), color: SpottoColors.sun),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(
                                weather != null
                                    ? '${weather.now.conditionLabel} · ${weather.now.temp.round()}°'
                                    : weatherAsync.hasError
                                    ? 'Weather unavailable'
                                    : 'Getting conditions…',
                                style: text.labelLarge,
                              ),
                              Text(
                                weather != null
                                    ? headline(category, rateHours(category, weather.hourly))
                                    : 'Tap for the full forecast',
                                style: text.bodySmall,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 8),
                PressScale(
                  key: const Key('discover_events_entry'),
                  scale: 0.98,
                  onTap: () => EventsSheet.show(context, (p) => showBusinessDrawer(context, p)),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(18),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.celebration_outlined, color: SpottoColors.accent, size: 20),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('Events nearby', style: text.labelLarge),
                              Text(
                                'Live nights, pop-ups & cultural gatherings',
                                style: text.bodySmall,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 8),
                Builder(
                  builder: (context) {
                    final predictedMoments = ref.watch(predictedMomentsProvider);
                    final overrideState = ref.watch(momentOverrideProvider);
                    final activeMoment = overrideState.activeMoment ?? predictedMoments.first;
                    return MomentBar(
                      activeMoment: activeMoment,
                      alternatives: predictedMoments,
                      isOverridden: overrideState.hasOverride,
                      onSelectMoment: (m) =>
                          ref.read(momentOverrideProvider.notifier).applyPreset(m),
                      onClearOverride: () =>
                          ref.read(momentOverrideProvider.notifier).clear(),
                      onSomethingElse: () async {
                        final result = await showSomethingElseSheet(
                          context,
                          currentOverride: overrideState,
                          timeSlot: time,
                        );
                        if (!mounted || result == null) return;
                        final notifier = ref.read(momentOverrideProvider.notifier);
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
                          case MomentOverrideSource.text:
                            notifier.applyCustomText(
                              result.query ?? moment.title,
                              timeSlot: time,
                            );
                          case MomentOverrideSource.voice:
                            notifier.applyVoiceTranscript(
                              result.query ?? moment.title,
                              timeSlot: time,
                            );
                        }
                      },
                    );
                  },
                ),
                const SizedBox(height: 8),
                PressScale(
                  key: const Key('discover_experiences_entry'),
                  scale: 0.98,
                  onTap: () => context.push('/t/experiences'),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(18),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.explore_outlined, color: SpottoColors.accent, size: 20),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text(ref.watch(l10nProvider).experiencesTitle, style: text.labelLarge),
                              Text(
                                ref.watch(l10nProvider).experiencesEntrySubtitle,
                                style: text.bodySmall,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
                      ],
                    ),
                  ),
                ),
                const SizedBox(height: 8),
                PressScale(
                  key: const Key('discover_events_entry'),
                  scale: 0.98,
                  onTap: () => EventsSheet.show(context, (p) => showBusinessDrawer(context, p)),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(18),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: Row(
                      children: [
                        const Icon(Icons.celebration_outlined, color: SpottoColors.accent, size: 20),
                        const SizedBox(width: 10),
                        Expanded(
                          child: Column(
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('Events nearby', style: text.labelLarge),
                              Text(
                                'Live nights, pop-ups & cultural gatherings',
                                style: text.bodySmall,
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                            ],
                          ),
                        ),
                        const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
                      ],
                    ),
                  ),
                ),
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
                const SizedBox(height: 8),
                Container(
                  decoration: BoxDecoration(
                    color: Colors.white,
                    borderRadius: BorderRadius.circular(16),
                    boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                  ),
                  child: TextField(
                    controller: _searchController,
                    onChanged: _onSearchQueryChanged,
                    decoration: InputDecoration(
                      hintText: ref.watch(l10nProvider).searchPlaceholder,
                      prefixIcon: const Icon(Icons.search, size: 18, color: SpottoColors.muted),
                      suffixIcon: _searchQuery.isNotEmpty
                          ? IconButton(
                              icon: const Icon(Icons.close, size: 18, color: SpottoColors.muted),
                              onPressed: () => setState(() {
                                _searchQuery = '';
                                _searchController.clear();
                                _googleResults = [];
                              }),
                            )
                          : null,
                      border: InputBorder.none,
                      contentPadding: const EdgeInsets.symmetric(vertical: 12, horizontal: 4),
                    ),
                  ),
                ),
                const SizedBox(height: 8),
                // Category Filter Bar (Google Maps style pills)
                SingleChildScrollView(
                  scrollDirection: Axis.horizontal,
                  child: Row(
                    children: [
                      _categoryChip('All', Icons.apps_rounded),
                      _categoryChip('Deals', Icons.local_offer_rounded),
                      for (final cat in categories.take(9)) _categoryChip(cat.label, spottoIcon(cat.icon)),
                      _categoryChip('Favorites', Icons.favorite_rounded),
                      // "More" button
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: PressScale(
                          scale: 0.95,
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
                          child: Container(
                            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
                            decoration: BoxDecoration(
                              color: Colors.white,
                              borderRadius: BorderRadius.circular(999),
                              border: Border.all(color: SpottoColors.line, width: 1.2),
                              boxShadow: const [
                                BoxShadow(color: Color(0x18103D3A), blurRadius: 6, offset: Offset(0, 2)),
                              ],
                            ),
                            child: const Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Icon(Icons.more_horiz_rounded, size: 16, color: SpottoColors.ink),
                                SizedBox(width: 6),
                                Text(
                                  'More',
                                  style: TextStyle(fontSize: 13, fontWeight: FontWeight.w600, color: SpottoColors.ink),
                                ),
                              ],
                            ),
                          ),
                        ),
                      ),
                    ],
                  ),
                ),

                // Live search results dropdown (Local Spots + Google Maps results)
                if (showSearchResults)
                  Container(
                    margin: const EdgeInsets.only(top: 6),
                    constraints: const BoxConstraints(maxHeight: 300),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(16),
                      boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 12, offset: Offset(0, 4))],
                    ),
                    child: ListView(
                      shrinkWrap: true,
                      padding: EdgeInsets.zero,
                      children: [
                        if (localResults.isNotEmpty) ...[
                          const Padding(
                            padding: EdgeInsets.fromLTRB(16, 10, 16, 4),
                            child: Text(
                              'SPOTTO SPOTS',
                              style: TextStyle(
                                fontSize: 10,
                                fontWeight: FontWeight.bold,
                                color: SpottoColors.muted,
                                letterSpacing: 0.8,
                              ),
                            ),
                          ),
                          for (final p in localResults)
                            ListTile(
                              dense: true,
                              leading: Icon(
                                spottoIcon(p.icon),
                                color: SpottoColors.pinTones[p.color] ?? SpottoColors.accent,
                              ),
                              title: Text(p.name, maxLines: 1, overflow: TextOverflow.ellipsis),
                              subtitle: Text(
                                [p.type, if (p.region.isNotEmpty) p.region].join(' · '),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                              ),
                              onTap: () => _selectSearchResult(p),
                            ),
                        ],
                        if (_googleResults.isNotEmpty) ...[
                          const Padding(
                            padding: EdgeInsets.fromLTRB(16, 10, 16, 4),
                            child: Text(
                              'GOOGLE MAPS PLACES',
                              style: TextStyle(
                                fontSize: 10,
                                fontWeight: FontWeight.bold,
                                color: SpottoColors.accent,
                                letterSpacing: 0.8,
                              ),
                            ),
                          ),
                          for (final gres in _googleResults)
                            ListTile(
                              dense: true,
                              leading: const Icon(Icons.place_rounded, color: SpottoColors.accent),
                              title: Text(gres.name, maxLines: 1, overflow: TextOverflow.ellipsis),
                              subtitle: Text(gres.address, maxLines: 1, overflow: TextOverflow.ellipsis),
                              trailing: Container(
                                padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
                                decoration: BoxDecoration(
                                  color: SpottoColors.accent.withValues(alpha: 0.1),
                                  borderRadius: BorderRadius.circular(6),
                                ),
                                child: const Text(
                                  'Google',
                                  style: TextStyle(
                                    fontSize: 10,
                                    color: SpottoColors.accent,
                                    fontWeight: FontWeight.bold,
                                  ),
                                ),
                              ),
                              onTap: () => _selectSearchResult(gres.toPlace()),
                            ),
                        ],
                        if (_isSearchingGoogle)
                          const Padding(
                            padding: EdgeInsets.all(12),
                            child: Center(
                              child: SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2)),
                            ),
                          ),
                      ],
                    ),
                  ),

                const SizedBox(height: 8),
                Row(
                  children: [
                    PressScale(
                      scale: 0.95,
                      onTap: () {
                        final on = ref.read(groupModeProvider);
                        if (!on) {
                          ref.read(groupModeProvider.notifier).state = true;
                          showGroupSheet(context);
                        } else {
                          ref.read(groupModeProvider.notifier).state = false;
                        }
                      },
                      child: Container(
                        height: 40,
                        padding: const EdgeInsets.symmetric(horizontal: 10),
                        decoration: BoxDecoration(
                          color: groupMode ? SpottoColors.accent : Colors.white,
                          borderRadius: BorderRadius.circular(16),
                          boxShadow: const [
                            BoxShadow(color: SpottoColors.inkShadow, blurRadius: 10, offset: Offset(0, 3)),
                          ],
                        ),
                        child: Row(
                          children: [
                            Icon(Icons.group_outlined, size: 17, color: groupMode ? Colors.white : SpottoColors.accent),
                            const SizedBox(width: 6),
                            Text(
                              groupMode ? '${group.name} · ${members.length + 1}' : 'Group',
                              style: TextStyle(
                                fontSize: 12.5,
                                fontWeight: FontWeight.w800,
                                color: groupMode ? Colors.white : SpottoColors.ink,
                              ),
                            ),
                          ],
                        ),
                      ),
                    ),
                    if (groupMode) ...[
                      const SizedBox(width: 8),
                      PressScale(
                        scale: 0.95,
                        onTap: () => showGroupSheet(context),
                        child: Container(
                          width: 40,
                          height: 40,
                          decoration: BoxDecoration(
                            color: Colors.white,
                            borderRadius: BorderRadius.circular(16),
                            boxShadow: const [
                              BoxShadow(color: SpottoColors.inkShadow, blurRadius: 10, offset: Offset(0, 3)),
                            ],
                          ),
                          child: const Icon(Icons.person_add_outlined, size: 17, color: SpottoColors.accent),
                        ),
                      ),
                    ],
                    const Spacer(),
                    PressScale(
                      scale: 0.95,
                      onTap: () => context.push('/t/profile'),
                      child: Container(
                        width: 40,
                        height: 40,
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
                          style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w800, color: Colors.white),
                        ),
                      ),
                    ),
                  ],
                ),
              ],
            ),
          ),
        ),

        // Location / compass button
        Positioned(
          right: 16,
          bottom: 150,
          child: _LocationCompassButton(mode: _locationMode, onTap: _onLocationButtonTap),
        ),

        // bottom: daily quest chip + time filter pills
        Positioned(
          left: 16,
          right: 16,
          bottom: 16,
          child: Column(
            children: [
              const _QuestChip(),
              const SizedBox(height: 8),
              Container(
                padding: const EdgeInsets.all(6),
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
                            padding: const EdgeInsets.symmetric(vertical: 9),
                            decoration: BoxDecoration(
                              color: time == t.id ? SpottoColors.accent : Colors.transparent,
                              borderRadius: BorderRadius.circular(999),
                            ),
                            child: Column(
                              children: [
                                Icon(
                                  spottoIcon(t.icon),
                                  size: 18,
                                  color: time == t.id ? Colors.white : SpottoColors.muted,
                                ),
                                Text(
                                  t.label,
                                  style: text.labelSmall?.copyWith(
                                    color: time == t.id ? Colors.white : SpottoColors.muted,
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

  Widget _categoryChip(String label, IconData icon) {
    final isSelected = _selectedCategories.contains(label);
    return Padding(
      padding: const EdgeInsets.only(right: 8),
      child: PressScale(
        scale: 0.95,
        onTap: () {
          setState(() {
            if (label == 'All') {
              _selectedCategories.clear();
              _selectedCategories.add('All');
              return;
            }

            _selectedCategories.remove('All');

            if (_selectedCategories.contains(label)) {
              _selectedCategories.remove(label);
              if (_selectedCategories.isEmpty) {
                _selectedCategories.add('All');
              }
            } else {
              _selectedCategories.add(label);
            }
          });
        },
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
          decoration: BoxDecoration(
            color: isSelected ? SpottoColors.accent : Colors.white,
            borderRadius: BorderRadius.circular(999), // Google Maps style pill
            border: Border.all(color: isSelected ? SpottoColors.accent : SpottoColors.line, width: 1.2),
            boxShadow: const [BoxShadow(color: Color(0x18103D3A), blurRadius: 6, offset: Offset(0, 2))],
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Icon(
                icon,
                size: 16, // Slightly larger icon to match Maps style
                color: isSelected ? Colors.white : SpottoColors.accent,
              ),
              const SizedBox(width: 6),
              Text(
                label,
                style: TextStyle(
                  fontSize: 13,
                  fontWeight: isSelected ? FontWeight.w700 : FontWeight.w600,
                  color: isSelected ? Colors.white : SpottoColors.ink,
                ),
              ),
            ],
          ),
        ),
      ),
    );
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
    return PressScale(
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
    );
  }
}

class _QuestChip extends ConsumerWidget {
  const _QuestChip();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final questAsync = ref.watch(dailyQuestProvider);
    final quest = questAsync.value ?? ref.watch(cachedQuestProvider) ?? kDefaultQuest;

    final done = quest.progress.clamp(0, quest.goal);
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
                        widthFactor: done / goal,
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
        borderRadius: BorderRadius.vertical(top: Radius.circular(24)),
      ),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Center(
            child: Container(
              margin: const EdgeInsets.only(top: 10, bottom: 8),
              width: 40,
              height: 4,
              decoration: BoxDecoration(
                color: Colors.grey.shade300,
                borderRadius: BorderRadius.circular(2),
              ),
            ),
          ),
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
                    for (final loc in kSriLankaWeatherLocations)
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
