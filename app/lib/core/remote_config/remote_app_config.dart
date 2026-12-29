// Remote app config from GET /config's "app" block, set by admins on the
// admin panel's App config page: force-update versions, maintenance mode,
// feature flags and the support and legal links.
//
// Loaded at launch (last good copy first, then the network), again whenever
// the app comes back to the foreground, and every minute while maintenance
// mode is on so the app reopens by itself when it ends.

import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/widgets.dart' show AppLifecycleListener;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:package_info_plus/package_info_plus.dart';

import '../../data/repositories/repositories.dart';
import '../brand.g.dart';
import 'package:spotto/core/api/api_error.dart';

/// Feature flag keys. Keep in step with server/internal/domain/app_config.go.
abstract final class AppFlags {
  static const localGuide = 'local_guide';
  static const inspirationBoard = 'inspiration_board';
  static const bookings = 'bookings';
  static const postVisitFeedback = 'post_visit_feedback';
  static const voiceSearch = 'voice_search';
  static const guideProximity = 'guide_proximity';
  static const dealUsedQuestion = 'deal_used_question';
}

/// Distances and limits for the "You're at … play the audio guide?"
/// prompt (core/audio/guide_proximity.dart), set on the admin App config
/// page. Keep the defaults and ranges in step with
/// server/internal/domain/guide_proximity.go.
class GuideProximityConfig {
  final double placeRadiusMeters;
  final double regionRadiusMeters;
  final int maxWatched;
  final Duration cooldown;
  const GuideProximityConfig({
    this.placeRadiusMeters = 300,
    this.regionRadiusMeters = 800,
    this.maxWatched = 5,
    this.cooldown = const Duration(hours: 24),
  });

  factory GuideProximityConfig.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    int pick(String key, int min, int max, int fallback) {
      final v = m[key];
      final n = v is num ? v.toInt() : null;
      return n == null || n < min || n > max ? fallback : n;
    }

    return GuideProximityConfig(
      placeRadiusMeters: pick('placeRadiusMeters', 50, 2000, 300).toDouble(),
      regionRadiusMeters: pick('regionRadiusMeters', 100, 5000, 800).toDouble(),
      maxWatched: pick('maxWatched', 1, 10, 5),
      cooldown: Duration(hours: pick('cooldownHours', 1, 168, 24)),
    );
  }

  Map<String, dynamic> toJson() => {
        'placeRadiusMeters': placeRadiusMeters.round(),
        'regionRadiusMeters': regionRadiusMeters.round(),
        'maxWatched': maxWatched,
        'cooldownHours': cooldown.inHours,
      };
}

class PlatformVersions {
  final String minVersion;
  final String latestVersion;
  final String storeUrl;
  const PlatformVersions({this.minVersion = '', this.latestVersion = '', this.storeUrl = ''});

  factory PlatformVersions.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    return PlatformVersions(
      minVersion: (m['minVersion'] as String?) ?? '',
      latestVersion: (m['latestVersion'] as String?) ?? '',
      storeUrl: (m['storeUrl'] as String?) ?? '',
    );
  }

  Map<String, dynamic> toJson() => {'minVersion': minVersion, 'latestVersion': latestVersion, 'storeUrl': storeUrl};
}

class AppLinks {
  final String supportEmail;
  final String supportWhatsApp;
  final String supportUrl;
  final String privacyUrl;
  final String termsUrl;
  const AppLinks({
    this.supportEmail = kBrandSupportEmail,
    this.supportWhatsApp = '',
    this.supportUrl = '',
    this.privacyUrl = 'https://$kBrandDomain/privacy',
    this.termsUrl = 'https://$kBrandDomain/terms',
  });

  factory AppLinks.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    String pick(String key, String fallback) {
      final v = m[key];
      return v is String && v.trim().isNotEmpty ? v.trim() : fallback;
    }

    const d = AppLinks();
    return AppLinks(
      supportEmail: pick('supportEmail', d.supportEmail),
      supportWhatsApp: pick('supportWhatsApp', ''),
      supportUrl: pick('supportUrl', ''),
      privacyUrl: pick('privacyUrl', d.privacyUrl),
      termsUrl: pick('termsUrl', d.termsUrl),
    );
  }

  Map<String, dynamic> toJson() => {
        'supportEmail': supportEmail,
        'supportWhatsApp': supportWhatsApp,
        'supportUrl': supportUrl,
        'privacyUrl': privacyUrl,
        'termsUrl': termsUrl,
      };
}

