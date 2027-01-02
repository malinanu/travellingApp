// State layer: Riverpod notifiers backed by the Spotto Go API, with the last
// good server response cached in LocalStore as an offline snapshot. Mutation
// method signatures are unchanged from the mock era so screens barely change.

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';
// StateProvider moved here in Riverpod 3 (still fully supported, just
// signalled as the "legacy" API) — see placesLocationStatusProvider/
// timeFilterProvider/groupModeProvider below, the only StateProviders in
// this app.
import 'package:flutter_riverpod/legacy.dart';
import 'package:geolocator/geolocator.dart';

import '../../core/api/api_client.dart';
import '../../core/location/dwell.dart';
import '../../core/remote_config/remote_app_config.dart';
import '../../core/storage/local_store.dart';
import '../catalog/sri_lanka_locations.dart';
import '../catalog/travellers.dart' as seed;
import '../catalog/trip_catalog.dart';
import '../models/models.dart';
import '../vendor_categories.dart';
import 'inspiration_repository.dart';
import 'match_profile_repository.dart';
import 'nearby_alerts_repository.dart';
import 'saved_guides_repository.dart';
import 'trips_sync.dart';
import 'package:spotto/core/brand.g.dart';

/// Parses a string-list field from server JSON that may still be in an
/// older single-string shape (e.g. travelStyle before it became
/// multi-select) — `v as List?` is a hard cast in Dart that throws on a
/// non-null, wrong-typed value rather than returning null, so a server
/// that hasn't redeployed a schema change yet (or has redeployed and the
/// app hasn't, in either direction) could crash login/profile instead of
/// just showing slightly-stale data. Never throws.
List<String> parseStringList(dynamic v) {
  if (v is List) return v.cast<String>();
  if (v is String && v.isNotEmpty) return [v];
  return const [];
}

// ── device location (shared best-effort helper) ────────────────────

/// The centre of Sri Lanka, used as a fallback location when device
/// position is denied/unavailable (never a forced default — just what the
/// map/weather show when we truly can't get the user's own position).
const kFallbackLat = 5.9483;
const kFallbackLng = 80.4552;

typedef LatLngAt = ({double lat, double lng});

enum DeviceLocationResult { granted, deniedForever, unavailable }

typedef DefaultLocationOverride = ({double lat, double lng, String name, double zoom});

DefaultLocationOverride? _serverDefaultLocation;

/// Configures or clears the default staging location override.
void setServerDefaultLocation(DefaultLocationOverride? loc) {
  _serverDefaultLocation = loc;
}

DefaultLocationOverride? get serverDefaultLocation => _serverDefaultLocation;

/// Resolves the simulated location for accounts with developer demo privilege.
/// Handles explicit coordinates (demoLat, demoLng), Sri Lanka town names (e.g. Ratnapura),
/// and comma-separated coordinates, falling back to Mirissa.
DefaultLocationOverride? resolveDemoLocation(Map<String, dynamic> userMap) {
  final demoPrivilege = userMap['demoPrivilege'] as bool? ?? false;
  if (!demoPrivilege) return null;
  final latNum = userMap['demoLat'] as num?;
  final lngNum = userMap['demoLng'] as num?;
  final rawLoc = (userMap['demoLocation'] as String?)?.trim() ?? '';
  if (latNum != null && lngNum != null) {
    final name = rawLoc.isNotEmpty ? rawLoc : 'Demo (${latNum.toStringAsFixed(3)}, ${lngNum.toStringAsFixed(3)})';
    return (lat: latNum.toDouble(), lng: lngNum.toDouble(), name: name, zoom: 14.5);
  }
  if (rawLoc.isNotEmpty) {
    final parts = rawLoc.split(',');
    if (parts.length == 2) {
      final pLat = double.tryParse(parts[0].trim());
      final pLng = double.tryParse(parts[1].trim());
      if (pLat != null && pLng != null) {
        return (lat: pLat, lng: pLng, name: 'Custom ($pLat, $pLng)', zoom: 14.5);
      }
    }
    for (final loc in sriLankaWeatherLocations()) {
      if (loc.name.toLowerCase() == rawLoc.toLowerCase() ||
          loc.id.toLowerCase() == rawLoc.toLowerCase() ||
          rawLoc.toLowerCase().contains(loc.name.toLowerCase())) {
        return (lat: loc.lat, lng: loc.lng, name: loc.name, zoom: 14.5);
      }
    }
    return (lat: kFallbackLat, lng: kFallbackLng, name: rawLoc, zoom: 14.5);
  }
  return (lat: 5.9483, lng: 80.4552, name: 'Mirissa', zoom: 14.5);
}

// bestEffortPosition has 4 independent callers (devicePositionProvider,
// weatherLocationProvider, PlacesNotifier._currentPosition,
// NearbyTravellersNotifier._tick) that can all fire within the same frame
// at cold start. Geolocator.requestPermission() has no Dart-side timeout,
// and on Android the plugin stores the pending native callback in a single
// field — if two requests race, the second silently overwrites the first,
// and the first caller's Future never resolves and never throws (looks
// exactly like an infinite spinner with nothing in the logs). Memoizing
// the in-flight call here means concurrent callers share one real
// permission request instead of racing separate ones.
Future<(Position?, DeviceLocationResult)>? _inFlightPosition;

Future<(Position?, DeviceLocationResult)> bestEffortPosition() {
  return _inFlightPosition ??= _resolvePosition().whenComplete(() => _inFlightPosition = null);
}

Future<(Position?, DeviceLocationResult)> _resolvePosition() async {
  if (_serverDefaultLocation != null) {
    return (
      Position(
        latitude: _serverDefaultLocation!.lat,
        longitude: _serverDefaultLocation!.lng,
        timestamp: DateTime.now(),
        accuracy: 5.0,
        altitude: 0.0,
        altitudeAccuracy: 0.0,
        heading: 0.0,
        headingAccuracy: 0.0,
        speed: 0.0,
        speedAccuracy: 0.0,
      ),
      DeviceLocationResult.granted,
    );
  }
  try {
    var permission = await Geolocator.checkPermission().timeout(
      const Duration(seconds: 5),
      onTimeout: () => LocationPermission.denied,
    );
    if (permission == LocationPermission.denied) {
      // Belt-and-suspenders alongside the single-flight de-dup above: even
      // a single, non-racing request could in principle hang on some
      // device, so this still can't be allowed to wait forever.
      permission = await Geolocator.requestPermission().timeout(
        const Duration(seconds: 20),
        onTimeout: () => LocationPermission.denied,
      );
    }
    if (permission == LocationPermission.deniedForever) {
      return (null, DeviceLocationResult.deniedForever);
    }
    if (permission == LocationPermission.denied) {
      return (null, DeviceLocationResult.unavailable);
    }
    if (!await Geolocator.isLocationServiceEnabled()) {
      return (null, DeviceLocationResult.unavailable);
    }
    // Check cached last known position first for instant startup resolution (<5ms)
    final lastPos = await Geolocator.getLastKnownPosition();
    if (lastPos != null) {
      return (lastPos, DeviceLocationResult.granted);
    }

    final pos = await Geolocator.getCurrentPosition(
      locationSettings: const LocationSettings(accuracy: LocationAccuracy.medium, timeLimit: Duration(seconds: 6)),
    );
    return (pos, DeviceLocationResult.granted);
  } catch (_) {
    return (null, DeviceLocationResult.unavailable);
  }
}

/// Guaranteed lat/lng — the user's real position, or the fallback point when
/// denied/unavailable — paired with the real [DeviceLocationResult] so a
/// caller that actually needs to tell "still resolving" apart from
/// "resolved to a fallback because permission was denied" apart from "a
/// genuine granted position" doesn't have to re-derive it (see
/// _VibeCheck in business_drawer.dart, which gates check-ins on `granted`
/// specifically rather than treating the fallback point as a real
/// position for geofence math). Callers that just want map-centering/
/// weather lat-lng and don't care why can ignore the second element.
/// Public app configuration loaded from the backend GET /config.
final FutureProvider<Map<String, dynamic>?> appConfigProvider = FutureProvider<Map<String, dynamic>?>((ref) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/config');
    final data = res.data is Map ? (res.data as Map).cast<String, dynamic>() : null;
    if (data != null && data['defaultLocation'] is Map) {
      final loc = (data['defaultLocation'] as Map).cast<String, dynamic>();
      if (loc['enabled'] == true) {
        final lat = (loc['lat'] as num?)?.toDouble() ?? kFallbackLat;
        final lng = (loc['lng'] as num?)?.toDouble() ?? kFallbackLng;
        final name = loc['name'] as String? ?? 'Mirissa';
        final zoom = (loc['zoom'] as num?)?.toDouble() ?? 14.5;
        _serverDefaultLocation = (lat: lat, lng: lng, name: name, zoom: zoom);
        await ref.read(localStoreProvider).setJson(StoreKeys.defaultLocation, loc);
        ref.invalidate(devicePositionProvider);
        ref.invalidate(locationPermissionProvider);
      } else {
        final hasDemo = (ref.read(meProvider)?['demoPrivilege'] as bool? ?? false) ||
            (ref.read(localStoreProvider).getJson(StoreKeys.me)?['demoPrivilege'] as bool? ?? false);
        if (!hasDemo) {
          _serverDefaultLocation = null;
          await ref.read(localStoreProvider).remove(StoreKeys.defaultLocation);
          ref.invalidate(devicePositionProvider);
          ref.invalidate(locationPermissionProvider);
          ref.invalidate(weatherLocationProvider);
          ref.invalidate(currentWeatherProvider);
          ref.invalidate(placesProvider);
        }
      }
    } else {
      final hasDemo = (ref.read(meProvider)?['demoPrivilege'] as bool? ?? false) ||
          (ref.read(localStoreProvider).getJson(StoreKeys.me)?['demoPrivilege'] as bool? ?? false);
      if (!hasDemo) {
        _serverDefaultLocation = null;
        await ref.read(localStoreProvider).remove(StoreKeys.defaultLocation);
        ref.invalidate(devicePositionProvider);
        ref.invalidate(locationPermissionProvider);
        ref.invalidate(weatherLocationProvider);
        ref.invalidate(currentWeatherProvider);
        ref.invalidate(placesProvider);
      }
    }
    return data;
  } catch (e) {
    logFailure('appConfigProvider fetch', e);
    return null;
  }
});

final FutureProvider<(LatLngAt, DeviceLocationResult)> devicePositionProvider = FutureProvider<(LatLngAt, DeviceLocationResult)>((ref) async {
  final (pos, result) = await bestEffortPosition();
  if (pos == null) return ((lat: kFallbackLat, lng: kFallbackLng), result);
  return ((lat: pos.latitude, lng: pos.longitude), DeviceLocationResult.granted);
});

/// Whether location permission is already granted right now — a plain
/// Geolocator.checkPermission() read, never requestPermission(), so
/// watching this can't itself pop an OS prompt. GoogleMap's
/// myLocationEnabled must not be set to true before permission is
/// actually confirmed granted: on Android the map's tile layer can fail
/// to initialize at all (not just skip the blue dot) if it's told to show
/// a location layer it doesn't have permission for yet.
final locationPermissionProvider = FutureProvider<bool>((ref) => hasLocationPermission());

/// A plain permission read (never a prompt): true only for always/whileInUse.
Future<bool> hasLocationPermission() async {
  if (_serverDefaultLocation != null) return true;
  try {
    final permission = await Geolocator.checkPermission().timeout(
      const Duration(seconds: 5),
      onTimeout: () => LocationPermission.denied,
    );
    return permission == LocationPermission.always || permission == LocationPermission.whileInUse;
  } catch (_) {
    return false;
  }
}

/// How much longer something saved at [atMs] (epoch ms) stays fresh under
/// [maxAge], or null if it's already stale, missing, or from the future
/// (clock changed).
Duration? freshFor(int? atMs, Duration maxAge) {
  if (atMs == null) return null;
  final age = DateTime.now().difference(DateTime.fromMillisecondsSinceEpoch(atMs));
  if (age.isNegative || age >= maxAge) return null;
  return maxAge - age;
}

/// How long a saved device fix stays good enough to start a places fetch
/// with while the real fix is still resolving.
const kSavedPositionMaxAge = Duration(hours: 6);

/// A fresh fix further than this from the saved one triggers a second
/// places fetch; closer than this, the first (saved-position) result stands.
const kRefetchDistanceMeters = 1000.0;

void rememberPosition(LocalStore store, Position pos) {
  store.setJson(StoreKeys.lastPosition, {
    'lat': pos.latitude,
    'lng': pos.longitude,
    // When the fix was taken, not when it was saved: bestEffortPosition can
    // hand back the OS's last known position, which may be days old.
    'at': pos.timestamp.millisecondsSinceEpoch,
  });
}

/// The last device fix saved on this device, if it's recent and location
/// permission is still granted right now. Only for things like sorting
/// places — never for geofenced actions such as check-ins, which need a
/// real current fix.
Future<LatLngAt?> recentSavedPosition(LocalStore store) async {
  final saved = store.getJson(StoreKeys.lastPosition);
  final lat = saved?['lat'], lng = saved?['lng'], at = saved?['at'];
  if (lat is! num || lng is! num || at is! int) return null;
  if (freshFor(at, kSavedPositionMaxAge) == null) return null;
  if (!await hasLocationPermission()) return null;
  return (lat: lat.toDouble(), lng: lng.toDouble());
}

/// Overridden in main() with the initialized instance.
final localStoreProvider = Provider<LocalStore>((ref) => throw UnimplementedError());

final apiProvider = Provider<ApiClient>((ref) {
  final client = ApiClient(ref.watch(localStoreProvider));
  client.onUnauthorized = () => ref.read(authProvider.notifier).signOut();
  return client;
});

// ── auth ──────────────────────────────────────────────────────────

