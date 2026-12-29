// SharedPreferences wrapper mirroring the prototype's localStorage keys.
// The session JWT is the one exception — it's kept in the OS-level secure
// store (Keychain on iOS, Keystore-backed EncryptedSharedPreferences on
// Android) instead of plaintext SharedPreferences, since it's a bearer
// credential: readable via ADB backup extraction or on a rooted device
// otherwise.

import 'dart:convert';

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_secure_storage/flutter_secure_storage.dart';
import 'package:shared_preferences/shared_preferences.dart';

import '../api/api_error.dart';

abstract final class StoreKeys {
  static const auth = 'spotto_auth';
  static const token = 'spotto_token'; // API JWT — secure storage, see below
  static const refreshToken = 'spotto_refresh_token'; // session refresh token — secure storage too
  static const prefs = 'spotto_prefs';
  static const group = 'spotto_group';
  static const trip = 'spotto_trip';

  /// The current trip has edits the server hasn't got yet (sent offline).
  static const tripPushPending = 'spotto_trip_push_pending';
  static const allTrips = 'spotto_all_trips';
  static const tripsDirty = 'spotto_trips_dirty'; // trip codes changed on this device, not yet sent to /me/trips
  static const tripsPendingDeletes = 'spotto_trips_pending_deletes'; // server trip ids deleted here, DELETE not sent yet
  static const tripDayPlans = 'spotto_trip_day_plans'; // last day-planner response per trip day, for offline
  static const serverMatches = 'spotto_server_matches'; // last /api/v1/match response per query, for offline
  static const claims = 'spotto_claims'; // placeId -> claimed deal code
  static const redeemedDeals = 'spotto_redeemed_deals'; // dealKeys of redeemed/used offers
  static const redeemedDealTimes = 'spotto_redeemed_deal_times'; // dealKey -> ISO time it was confirmed
  static const coupons = 'spotto_coupons'; // placeId -> claimed coupon (QR token, venue, expiry)
  static const bookings = 'spotto_bookings'; // last good /me/bookings response
  static const places = 'spotto_places'; // last good /places response
  static const placesEtag = 'spotto_places_etag'; // ETag for conditional GET /places
  static const weatherPins = 'spotto_weather_pins'; // saved Weather-screen locations
  static const checkIns = 'spotto_checkins'; // "<UTC quest day>|placeId" daily-quest check-ins (today only)
  static const favorites = 'spotto_favorites'; // bookmarked placeIds
  static const favoritesUploaded = 'spotto_favorites_uploaded'; // local bookmarks sent to /me/saved-places once
  static const boardLinks = 'spotto_board_links'; // last /me/inspirations response
  static const boardMigrated = 'spotto_board_migrated'; // trip-only inspiration links uploaded once
  static const savedPlaces = 'spotto_saved_places'; // last /me/saved-places response
  static const categories = 'spotto_categories'; // fetched dynamic categories
  static const categoriesAt = 'spotto_categories_at'; // when categories were last fetched (ms epoch)
  static const categoriesEtag = 'spotto_categories_etag'; // ETag for conditional GET /categories
  static const signupOptions = 'spotto_signup_options'; // last good /signup-options response
  static const signupOptionsAt = 'spotto_signup_options_at'; // when it was last fetched (ms epoch)
  static const signupOptionsEtag = 'spotto_signup_options_etag'; // ETag for conditional GET /signup-options
  static const taxonomy = 'spotto_taxonomy'; // last good /api/v1/taxonomy response (shared tag list)
  static const taxonomyAt = 'spotto_taxonomy_at'; // when it was last fetched (ms epoch)
  static const taxonomyEtag = 'spotto_taxonomy_etag'; // ETag for conditional GET /api/v1/taxonomy
  static const coreTags = 'spotto_core_tags'; // last good /api/v1/taxonomy/tags response (Core Engine tags)
  static const coreTagsAt = 'spotto_core_tags_at'; // when it was last fetched (ms epoch)
  static const coreTagsEtag = 'spotto_core_tags_etag'; // ETag for conditional GET /api/v1/taxonomy/tags
  static const destinations = 'spotto_destinations'; // last good /api/v1/destinations response
  static const destinationsAt = 'spotto_destinations_at'; // when it was last fetched (ms epoch)
  static const destinationsEtag = 'spotto_destinations_etag'; // ETag for conditional GET /api/v1/destinations
  static const discovery = 'spotto_discovery'; // last good /api/v1/discovery response (plan options, quick searches, guide prompts)
  static const discoveryAt = 'spotto_discovery_at'; // when it was last fetched (ms epoch)
  static const discoveryEtag = 'spotto_discovery_etag'; // ETag for conditional GET /api/v1/discovery
  static const lastPosition = 'spotto_last_pos'; // {lat, lng, at} of the last device fix
  // Last good responses for the rest of the Discover screen, so it opens
  // fully populated instead of on placeholders while the network catches up.
  static const me = 'spotto_me'; // last /me
  static const quest = 'spotto_quest'; // {day, data} of the last /me/quest
  static const weather = 'spotto_weather'; // {at, data} of the last current-location /weather
  static const defaultLocation = 'spotto_default_loc'; // staging default location override from /config
  static const appLanguage = 'spotto_app_language'; // active language code (e.g. en, nl, de, fr, ru, si)
  static const hasSelectedLanguage = 'spotto_has_selected_lang'; // whether traveller completed initial language choice
  static const installed = 'spotto_installed'; // set on first launch, see LocalStore.init
  static const onboarded = 'spotto_onboarded'; // onboarding finished on this device; survives sign-out
  static const userProfile = 'spotto_user_profile'; // Core Engine UserProfile JSON (post-visit learned tag weights)
  // Locals onboarding (match_profile_repository.dart).
  static const matchProfile = 'spotto_match_profile'; // last GET/PUT /me/match-profile response
  static const pendingMatchProfile = 'spotto_pending_match_profile'; // answers given signed out/offline, sent later
  // Finish your vibe (features/traveller/vibe/finish_vibe.dart): session
  // count, card snooze, when each skipped question was last asked.
  static const finishVibe = 'spotto_finish_vibe';
}