/// The sponsored slot, set by admins at Ads > Sponsored slot: how many paid
/// places the Spots feed's Featured Partners row holds (0 = no slot) and how
/// many feed sections sit above it. The server applies the relevance floor:
/// paid places below it reach the app unlabelled, as ordinary places.
class SponsoredSlotSettings {
  final int slots;
  final int position;
  const SponsoredSlotSettings({this.slots = 8, this.position = 2});

  factory SponsoredSlotSettings.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    const d = SponsoredSlotSettings();
    int pick(String key, int fallback, int max) {
      final v = m[key];
      return v is num ? v.toInt().clamp(0, max) : fallback;
    }

    return SponsoredSlotSettings(slots: pick('slots', d.slots, 12), position: pick('position', d.position, 10));
  }

  Map<String, dynamic> toJson() => {'slots': slots, 'position': position};
}

/// How the spot list and the map load spots (GET /config "places", from
/// the server's PLACES_PAGE_SIZE, MAP_TILE_MIN_ZOOM and MAP_TILE_MAX_ZOOM).
/// The list loads [pageSize] spots at a time; the map asks for tiles at its
/// zoom, kept between [mapTileMinZoom] and [mapTileMaxZoom].
class PlacesSettings {
  final int pageSize;
  final int mapTileMinZoom;
  final int mapTileMaxZoom;
  const PlacesSettings({this.pageSize = 30, this.mapTileMinZoom = 5, this.mapTileMaxZoom = 16});

  factory PlacesSettings.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    const d = PlacesSettings();
    int pick(String key, int fallback, int min, int max) {
      final v = m[key];
      final n = v is num ? v.toInt() : null;
      return n == null || n < min || n > max ? fallback : n;
    }

    final minZ = pick('mapTileMinZoom', d.mapTileMinZoom, 0, 22);
    final maxZ = pick('mapTileMaxZoom', d.mapTileMaxZoom, 0, 22);
    return PlacesSettings(
      pageSize: pick('pageSize', d.pageSize, 1, 500),
      mapTileMinZoom: minZ <= maxZ ? minZ : d.mapTileMinZoom,
      mapTileMaxZoom: minZ <= maxZ ? maxZ : d.mapTileMaxZoom,
    );
  }

  Map<String, dynamic> toJson() => {'pageSize': pageSize, 'mapTileMinZoom': mapTileMinZoom, 'mapTileMaxZoom': mapTileMaxZoom};
}

/// How skipped onboarding questions are asked again (admin App config
/// page). Out-of-range or missing values fall back to the spec's defaults.
class AskAgainConfig {
  /// How long "Not now" hides a prompt.
  final int notNowSnoozeDays;

  /// After this many "Not now" taps a prompt never shows again.
  final int maxNotNow;

  const AskAgainConfig({this.notNowSnoozeDays = 14, this.maxNotNow = 3});

  factory AskAgainConfig.fromJson(Object? raw) {
    final m = raw is Map ? raw : const {};
    int pick(String key, int fallback, int min, int max) {
      final v = m[key];
      return v is num && v >= min && v <= max ? v.toInt() : fallback;
    }

    const d = AskAgainConfig();
    return AskAgainConfig(
      notNowSnoozeDays: pick('notNowSnoozeDays', d.notNowSnoozeDays, 1, 90),
      maxNotNow: pick('maxNotNow', d.maxNotNow, 1, 10),
    );
  }

  Map<String, dynamic> toJson() => {'notNowSnoozeDays': notNowSnoozeDays, 'maxNotNow': maxNotNow};
}

class RemoteAppConfig {
  final PlatformVersions android;
  final PlatformVersions ios;
  final String updateMessage;
  final bool maintenance;
  final String maintenanceMessage;
  final DateTime? maintenanceEndsAt;
  final Map<String, bool> flags;
  final AppLinks links;
  final SponsoredSlotSettings sponsoredSlot;
  final GuideProximityConfig guideProximity;
  final AskAgainConfig askAgain;
  final PlacesSettings places;

  const RemoteAppConfig({
    this.android = const PlatformVersions(),
    this.ios = const PlatformVersions(),
    this.updateMessage = '',
    this.maintenance = false,
    this.maintenanceMessage = '',
    this.maintenanceEndsAt,
    this.flags = const {},
    this.links = const AppLinks(),
    this.sponsoredSlot = const SponsoredSlotSettings(),
    this.guideProximity = const GuideProximityConfig(),
    this.askAgain = const AskAgainConfig(),
    this.places = const PlacesSettings(),
  });