class AuthNotifier extends Notifier<bool> {
  @override
  bool build() {
    final token = ref.read(localStoreProvider).getToken();
    final signedIn = token != null && token.isNotEmpty;
    if (signedIn) Future.microtask(() => ref.read(apiProvider).upgradeLegacySession());
    return signedIn;
  }

  String? _pendingTwoFactorToken;
  String? get pendingTwoFactorToken => _pendingTwoFactorToken;

  void clearTwoFactor() {
    _pendingTwoFactorToken = null;
  }

  /// Returns null on success, or a user-facing error message.
  Future<String?> login(String email, String password) async {
    try {
      _pendingTwoFactorToken = null;
      final res = await ref.read(apiProvider).dio.post('/auth/login', data: {'email': email, 'password': password});
      final data = res.data as Map<String, dynamic>;
      if (data['twoFactorRequired'] == true) {
        _pendingTwoFactorToken = data['twoFactorToken'] as String?;
        return null;
      }
      await _adoptSession(data);
      return null;
    } catch (e, st) {
      logFailure('auth: email sign-in', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  Future<String?> verifyTwoFactorLogin(String code) async {
    if (_pendingTwoFactorToken == null) return 'That sign-in has expired. Please sign in again.';
    final cleanCode = code.replaceAll(RegExp(r'\s+|-'), '');
    try {
      final res = await ref.read(apiProvider).dio.post('/auth/2fa/login-verify', data: {
        'twoFactorToken': _pendingTwoFactorToken,
        'code': cleanCode,
      });
      _pendingTwoFactorToken = null;
      await _adoptSession(res.data as Map<String, dynamic>);
      return null;
    } catch (e, st) {
      logFailure('auth: two-factor sign-in', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  Future<String?> register(String name, String email, String password,
      {int? acceptedTermsVersion, int? seenPrivacyVersion}) async {
    try {
      final res = await ref.read(apiProvider).dio.post('/auth/register', data: {
        'name': name,
        'email': email,
        'password': password,
        'acceptedTermsVersion': ?acceptedTermsVersion,
        'seenPrivacyVersion': ?seenPrivacyVersion,
      });
      await _adoptSession(res.data as Map<String, dynamic>);
      return null;
    } catch (e, st) {
      logFailure('auth: create account', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  /// Signs in with a Sign in with Apple identity token. The server verifies
  /// the token with Apple and takes the user id/email from it, so nothing
  /// else about the user is sent as a claim.
  Future<String?> appleAuth(String identityToken, {String? name}) async {
    try {
      final res = await ref
          .read(apiProvider)
          .dio
          .post('/auth/apple', data: {'identityToken': identityToken, 'name': ?name});
      await _adoptSession(res.data as Map<String, dynamic>);
      return null;
    } catch (e, st) {
      logFailure('auth: Sign in with Apple (server)', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  /// Signs in with a Google ID token from the mobile Google Sign-In. The
  /// server verifies it with Google and takes the id/email from the token.
  Future<String?> googleAuth(String idToken) async {
    try {
      final res = await ref.read(apiProvider).dio.post('/auth/google/mobile', data: {'idToken': idToken});
      await _adoptSession(res.data as Map<String, dynamic>);
      return null;
    } catch (e, st) {
      logFailure('auth: Google sign-in (server)', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  Future<String?> forgotPassword(String email) async {
    try {
      await ref.read(apiProvider).dio.post('/auth/forgot-password', data: {'email': email});
      return null;
    } catch (e, st) {
      logFailure('auth: forgot password', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  Future<String?> resetPassword(String token, String newPassword) async {
    try {
      await ref.read(apiProvider).dio.post('/auth/reset-password', data: {'token': token, 'newPassword': newPassword});
      return null;
    } catch (e, st) {
      logFailure('auth: reset password', e, stack: st);
      return ApiClient.errorMessage(e);
    }
  }

  Future<void> _adoptSession(Map<String, dynamic> data) async {
    final store = ref.read(localStoreProvider);
    await store.setToken(data['token'] as String, refreshToken: data['refreshToken'] as String?);
    await store.setBool(StoreKeys.auth, true);

    // Adopt server-side prefs so a returning user skips onboarding.
    final user = data['user'] as Map<String, dynamic>? ?? const {};
    await store.setJson(StoreKeys.me, user);
    final styles = parseStringList(user['travelStyle']);
    if (styles.isNotEmpty) {
      ref
          .read(prefsProvider.notifier)
          .saveLocal(
            UserPrefs(
              styles: styles,
              interests: [for (final i in (user['interests'] as List? ?? const [])) i as String],
            ),
          );
    } else {
      // A new account: send what they answered in onboarding before signing
      // in. Best effort; the answers stay on the device either way.
      final local = ref.read(prefsProvider);
      if (local != null) ref.read(prefsProvider.notifier).save(local);
    }
    final demoOverride = resolveDemoLocation(user);
    setServerDefaultLocation(demoOverride);
    ref.invalidate(devicePositionProvider);
    ref.invalidate(locationPermissionProvider);
    ref.invalidate(weatherLocationProvider);
    ref.invalidate(currentWeatherProvider);
    state = true;
    // Locals onboarding: keep a returning account's profile, or send the
    // answers given before this sign-in (bounded; never fails sign-in).
    // Awaited so the router knows straight away whether to ask the
    // questions.
    await ref.read(matchProfileProvider.notifier).syncAfterSignIn();
    ref.invalidate(claimsProvider);
    ref.invalidate(tripProvider);
    ref.invalidate(savedTripsProvider); // rebuilt signed in: pulls /me/trips
    ref.invalidate(groupProvider);
    ref.invalidate(placesProvider);
    ref.invalidate(meProvider);
    // Today's quest watches authProvider, so it refetches by itself;
    // invalidating it from here is a circular dependency (Riverpod 3).
  }

  void signOut() {
    state = false;
    setServerDefaultLocation(null);
    ref.invalidate(devicePositionProvider);
    ref.invalidate(locationPermissionProvider);
    ref.invalidate(weatherLocationProvider);
    ref.invalidate(currentWeatherProvider);
    ref.invalidate(placesProvider);
    final store = ref.read(localStoreProvider);
    // Before clearToken(): logout() needs the refresh token to end the
    // server-side session.
    ref.read(apiProvider).logout();
    store.clearToken();
    store.setBool(StoreKeys.auth, false);
    store.remove(StoreKeys.prefs);
    ref.read(matchProfileProvider.notifier).clear();
    store.remove(StoreKeys.claims);
    store.remove(StoreKeys.coupons);
    store.remove(StoreKeys.redeemedDeals);
    store.remove(StoreKeys.redeemedDealTimes);
    store.remove(StoreKeys.trip);
    // Other trips sync to the account (/me/trips), so they leave with it
    // and come back on sign-in; never pushed into the next account.
    store.remove(StoreKeys.allTrips);
    store.remove(StoreKeys.tripsDirty);
    store.remove(StoreKeys.tripsPendingDeletes);
    store.remove(StoreKeys.tripDayPlans);
    store.remove(StoreKeys.serverMatches);
    store.remove(StoreKeys.group);
    store.remove(StoreKeys.me);
    store.remove(StoreKeys.quest);
    // "Learn my taste" belongs to the account: the next one starts off.
    store.remove(kTasteLearningKey);
    store.remove(kDwellOpenKey);
    store.remove(kDwellQueueKey);
    ref.read(nearbyAlertsProvider.notifier).disable();
    store.remove(StoreKeys.boardLinks);
    store.remove(StoreKeys.savedPlaces);
    store.remove(savedGuidesStoreKey);
    store.remove(StoreKeys.favorites);
    ref.invalidate(boardLinksProvider);
    ref.invalidate(savedPlacesProvider);
    ref.invalidate(savedGuidesProvider);
    ref.invalidate(favoritesProvider);
    ref.invalidate(prefsProvider);
    ref.invalidate(claimsProvider);
    ref.invalidate(couponsProvider);
    ref.invalidate(redeemedDealsProvider);
    ref.invalidate(tripProvider);
    ref.invalidate(savedTripsProvider);
    ref.invalidate(groupProvider);
    ref.invalidate(meProvider);
  }
}

final authProvider = NotifierProvider<AuthNotifier, bool>(AuthNotifier.new);

// ── current user (email, totpEnabled, shareLocation, …) ────────────

/// Raw `/me` response — read directly by the security/privacy profile pages
/// rather than modeled, since those are the only consumers so far.
///
/// Starts from the last /me saved on the device (so the avatar initial and
/// shareLocation are right on the first frame), then refreshes in the
/// background.
class MeNotifier extends Notifier<Map<String, dynamic>?> {
  @override
  Map<String, dynamic>? build() {
    Future.microtask(refresh);
    if (!ref.read(authProvider)) return null;
    final cached = ref.read(localStoreProvider).getJson(StoreKeys.me);
    if (cached == null) return null;
    final demoOverride = resolveDemoLocation(cached);
    if (demoOverride != null) {
      setServerDefaultLocation(demoOverride);
    }
    try {
      seed.me = Traveler.fromMe(cached);
    } catch (e) {
      debugPrint('meProvider: ignoring unparseable cached /me: ${describeError(e)}');
      return null;
    }
    return cached;
  }

  Future<void> refresh() async {
    if (!ref.read(authProvider)) return;
    final store = ref.read(localStoreProvider);
    final token = store.getToken();
    try {
      final res = await ref.read(apiProvider).dio.get('/me');
      // Signed out (or into another account) while this was in flight —
      // this /me belongs to the old session, so don't show or save it.
      if (store.getToken() != token || !ref.mounted) return;
      final data = (res.data as Map).cast<String, dynamic>();
      state = data;
      seed.me = Traveler.fromMe(data);
      await store.setJson(StoreKeys.me, data);
      final demoOverride = resolveDemoLocation(data);
      final prevLoc = _serverDefaultLocation;
      final locChanged = (prevLoc == null && demoOverride != null) ||
          (prevLoc != null && demoOverride == null) ||
          (prevLoc != null && demoOverride != null &&
              (prevLoc.lat != demoOverride.lat ||
               prevLoc.lng != demoOverride.lng ||
               prevLoc.name != demoOverride.name));
      setServerDefaultLocation(demoOverride);
      if (locChanged) {
        ref.invalidate(devicePositionProvider);
        ref.invalidate(locationPermissionProvider);
        ref.invalidate(weatherLocationProvider);
        ref.invalidate(currentWeatherProvider);
        ref.invalidate(placesProvider);
      }
      // prefsProvider is otherwise local-storage-only until the user
      // explicitly saves — hydrate it from the server's real values here so
      // a fresh install/login shows the traveller's actual saved
      // style/interests instead of blank/default onboarding state.
      final styles = parseStringList(data['travelStyle']);
      if (styles.isNotEmpty) {
        final interests = (data['interests'] as List?)?.cast<String>() ?? const [];
        ref.read(prefsProvider.notifier).saveLocal(UserPrefs(styles: styles, interests: interests));
      }
    } catch (e) {
      logFailure('meProvider: refresh /me', e);
      // Offline — leave the previous state (or null) as-is.
    }
  }

  /// Allows developers or demo users to switch their simulated location.
  Future<String?> updateDemoLocation({
    required String name,
    required double lat,
    required double lng,
  }) async {
    try {
      await ref.read(apiProvider).dio.put('/me/demo-location', data: {
        'location': name,
        'lat': lat,
        'lng': lng,
      });
      final updatedData = Map<String, dynamic>.from(state ?? {});
      updatedData['demoPrivilege'] = true;
      updatedData['demoLocation'] = name;
      updatedData['demoLat'] = lat;
      updatedData['demoLng'] = lng;
      state = updatedData;
      await ref.read(localStoreProvider).setJson(StoreKeys.me, updatedData);

      final newOverride = (lat: lat, lng: lng, name: name, zoom: 14.5);
      setServerDefaultLocation(newOverride);
      ref.invalidate(devicePositionProvider);
      ref.invalidate(locationPermissionProvider);
      ref.invalidate(weatherLocationProvider);
      ref.invalidate(currentWeatherProvider);
      ref.invalidate(placesProvider);
      return null;
    } catch (e) {
      return ApiClient.errorMessage(e);
    }
  }
}

final meProvider = NotifierProvider<MeNotifier, Map<String, dynamic>?>(MeNotifier.new);

// ── prefs (travel style + interests) ──────────────────────────────

class PrefsNotifier extends Notifier<UserPrefs?> {
  @override
  UserPrefs? build() {
    try {
      final json = ref.read(localStoreProvider).getJson(StoreKeys.prefs);
      return json == null ? null : UserPrefs.fromJson(json);
    } catch (_) {
      return null;
    }
  }

  void saveLocal(UserPrefs prefs) {
    state = prefs;
    ref.read(localStoreProvider).setJson(StoreKeys.prefs, prefs.toJson());
  }

  /// Persists locally and pushes to the server (fire-and-forget).
  void save(UserPrefs prefs) {
    saveLocal(prefs);
    ref.read(apiProvider).dio.put('/me', data: {'travelStyle': prefs.styles, 'interests': prefs.interests}).ignore();
  }
}

final prefsProvider = NotifierProvider<PrefsNotifier, UserPrefs?>(PrefsNotifier.new);

// ── places (server-owned, seed as offline fallback) ───────────────

/// Whether the last places fetch was sorted by device location, and why not
/// when it wasn't — lets the UI tell the user instead of silently showing
/// an unsorted list that looks identical to "the feature is broken".
enum PlacesLocationStatus { unknown, sorted, deniedForever, unavailable }

final placesLocationStatusProvider = StateProvider<PlacesLocationStatus>((ref) => PlacesLocationStatus.unknown);

/// Parses each raw place row independently, skipping (and logging) any
/// single record that fails instead of throwing and losing the whole batch
/// — one malformed record from the server or a stale local cache must never
/// blank out the entire live places list.
List<Place> _parsePlaces(List raw) {
  final places = <Place>[];
  for (final p in raw) {
    try {
      places.add(Place.fromJson((p as Map).cast<String, dynamic>()));
    } catch (e) {
      debugPrint('placesProvider: skipping unparseable place: ${describeError(e)}');
    }
  }
  return places;
}

/// Fallback page size for the spot list; the live value comes from the
/// server's /config (PlacesSettings.pageSize).
const kPlacesPageSize = 30;

final placesHasMoreProvider = StateProvider<bool>((ref) => false);

class PlacesNotifier extends Notifier<List<Place>> {
  bool _loadingMore = false;
  LatLngAt? _lastFetchAt;

  /// Spots per page, from the server's /config.
  int get _pageSize => ref.read(remoteAppConfigProvider).places.pageSize;

  @override
  List<Place> build() {
    Future.microtask(refresh);
    final cached = ref.read(localStoreProvider).getJsonList(StoreKeys.places);
    if (cached != null && cached.isNotEmpty) {
      final places = _parsePlaces(cached);
      if (places.isNotEmpty) {
        _syncTripCatalog(places);
        return places;
      }
    }
    return const [];
  }

  /// Fills the trip planner's catalog with the real places just loaded.
  void _syncTripCatalog(List<Place> places) {
    tripCatalog = [for (final p in places) TripCatalogItem.fromPlace(p)];
  }

  /// Fetches places sorted around the last saved device fix straight away,
  /// instead of waiting several seconds for GPS, then refetches only if the
  /// fresh fix turns out to be somewhere else. The GPS lookup starts at the
  /// same time as the first fetch rather than after it.
  Future<void> refresh() async {
    final store = ref.read(localStoreProvider);
    final saved = await recentSavedPosition(store);
    final freshPos = _currentPosition();
    var fetchedSaved = false;
    if (saved != null) {
      try {
        await _fetch(saved);
        fetchedSaved = true;
      } catch (e) {
        logFailure('placesProvider fetch from saved position', e);
      }
    }
    final pos = await freshPos;
    if (!ref.mounted) return;
    if (pos != null) rememberPosition(store, pos);
    final moved =
        saved != null &&
        pos != null &&
        Geolocator.distanceBetween(saved.lat, saved.lng, pos.latitude, pos.longitude) > kRefetchDistanceMeters;
    if (fetchedSaved && !moved) {
      // Sorted around a recent real fix that the fresh one agrees with (or
      // there's no fresh fix to contradict it).
      ref.read(placesLocationStatusProvider.notifier).state = PlacesLocationStatus.sorted;
      return;
    }
    try {
      await _fetch(pos == null ? null : (lat: pos.latitude, lng: pos.longitude));
    } catch (e) {
      if (!ref.mounted) return;
      ref.read(placesLocationStatusProvider.notifier).state = PlacesLocationStatus.unavailable;
      logFailure('placesProvider refresh', e);
    }
  }

  Future<void> _fetch(LatLngAt? at) async {
    _lastFetchAt = at;
    final store = ref.read(localStoreProvider);
    final cachedEtag = state.isNotEmpty ? store.getString(StoreKeys.placesEtag) : null;
    final res = await ref.read(apiProvider).dio.get(
          '/places',
          // One page, nearest first. Pages after it come from loadMore, and
          // the map loads its own spots by tile (mapTilePlacesProvider).
          queryParameters: {
            if (at != null) 'lat': at.lat,
            if (at != null) 'lng': at.lng,
            'limit': _pageSize,
          },
          options: Options(
            headers: cachedEtag != null ? {'If-None-Match': cachedEtag} : null,
            validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
          ),
        );
    if (res.statusCode == 304) return;
    final list = res.data as List;
    if (list.isEmpty) return;
    final places = _parsePlaces(list);
    if (places.isEmpty) return;
    state = places;
    _syncTripCatalog(places);
    ref.read(placesHasMoreProvider.notifier).state = places.length >= _pageSize;
    await store.setJsonList(StoreKeys.places, list);
    final etag = res.headers.value('etag');
    if (etag != null && etag.isNotEmpty) {
      await store.setString(StoreKeys.placesEtag, etag);
    }
  }

  /// Fetches the next page of places using offset/limit pagination and appends
  /// unseen items to [state] without disturbing existing map/list items.
  Future<void> loadMore() async {
    if (_loadingMore || !ref.read(placesHasMoreProvider)) return;
    _loadingMore = true;
    final pageSize = _pageSize;
    try {
      final at = _lastFetchAt;
      final res = await ref.read(apiProvider).dio.get('/places', queryParameters: {
        if (at != null) 'lat': at.lat,
        if (at != null) 'lng': at.lng,
        'offset': state.length,
        'limit': pageSize,
      });
      final list = res.data as List;
      final next = _parsePlaces(list);
      if (!ref.mounted) return;
      if (next.isEmpty) {
        ref.read(placesHasMoreProvider.notifier).state = false;
        return;
      }
      final seen = {for (final p in state) p.id};
      final additions = [for (final p in next) if (!seen.contains(p.id)) p];
      if (additions.isNotEmpty) {
        final merged = [...state, ...additions];
        state = merged;
        _syncTripCatalog(merged);
      }
      if (next.length < pageSize || additions.isEmpty) {
        ref.read(placesHasMoreProvider.notifier).state = false;
      }
    } catch (e) {
      logFailure('placesProvider loadMore', e);
    } finally {
      _loadingMore = false;
    }
  }

  /// Best-effort device position for nearest-first sorting — delegates to
  /// the shared bestEffortPosition() helper, then records why into
  /// placesLocationStatusProvider so the UI can surface it instead of
  /// silently looking unsorted.
  Future<Position?> _currentPosition() async {
    final (pos, result) = await bestEffortPosition();
    if (!ref.mounted) return pos;
    ref.read(placesLocationStatusProvider.notifier).state = switch (result) {
      DeviceLocationResult.granted => PlacesLocationStatus.sorted,
      DeviceLocationResult.deniedForever => PlacesLocationStatus.deniedForever,
      DeviceLocationResult.unavailable => PlacesLocationStatus.unavailable,
    };
    return pos;
  }
}

final placesProvider = NotifierProvider<PlacesNotifier, List<Place>>(PlacesNotifier.new);

// ── categories (dynamic from server) ──────────────────────────────

/// How long a fetched category list counts as fresh enough to skip the
/// launch/resume refetch.
const kCategoriesFreshFor = Duration(minutes: 30);

class CategoriesNotifier extends Notifier<List<VendorCategory>> {
  Timer? _timer;
  AppLifecycleListener? _lifecycleListener;

  @override
  List<VendorCategory> build() {
    ref.onDispose(() {
      _timer?.cancel();
      _lifecycleListener?.dispose();
    });
    Future.microtask(_refreshIfStale);
    // Re-poll periodically as a backstop, and also refresh when the app
    // comes back to the foreground — an admin-added category (or icon
    // change) then reaches an already-running app instance on the next
    // resume instead of waiting up to 24h for the periodic timer. Both the
    // launch and resume checks skip the request if the list was fetched in
    // the last kCategoriesFreshFor, so quick app switches don't refetch it.
    _timer?.cancel();
    _timer = Timer.periodic(const Duration(hours: 24), (_) => refresh());
    _lifecycleListener?.dispose();
    _lifecycleListener = AppLifecycleListener(onResume: _refreshIfStale);
    final cached = ref.read(localStoreProvider).getJsonList(StoreKeys.categories);
    if (cached != null && cached.isNotEmpty) {
      final categories = <VendorCategory>[];
      for (final raw in cached) {
        try {
          final cat = VendorCategory.fromJson((raw as Map).cast<String, dynamic>());
          final id = cat.id.toLowerCase();
          if (id != 'general' && id != 'genaral' && id != 'uncategorized') {
            categories.add(cat);
          }
        } catch (e) {
          debugPrint('CategoriesNotifier: skipping unparseable category: ${describeError(e)}');
        }
      }
      if (categories.isNotEmpty) {
        vendorCategories = categories;
        return categories;
      }
    }
    return vendorCategories;
  }

  Future<void> _refreshIfStale() async {
    final at = int.tryParse(ref.read(localStoreProvider).getString(StoreKeys.categoriesAt) ?? '');
    if (freshFor(at, kCategoriesFreshFor) != null) return;
    await refresh();
  }

  Future<void> refresh() async {
    try {
      final store = ref.read(localStoreProvider);
      final cachedEtag = state.isNotEmpty ? store.getString(StoreKeys.categoriesEtag) : null;
      final res = await ref.read(apiProvider).dio.get(
            '/categories',
            options: Options(
              headers: cachedEtag != null ? {'If-None-Match': cachedEtag} : null,
              validateStatus: (s) => s != null && ((s >= 200 && s < 300) || s == 304),
            ),
          );
      if (res.statusCode == 304) {
        await store.setString(StoreKeys.categoriesAt, '${DateTime.now().millisecondsSinceEpoch}');
        return;
      }
      final list = res.data as List;
      if (list.isEmpty) return;
      final categories = <VendorCategory>[];
      for (final raw in list) {
        try {
          final cat = VendorCategory.fromJson((raw as Map).cast<String, dynamic>());
          final id = cat.id.toLowerCase();
          if (id != 'general' && id != 'genaral' && id != 'uncategorized') {
            categories.add(cat);
          }
        } catch (e) {
          debugPrint('CategoriesNotifier: skipping unparseable category: ${describeError(e)}');
        }
      }
      if (categories.isEmpty) return;
      state = categories;
      vendorCategories = categories; // update global fallback synchronously
      await store.setJsonList(StoreKeys.categories, list);
      await store.setString(StoreKeys.categoriesAt, '${DateTime.now().millisecondsSinceEpoch}');
      final etag = res.headers.value('etag');
      if (etag != null && etag.isNotEmpty) {
        await store.setString(StoreKeys.categoriesEtag, etag);
      }
    } catch (e) {
      logFailure('categoriesProvider refresh', e);
    }
  }
}

final categoriesProvider = NotifierProvider<CategoriesNotifier, List<VendorCategory>>(CategoriesNotifier.new);

// ── group ─────────────────────────────────────────────────────────

class GroupNotifier extends Notifier<Group> {
  @override
  Group build() {
    Future.microtask(_pull);
    final store = ref.read(localStoreProvider);
    final json = store.getJson(StoreKeys.group);
    // Older builds started everyone on the same sample group (code
    // WLG-4K2), so a saved copy of it isn't really this user's. The server
    // gives a saved one a new code, which the pull above picks up.
    if (json != null && json['code'] != _legacySampleGroupCode) return Group.fromJson(json);
    final blank = Group(name: '$kBrandName Crew', code: newGroupCode(), memberIds: const []);
    store.setJson(StoreKeys.group, blank.toJson());
    return blank;
  }

  static const _legacySampleGroupCode = 'WLG-4K2';

  Future<void> _pull() async {
    if (!ref.read(authProvider)) return;
    try {
      final res = await ref.read(apiProvider).dio.get('/me/group');
      final data = res.data;
      if (data is Map<String, dynamic> && data['code'] != null) {
        state = Group.fromJson(data);
        await ref.read(localStoreProvider).setJson(StoreKeys.group, state.toJson());
        _syncKnownTravelers();
      }
    } catch (e) {
      logFailure('group: pull', e);
    }
  }

  /// Keeps tripWho()'s lookup pool (trip_common.dart) current — trip
  /// collaborators are drawn from the same real group members shown
  /// elsewhere.
  void _syncKnownTravelers() {
    seed.travelers = state.members.map(Traveler.fromGroupMember).toList();
  }

  void _persist(Group g) {
    state = g;
    ref.read(localStoreProvider).setJson(StoreKeys.group, g.toJson());
    if (ref.read(authProvider)) {
      _push(g);
    }
  }

  /// The server swaps out a code another group already uses, so adopt
  /// whatever code it saved — the live-location socket only lets us in
  /// under that one.
  Future<void> _push(Group g) async {
    try {
      final res = await ref.read(apiProvider).dio.put('/me/group', data: g.toJson());
      final code = res.data is Map ? res.data['code'] : null;
      if (code is String && code.isNotEmpty && code != state.code) {
        state = state.copyWith(code: code);
        await ref.read(localStoreProvider).setJson(StoreKeys.group, state.toJson());
      }
    } catch (e) {
      logFailure('group: push', e);
    }
  }

  void addMember(String id) {
    if (state.memberIds.contains(id)) return;
    _persist(state.copyWith(memberIds: [...state.memberIds, id]));
  }

  void removeMember(String id) {
    _persist(state.copyWith(memberIds: state.memberIds.where((m) => m != id).toList()));
  }

  void leave() => _persist(state.copyWith(memberIds: []));
}

// ── nearby travellers (live location, opt-in) ──────────────────────

/// Reports the device's position (only while the user has opted into
/// location sharing) and fetches other opted-in travellers nearby. Only
/// runs while something is actually watching nearbyTravellersProvider
/// (Riverpod tears the notifier down otherwise) — e.g. the Discover map.
class NearbyTravellersNotifier extends Notifier<List<NearbyTraveller>> {
  Timer? _timer;

  @override
  List<NearbyTraveller> build() {
    ref.onDispose(() => _timer?.cancel());
    final shareLocation = ref.watch(meProvider)?['shareLocation'] as bool? ?? false;
    _timer?.cancel();
    if (shareLocation && ref.watch(authProvider)) {
      Future.microtask(_tick);
      _timer = Timer.periodic(const Duration(minutes: 2), (_) => _tick());
    }
    return shareLocation ? (stateOrNull ?? const []) : const [];
  }

  Future<void> _tick() async {
    try {
      final (pos, _) = await bestEffortPosition();
      if (pos == null) return;
      await ref.read(apiProvider).dio.put('/me/location', data: {'lat': pos.latitude, 'lng': pos.longitude});
      final res = await ref.read(apiProvider).dio.get('/travellers/nearby');
      state = [for (final t in (res.data as List)) NearbyTraveller.fromJson((t as Map).cast<String, dynamic>())];
      // Extend tripWho()'s lookup pool (trip_common.dart) with real nearby
      // travellers too, alongside group members — trip_share_sheet.dart's
      // "invite travellers" suggestions draw from the same pool.
      final knownIds = seed.travelers.map((t) => t.id).toSet();
      seed.travelers = [
        ...seed.travelers,
        for (final t in state)
          if (!knownIds.contains(t.id)) Traveler.fromNearby(t),
      ];
    } catch (e) {
      logFailure('nearby travellers: refresh', e);
      // Offline, permission denied, or not opted in server-side — leave
      // the last-known state rather than clearing it on a transient error.
    }
  }
}

final nearbyTravellersProvider = NotifierProvider<NearbyTravellersNotifier, List<NearbyTraveller>>(
  NearbyTravellersNotifier.new,
);

final groupProvider = NotifierProvider<GroupNotifier, Group>(GroupNotifier.new);

// ── trip (whole-document sync, debounced PUT) ─────────────────────

class TripNotifier extends Notifier<Trip> {
  Timer? _pushTimer;

  @override
  Trip build() {
    ref.onDispose(() => _pushTimer?.cancel());
    final json = ref.read(localStoreProvider).getJson(StoreKeys.trip);
    final hasLocal = json != null;
    Future.microtask(() => _pull(adopt: !hasLocal));
    return hasLocal ? cleanLegacySampleTrip(Trip.fromJson(json)) : _blankTrip();
  }

  /// A new user's first trip: three empty days from today.
  static Trip _blankTrip() => Trip(
        name: '$kBrandName Trip',
        code: newTripCode(),
        startDate: todayIso(),
        collaborators: const [],
        days: [for (var i = 0; i < 3; i++) TripDay(id: tripNewId('d'), stops: const [])],
      );

  Future<void> _pull({required bool adopt}) async {
    if (!ref.read(authProvider)) return;
    // Offline edits from an earlier session go up before anything is read,
    // so the server's older copy doesn't win.
    if (!adopt && _pushPending) {
      await _push();
      return;
    }
    try {
      final res = await ref.read(apiProvider).dio.get('/me/trip');
      final data = res.data;
      if (data is Map<String, dynamic> && data['days'] != null) {
        // The server may say which of its trips (GET /me/trips) this is.
        final rawId = data['serverId'] ?? data['id'] ?? data['tripId'];
        final serverId = rawId is String && rawId.isNotEmpty ? rawId : null;
        if (adopt) {
          final pulled = cleanLegacySampleTrip(Trip.fromJson(data));
          state = pulled.serverId == null && serverId != null ? pulled.copyWith(serverId: serverId) : pulled;
          await ref.read(localStoreProvider).setJson(StoreKeys.trip, state.toJson());
        } else if (serverId != null && state.serverId == null && data['code'] == state.code) {
          adoptServerLink(state.code, serverId);
        }
      } else if (!adopt) {
        _schedulePush(); // server empty, local exists — push ours up
      }
    } catch (e) {
      logFailure('trip: pull', e);
    }
  }

  /// Edits made while the last push couldn't reach the server (offline):
  /// the device copy has them, and the next app start sends them first.
  bool get _pushPending => ref.read(localStoreProvider).getBool(StoreKeys.tripPushPending);

  void _schedulePush() {
    if (!ref.read(authProvider)) return;
    _pushTimer?.cancel();
    _pushTimer = Timer(const Duration(milliseconds: 800), _push);
  }

  Future<void> _push() async {
    final store = ref.read(localStoreProvider);
    final sent = state;
    try {
      await ref.read(apiProvider).dio.put('/me/trip', data: sent.toJson());
      if (ref.mounted && identical(state, sent)) await store.setBool(StoreKeys.tripPushPending, false);
    } catch (e) {
      // Only when the server couldn't be reached; one that answered with an
      // error would refuse the same copy again on every start.
      logFailure('trip: push', e);
      if (e is DioException && e.response == null) await store.setBool(StoreKeys.tripPushPending, true);
    }
  }

  void update(Trip trip) {
    state = trip;
    ref.read(localStoreProvider).setJson(StoreKeys.trip, trip.toJson());
    ref.read(savedTripsProvider.notifier).saveTrip(trip);
    _schedulePush();
  }

  /// Records the server's id (and updatedAt) for the current trip, found by
  /// the trips sync. Changes nothing else and sends nothing.
  void adoptServerLink(String code, String serverId, [String? updatedAt]) {
    if (state.code != code) return;
    state = state.copyWith(serverId: serverId, serverUpdatedAt: updatedAt);
    ref.read(localStoreProvider).setJson(StoreKeys.trip, state.toJson());
  }

  void setDayLocation(int dayIndex, {String? location, String? regionId}) {
    if (dayIndex < 0 || dayIndex >= state.days.length) return;
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(
      location: location,
      regionId: regionId,
      clearLocation: location == null,
    );
    update(state.copyWith(days: days));
  }

  /// Adds or updates a multi-day area segment (1-based inclusive [startDay]..[endDay]),
  /// resolving overlaps with existing segments and syncing [TripDay.location]/[regionId].
  void upsertAreaSegment({
    String? id,
    required String location,
    String? regionId,
    required int startDay,
    required int endDay,
  }) {
    if (state.days.isEmpty) return;
    final maxDay = state.days.length;
    var s = startDay.clamp(1, maxDay);
    var e = endDay.clamp(1, maxDay);
    if (s > e) {
      final tmp = s;
      s = e;
      e = tmp;
    }

    final segId = id ?? tripNewId('seg_');
    final nextSegments = <TripSegment>[];
    for (final existing in state.segments) {
      if (existing.id == segId) continue;
      if (existing.endDay < s || existing.startDay > e) {
        nextSegments.add(existing);
      } else if (existing.startDay < s && existing.endDay > e) {
        nextSegments.add(existing.copyWith(endDay: s - 1));
        nextSegments.add(existing.copyWith(id: tripNewId('seg_'), startDay: e + 1));
      } else if (existing.startDay < s) {
        nextSegments.add(existing.copyWith(endDay: s - 1));
      } else if (existing.endDay > e) {
        nextSegments.add(existing.copyWith(startDay: e + 1));
      }
      // Otherwise completely covered by [s, e] -> dropped.
    }

    nextSegments.add(TripSegment(
      id: segId,
      location: location,
      regionId: regionId,
      startDay: s,
      endDay: e,
    ));
    nextSegments.sort((a, b) => a.startDay.compareTo(b.startDay));

    final days = [...state.days];
    for (var i = s - 1; i <= e - 1; i++) {
      days[i] = days[i].copyWith(location: location, regionId: regionId);
    }
    update(state.copyWith(days: days, segments: nextSegments));
  }

  /// Removes an area segment by [segmentId] and clears synced day locations for its range.
  void removeAreaSegment(String segmentId) {
    final idx = state.segments.indexWhere((s) => s.id == segmentId);
    if (idx == -1) return;
    final removed = state.segments[idx];
    final nextSegments = [...state.segments]..removeAt(idx);
    final days = [...state.days];
    final s = removed.startDay.clamp(1, days.length);
    final e = removed.endDay.clamp(1, days.length);
    for (var i = s - 1; i <= e - 1; i++) {
      if (days[i].location == removed.location) {
        days[i] = days[i].copyWith(clearLocation: true);
      }
    }
    update(state.copyWith(days: days, segments: nextSegments));
  }

  void addStop(int dayIndex, TripStop stop) {
    final days = [...state.days];
    final stops = [...days[dayIndex].stops, stop]..sort((a, b) => a.time.compareTo(b.time));
    days[dayIndex] = days[dayIndex].copyWith(stops: stops);
    update(state.copyWith(days: days));
  }

  void removeStop(int dayIndex, String stopId) {
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(stops: days[dayIndex].stops.where((s) => s.id != stopId).toList());
    update(state.copyWith(days: days));
  }

  void toggleSkipStop(int dayIndex, String stopId) {
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(
      stops: [for (final s in days[dayIndex].stops) s.id == stopId ? s.copyWith(skipped: !s.skipped) : s],
    );
    update(state.copyWith(days: days));
  }

  void toggleSkipDay(int dayIndex) {
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(skipped: !days[dayIndex].skipped);
    update(state.copyWith(days: days));
  }

  void setStopTime(int dayIndex, String stopId, int mins) {
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(
      stops: [for (final s in days[dayIndex].stops) s.id == stopId ? s.copyWith(time: mins) : s],
    );
    update(state.copyWith(days: days));
  }

  /// Swap a stop with its neighbour but keep the time slots in place,
  /// so the timeline stays chronological (prototype semantics).
  void moveStop(int dayIndex, int ix, int dir) {
    final stops = [...state.days[dayIndex].stops];
    final j = ix + dir;
    if (j < 0 || j >= stops.length) return;
    final a = stops[ix], b = stops[j];
    stops[ix] = b.copyWith(time: a.time);
    stops[j] = a.copyWith(time: b.time);
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(stops: stops);
    update(state.copyWith(days: days));
  }

  /// Drag-and-drop within a day: move the stop at [from] to [to] and keep
  /// the day's time slots where they were (like [moveStop]), so the
  /// timeline stays chronological.
  void reorderStop(int dayIndex, int from, int to) {
    if (dayIndex < 0 || dayIndex >= state.days.length) return;
    final stops = [...state.days[dayIndex].stops];
    if (from < 0 || from >= stops.length || to < 0 || to >= stops.length || from == to) return;
    final times = stops.map((s) => s.time).toList();
    stops.insert(to, stops.removeAt(from));
    final days = [...state.days];
    days[dayIndex] = days[dayIndex].copyWith(stops: [
      for (final (i, s) in stops.indexed) s.copyWith(time: times[i]),
    ]);
    update(state.copyWith(days: days));
  }

  /// Move a stop from one index to another, possibly crossing days.
  void moveStopBetweenDays(int oldDayIx, int oldStopIx, int newDayIx, int newStopIx) {
    if (oldDayIx < 0 || oldDayIx >= state.days.length || newDayIx < 0 || newDayIx >= state.days.length) return;

    final oldStops = [...state.days[oldDayIx].stops];
    if (oldStopIx < 0 || oldStopIx >= oldStops.length) return;

    final stop = oldStops.removeAt(oldStopIx);

    if (oldDayIx == newDayIx) {
      if (newStopIx > oldStops.length) newStopIx = oldStops.length;
      oldStops.insert(newStopIx, stop);

      final days = [...state.days];
      days[oldDayIx] = days[oldDayIx].copyWith(stops: oldStops);
      update(state.copyWith(days: days));
    } else {
      final newStops = [...state.days[newDayIx].stops];
      if (newStopIx > newStops.length) newStopIx = newStops.length;

      int time = 9 * 60;
      if (newStops.isNotEmpty) {
        if (newStopIx == 0) {
          time = newStops.first.time - 60;
        } else if (newStopIx >= newStops.length) {
          time = newStops.last.time + 60;
        } else {
          time = (newStops[newStopIx - 1].time + newStops[newStopIx].time) ~/ 2;
        }
      }
      // Stays on that day's clock (00:00 to 23:59).
      time = time.clamp(0, 24 * 60 - 1);

      newStops.insert(newStopIx, stop.copyWith(time: time));

      final days = [...state.days];
      days[oldDayIx] = days[oldDayIx].copyWith(stops: oldStops);
      days[newDayIx] = days[newDayIx].copyWith(stops: newStops);
      update(state.copyWith(days: days));
    }
  }

  /// New stop from the catalog: 90 min after the last stop (clamped to
  /// 23:30), or the item's suggested time on an empty day.
  void addCatalogStop(int dayIndex, TripCatalogItem item) {
    final stops = state.days[dayIndex].stops;
    final parts = item.hint.split(':');
    final hinted = (int.tryParse(parts[0]) ?? 9) * 60 + (parts.length > 1 ? int.tryParse(parts[1]) ?? 0 : 0);
    final t = stops.isEmpty ? hinted : (stops.last.time + 90).clamp(0, 23 * 60 + 30);
    addStop(dayIndex, TripStop(id: tripNewId('s'), placeId: item.id, time: t, by: 'me'));
  }

  void addCustomStop(int dayIndex, String name) {
    final stops = state.days[dayIndex].stops;
    final t = stops.isEmpty ? 9 * 60 : (stops.last.time + 90).clamp(0, 23 * 60 + 30);
    addStop(
      dayIndex,
      TripStop(
        id: tripNewId('s'),
        placeId: '',
        time: t,
        by: 'me',
        custom: CustomStopInfo(name: name),
      ),
    );
  }

  /// A place found outside the catalog (e.g. from a reel), with its real
  /// coordinates rather than CustomStopInfo's default position.
  void addGeoStop(int dayIndex, {required String name, required double lat, required double lng, String type = 'Saved place', String icon = 'MapPin'}) {
    final stops = state.days[dayIndex].stops;
    final t = stops.isEmpty ? 9 * 60 : (stops.last.time + 90).clamp(0, 23 * 60 + 30);
    addStop(
      dayIndex,
      TripStop(
        id: tripNewId('s'),
        placeId: '',
        time: t,
        by: 'me',
        custom: CustomStopInfo(name: name, type: type, icon: icon, lat: lat, lng: lng),
      ),
    );
  }

  /// Adds an audio guide story to [dayIndex] as an `audio_guide` stop, at
  /// [lat]/[lng] when the story has a place or region. Returns false (and
  /// changes nothing) when that story is already on that day.
  bool addAudioGuideStop(
    int dayIndex, {
    required String contentId,
    required String title,
    double? lat,
    double? lng,
  }) {
    if (dayIndex < 0 || dayIndex >= state.days.length) return false;
    final stops = state.days[dayIndex].stops;
    if (stops.any((s) => s.isAudioGuide && s.contentId == contentId)) return false;
    final t = stops.isEmpty ? 9 * 60 : (stops.last.time + 90).clamp(0, 23 * 60 + 30);
    addStop(
      dayIndex,
      TripStop(
        id: tripNewId('ag_'),
        placeId: '',
        time: t,
        by: 'me',
        kind: TripStop.kindAudioGuide,
        contentId: contentId,
        custom: CustomStopInfo(
          name: title,
          type: 'Audio guide',
          icon: 'Headphones',
          lat: lat ?? 5.9749,
          lng: lng ?? 80.4293,
        ),
      ),
    );
    return true;
  }

  /// Adds [place] to [dayIndex], at [at] (minutes since midnight) when
  /// given, else 90 min after the last stop. A place the trip catalog
  /// doesn't hold (e.g. a day-planner pick from further away) keeps its own
  /// name and position so the stop still shows.
  void addPlaceStop(int dayIndex, Place place, {int? at}) {
    final stops = state.days[dayIndex].stops;
    final t = at ?? (stops.isEmpty ? 9 * 60 : (stops.last.time + 90).clamp(0, 23 * 60 + 30));
    final inCatalog = tripCatalog.any((c) => c.id == place.id);
    addStop(
      dayIndex,
      TripStop(
        id: tripNewId('s'),
        placeId: place.id,
        time: t,
        by: 'me',
        custom: place.id.startsWith('gplace_')
            ? CustomStopInfo(name: place.name)
            : (!inCatalog && place.lat.isFinite && place.lng.isFinite && (place.lat != 0 || place.lng != 0))
                ? CustomStopInfo(
                    name: place.name,
                    type: place.type.isEmpty ? 'Place' : place.type,
                    icon: place.icon.isEmpty ? 'MapPin' : place.icon,
                    lat: place.lat,
                    lng: place.lng,
                    cost: place.cost,
                  )
                : null,
      ),
    );
  }

  void addDay() {
    update(
      state.copyWith(
        days: [
          ...state.days,
          TripDay(id: tripNewId('d'), stops: const []),
        ],
      ),
    );
  }

  /// Removes the day at [dayIndex] with its stops; the days after it move
  /// up one, and the area segments follow (a segment of only that day goes).
  /// A trip keeps at least one day.
  void removeDay(int dayIndex) {
    if (state.days.length <= 1 || dayIndex < 0 || dayIndex >= state.days.length) return;
    final days = [...state.days]..removeAt(dayIndex);
    update(state.copyWith(days: days, segments: segmentsWithoutDay(state.segments, dayIndex)));
  }

  /// A new trip becomes the current one. [party], [pace] and [interests]
  /// shape its day suggestions; [segments] (e.g. from a route idea) set
  /// where each day is.
  void createTrip(
    String name,
    int days,
    String startDate, {
    String? party,
    String? pace,
    List<String> interests = const [],
    List<TripSegment> segments = const [],
  }) {
    final previous = state.code;
    update(
      Trip(
        name: name.trim().isEmpty ? '$kBrandName Trip' : name.trim(),
        code: newTripCode(),
        startDate: startDate,
        collaborators: const [],
        days: [
          for (var i = 0; i < days; i++)
            () {
              final seg = segments.where((s) => s.containsDayIndex(i)).firstOrNull;
              return TripDay(id: tripNewId('d'), stops: const [], location: seg?.location, regionId: seg?.regionId);
            }(),
        ],
        segments: segments,
        party: party,
        pace: pace,
        interests: interests,
      ),
    );
    // The trip that was current now syncs through /me/trips.
    ref.read(savedTripsProvider.notifier).requestSync(previous);
  }

  void switchActiveTrip(String code) {
    final previous = state.code;
    final all = ref.read(savedTripsProvider);
    final target = all.firstWhere((t) => t.code == code, orElse: () => state);
    update(target);
    if (previous != target.code) ref.read(savedTripsProvider.notifier).requestSync(previous);
  }

  void deleteTrip(String code) {
    ref.read(savedTripsProvider.notifier).deleteTrip(code);
    final remaining = ref.read(savedTripsProvider);
    if (remaining.isNotEmpty) {
      update(remaining.first);
    } else {
      createTrip('$kBrandName Trip', 3, todayIso());
    }
  }

  void updateTripDetails(String code, String newName, String newStartDate, int newDays) {
    final all = ref.read(savedTripsProvider);
    final target = all.firstWhere((t) => t.code == code, orElse: () => state);
    final trimmedName = newName.trim().isEmpty ? target.name : newName.trim();

    List<TripDay> days = [...target.days];
    if (newDays > days.length) {
      final toAdd = newDays - days.length;
      for (var i = 0; i < toAdd; i++) {
        days.add(TripDay(id: tripNewId('d'), stops: const []));
      }
    } else if (newDays < days.length && newDays > 0) {
      days = days.take(newDays).toList();
    }

    final updated = target.copyWith(name: trimmedName, startDate: newStartDate, days: days);

    ref.read(savedTripsProvider.notifier).saveTrip(updated);
    if (state.code == code) {
      state = updated;
      ref.read(localStoreProvider).setJson(StoreKeys.trip, updated.toJson());
      _schedulePush();
    }
  }

  void addCollaborator(String id) {
    if (state.collaborators.contains(id)) return;
    update(state.copyWith(collaborators: [...state.collaborators, id]));
  }

  void removeCollaborator(String id) =>
      update(state.copyWith(collaborators: state.collaborators.where((c) => c != id).toList()));

  // ── inspiration links ──────────────────────────────────────────────

  void addInspiration(InspirationLink link) {
    if (state.inspirations.any((l) => l.url == link.url)) return; // dedupe by URL
    update(state.copyWith(inspirations: [link, ...state.inspirations]));
  }

  void removeInspiration(String id) {
    update(state.copyWith(inspirations: state.inspirations.where((l) => l.id != id).toList()));
  }

  void editInspirationNote(String id, String note) {
    update(state.copyWith(inspirations: [for (final l in state.inspirations) l.id == id ? l.copyWith(note: note) : l]));
  }
}

final tripProvider = NotifierProvider<TripNotifier, Trip>(TripNotifier.new);

/// Where the stop [stopId] is in [trip]: its day and its index in that day.
({int day, int index})? tripStopLocation(Trip trip, String stopId) {
  for (final (d, day) in trip.days.indexed) {
    final i = day.stops.indexWhere((s) => s.id == stopId);
    if (i >= 0) return (day: d, index: i);
  }
  return null;
}

/// [segments] after the day at [dayIndex] (0-based) is removed: segments
/// after it move up a day, one that spans it gets a day shorter, and one of
/// only that day is dropped.
List<TripSegment> segmentsWithoutDay(List<TripSegment> segments, int dayIndex) {
  final n = dayIndex + 1;
  return [
    for (final s in segments)
      if (s.endDay < n)
        s
      else if (s.startDay > n)
        s.copyWith(startDay: s.startDay - 1, endDay: s.endDay - 1)
      else if (s.startDay < s.endDay)
        s.copyWith(endDay: s.endDay - 1),
  ];
}

/// A trip day (0-based) the Trip tab should open on next, set by flows that
/// add stops from elsewhere (the Local Guide). The Trip tab clears it.
class TripFocusDayNotifier extends Notifier<int?> {
  @override
  int? build() => null;
  void focus(int day) => state = day;
  void clear() => state = null;
}

final tripFocusDayProvider = NotifierProvider<TripFocusDayNotifier, int?>(TripFocusDayNotifier.new);

/// Saved trips collection: every trip on the device, kept in sync with the
/// server's trips (GET/POST/PUT/DELETE /me/trips) when signed in. The device
/// copy stays the cache and the offline fallback; see trips_sync.dart.
class SavedTripsNotifier extends Notifier<List<Trip>> {
  final Map<String, Timer> _pushTimers = {};
  bool _syncing = false;

  TripsApi get _api => ref.read(tripsApiProvider);

  @override
  List<Trip> build() {
    ref.onDispose(() {
      for (final t in _pushTimers.values) {
        t.cancel();
      }
      _pushTimers.clear();
    });
    // Read, not watched: AuthNotifier invalidates this on sign-in/out.
    if (ref.read(authProvider)) Future.microtask(syncWithServer);
    final store = ref.read(localStoreProvider);
    final jsonList = store.getJsonList(StoreKeys.allTrips);
    if (jsonList != null && jsonList.isNotEmpty) {
      return [for (final j in jsonList) cleanLegacySampleTrip(Trip.fromJson(j as Map<String, dynamic>))];
    }
    final seed = ref.read(tripProvider);
    return [seed];
  }

  void saveTrip(Trip trip) {
    final list = [...state];
    final index = list.indexWhere((t) => t.code == trip.code);
    if (index >= 0) {
      list[index] = trip;
    } else {
      list.insert(0, trip);
    }
    state = list;
    _persist();
    requestSync(trip.code);
  }

  void deleteTrip(String code) {
    final serverId = state.where((t) => t.code == code).firstOrNull?.serverId;
    state = state.where((t) => t.code != code).toList();
    _persist();
    _pushTimers.remove(code)?.cancel();
    _setDirty(code, false);
    if (serverId != null) {
      final pending = {..._pendingDeletes(), serverId};
      _savePendingDeletes(pending);
      if (ref.read(authProvider)) Future.microtask(_sendDeletes);
    }
  }

  /// Marks [code] as changed and sends it up shortly (signed in only).
  void requestSync(String code) {
    _setDirty(code, true);
    if (!ref.read(authProvider)) return;
    _pushTimers.remove(code)?.cancel();
    _pushTimers[code] = Timer(const Duration(milliseconds: 1500), () {
      _pushTimers.remove(code);
      _push(code);
    });
  }

  /// Pulls the server's trips into the device's and sends up local
  /// changes. Best effort: offline, or before the server has the trips
  /// API, the device copy is left as it is.
  Future<void> syncWithServer() async {
    if (_syncing || !ref.read(authProvider)) return;
    _syncing = true;
    try {
      await _sendDeletes();
      final server = await _api.list();
      if (server == null || !ref.mounted) return;
      final deleted = _pendingDeletes();
      final current = ref.read(tripProvider);
      final merged = mergeServerTrips(
        state,
        [for (final s in server) if (!deleted.contains(s['id'])) s],
        currentCode: current.code,
        dirty: _dirty(),
      );
      state = merged.trips;
      _persist();
      final linked = merged.trips.where((t) => t.code == current.code).firstOrNull?.serverId;
      if (linked != null && current.serverId == null) {
        ref.read(tripProvider.notifier).adoptServerLink(current.code, linked);
      }
      for (final code in merged.push) {
        _setDirty(code, true);
        await _push(code);
        if (!ref.mounted) return;
      }
    } catch (e) {
      logFailure('trips sync', e);
    } finally {
      _syncing = false;
    }
  }

  Future<void> _push(String code) async {
    if (!ref.mounted || !ref.read(authProvider)) return;
    final trip = state.where((t) => t.code == code).firstOrNull;
    final isCurrent = ref.read(tripProvider).code == code;
    if (trip == null || (isCurrent && trip.serverId == null)) {
      // Gone, or the current trip, which only /me/trip creates.
      _setDirty(code, false);
      return;
    }
    try {
      final pushed = await _api.push(trip, items: !isCurrent);
      if (pushed == null || !ref.mounted) return;
      final ix = state.indexWhere((t) => t.code == code);
      if (ix < 0) return;
      final latest = state[ix];
      final list = [...state];
      list[ix] = latest.copyWith(serverId: pushed.serverId, serverUpdatedAt: pushed.serverUpdatedAt);
      state = list;
      _persist();
      if (identical(latest, trip)) _setDirty(code, false);
      if (isCurrent && pushed.serverId != null) {
        ref.read(tripProvider.notifier).adoptServerLink(code, pushed.serverId!, pushed.serverUpdatedAt);
      }
    } catch (e) {
      // Offline or refused: stays marked, sent on the next sync.
      logFailure('trip push', e);
    }
  }

  Future<void> _sendDeletes() async {
    final pending = _pendingDeletes();
    if (pending.isEmpty || !ref.read(authProvider)) return;
    final left = {...pending};
    for (final id in pending) {
      try {
        await _api.delete(id);
        left.remove(id);
      } catch (_) {
        break;
      }
    }
    if (_api.unavailable) left.clear();
    _savePendingDeletes(left);
  }

  Set<String> _readSet(String key) => {
        for (final v in ref.read(localStoreProvider).getJsonList(key) ?? const [])
          if (v is String) v,
      };

  Set<String> _dirty() => _readSet(StoreKeys.tripsDirty);

  void _setDirty(String code, bool dirty) {
    final set = _dirty();
    final changed = dirty ? set.add(code) : set.remove(code);
    if (changed) ref.read(localStoreProvider).setJsonList(StoreKeys.tripsDirty, set.toList());
  }

  Set<String> _pendingDeletes() => _readSet(StoreKeys.tripsPendingDeletes);

  void _savePendingDeletes(Set<String> ids) =>
      ref.read(localStoreProvider).setJsonList(StoreKeys.tripsPendingDeletes, ids.toList());

  void _persist() {
    final store = ref.read(localStoreProvider);
    store.setJsonList(StoreKeys.allTrips, [for (final t in state) t.toJson()]);
  }
}

/// The server's trips API (trips_sync.dart), shared by the trips sync, the
/// trip feedback and a trip day's events.
final tripsApiProvider = Provider<TripsApi>((ref) => TripsApi(ref.watch(apiProvider).dio));

final savedTripsProvider = NotifierProvider<SavedTripsNotifier, List<Trip>>(SavedTripsNotifier.new);

// ── deal claims (server-issued single-use SPOTTO codes) ───────────

/// The key a redeemed deal is remembered by: the place and the deal, so a
/// new deal at the same place can still be claimed after an earlier one
/// was used.
String dealKey(Place place) => place.deal.id != null ? '${place.id}|${place.deal.id}' : place.id;

class ClaimsNotifier extends Notifier<Map<String, String>> {
  @override
  Map<String, String> build() {
    Future.microtask(_pull);
    final json = ref.read(localStoreProvider).getJson(StoreKeys.claims);
    return json?.map((k, v) => MapEntry(k, v as String)) ?? {};
  }

  Future<void> _pull() async {
    if (!ref.read(authProvider)) return;
    try {
      final res = await ref.read(apiProvider).dio.get('/me/claims');
      final coupons = <String, ClaimedCoupon>{
        for (final c in (res.data as List))
          if ((c as Map)['status'] == null || c['status'] == 'claimed')
            (c['placeId'] as String): ClaimedCoupon.fromJson(Map<String, dynamic>.from(c)),
      };
      state = {for (final e in coupons.entries) e.key: e.value.code};
      await ref.read(localStoreProvider).setJson(StoreKeys.claims, state);
      ref.read(couponsProvider.notifier).replaceAll(coupons);
    } catch (e) {
      logFailure('claims: pull', e);
    }
  }

  void removeClaim(String placeId) {
    ref.read(couponsProvider.notifier).remove(placeId);
    if (!state.containsKey(placeId)) return;
    final updated = Map<String, String>.from(state)..remove(placeId);
    state = updated;
    ref.read(localStoreProvider).setJson(StoreKeys.claims, state);
  }

  /// Claims a place's deal on the server → a free personal coupon (short
  /// code plus the QR token). Throws on network failure (callers show an
  /// error state). offerId links the claim back to the specific vendor
  /// Offer (when the deal came from one) so the vendor sees real
  /// claimed/redeemed stats for it. No payment is ever asked for.
  Future<String> claim(String placeId, {String? offerId, String offerLabel = '', String offerValue = ''}) async {
    final existing = state[placeId];
    if (existing != null) return existing;
    final res = await ref
        .read(apiProvider)
        .dio
        .post(
          '/claims',
          data: {'placeId': placeId, 'offerId': ?offerId, 'offerLabel': offerLabel, 'offerValue': offerValue},
        );
    final coupon = ClaimedCoupon.fromJson(Map<String, dynamic>.from(res.data as Map));
    state = {...state, placeId: coupon.code};
    ref.read(localStoreProvider).setJson(StoreKeys.claims, state);
    ref.read(couponsProvider.notifier).put(placeId, coupon);
    return coupon.code;
  }

  String? codeFor(String placeId) => state[placeId];

  /// Records a deal code the server issued some other way (a reserve-to-
  /// unlock deal's code comes with its confirmed booking, not a claim),
  /// then fetches the coupon's details (QR token, expiry) in the
  /// background.
  void adopt(String placeId, String code) {
    if (state[placeId] == code) return;
    state = {...state, placeId: code};
    ref.read(localStoreProvider).setJson(StoreKeys.claims, state);
    Future.microtask(_pull);
  }
}

final claimsProvider = NotifierProvider<ClaimsNotifier, Map<String, String>>(ClaimsNotifier.new);

/// The details of each claimed coupon by place (QR token, venue, expiry),
/// kept beside [claimsProvider]'s codes and cached for offline use.
class CouponsNotifier extends Notifier<Map<String, ClaimedCoupon>> {
  @override
  Map<String, ClaimedCoupon> build() {
    final json = ref.read(localStoreProvider).getJson(StoreKeys.coupons);
    final out = <String, ClaimedCoupon>{};
    json?.forEach((k, v) {
      if (v is Map) out[k] = ClaimedCoupon.fromJson(Map<String, dynamic>.from(v));
    });
    return out;
  }

  void _save() => ref.read(localStoreProvider).setJson(StoreKeys.coupons, {
        for (final e in state.entries) e.key: e.value.toJson(),
      });

  void put(String placeId, ClaimedCoupon coupon) {
    state = {...state, placeId: coupon};
    _save();
  }

  void replaceAll(Map<String, ClaimedCoupon> coupons) {
    state = coupons;
    _save();
  }

  void remove(String placeId) {
    if (!state.containsKey(placeId)) return;
    state = Map<String, ClaimedCoupon>.from(state)..remove(placeId);
    _save();
  }
}

final couponsProvider = NotifierProvider<CouponsNotifier, Map<String, ClaimedCoupon>>(CouponsNotifier.new);

/// Deals the traveller has used, by [dealKey], with when each was
/// confirmed so the deal card can show "Confirmed" for a while after the
/// staff scan.
class RedeemedDealsNotifier extends Notifier<Set<String>> {
  @override
  Set<String> build() {
    final list = ref.read(localStoreProvider).getJsonList(StoreKeys.redeemedDeals);
    return list != null ? list.cast<String>().toSet() : <String>{};
  }

  /// [confirmed]: staff scanned it (the card shows "Confirmed" for a
  /// while); false for one the traveller marked used themselves.
  void markRedeemed(String key, {bool confirmed = true}) {
    final store = ref.read(localStoreProvider);
    if (confirmed) {
      final times = store.getJson(StoreKeys.redeemedDealTimes) ?? <String, dynamic>{};
      store.setJson(StoreKeys.redeemedDealTimes, {...times, key: DateTime.now().toUtc().toIso8601String()});
    }
    if (state.contains(key)) return;
    state = {...state, key};
    store.setJsonList(StoreKeys.redeemedDeals, state.toList());
  }

  bool isRedeemed(String key) => state.contains(key);

  /// When the deal [key] was confirmed, if known.
  DateTime? confirmedAt(String key) {
    final v = ref.read(localStoreProvider).getJson(StoreKeys.redeemedDealTimes)?[key];
    return v is String ? DateTime.tryParse(v)?.toLocal() : null;
  }
}

final redeemedDealsProvider = NotifierProvider<RedeemedDealsNotifier, Set<String>>(RedeemedDealsNotifier.new);

// ── bookings (real, auto-confirmed commitments — see server's booking.go) ─

/// A place's active bookable services — empty for a non-bookable place.
final placeServicesProvider = FutureProvider.family<List<BookableService>, String>((ref, placeId) async {
  final res = await ref.read(apiProvider).dio.get('/places/$placeId/services');
  return [for (final s in (res.data as List)) BookableService.fromJson((s as Map).cast<String, dynamic>())];
});

/// Raw availability response for one service — `query` is the caller-built
/// query string (`date=2026-08-10` for session/table, `checkIn=...&checkOut=...`
/// for stay), since the two service shapes need different params (see
/// server's handleServiceAvailability). UI reads `slots` or `remaining` out
/// of the decoded map depending on the service's type.
final serviceAvailabilityProvider =
    FutureProvider.family<Map<String, dynamic>, ({String placeId, String serviceId, String query})>((ref, args) async {
      final res = await ref
          .read(apiProvider)
          .dio
          .get('/places/${args.placeId}/services/${args.serviceId}/availability?${args.query}');
      return (res.data as Map).cast<String, dynamic>();
    });

/// The traveller's own bookings — no optimistic writes: [create] adds the
/// server's answer, [cancel] applies the refund the server reports.
class BookingsNotifier extends Notifier<List<Booking>> {
  @override
  List<Booking> build() {
    Future.microtask(_pull);
    final cached = ref.read(localStoreProvider).getJsonList(StoreKeys.bookings);
    return _parseBookings(cached);
  }

  List<Booking> _parseBookings(List<dynamic>? rawList) {
    if (rawList == null || rawList.isEmpty) return const [];
    final out = <Booking>[];
    for (final b in rawList) {
      try {
        out.add(Booking.fromJson((b as Map).cast<String, dynamic>()));
      } catch (e) {
        debugPrint('BookingsNotifier: skipping unparseable booking: ${describeError(e)}');
      }
    }
    return out;
  }

  Future<void> _pull() async {
    if (!ref.read(authProvider)) return;
    try {
      final res = await ref.read(apiProvider).dio.get('/me/bookings');
      state = _parseBookings(res.data as List);
      _persist();
    } catch (e) {
      logFailure('bookings: pull', e);
    }
  }

  void _persist() => ref.read(localStoreProvider).setJsonList(StoreKeys.bookings, [for (final b in state) b.toJson()]);

  void _upsert(Booking booking) {
    final exists = state.any((b) => b.id == booking.id);
    state = exists ? [for (final b in state) b.id == booking.id ? booking : b] : [booking, ...state];
    _persist();
  }

  /// Creates a booking. A free one comes back confirmed; a paid one comes
  /// back awaiting payment with [BookingCreated.checkout] to pay for it.
  /// Throws on failure (caller shows the error via ApiClient.errorMessage).
  Future<BookingCreated> create({
    String? placeId,
    required String serviceId,
    DateTime? startAt,
    DateTime? checkIn,
    DateTime? checkOut,
    String? occurrenceId,
    required int partySize,
    String note = '',
    String? gateway,
    String? offerId,
  }) async {
    final res = await ref
        .read(apiProvider)
        .dio
        .post(
          '/bookings',
          data: {
            'placeId': ?placeId,
            'serviceId': serviceId,
            if (startAt != null) 'startAt': startAt.toUtc().toIso8601String(),
            if (checkIn != null) 'checkIn': _ymd(checkIn),
            if (checkOut != null) 'checkOut': _ymd(checkOut),
            'occurrenceId': ?occurrenceId,
            'partySize': partySize,
            'note': note,
            'gateway': ?gateway,
            'offerId': ?offerId,
          },
        );
    final data = (res.data as Map).cast<String, dynamic>();
    final booking = Booking.fromJson(data);
    _upsert(booking);
    final co = data['checkout'];
    return (booking: booking, checkout: co is Map ? CheckoutInfo.fromJson(co.cast<String, dynamic>()) : null);
  }

  static String _ymd(DateTime d) =>
      '${d.year.toString().padLeft(4, '0')}-${d.month.toString().padLeft(2, '0')}-${d.day.toString().padLeft(2, '0')}';

  /// Re-reads one booking's status (polled while the traveller pays).
  Future<Booking?> refresh(String bookingId) async {
    final res = await ref.read(apiProvider).dio.get('/bookings/$bookingId/status');
    final data = (res.data as Map).cast<String, dynamic>();
    final current = state.where((b) => b.id == bookingId).firstOrNull;
    if (current == null) {
      await _pull();
      return state.where((b) => b.id == bookingId).firstOrNull;
    }
    final updated = Booking.fromJson({...current.toJson(), ...data});
    _upsert(updated);
    return updated;
  }

  /// Starts a fresh payment for a booking still holding its seats.
  /// The server keeps the traveller's earlier choice of gateway unless
  /// [gateway] picks another.
  Future<CheckoutInfo> checkout(String bookingId, {String? gateway}) async {
    final res = await ref
        .read(apiProvider)
        .dio
        .post('/bookings/$bookingId/checkout', data: {'gateway': ?gateway});
    final data = (res.data as Map).cast<String, dynamic>();
    _upsert(Booking.fromJson(data));
    return CheckoutInfo.fromJson((data['checkout'] as Map).cast<String, dynamic>());
  }

  /// Pays [bookingId] with a saved card. Returns true when the booking is
  /// confirmed straight away, false when PayHere is still settling it (the
  /// caller then polls the booking). Errors (declined card, switch off)
  /// throw with the server's message.
  Future<bool> chargeSavedCard(String bookingId, String paymentMethodId) async {
    final res = await ref
        .read(apiProvider)
        .dio
        .post('/bookings/$bookingId/charge', data: {'paymentMethodId': paymentMethodId});
    if (res.statusCode == 202) return false;
    final data = (res.data as Map).cast<String, dynamic>();
    final b = Booking.fromJson(data);
    _upsert(b);
    return b.status == 'confirmed' || b.status == 'completed';
  }

  /// Cancels a booking and returns what's refunded: in LKR, and in the
  /// currency the traveller was charged in (the same unless e.g. PayPal
  /// charged USD). The list is updated from the server's answer, not
  /// optimistically, because the refund depends on the cancellation terms.
  Future<CancelResult> cancel(String bookingId) async {
    final res = await ref.read(apiProvider).dio.post('/bookings/$bookingId/cancel');
    final data = (res.data as Map).cast<String, dynamic>();
    final refunded = (data['refundMinor'] as num?)?.toInt() ?? 0;
    state = [
      for (final b in state)
        if (b.id == bookingId)
          b.copyWith(
            status: 'cancelled',
            refundedMinor: b.refundedMinor + refunded,
            paymentStatus: refunded <= 0
                ? (b.awaitingPayment ? 'failed' : b.paymentStatus)
                : (b.refundedMinor + refunded >= b.amountMinor ? 'refunded' : 'partially_refunded'),
          )
        else
          b,
    ];
    _persist();
    return (
      refundMinor: refunded,
      gatewayRefundMinor: (data['gatewayRefundMinor'] as num?)?.toInt() ?? refunded,
      gatewayCurrency: data['gatewayCurrency'] as String? ?? 'LKR',
    );
  }

  Future<void> reload() => _pull();
}

/// A booking just created, and for a paid one how to pay for it.
typedef BookingCreated = ({Booking booking, CheckoutInfo? checkout});

/// What a cancellation refunded, in LKR and in the currency it goes back in.
typedef CancelResult = ({int refundMinor, int gatewayRefundMinor, String gatewayCurrency});

/// What cancelling a booking now would refund (GET /bookings/{id}/cancel-preview).
/// The gateway* amounts are in the currency the traveller was charged in.
typedef CancelPreview = ({
  bool cancellable,
  int refundMinor,
  int paidMinor,
  bool fullRefund,
  DateTime? freeCancelUntil,
  int gatewayRefundMinor,
  int gatewayPaidMinor,
  String gatewayCurrency,
});

final cancelPreviewProvider = FutureProvider.autoDispose.family<CancelPreview, String>((ref, bookingId) async {
  final res = await ref.read(apiProvider).dio.get('/bookings/$bookingId/cancel-preview');
  final d = (res.data as Map).cast<String, dynamic>();
  return (
    cancellable: d['cancellable'] as bool? ?? false,
    refundMinor: (d['refundMinor'] as num?)?.toInt() ?? 0,
    paidMinor: (d['paidMinor'] as num?)?.toInt() ?? 0,
    fullRefund: d['fullRefund'] as bool? ?? false,
    freeCancelUntil: DateTime.tryParse(d['freeCancelUntil'] as String? ?? '')?.toLocal(),
    gatewayRefundMinor: (d['gatewayRefundMinor'] as num?)?.toInt() ?? (d['refundMinor'] as num?)?.toInt() ?? 0,
    gatewayPaidMinor: (d['gatewayPaidMinor'] as num?)?.toInt() ?? (d['paidMinor'] as num?)?.toInt() ?? 0,
    gatewayCurrency: d['gatewayCurrency'] as String? ?? 'LKR',
  );
});

/// How a traveller can pay an LKR amount: one option per payment gateway
/// that can take it right now, the default first.
final paymentOptionsProvider = FutureProvider.autoDispose.family<List<PaymentOption>, int>((ref, amountMinor) async {
  final res = await ref.read(apiProvider).dio.get('/payments/options', queryParameters: {'amountMinor': amountMinor});
  final list = ((res.data as Map)['options'] as List?) ?? const [];
  return [for (final o in list) PaymentOption.fromJson((o as Map).cast<String, dynamic>())];
});

/// Whether bookings can be paid with a saved card right now (the server's
/// PAYHERE_CHARGING_ENABLED switch and its Charging API credentials).
/// False on any error, so the app falls back to the hosted checkout.
final savedCardChargingProvider = FutureProvider.autoDispose<bool>((ref) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/payments/options', queryParameters: {'amountMinor': 100});
    return (res.data as Map)['savedCards'] as bool? ?? false;
  } catch (e) {
    logFailure('payments: saved-card options', e);
    return false;
  }
});

/// Bookable experiences and events, optionally one category, nearest first
/// when a position is known.
final experiencesProvider = FutureProvider.autoDispose.family<List<ExperienceListing>, ({String category, double? lat, double? lng})>(
  (ref, args) async {
    final res = await ref.read(apiProvider).dio.get(
      '/experiences',
      queryParameters: {
        if (args.category.isNotEmpty) 'category': args.category,
        if (args.lat != null) 'lat': args.lat,
        if (args.lng != null) 'lng': args.lng,
        if (args.lat != null) 'radiusKm': 150,
      },
    );
    return [for (final e in (res.data as List)) ExperienceListing.fromJson((e as Map).cast<String, dynamic>())];
  },
);

/// Live events (`GET /events` + `GET /experiences?type=event`), nearest first
/// when a position is known.
final eventsFeedProvider = FutureProvider.autoDispose.family<List<ExperienceListing>, ({double? lat, double? lng})>(
  (ref, args) async {
    final dio = ref.read(apiProvider).dio;
    final qp = <String, dynamic>{
      if (args.lat != null) 'lat': args.lat,
      if (args.lng != null) 'lng': args.lng,
      if (args.lat != null) 'radiusKm': 150,
    };
    final results = await Future.wait([
      dio.get('/events', queryParameters: qp).then((r) => r.data as List).catchError((Object e) {
        logFailure('events: load events feed', e);
        return const <dynamic>[];
      }),
      dio
          .get('/experiences', queryParameters: {'type': 'event', ...qp})
          .then((r) => r.data as List)
          .catchError((Object e) {
            logFailure('events: load event experiences', e);
            return const <dynamic>[];
          }),
    ]);
    final out = <ExperienceListing>[];
    final seen = <String>{};
    for (final raw in results[0]) {
      final ev = ExperienceListing.fromEventJson((raw as Map).cast<String, dynamic>());
      if (seen.add(ev.service.id)) out.add(ev);
    }
    for (final raw in results[1]) {
      final ev = ExperienceListing.fromJson((raw as Map).cast<String, dynamic>());
      if (seen.add(ev.service.id)) out.add(ev);
    }
    return out;
  },
);

/// Upcoming published events for a single place (`GET /places/{id}/events`).
final placeEventsListProvider = FutureProvider.family<List<ExperienceListing>, String>((ref, placeId) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/places/$placeId/events');
    return [for (final e in (res.data as List)) ExperienceListing.fromEventJson((e as Map).cast<String, dynamic>())];
  } catch (e) {
    logFailure('events: load place events (place=$placeId)', e);
    return const [];
  }
});

final bookingsProvider = NotifierProvider<BookingsNotifier, List<Booking>>(BookingsNotifier.new);

// ── weather (server-owned, real via Tomorrow.io) ───────────────────

/// Best-effort device position for weather, rounded to 2dp (~1.1km) so
/// small GPS jitter doesn't spawn a fresh /weather fetch every refresh —
/// delegates to the shared bestEffortPosition() helper, falling back to
/// the centre of Sri Lanka on denied/disabled location.
final weatherLocationProvider = FutureProvider<LatLngAt>((ref) async {
  final (pos, _) = await bestEffortPosition();
  if (pos == null) return (lat: kFallbackLat, lng: kFallbackLng);
  double round(double v) => double.parse(v.toStringAsFixed(2));
  return (lat: round(pos.latitude), lng: round(pos.longitude));
});

/// Raw GET /weather JSON for one location.
final _weatherJsonProvider = FutureProvider.family<Map<String, dynamic>, LatLngAt>((ref, at) async {
  final res = await ref.read(apiProvider).dio.get('/weather', queryParameters: {'lat': at.lat, 'lng': at.lng});
  return (res.data as Map).cast<String, dynamic>();
});

/// GET /weather for one location.
final weatherSnapshotProvider = FutureProvider.family<WeatherSnapshot, LatLngAt>((ref, at) async {
  return WeatherSnapshot.fromJson(await ref.watch(_weatherJsonProvider(at).future));
});

/// The provider screens actually watch — chains device location to the
/// weather fetch. Not autoDispose: keeps the snapshot warm for the session.
/// Saves each result so the next launch can show it via
/// [cachedWeatherProvider] while this one is still loading.
///
/// Riverpod's own retry is off app-wide (main.dart), so one failed /weather
/// call used to leave the Discover chip at "--°" until the app restarted.
/// A failure now tries again after [kWeatherRetryDelays], the last delay
/// repeating, until a call succeeds.
final currentWeatherProvider = FutureProvider<WeatherSnapshot>((ref) async {
  final store = ref.read(localStoreProvider); // before the awaits, see dailyQuestProvider
  final at = await ref.watch(weatherLocationProvider.future);
  try {
    final json = await ref.watch(_weatherJsonProvider(at).future);
    final snapshot = WeatherSnapshot.fromJson(json);
    _weatherFailures = 0;
    store.setJson(StoreKeys.weather, {'at': DateTime.now().millisecondsSinceEpoch, 'data': json});
    return snapshot;
  } catch (e) {
    final delay = kWeatherRetryDelays[_weatherFailures.clamp(0, kWeatherRetryDelays.length - 1)];
    _weatherFailures++;
    debugPrint('currentWeatherProvider: /weather failed (try $_weatherFailures), retrying in ${delay.inSeconds}s: ${describeError(e)}');
    final retry = Timer(delay, () {
      ref.invalidate(_weatherJsonProvider(at));
      ref.invalidateSelf();
    });
    ref.onDispose(retry.cancel);
    rethrow;
  }
});

/// Waits between /weather retries after a failure; the last one repeats.
const kWeatherRetryDelays = [Duration(seconds: 5), Duration(seconds: 20), Duration(minutes: 1), Duration(minutes: 5)];

int _weatherFailures = 0;

/// How old a saved weather snapshot can be and still be shown at launch.
const kCachedWeatherMaxAge = Duration(hours: 1);

/// The last current-location weather saved on this device, if it's under
/// [kCachedWeatherMaxAge] old — shown while [currentWeatherProvider] loads
/// (or if it fails). Rebuilds itself when the snapshot passes that age, so
/// it never keeps serving an expired snapshot for the rest of the session.
final cachedWeatherProvider = Provider<WeatherSnapshot?>((ref) {
  final saved = ref.read(localStoreProvider).getJson(StoreKeys.weather);
  final at = saved?['at'], data = saved?['data'];
  if (at is! int || data is! Map) return null;
  final left = freshFor(at, kCachedWeatherMaxAge);
  if (left == null) return null;
  final expiry = Timer(left, ref.invalidateSelf);
  ref.onDispose(expiry.cancel);
  try {
    return WeatherSnapshot.fromJson(data.cast<String, dynamic>());
  } catch (e) {
    debugPrint('cachedWeatherProvider: ignoring unparseable snapshot: ${describeError(e)}');
    return null;
  }
});

/// Single batched provider that fetches weather for Current Location + all Pinned Locations
/// in ONE single POST /weather/batch API request to minimize network traffic and API costs.
final batchedWeatherDeckProvider = FutureProvider<Map<String, WeatherSnapshot>>((ref) async {
  final currentAt = await ref.watch(weatherLocationProvider.future);
  final pins = ref.watch(weatherPinsProvider);

  final locations = <Map<String, dynamic>>[
    {'id': 'current', 'lat': currentAt.lat, 'lng': currentAt.lng},
    for (final pin in pins) {'id': pin.id, 'lat': pin.lat, 'lng': pin.lng},
  ];

  try {
    final res = await ref.read(apiProvider).dio.post('/weather/batch', data: {'locations': locations});
    final rawResults = (res.data as Map)['results'] as Map? ?? {};
    final out = <String, WeatherSnapshot>{};
    for (final entry in rawResults.entries) {
      final id = entry.key.toString();
      final val = entry.value;
      if (val is Map) {
        out[id] = WeatherSnapshot.fromJson(val.cast<String, dynamic>());
      }
    }
    return out;
  } catch (e) {
    logFailure('weather: batch', e);
    final out = <String, WeatherSnapshot>{};
    final curSnap = await ref.read(weatherSnapshotProvider(currentAt).future);
    out['current'] = curSnap;
    for (final pin in pins) {
      final at = (lat: pin.lat, lng: pin.lng);
      final snap = await ref.read(weatherSnapshotProvider(at).future);
      out[pin.id] = snap;
    }
    return out;
  }
});

/// Legacy sunny|cloudy|rainy string derived from live data — drives
/// guide_screen.dart's weather-aware greeting/suggestion chips locally.
final weatherConditionProvider = Provider<String>((ref) {
  final snapshot = ref.watch(currentWeatherProvider).value ?? ref.watch(cachedWeatherProvider);
  return snapshot?.now.condition ?? 'sunny';
});

final paymentMethodsProvider = FutureProvider<List<PaymentCard>>((ref) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/me/payment-methods');
    if (res.data is List) {
      return (res.data as List).map((e) => PaymentCard.fromJson((e as Map).cast<String, dynamic>())).toList();
    }
  } catch (e) {
    logFailure('payments: load saved cards', e);
  }
  return const [];
});

/// Locations the traveller has pinned on the Weather screen to swipe
/// between — e.g. checking Arugam Bay's surf weather while in Colombo.
/// Capped at 3 so the swipe deck stays quick to page through.
const kMaxWeatherPins = 3;

class WeatherPinsNotifier extends Notifier<List<PinnedLocation>> {
  @override
  List<PinnedLocation> build() {
    final raw = ref.read(localStoreProvider).getJsonList(StoreKeys.weatherPins) ?? const [];
    return [for (final p in raw) PinnedLocation.fromJson((p as Map).cast<String, dynamic>())];
  }

  void _persist(List<PinnedLocation> pins) {
    state = pins;
    ref.read(localStoreProvider).setJsonList(StoreKeys.weatherPins, [for (final p in pins) p.toJson()]);
  }

  /// No-ops past kMaxWeatherPins or on a duplicate id — callers should
  /// check `canAddMore`/existing ids first to give the user a clear reason
  /// rather than a silent no-op.
  void add(PinnedLocation pin) {
    if (state.length >= kMaxWeatherPins || state.any((p) => p.id == pin.id)) return;
    _persist([...state, pin]);
  }

  void remove(String id) => _persist(state.where((p) => p.id != id).toList());
}

final weatherPinsProvider = NotifierProvider<WeatherPinsNotifier, List<PinnedLocation>>(WeatherPinsNotifier.new);

// ── session-only traveller state (matches prototype useState) ─────

/// Active time-of-day filter: morning | afternoon | evening.
/// Starts on the slot it is right now, since the Discover map hides places
/// that are closed in the selected slot.
final timeFilterProvider = StateProvider<String>((ref) => timeSlotFor(DateTime.now()));

/// morning until noon, afternoon until 5 PM, evening after (and overnight).
String timeSlotFor(DateTime now) {
  final h = now.hour;
  if (h >= 5 && h < 12) return 'morning';
  if (h >= 12 && h < 17) return 'afternoon';
  return 'evening';
}

/// One place's vibe state as submitted this session — a fresh three-
/// dimension snapshot every time (see VibeCheckInsNotifier.rate).
typedef VibeState = ({VibeAggregate vibe, VibeCheckin mine});

/// Session overrides for vibe check-ins, keyed by placeId. Starts empty —
/// the vibe widget falls back to placeDetailsProvider's `vibe`/`myVibe`
/// (from GET /places/{id}) until the traveller actually rates a place here,
/// so an entry only ever exists once they've tapped something this session.
class VibeCheckInsNotifier extends Notifier<Map<String, VibeState>> {
  @override
  Map<String, VibeState> build() => {};

  /// Submits a full check-in — pass only the dimension(s) that actually
  /// changed; the rest carry over from the current known "mine" value
  /// ([previousMine] when nothing's been submitted here yet this session,
  /// else 0), since the server always records a full three-dimension
  /// snapshot rather than editing one dimension in place.
  ///
  /// Optimistic: writes the traveller's own tap into [state] immediately,
  /// before the network round-trip, so the card confirms instantly instead
  /// of waiting on the request — [currentVibe] is the aggregate the caller
  /// already has on hand (there's no way to correctly recompute the average
  /// locally without knowing the server's true sample size, so it's kept
  /// as-is until the response reconciles it). Rolls back to whatever was
  /// there before on failure, so a failed submission doesn't leave a false
  /// confirmation on screen.
  Future<void> rate(
    String placeId, {
    int? productive,
    int? loud,
    int? crowded,
    required VibeCheckin? previousMine,
    required VibeAggregate currentVibe,
    required double lat,
    required double lng,
  }) async {
    final previousState = state[placeId];
    final current = previousState?.mine ?? previousMine;
    final optimisticMine = VibeCheckin(
      productive: productive ?? current?.productive ?? 0,
      loud: loud ?? current?.loud ?? 0,
      crowded: crowded ?? current?.crowded ?? 0,
      createdAt: DateTime.now(),
    );
    state = {...state, placeId: (vibe: currentVibe, mine: optimisticMine)};
    try {
      final res = await ref
          .read(apiProvider)
          .dio
          .post(
            '/places/$placeId/vibe-checkin',
            data: {
              'productive': optimisticMine.productive,
              'loud': optimisticMine.loud,
              'crowded': optimisticMine.crowded,
              'lat': lat,
              'lng': lng,
            },
          );
      final resp = (res.data as Map).cast<String, dynamic>();
      state = {
        ...state,
        placeId: (
          vibe: VibeAggregate.fromJson((resp['vibe'] as Map).cast<String, dynamic>()),
          mine: VibeCheckin.fromJson((resp['myVibe'] as Map).cast<String, dynamic>()),
        ),
      };
    } catch (e) {
      if (previousState != null) {
        state = {...state, placeId: previousState};
      } else {
        state = {...state}..remove(placeId);
      }
      rethrow;
    }
  }
}

final vibeCheckInsProvider = NotifierProvider<VibeCheckInsNotifier, Map<String, VibeState>>(VibeCheckInsNotifier.new);

/// What happened when the traveller tapped "Check in for Daily Quest".
enum CheckInResult { saved, alreadyToday, needsSignIn, failed }

/// Today's daily-quest check-ins (optimistic, posted to the server).
/// Persisted locally so "already checked in" survives an app restart —
/// there's no GET to hydrate this from the server, so LocalStore is the
/// only record of it. Entries are "<quest day>|<placeId>", keyed by the same
/// UTC quest day the server uses, so a place can be checked into again on a
/// later day. (They used to be bare place ids kept forever, so after day one
/// every place visited before showed "Checked in" and the quest stopped
/// moving.)
class CheckInsNotifier extends Notifier<Set<String>> {
  static String entry(String placeId, [DateTime? now]) => '${questDay(now ?? DateTime.now())}|$placeId';

  @override
  Set<String> build() {
    final saved = ref.read(localStoreProvider).getJsonList(StoreKeys.checkIns);
    final today = '${questDay(DateTime.now())}|';
    // Drops other days' entries and the old bare-id format.
    return saved?.cast<String>().where((e) => e.startsWith(today)).toSet() ?? {};
  }

  /// Whether [placeId] was checked into on today's quest day.
  bool checkedInToday(String placeId) => state.contains(entry(placeId));

  void _save(Set<String> next) {
    final today = '${questDay(DateTime.now())}|';
    state = next.where((e) => e.startsWith(today)).toSet();
    ref.read(localStoreProvider).setJsonList(StoreKeys.checkIns, state.toList());
  }

  Future<CheckInResult> checkIn(String placeId) async {
    final key = entry(placeId);
    if (state.contains(key)) return CheckInResult.alreadyToday;
    // Progress lives on the server; a guest's tap can't count, so don't
    // pretend it was saved.
    if (!ref.read(authProvider)) return CheckInResult.needsSignIn;
    _save({...state, key});
    try {
      final store = ref.read(localStoreProvider);
      final res = await ref.read(apiProvider).dio.post('/checkins', data: {'placeId': placeId});
      // The server returns the updated quest with the check-in (and records
      // a completion there the moment the goal is reached). Show it right
      // away via the saved copy while dailyQuestProvider refetches.
      final quest = res.data is Map ? (res.data as Map)['quest'] : null;
      if (quest is Map) {
        _saveQuest(store, quest.cast<String, dynamic>());
        ref.invalidate(cachedQuestProvider);
      }
      ref.invalidate(dailyQuestProvider);
      return CheckInResult.saved;
    } catch (e) {
      // Roll back so the button can be tapped again instead of claiming
      // progress the server never recorded.
      debugPrint('check-in failed place=$placeId: ${describeError(e)}');
      _save({...state}..remove(key));
      return CheckInResult.failed;
    }
  }
}

final checkInsProvider = NotifierProvider<CheckInsNotifier, Set<String>>(CheckInsNotifier.new);

/// Shown before the server answers (and to guests). Matches the server's
/// quest for a day with nothing scheduled (fallbackQuestGoal/Reward in
/// server/internal/http/traveller.go), so the goal doesn't jump from 2 to 5
/// once /me/quest loads.
const kDefaultQuest = DailyQuest(goal: 5, progress: 0, rewardDescription: 'Mystery Reward', isComplete: false);

/// The server's quest day for [t], in the same 'YYYY-MM-DD' (UTC) form as
/// the `date` it returns with each quest. handleGetQuest picks the schedule
/// by the UTC date, so the saved quest must be keyed the same way — keying
/// by the local date would keep showing yesterday's quest for hours after the
/// server has reset it (from 05:30 to midnight in Sri Lanka).
String questDay(DateTime t) {
  final u = t.toUtc();
  String two(int n) => n.toString().padLeft(2, '0');
  return '${u.year}-${two(u.month)}-${two(u.day)}';
}

/// Saves a quest the server just returned, under the day the server says it
/// is for (falling back to today's UTC day for an older server).
void _saveQuest(LocalStore store, Map<String, dynamic> data) {
  final day = data['date'] is String ? data['date'] as String : questDay(DateTime.now());
  store.setJson(StoreKeys.quest, {'day': day, 'data': data});
}

/// Today's quest as last saved on this device (null if it's from another
/// quest day) — shown while [dailyQuestProvider] loads, and kept if it fails.
final cachedQuestProvider = Provider<DailyQuest?>((ref) {
  if (!ref.watch(authProvider)) return null;
  return _savedQuest(ref.read(localStoreProvider));
});

DailyQuest? _savedQuest(LocalStore store) {
  final saved = store.getJson(StoreKeys.quest);
  final data = saved?['data'];
  if (saved?['day'] != questDay(DateTime.now()) || data is! Map) return null;
  try {
    return DailyQuest.fromJson(data.cast<String, dynamic>());
  } catch (e) {
    debugPrint('cachedQuestProvider: ignoring unparseable quest: ${describeError(e)}');
    return null;
  }
}

final dailyQuestProvider = FutureProvider<DailyQuest>((ref) async {
  if (!ref.watch(authProvider)) return kDefaultQuest;
  // Read before the await: ref.read isn't safe after it.
  final store = ref.read(localStoreProvider);
  final token = store.getToken();
  try {
    final res = await ref.read(apiProvider).dio.get('/me/quest');
    final data = (res.data as Map).cast<String, dynamic>();
    final quest = DailyQuest.fromJson(data);
    // Don't save the old session's quest if the user signed out meanwhile.
    if (store.getToken() == token) _saveQuest(store, data);
    return quest;
  } catch (e) {
    logFailure('dailyQuestProvider refresh', e);
    return _savedQuest(store) ?? kDefaultQuest;
  }
});

/// Bookmarked catalog places (map hearts, the Favorites filter). The source
/// of truth is the server's saved places (savedPlacesProvider); this keeps a
/// quick local set of their place ids so the map can render instantly.
class FavoritesNotifier extends Notifier<Set<String>> {
  @override
  Set<String> build() {
    final saved = ref.read(localStoreProvider).getJsonList(StoreKeys.favorites);
    return saved?.cast<String>().toSet() ?? {};
  }

  /// Bookmarks or un-bookmarks a place, optimistically, then on the server.
  Future<void> toggle(String placeId) async {
    final saved = ref.read(savedPlacesProvider.notifier);
    final wasSaved = state.contains(placeId);
    _write(wasSaved ? state.where((id) => id != placeId).toSet() : {...state, placeId});
    try {
      if (wasSaved) {
        final entry = saved.forCatalogPlace(placeId);
        if (entry != null) await saved.remove(entry.id);
      } else {
        await saved.saveCatalogPlace(placeId);
      }
    } catch (e) {
      _write(wasSaved ? {...state, placeId} : state.where((id) => id != placeId).toSet());
      debugPrint('favorite toggle failed: ${describeError(e)}');
    }
  }

  /// Mirrors the server's saved catalog places. Until older local bookmarks
  /// have been uploaded once, they're kept alongside.
  void syncFromServer(Set<String> placeIds) {
    final store = ref.read(localStoreProvider);
    _write(store.getBool(StoreKeys.favoritesUploaded) ? placeIds : {...state, ...placeIds});
  }

  void _write(Set<String> ids) {
    state = ids;
    ref.read(localStoreProvider).setJsonList(StoreKeys.favorites, ids.toList());
  }
}

final favoritesProvider = NotifierProvider<FavoritesNotifier, Set<String>>(FavoritesNotifier.new);

/// Group mode: show group members on the Discover map (session-only).
final groupModeProvider = StateProvider<bool>((ref) => false);

// ── reviews (real traveller ratings; 1-2 stars flag the vendor) ───

/// How long a resolved reviews/photos fetch is served from cache before a
/// re-watch (e.g. reopening the same place's drawer) triggers a background
/// refetch — reopening within the window is instant, and a write (review
/// submit, photo upload) still calls `ref.invalidate(...)` for an immediate
/// refresh regardless of this timer.
const _placeDetailCacheTtl = Duration(minutes: 3);

/// Reviews for a single place, newest first. Call
/// `ref.invalidate(placeReviewsProvider(placeId))` after submitting to refresh.
final placeReviewsProvider = FutureProvider.family<List<Review>, String>((ref, placeId) async {
  final timer = Timer(_placeDetailCacheTtl, ref.invalidateSelf);
  ref.onDispose(timer.cancel);
  final res = await ref.read(apiProvider).dio.get('/places/$placeId/reviews');
  return [for (final r in (res.data as List)) Review.fromJson((r as Map).cast<String, dynamic>())];
});

/// Traveller-contributed photos for a place (media role "contrib").
/// Invalidate after uploading/deleting to refresh the place detail's photo
/// grid.
final placePhotosProvider = FutureProvider.family<List<PlacePhoto>, String>((ref, placeId) async {
  final timer = Timer(_placeDetailCacheTtl, ref.invalidateSelf);
  ref.onDispose(timer.cancel);
  final res = await ref.read(apiProvider).dio.get('/places/$placeId/photos');
  return [for (final m in (res.data as List)) PlacePhoto.fromJson((m as Map).cast<String, dynamic>())];
});

/// Fetches a single place fresh from `GET /places/{id}` — unlike the bulk
/// `placesProvider` list, this is what the server enriches with live,
/// cached Google Places details (wheelchairAccessible/priceLevel) for
/// imported spots, and tells it which of phone/website it may look up live
/// on tap (googleContact; see google_place_contact.dart). The drawer merges the result on top of
/// the list-derived Place it already has (see business_drawer.dart), so a
/// slow/failed fetch never blocks the sheet — it just keeps showing what it
/// already knew.
final placeDetailsProvider = FutureProvider.family<Place, String>((ref, placeId) async {
  final timer = Timer(_placeDetailCacheTtl, ref.invalidateSelf);
  ref.onDispose(timer.cancel);
  final res = await ref.read(apiProvider).dio.get('/places/$placeId');
  return Place.fromJson((res.data as Map).cast<String, dynamic>());
});

/// Submits (or edits) the current traveller's review for a place, then
/// refreshes [placeReviewsProvider] for that place.
Future<String> submitReview(
  WidgetRef ref,
  String placeId,
  int rating,
  String text, {
  Map<String, int>? subRatings,
}) async {
  final payload = <String, dynamic>{'rating': rating, 'text': text};
  if (subRatings != null && subRatings.isNotEmpty) {
    payload['subRatings'] = subRatings;
  }
  final res = await ref.read(apiProvider).dio.post('/places/$placeId/reviews', data: payload);
  ref.invalidate(placeReviewsProvider(placeId));
  ref.invalidate(placeDetailsProvider(placeId));
  return (res.data as Map)['id'] as String? ?? '';
}

/// Submits a traveller report against a place, review, or photo.
Future<void> submitContentReport(
  WidgetRef ref, {
  required String targetType,
  required String targetId,
  String placeId = '',
  required String reason,
  String details = '',
}) async {
  await ref.read(apiProvider).dio.post('/reports', data: {
    'targetType': targetType,
    'targetId': targetId,
    if (placeId.isNotEmpty) 'placeId': placeId,
    'reason': reason,
    if (details.trim().isNotEmpty) 'details': details.trim(),
  });
}