class LocalStore {
  final SharedPreferences _prefs;
  final FlutterSecureStorage _secure;

  // flutter_secure_storage has no synchronous read (Keychain/Keystore access
  // is inherently async on both platforms), but callers throughout the app
  // expect a synchronous getToken() — so it's loaded once into memory here
  // during init() and kept current on every write/clear.
  String? _cachedToken;
  // Same in-memory copy for the refresh token, which keeps the session alive
  // past the 1-hour access token (see ApiClient's refresh-and-retry).
  String? _cachedRefresh;

  LocalStore(this._prefs, this._secure, this._cachedToken, [this._cachedRefresh]);

  static Future<LocalStore> init() async {
    final prefs = await SharedPreferences.getInstance();
    const secure = FlutterSecureStorage();
    // First launch after an install: nothing has been saved yet. iOS keeps
    // Keychain items when an app is deleted, so a reinstall would otherwise
    // start half signed-in on a dead session (onboarding before sign-in,
    // where Android starts at sign-in). Start every fresh install signed out.
    if (prefs.getKeys().isEmpty) {
      try {
        await secure.delete(key: StoreKeys.token);
        await secure.delete(key: StoreKeys.refreshToken);
      } catch (_) {
        // Keychain unusable: the reads below fall back to signed-out anyway.
      }
      await prefs.setBool(StoreKeys.installed, true);
    }
    String? token;
    try {
      token = await secure.read(key: StoreKeys.token);
    } catch (e) {
      debugPrint('storage: saved session unreadable, starting signed out: ${describeError(e)}');
      // Corrupted/undecryptable secure storage (e.g. the Android Keystore
      // key changed since this value was written, such as after a debug
      // reinstall) — can't be recovered, so drop it and continue logged-out
      // instead of throwing here and crashing before runApp() ever runs.
      try {
        await secure.delete(key: StoreKeys.token);
      } catch (_) {
        // Keychain unusable altogether (e.g. a re-signed sideloaded iOS
        // build) — still must not stop the app from launching.
      }
    }
    // One-time migration for installs from before secure storage: move a
    // plaintext token left over in SharedPreferences into secure storage.
    final legacy = prefs.getString(StoreKeys.token);
    var migrated = true;
    if (token == null && legacy != null) {
      try {
        await secure.write(key: StoreKeys.token, value: legacy);
      } catch (e) {
        debugPrint('storage: moving the old session to secure storage failed: ${describeError(e)}');
        migrated = false; // keychain unusable: keep the legacy copy
      }
      token = legacy;
    }
    if (legacy != null && migrated) {
      await prefs.remove(StoreKeys.token);
    }
    String? refresh;
    try {
      refresh = await secure.read(key: StoreKeys.refreshToken);
    } catch (e) {
      debugPrint('storage: saved refresh token unreadable: ${describeError(e)}');
      // Same unrecoverable-keystore case as the token above; without it the
      // app just signs in again once the access token expires.
    }
    return LocalStore(prefs, secure, token, refresh);
  }

  String? getToken() => _cachedToken;
  String? getRefreshToken() => _cachedRefresh;

  /// Saves a new access token, and the refresh token when the server sent one.
  Future<void> setToken(String token, {String? refreshToken}) async {
    _cachedToken = token;
    if (refreshToken != null) _cachedRefresh = refreshToken;
    await _secure.write(key: StoreKeys.token, value: token);
    if (refreshToken != null) await _secure.write(key: StoreKeys.refreshToken, value: refreshToken);
  }

  /// Signs this device out locally: drops both the access and refresh token.
  Future<void> clearToken() async {
    _cachedToken = null;
    _cachedRefresh = null;
    await _secure.delete(key: StoreKeys.token);
    await _secure.delete(key: StoreKeys.refreshToken);
  }

  bool getBool(String key) => _prefs.getBool(key) ?? false;
  Future<void> setBool(String key, bool value) => _prefs.setBool(key, value);

  String? getString(String key) => _prefs.getString(key);
  Future<void> setString(String key, String value) => _prefs.setString(key, value);

  Map<String, dynamic>? getJson(String key) {
    final raw = _prefs.getString(key);
    if (raw == null) return null;
    try {
      return jsonDecode(raw) as Map<String, dynamic>;
    } catch (_) {
      return null;
    }
  }

  Future<void> setJson(String key, Map<String, dynamic> value) => _prefs.setString(key, jsonEncode(value));

  List<dynamic>? getJsonList(String key) {
    final raw = _prefs.getString(key);
    if (raw == null) return null;
    try {
      return jsonDecode(raw) as List<dynamic>;
    } catch (_) {
      return null;
    }
  }

  Future<void> setJsonList(String key, List<dynamic> value) => _prefs.setString(key, jsonEncode(value));

  Future<void> remove(String key) => _prefs.remove(key);
}