  factory RemoteAppConfig.fromJson(Map<String, dynamic> j) {
    final m = j['maintenance'] is Map ? j['maintenance'] as Map : const {};
    final f = j['flags'] is Map ? j['flags'] as Map : const {};
    return RemoteAppConfig(
      android: PlatformVersions.fromJson(j['android']),
      ios: PlatformVersions.fromJson(j['ios']),
      updateMessage: (j['updateMessage'] as String?) ?? '',
      maintenance: m['enabled'] == true,
      maintenanceMessage: (m['message'] as String?) ?? '',
      maintenanceEndsAt: m['endsAt'] is String ? DateTime.tryParse(m['endsAt'] as String)?.toLocal() : null,
      flags: {for (final e in f.entries) if (e.key is String && e.value is bool) e.key as String: e.value as bool},
      links: AppLinks.fromJson(j['links']),
      sponsoredSlot: SponsoredSlotSettings.fromJson(j['sponsoredSlot']),
      guideProximity: GuideProximityConfig.fromJson(j['guideProximity']),
      askAgain: AskAgainConfig.fromJson(j['askAgain']),
      places: PlacesSettings.fromJson(j['places']),
    );
  }

  /// What's kept on the phone between launches. Maintenance is left out on
  /// purpose: an offline launch must never get stuck behind an old
  /// maintenance screen.
  Map<String, dynamic> toCacheJson() => {
        'android': android.toJson(),
        'ios': ios.toJson(),
        'updateMessage': updateMessage,
        'flags': flags,
        'links': links.toJson(),
        'sponsoredSlot': sponsoredSlot.toJson(),
        'guideProximity': guideProximity.toJson(),
        'askAgain': askAgain.toJson(),
        'places': places.toJson(),
      };

  /// Unknown flags count as on, so a missing config never hides a feature.
  bool flagOn(String key) => flags[key] ?? true;

  /// This phone's store entry, or null on platforms without one (web, desktop).
  PlatformVersions? get forThisPlatform {
    if (kIsWeb) return null;
    return switch (defaultTargetPlatform) {
      TargetPlatform.android => android,
      TargetPlatform.iOS => ios,
      _ => null,
    };
  }
}

/// Compares dotted versions ("1.4" == "1.4.0"). Build suffixes such as
/// "+12" or "-beta" are ignored. Returns <0, 0 or >0.
int compareAppVersions(String a, String b) {
  List<int> parts(String v) => v
      .split(RegExp(r'[+\-]'))
      .first
      .split('.')
      .map((p) => int.tryParse(p.trim()) ?? 0)
      .toList();
  final pa = parts(a), pb = parts(b);
  for (var i = 0; i < 3; i++) {
    final x = i < pa.length ? pa[i] : 0;
    final y = i < pb.length ? pb[i] : 0;
    if (x != y) return x < y ? -1 : 1;
  }
  return 0;
}

const _cacheKey = 'spotto_app_config';

class RemoteAppConfigNotifier extends Notifier<RemoteAppConfig> {
  Timer? _poll;
  AppLifecycleListener? _lifecycle;
  bool _loading = false;

  @override
  RemoteAppConfig build() {
    _lifecycle = AppLifecycleListener(onResume: refresh);
    ref.onDispose(() {
      _poll?.cancel();
      _lifecycle?.dispose();
    });
    Future.microtask(refresh);
    final cached = ref.read(localStoreProvider).getJson(_cacheKey);
    return cached == null ? const RemoteAppConfig() : RemoteAppConfig.fromJson(cached);
  }

  Future<void> refresh() async {
    if (_loading) return;
    _loading = true;
    try {
      final res = await ref.read(apiProvider).dio.get('/config');
      final data = res.data;
      final app = data is Map && data['app'] is Map ? (data['app'] as Map).cast<String, dynamic>() : null;
      if (app == null) return;
      final cfg = RemoteAppConfig.fromJson(app);
      state = cfg;
      await ref.read(localStoreProvider).setJson(_cacheKey, cfg.toCacheJson());
      _schedulePoll(cfg.maintenance);
    } catch (e) {
      // Offline or the API is down: keep what we have. If maintenance was
      // on, keep polling so the app reopens once the API answers again.
      logFailure('remote app config refresh', e);
    } finally {
      _loading = false;
    }
  }

  void _schedulePoll(bool maintenance) {
    if (!maintenance) {
      _poll?.cancel();
      _poll = null;
      return;
    }
    _poll ??= Timer.periodic(const Duration(minutes: 1), (_) => refresh());
  }
}

final remoteAppConfigProvider =
    NotifierProvider<RemoteAppConfigNotifier, RemoteAppConfig>(RemoteAppConfigNotifier.new);

/// This build's version name, e.g. "1.3.0".
final appVersionProvider = FutureProvider<String>((ref) async {
  final info = await PackageInfo.fromPlatform();
  return info.version;
});
