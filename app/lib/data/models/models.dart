// Core Spotto data models — ported from Prototype/design/data.jsx.
// Plain immutable classes; only persisted types get toJson/fromJson.

import '../../core/utils/money.dart';

/// Parses a string-list field that may still be in an older single-string
/// shape — `v as List?` is a hard cast in Dart that throws on a non-null,
/// wrong-typed value rather than returning null, so a server/app running
/// mismatched versions of a field's shape could crash parsing instead of
/// just showing slightly-stale data. Never throws.
List<String> _parseStringList(dynamic v) {
  if (v is List) return v.cast<String>();
  if (v is String && v.isNotEmpty) return [v];
  return const [];
}

class WifiInfo {
  final double score;
  final String speed;
  final String label;
  const WifiInfo({required this.score, required this.speed, required this.label});

  factory WifiInfo.fromJson(Map<String, dynamic> json) => WifiInfo(
        score: (json['score'] as num?)?.toDouble() ?? 0,
        speed: json['speed'] as String? ?? '',
        label: json['label'] as String? ?? '',
      );
}

class DailyQuest {
  final int goal;
  final int progress;
  final String rewardDescription;
  final bool isComplete;
  final String? sponsorName;
  final String? sponsorId;

  /// The UTC quest day the server says this is for ('YYYY-MM-DD').
  final String? date;

  /// When the server recorded the traveller finishing it, and when the
  /// sponsor scanned the reward — both from the server, never inferred here.
  final DateTime? completedAt;
  final DateTime? redeemedAt;

  const DailyQuest({
    required this.goal,
    required this.progress,
    required this.rewardDescription,
    required this.isComplete,
    this.sponsorName,
    this.sponsorId,
    this.date,
    this.completedAt,
    this.redeemedAt,
  });

  factory DailyQuest.fromJson(Map<String, dynamic> json) {
    return DailyQuest(
      goal: json['goal'] as int? ?? 2,
      progress: json['progress'] as int? ?? 0,
      rewardDescription: json['rewardDescription'] as String? ?? 'Reward',
      isComplete: json['isComplete'] as bool? ?? false,
      sponsorName: json['sponsorName'] as String?,
      sponsorId: json['sponsorId'] as String?,
      date: json['date'] as String?,
      completedAt: DateTime.tryParse(json['completedAt'] as String? ?? ''),
      redeemedAt: DateTime.tryParse(json['redeemedAt'] as String? ?? ''),
    );
  }
}

class PaymentCard {
  final String id;
  final String brand;
  final String last4;
  final int expMonth;
  final int expYear;
  final String holderName;
  final bool isDefault;

  const PaymentCard({
    required this.id,
    required this.brand,
    required this.last4,
    required this.expMonth,
    required this.expYear,
    required this.holderName,
    required this.isDefault,
  });

  factory PaymentCard.fromJson(Map<String, dynamic> json) => PaymentCard(
        id: json['id'] as String? ?? '',
        brand: json['brand'] as String? ?? 'Card',
        last4: json['last4'] as String? ?? '0000',
        expMonth: (json['expMonth'] as num?)?.toInt() ?? 12,
        expYear: (json['expYear'] as num?)?.toInt() ?? 2026,
        holderName: json['holderName'] as String? ?? '',
        isDefault: json['isDefault'] as bool? ?? false,
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'brand': brand,
        'last4': last4,
        'expMonth': expMonth,
        'expYear': expYear,
        'holderName': holderName,
        'isDefault': isDefault,
      };
}

class ContactInfo {
  final String? phone;
  final String? website;
  final String? instagram;
  final String? facebook;
  const ContactInfo({this.phone, this.website, this.instagram, this.facebook});
  static const none = ContactInfo();

  bool get isEmpty =>
      (phone == null || phone!.isEmpty) &&
      (website == null || website!.isEmpty) &&
      (instagram == null || instagram!.isEmpty) &&
      (facebook == null || facebook!.isEmpty);

  factory ContactInfo.fromJson(Map<String, dynamic> json) => ContactInfo(
        phone: json['phone'] as String?,
        website: json['website'] as String?,
        instagram: json['instagram'] as String?,
        facebook: json['facebook'] as String?,
      );
}

class Deal {
  final String? id;
  final bool active;
  final String? label;
  final String? tag;
  final String? start;
  final String? end;
  final DateTime? startsAt;
  final DateTime? endsAt;
  final String? terms;
  final String? category;
  final bool reservationRequired;
  /// Reserve-to-unlock: the bookable service whose confirmed booking
  /// issues this deal's code. Null when the deal is claimed directly.
  final String? serviceId;
  /// A scheduled deal that hasn't gone live yet (startsAt is in the future).
  final bool upcoming;
  /// The deal's daily hours, e.g. "2:00 PM - 5:00 PM" (Sri Lankan time);
  /// null when it runs all day.
  final String? hours;

  const Deal({
    this.id,
    required this.active,
    this.label,
    this.tag,
    this.start,
    this.end,
    this.startsAt,
    this.endsAt,
    this.terms,
    this.category,
    this.reservationRequired = false,
    this.serviceId,
    this.upcoming = false,
    this.hours,
  });
  static const none = Deal(active: false);

  /// The deal's code comes with a booking rather than a direct claim.
  bool get unlocksWithBooking => reservationRequired && (serviceId ?? '').isNotEmpty;

  factory Deal.fromJson(Map<String, dynamic> json) => Deal(
        id: json['id'] as String?,
        active: json['active'] as bool? ?? false,
        label: json['label'] as String?,
        tag: json['tag'] as String?,
        start: json['start'] as String?,
        end: json['end'] as String?,
        startsAt: DateTime.tryParse(json['startsAt'] as String? ?? ''),
        endsAt: DateTime.tryParse(json['endsAt'] as String? ?? ''),
        terms: json['terms'] as String?,
        category: json['category'] as String?,
        reservationRequired: json['reservationRequired'] as bool? ?? false,
        serviceId: json['serviceId'] as String?,
        upcoming: json['upcoming'] as bool? ?? false,
        hours: json['hours'] as String?,
      );
}

/// A claimed deal coupon as the server sends it to its traveller
/// (POST /claims, GET /me/claims). [token] is what the QR code carries
/// (older coupons have none and show their short [code]).
class ClaimedCoupon {
  final String id;
  final String code;
  final String token;
  final String placeId;
  final String? offerId;
  final String offerLabel;
  final String placeName;
  final String status; // claimed | redeemed | expired
  final DateTime? expiresAt;

  const ClaimedCoupon({
    required this.id,
    required this.code,
    this.token = '',
    required this.placeId,
    this.offerId,
    this.offerLabel = '',
    this.placeName = '',
    this.status = 'claimed',
    this.expiresAt,
  });

  /// What the QR code shows: the unguessable token, else the short code.
  String get qrData => token.isNotEmpty ? token : code;

  factory ClaimedCoupon.fromJson(Map<String, dynamic> json) => ClaimedCoupon(
        id: json['id'] as String? ?? '',
        code: json['code'] as String? ?? '',
        token: json['token'] as String? ?? '',
        placeId: json['placeId'] as String? ?? '',
        offerId: json['offerId'] as String?,
        offerLabel: json['offerLabel'] as String? ?? '',
        placeName: json['placeName'] as String? ?? '',
        status: json['status'] as String? ?? 'claimed',
        expiresAt: DateTime.tryParse(json['expiresAt'] as String? ?? '')?.toLocal(),
      );

  Map<String, dynamic> toJson() => {
        'id': id,
        'code': code,
        'token': token,
        'placeId': placeId,
        'offerId': ?offerId,
        'offerLabel': offerLabel,
        'placeName': placeName,
        'status': status,
        if (expiresAt != null) 'expiresAt': expiresAt!.toUtc().toIso8601String(),
      };
}

/// A place's loyalty card as GET /places/{id}/loyalty sends it (Deals
/// 8/8): what the card offers, and the traveller's own card there.
class PlaceLoyalty {
  /// Null when the place offers no card now.
  final int? stampsNeeded;
  final String? reward;
  /// The traveller's open card (also while only its reward waits).
  final LoyaltyCardInfo? card;
  /// How long a personal QR works.
  final int qrSeconds;

  const PlaceLoyalty({this.stampsNeeded, this.reward, this.card, this.qrSeconds = 120});

  static const none = PlaceLoyalty();

  bool get offered => stampsNeeded != null;
  /// Something to show: the card is offered, or a reward waits.
  bool get visible => offered || card != null;
  bool get rewardReady => card?.status == 'reward_ready';
  int get stamps => card?.stamps ?? 0;
  int get needed => card?.stampsNeeded ?? stampsNeeded ?? 0;
  String get rewardText => card?.reward ?? reward ?? '';

  factory PlaceLoyalty.fromJson(Map<String, dynamic> json) {
    final program = json['program'] as Map?;
    final card = json['card'] as Map?;
    return PlaceLoyalty(
      stampsNeeded: (program?['stampsNeeded'] as num?)?.toInt(),
      reward: program?['reward'] as String?,
      card: card != null ? LoyaltyCardInfo.fromJson(Map<String, dynamic>.from(card)) : null,
      qrSeconds: (json['qrSeconds'] as num?)?.toInt() ?? 120,
    );
  }
}

class LoyaltyCardInfo {
  final String id;
  final int stamps;
  final int stampsNeeded;
  final String reward;
  final String status; // collecting | reward_ready

  const LoyaltyCardInfo({
    required this.id,
    required this.stamps,
    required this.stampsNeeded,
    required this.reward,
    required this.status,
  });

  factory LoyaltyCardInfo.fromJson(Map<String, dynamic> json) => LoyaltyCardInfo(
        id: json['id'] as String? ?? '',
        stamps: (json['stamps'] as num?)?.toInt() ?? 0,
        stampsNeeded: (json['stampsNeeded'] as num?)?.toInt() ?? 0,
        reward: json['reward'] as String? ?? '',
        status: json['status'] as String? ?? 'collecting',
      );
}

/// The deal a reserve-to-unlock booking carries. [code] is empty until the
/// booking is confirmed (after payment for a paid booking).
class BookingDeal {
  final String offerId;
  final String title;
  final String value;
  final String terms;
  final String code;
  final String claimStatus; // claimed | redeemed | ''

  const BookingDeal({
    required this.offerId,
    this.title = '',
    this.value = '',
    this.terms = '',
    this.code = '',
    this.claimStatus = '',
  });

  bool get unlocked => code.isNotEmpty;
  bool get redeemed => claimStatus == 'redeemed';

  factory BookingDeal.fromJson(Map<String, dynamic> json) => BookingDeal(
        offerId: json['offerId'] as String? ?? '',
        title: json['title'] as String? ?? '',
        value: json['value'] as String? ?? '',
        terms: json['terms'] as String? ?? '',
        code: json['code'] as String? ?? '',
        claimStatus: json['claimStatus'] as String? ?? '',
      );

  Map<String, dynamic> toJson() => {
        'offerId': offerId, 'title': title, 'value': value, 'terms': terms,
        'code': code, 'claimStatus': claimStatus,
      };
}

class MenuItem {
  final String id;
  final String name;
  final int price; // Rs
  final String desc;
  final String icon;
  final String img; // public R2 photo URL, or '' to show the icon
  const MenuItem({
    required this.id,
    required this.name,
    required this.price,
    required this.desc,
    required this.icon,
    this.img = '',
  });

  factory MenuItem.fromJson(Map<String, dynamic> json) => MenuItem(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        price: (json['price'] as num?)?.toInt() ?? 0,
        desc: json['desc'] as String? ?? '',
        icon: json['icon'] as String? ?? '',
        img: json['img'] as String? ?? '',
      );
}

class MenuSection {
  final String id;
  final String name;
  final List<MenuItem> items;
  const MenuSection({required this.id, required this.name, required this.items});

  factory MenuSection.fromJson(Map<String, dynamic> json) => MenuSection(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        items: [
          if (json['items'] is List)
            for (final i in (json['items'] as List))
              MenuItem.fromJson(i as Map<String, dynamic>)
        ],
      );
}

/// A place's current vibe reading — the average of each traveller's most
/// recent check-in (see server VibeAggregate), not an all-time blend.
class VibeAggregate {
  final double productive;
  final double loud;
  final double crowded;
  final int sampleSize;
  const VibeAggregate({
    this.productive = 0,
    this.loud = 0,
    this.crowded = 0,
    this.sampleSize = 0,
  });

  factory VibeAggregate.fromJson(Map<String, dynamic> json) => VibeAggregate(
        productive: (json['productive'] as num?)?.toDouble() ?? 0,
        loud: (json['loud'] as num?)?.toDouble() ?? 0,
        crowded: (json['crowded'] as num?)?.toDouble() ?? 0,
        sampleSize: (json['sampleSize'] as num?)?.toInt() ?? 0,
      );
}

/// One traveller's own timestamped vibe rating of a place — only ever the
/// latest one (see server MyLatestVibeCheckin); null means they haven't
/// rated this place (yet, or ever).
class VibeCheckin {
  final int productive;
  final int loud;
  final int crowded;
  final DateTime createdAt;
  const VibeCheckin({
    required this.productive,
    required this.loud,
    required this.crowded,
    required this.createdAt,
  });

  factory VibeCheckin.fromJson(Map<String, dynamic> json) => VibeCheckin(
        productive: (json['productive'] as num?)?.toInt() ?? 0,
        loud: (json['loud'] as num?)?.toInt() ?? 0,
        crowded: (json['crowded'] as num?)?.toInt() ?? 0,
        createdAt: DateTime.tryParse(json['createdAt'] as String? ?? '') ?? DateTime.now(),
      );
}

class Place {
  final String id;
  final String name;
  final String type;
  final String categoryId; // canonical vendor-category id, see data/vendor_categories.dart
  final String region; // display name, e.g. "Galle" — '' for older/seed data
  final String regionId; // e.g. "galle" — matches server/internal/geo.Regions
  final String address; // full street address, from Google Places imports
  final String icon; // Lucide icon name from the prototype
  final String color; // pin tone key: teal/coral/sun/clay/plum
  final double x; // map position, percent 0-100
  final double y;
  final double lat; // real-world coordinates, for the Google Map
  final double lng;
  final double rating;
  final int reviews;
  final String distance;
  final double? distanceKm; // real straight-line km, null unless the fetch was location-sorted
  final String priceLevel;
  final WifiInfo wifi;
  final String hours;
  final bool openNow;
  final List<String> bestTimes; // 'morning' | 'afternoon' | 'evening'
  final Deal deal;
  final List<String> tags;
  final String blurb;
  final String special;
  final String popularFor;
  final String targetCustomer;
  final String priceRange;
  final String reservationNote;
  final ContactInfo contact;

  /// Which of 'phone' and 'website' the app may look up live from Google
  /// when the traveller taps Call or Website (GET /places/{id}/google-contact).
  /// Only set on the single-place fetch, for Google-listed spots whose
  /// vendor hasn't entered that field. Google's terms don't let Spotto store
  /// these, so they never come with the place itself.
  final List<String> googleContact;
  final bool? wheelchairAccessible; // null = unknown, from live Google Places details
  final bool seaView;
  final bool indoor;
  final bool artisan;
  final bool popularEvening;
  final String photo; // illustration kind: cowork/surf/sunset/clay/batik
  final String cover; // uploaded cover photo URL (R2), '' = use illustration
  // ~320px thumbnail derivative of [cover] — '' if not generated yet (the
  // background thumbnail worker fills it in within ~30s of upload) or if
  // [cover] itself is empty. Card/header UI should prefer this over
  // [cover], which is only worth requesting for something more prominent
  // than a card thumbnail — there currently isn't one for covers.
  final String coverThumb;
  // Inline base64 blur placeholder for [cover] ('data:image/jpeg;base64,...'),
  // shown instantly with no extra network fetch. '' under the same
  // conditions as [coverThumb].
  final String coverMicro;
  final List<String> gallery; // uploaded gallery photo URLs (R2)
  // Same-order thumbnail derivatives of [gallery] — each entry may be ''
  // under the same conditions as [coverThumb].
  final List<String> galleryThumbs;
  final String promoVideo; // uploaded promo video URL (R2), '' = none
  final List<MenuSection> menu;
  final VibeAggregate vibe; // place's current vibe reading, from the server
  final VibeCheckin? myVibe; // caller's own latest check-in — handlePlace only
  final List<PlaceSubRating> subRatings; // per-dimension averages — handlePlace only
  // Trip-planner fields — only meaningful for stops surfaced in the trip
  // catalog (see TripCatalogItem.fromPlace in data/catalog/trip_catalog.dart).
  final int cost; // suggested visit cost, Rs
  final List<String> styles; // travel styles this stop suits
  final String hint; // suggested time "HH:mm"
  final bool curated; // true for the 5 original Spotto business places —
  final bool isSponsored; // active vendor sponsorship or promo ad
  // A vendor profile boost (included with the plan or paid one-off) runs
  // until [boostedUntil]. A live boost goes first in the sponsored slot.
  final DateTime? boostedUntil;
  // "Verified by Spotto": the field team checked this business and it is
  // live (server: setPlaceVerification). Facts staff verified are in
  // [verifiedFacts]; the amenity tags among them in [verifiedTags].
  final bool verified;
  final List<String> verifiedFacts;
  final List<String> verifiedTags;
  // gates whether the trip planner links a stop to the full business drawer
  // (menu/wifi/deal/reviews); plain points of interest have none of that.

  const Place({
    required this.id,
    required this.name,
    required this.type,
    this.categoryId = '',
    this.region = '',
    this.regionId = '',
    this.address = '',
    required this.icon,
    required this.color,
    required this.x,
    required this.y,
    this.lat = 0,
    this.lng = 0,
    required this.rating,
    required this.reviews,
    required this.distance,
    this.distanceKm,
    required this.priceLevel,
    required this.wifi,
    required this.hours,
    required this.openNow,
    required this.bestTimes,
    required this.deal,
    required this.tags,
    required this.blurb,
    this.special = '',
    this.popularFor = '',
    this.targetCustomer = '',
    this.priceRange = '',
    this.reservationNote = '',
    this.contact = ContactInfo.none,
    this.googleContact = const [],
    this.wheelchairAccessible,
    required this.seaView,
    this.indoor = false,
    this.artisan = false,
    this.popularEvening = false,
    required this.photo,
    this.cover = '',
    this.coverThumb = '',
    this.coverMicro = '',
    this.gallery = const [],
    this.galleryThumbs = const [],
    this.promoVideo = '',
    this.menu = const [],
    this.vibe = const VibeAggregate(),
    this.myVibe,
    this.subRatings = const [],
    this.cost = 0,
    this.styles = const [],
    this.hint = '',
    this.curated = false,
    this.isSponsored = false,
    this.boostedUntil,
    this.verified = false,
    this.verifiedFacts = const [],
    this.verifiedTags = const [],
  });

  /// Parses the API shape: place row flattened with its JSONB data document.
  ///
  /// `cost`/`priceLevel` need defensive handling: `cost` is normally the
  /// trip-planner's numeric Rs estimate, but some imported records instead
  /// carry a Google-style `$`/`$$`/`$$$` string under that same key (a data
  /// pipeline mix-up) — a plain `as num?` cast throws on that shape, and
  /// since this factory runs inside a list comprehension (see
  /// PlacesNotifier.refresh), one bad record would otherwise blank out the
  /// entire live places list. Treat a non-numeric `cost` as the price-level
  /// tier when `priceLevel` itself wasn't set.
  factory Place.fromJson(Map<String, dynamic> json) {
    final rawCost = json['cost'];
    final numericCost = rawCost is num ? rawCost.toInt() : 0;
    var priceLevel = json['priceLevel'] as String? ?? '';
    if (priceLevel.isEmpty && rawCost is String) priceLevel = rawCost;

    return Place(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      type: json['type'] as String? ?? '',
      categoryId: json['categoryId'] as String? ?? '',
      region: json['region'] as String? ?? '',
      regionId: json['regionId'] as String? ?? '',
      address: json['address'] as String? ?? '',
      icon: json['icon'] as String? ?? 'MapPin',
      color: json['color'] as String? ?? 'teal',
      x: (json['x'] as num?)?.toDouble() ?? 50,
      y: (json['y'] as num?)?.toDouble() ?? 50,
      lat: (json['lat'] as num?)?.toDouble() ?? 0,
      lng: (json['lng'] as num?)?.toDouble() ?? 0,
      rating: (json['rating'] as num?)?.toDouble() ?? 0,
      reviews: (json['reviews'] as num?)?.toInt() ?? 0,
      distance: json['distance'] as String? ?? '',
      distanceKm: (json['distanceKm'] as num?)?.toDouble(),
      priceLevel: priceLevel,
      wifi: json['wifi'] is Map
          ? WifiInfo.fromJson((json['wifi'] as Map).cast<String, dynamic>())
          : const WifiInfo(score: 0, speed: '', label: ''),
      hours: json['hours'] is String ? json['hours'] as String : '',
      openNow: json['openNow'] as bool? ?? false,
      bestTimes: _parseStringList(json['bestTimes']),
      deal: json['deal'] is Map
          ? Deal.fromJson((json['deal'] as Map).cast<String, dynamic>())
          : Deal.none,
      tags: _parseStringList(json['tags']),
      blurb: json['blurb'] as String? ?? '',
      special: json['special'] as String? ?? '',
      popularFor: json['popularFor'] as String? ?? '',
      targetCustomer: json['targetCustomer'] as String? ?? '',
      priceRange: json['priceRange'] as String? ?? '',
      reservationNote: json['reservationNote'] as String? ?? '',
      contact: json['contact'] is Map
          ? ContactInfo.fromJson((json['contact'] as Map).cast<String, dynamic>())
          : ContactInfo.none,
      googleContact: _parseStringList(json['googleContact'])
          .where((f) => f == 'phone' || f == 'website')
          .toList(),
      wheelchairAccessible: json['wheelchairAccessible'] as bool?,
      seaView: json['seaView'] as bool? ?? false,
      indoor: json['indoor'] as bool? ?? false,
      artisan: json['artisan'] as bool? ?? false,
      popularEvening: json['popularEvening'] as bool? ?? false,
      photo: json['photo'] as String? ?? 'cowork',
      cover: json['cover'] as String? ?? '',
      coverThumb: json['coverThumb'] as String? ?? '',
      coverMicro: json['coverMicro'] as String? ?? '',
      gallery: _parseStringList(json['gallery']),
      galleryThumbs: _parseStringList(json['galleryThumbs']),
      promoVideo: json['promoVideo'] as String? ?? '',
      menu: [
        if (json['menu'] is List)
          for (final s in (json['menu'] as List))
            MenuSection.fromJson((s as Map).cast<String, dynamic>())
      ],
      vibe: json['vibe'] is Map
          ? VibeAggregate.fromJson((json['vibe'] as Map).cast<String, dynamic>())
          : const VibeAggregate(),
      myVibe: json['myVibe'] is Map
          ? VibeCheckin.fromJson((json['myVibe'] as Map).cast<String, dynamic>())
          : null,
      subRatings: json['subRatings'] is List
          ? [
              for (final s in (json['subRatings'] as List))
                if (s is Map) PlaceSubRating.fromJson(s.cast<String, dynamic>()),
            ]
          : const [],
      cost: numericCost,
      styles: _parseStringList(json['styles']),
      hint: json['hint'] as String? ?? '',
      curated: json['curated'] as bool? ?? false,
      isSponsored: json['isSponsored'] as bool? ??
          json['sponsored'] as bool? ??
          (json['tags'] is List &&
              (json['tags'] as List).any((t) =>
                  t.toString().toLowerCase() == 'sponsored' ||
                  t.toString().toLowerCase() == 'promoted')),
      boostedUntil: json['isBoosted'] == true ? DateTime.tryParse(json['boostedUntil'] as String? ?? '') : null,
      verified: json['verified'] as bool? ?? false,
      verifiedFacts: _parseStringList(json['verifiedFacts']),
      verifiedTags: _parseStringList(json['verifiedTags']),
    );
  }
}

class TravelStyle {
  final String id;
  final String label;
  final String icon;
  final String blurb;
  const TravelStyle({required this.id, required this.label, required this.icon, required this.blurb});
}

class Interest {
  final String id;
  final String label;
  final String icon;
  const Interest({required this.id, required this.label, required this.icon});
}

class Traveler {
  final String id;
  final String name;
  final String initial;
  final int color; // ARGB
  final double x;
  final double y;
  final double lat; // real-world coordinates, for the Google Map
  final double lng;
  final String at;
  final String sub;
  final bool seededIn; // `in` in the prototype: seeded group member
  // hasPosition is false when a real group member hasn't opted into (or
  // recently reported) their location — the map should skip their pin
  // rather than show one at a stale/default (0,0) position.
  final bool hasPosition;
  const Traveler({
    required this.id,
    required this.name,
    required this.initial,
    required this.color,
    this.x = 0,
    this.y = 0,
    this.lat = 0,
    this.lng = 0,
    required this.at,
    required this.sub,
    this.seededIn = false,
    this.hasPosition = true,
  });

  static const _colors = [0xFFF0682F, 0xFF0369A1, 0xFF7C5CFF, 0xFF0B6F86, 0xFF16A34A];

  /// Maps a real, resolved group member onto the Traveler shape the map/UI
  /// already knows how to render — real position only if they've shared it
  /// (see GroupMember.lat/lng), never a fabricated one.
  factory Traveler.fromGroupMember(GroupMember m) => Traveler(
        id: m.id,
        name: m.name,
        initial: m.name.isNotEmpty ? m.name[0].toUpperCase() : '?',
        color: _colors[m.id.hashCode.abs() % _colors.length],
        lat: m.lat ?? 0,
        lng: m.lng ?? 0,
        at: m.lat != null ? 'their live location' : 'not sharing location right now',
        sub: m.email,
        seededIn: true,
        hasPosition: m.lat != null && m.lng != null,
      );

  /// Maps a nearby-traveller lookup result onto the same display shape used
  /// for the "add nearby travellers" suggestion list — distance shown
  /// instead of an exact position, since NearbyTraveller never carries one.
  factory Traveler.fromNearby(NearbyTraveller t) => Traveler(
        id: t.id,
        name: t.name,
        initial: t.name.isNotEmpty ? t.name[0].toUpperCase() : '?',
        color: _colors[t.id.hashCode.abs() % _colors.length],
        at: t.distanceKm < 1
            ? '${(t.distanceKm * 1000).round()} m away'
            : '${t.distanceKm.toStringAsFixed(1)} km away',
        sub: t.travelStyle.join(', '),
        hasPosition: false,
      );

  /// The current user's own row (group host), from /me's raw map
  /// (see meProvider) — falls back to generic text before /me has loaded.
  factory Traveler.fromMe(Map<String, dynamic>? me) {
    final name = me?['name'] as String? ?? 'You';
    return Traveler(
      id: 'me',
      name: name,
      initial: name.isNotEmpty ? name[0].toUpperCase() : '?',
      color: 0xFF0B6F86,
      at: 'here',
      sub: 'Trip host',
    );
  }
}

/// A nearby opted-in traveller (GET /travellers/nearby) — coarse distance
/// only, never their exact position (unlike group members, who are a
/// mutual-trust circle the user explicitly joined).
class NearbyTraveller {
  final String id;
  final String name;
  final List<String> travelStyle;
  final double distanceKm;
  const NearbyTraveller({
    required this.id,
    required this.name,
    required this.travelStyle,
    required this.distanceKm,
  });

  factory NearbyTraveller.fromJson(Map<String, dynamic> json) => NearbyTraveller(
        id: json['id'] as String,
        name: json['name'] as String,
        travelStyle: _parseStringList(json['travelStyle']),
        distanceKm: (json['distanceKm'] as num).toDouble(),
      );
}

class PlaceSubRating {
  final String dimension;
  final double avg;
  final int count;

  const PlaceSubRating({
    required this.dimension,
    required this.avg,
    required this.count,
  });

  factory PlaceSubRating.fromJson(Map<String, dynamic> json) => PlaceSubRating(
        dimension: json['dimension'] as String? ?? '',
        avg: (json['avg'] as num?)?.toDouble() ?? 0,
        count: (json['count'] as num?)?.toInt() ?? 0,
      );
}

/// A traveller's rating (1-5) + text for a place. 1-2 star reviews count
/// against the vendor for the admin map's red-flag threshold.
class Review {
  final String id;
  final String placeId;
  final int rating;
  final Map<String, int> subRatings;
  final String text;
  final String createdAt;
  final String? travellerName;
  final List<ReviewPhoto> photos;

  const Review({
    required this.id,
    required this.placeId,
    required this.rating,
    this.subRatings = const {},
    required this.text,
    required this.createdAt,
    this.travellerName,
    this.photos = const [],
  });

  factory Review.fromJson(Map<String, dynamic> json) => Review(
        id: json['id'] as String? ?? '',
        placeId: json['placeId'] as String? ?? '',
        rating: (json['rating'] as num?)?.toInt() ?? 0,
        subRatings: json['subRatings'] is Map
            ? {
                for (final e in (json['subRatings'] as Map).entries)
                  if (e.value is num) e.key.toString(): (e.value as num).toInt(),
              }
            : const {},
        text: json['text'] as String? ?? '',
        createdAt: json['createdAt'] as String? ?? '',
        travellerName: json['travellerName'] as String?,
        photos: [
          for (final p in (json['photos'] as List? ?? const []))
            ReviewPhoto.fromJson(p as Map<String, dynamic>),
        ],
      );
}

/// One attached review photo. Mirrors [PlacePhoto]'s url/thumbUrl split: a
/// small (~320px) JPEG derivative for the grid, empty for photos uploaded
/// before thumbnails existed or if generation failed — fall back to [url]
/// whenever [thumbUrl] is empty. The full-screen viewer always uses [url].
class ReviewPhoto {
  final String url;
  final String thumbUrl;
  // Inline base64 blur placeholder ('data:image/jpeg;base64,...'), shown
  // instantly with no extra network fetch — '' under the same conditions
  // as [thumbUrl].
  final String microThumb;
  const ReviewPhoto({required this.url, this.thumbUrl = '', this.microThumb = ''});

  factory ReviewPhoto.fromJson(Map<String, dynamic> json) => ReviewPhoto(
        url: json['url'] as String? ?? '',
        thumbUrl: json['thumbUrl'] as String? ?? '',
        microThumb: json['microThumb'] as String? ?? '',
      );
}

/// One bookable thing a vendor offers (e.g. "Beginner surf lesson", "Deluxe
/// Room", "Dawn whale watch") — see GET /places/{id}/services. Paid
/// services are paid for in the app through the gateway's hosted checkout;
/// free ones (most table reservations) cost the traveller nothing.
class BookableService {
  final String id;
  final String vendorId;
  final String type; // session | table | stay | rental | experience | event
  final String name;
  final String description;
  final int durationMins; // session/table only
  final int capacity;
  final int partySizeMin; // session/table only
  final int partySizeMax; // session/table only
  final int guestsPerRoom; // stay only
  final String priceLabel; // optional extra text shown next to the price
  final bool active;
  final int priceMinor;
  final String currency;
  final String pricingMode; // free | per_person | per_booking | per_night
  final int freeCancelHours;
  final int lateCancelRefundPct;
  final String scheduling; // weekly | occurrences
  final String meetingPointNote;

  const BookableService({
    required this.id,
    required this.vendorId,
    required this.type,
    required this.name,
    this.description = '',
    this.durationMins = 0,
    this.capacity = 1,
    this.partySizeMin = 1,
    this.partySizeMax = 1,
    this.guestsPerRoom = 1,
    this.priceLabel = '',
    this.active = true,
    this.priceMinor = 0,
    this.currency = 'LKR',
    this.pricingMode = 'free',
    this.freeCancelHours = 24,
    this.lateCancelRefundPct = 0,
    this.scheduling = 'weekly',
    this.meetingPointNote = '',
  });

  factory BookableService.fromJson(Map<String, dynamic> json) => BookableService(
        id: json['id'] as String? ?? '',
        vendorId: json['vendorId'] as String? ?? '',
        type: json['type'] as String? ?? '',
        name: json['name'] as String? ?? '',
        description: json['description'] as String? ?? '',
        durationMins: (json['durationMins'] as num?)?.toInt() ?? 0,
        capacity: (json['capacity'] as num?)?.toInt() ?? 1,
        partySizeMin: (json['partySizeMin'] as num?)?.toInt() ?? 1,
        partySizeMax: (json['partySizeMax'] as num?)?.toInt() ?? 1,
        guestsPerRoom: (json['guestsPerRoom'] as num?)?.toInt() ?? 1,
        priceLabel: json['priceLabel'] as String? ?? '',
        active: json['active'] as bool? ?? true,
        priceMinor: (json['priceMinor'] as num?)?.toInt() ?? 0,
        currency: json['currency'] as String? ?? 'LKR',
        pricingMode: json['pricingMode'] as String? ?? 'free',
        freeCancelHours: (json['freeCancelHours'] as num?)?.toInt() ?? 24,
        lateCancelRefundPct: (json['lateCancelRefundPct'] as num?)?.toInt() ?? 0,
        scheduling: json['scheduling'] as String? ?? 'weekly',
        meetingPointNote: ((json['meetingPoint'] as Map?)?['note'] as String?) ?? '',
      );

  bool get isFree => pricingMode == 'free' || priceMinor <= 0;
  bool get usesOccurrences => scheduling == 'occurrences';

  /// What a booking costs, mirroring the server's QuoteBooking: the server
  /// always recomputes it, this is only for showing the total before
  /// booking.
  int quote({required int partySize, int nights = 1}) => switch (pricingMode) {
        'per_person' => priceMinor * (partySize < 1 ? 1 : partySize),
        'per_booking' => priceMinor,
        'per_night' => priceMinor * (nights < 1 ? 1 : nights),
        _ => 0,
      };
}

/// One dated run of a service: a departure, an event night (see
/// GET /places/{id}/services/{serviceId}/availability's `occurrences`).
class ServiceOccurrence {
  final String id;
  final DateTime start;
  final DateTime end;
  final int remaining;
  const ServiceOccurrence({required this.id, required this.start, required this.end, required this.remaining});

  factory ServiceOccurrence.fromJson(Map<String, dynamic> json) => ServiceOccurrence(
        id: json['id'] as String? ?? '',
        start: DateTime.tryParse(json['startAt'] as String? ?? '')?.toLocal() ?? DateTime.now(),
        end: DateTime.tryParse(json['endAt'] as String? ?? '')?.toLocal() ?? DateTime.now(),
        remaining: (json['remaining'] as num?)?.toInt() ?? 0,
      );
}

/// How to pay for a booking awaiting payment: [url] is a Spotto page that
/// forwards to the gateway's hosted checkout. Card details never reach
/// Spotto or this app.
class CheckoutInfo {
  final String paymentId;
  final String url;
  final String returnUrlPrefix;
  final DateTime? expiresAt;
  final String gateway;
  /// What the gateway will charge; differs from the booking's LKR price on
  /// gateways that charge another currency (PayPal).
  final int chargeAmountMinor;
  final String chargeCurrency;
  const CheckoutInfo({
    required this.paymentId,
    required this.url,
    this.returnUrlPrefix = '',
    this.expiresAt,
    this.gateway = '',
    this.chargeAmountMinor = 0,
    this.chargeCurrency = 'LKR',
  });

  factory CheckoutInfo.fromJson(Map<String, dynamic> json) => CheckoutInfo(
        paymentId: json['paymentId'] as String? ?? '',
        url: json['url'] as String? ?? '',
        returnUrlPrefix: json['returnUrlPrefix'] as String? ?? '',
        expiresAt: DateTime.tryParse(json['expiresAt'] as String? ?? '')?.toLocal(),
        gateway: json['gateway'] as String? ?? '',
        chargeAmountMinor: (json['chargeAmountMinor'] as num?)?.toInt() ?? 0,
        chargeCurrency: json['chargeCurrency'] as String? ?? 'LKR',
      );
}

/// One way to pay, as GET /payments/options lists them.
class PaymentOption {
  final String gateway;
  final String displayName;
  final String chargeCurrency;
  final int chargeAmountMinor;
  /// True when the gateway charges another currency than LKR, converted at
  /// the current exchange rate.
  final bool converted;
  const PaymentOption({
    required this.gateway,
    required this.displayName,
    required this.chargeCurrency,
    required this.chargeAmountMinor,
    this.converted = false,
  });

  factory PaymentOption.fromJson(Map<String, dynamic> json) => PaymentOption(
        gateway: json['gateway'] as String? ?? '',
        displayName: json['displayName'] as String? ?? '',
        chargeCurrency: json['chargeCurrency'] as String? ?? 'LKR',
        chargeAmountMinor: (json['chargeAmountMinor'] as num?)?.toInt() ?? 0,
        converted: json['converted'] as bool? ?? false,
      );
}

/// A bookable experience or event, as GET /experiences lists them.
class ExperienceListing {
  final BookableService service;
  final String vendorName;
  final String vendorKind; // venue | host
  final String category;
  final String placeId;
  final String town;
  final ServiceOccurrence? nextOccurrence;
  final double? distanceKm;
  const ExperienceListing({
    required this.service,
    required this.vendorName,
    required this.vendorKind,
    required this.category,
    required this.placeId,
    this.town = '',
    this.nextOccurrence,
    this.distanceKm,
  });

  factory ExperienceListing.fromJson(Map<String, dynamic> json) => ExperienceListing(
        service: BookableService.fromJson((json['service'] as Map? ?? const {}).cast<String, dynamic>()),
        vendorName: json['vendorName'] as String? ?? '',
        vendorKind: json['vendorKind'] as String? ?? 'venue',
        category: json['category'] as String? ?? '',
        placeId: json['placeId'] as String? ?? '',
        town: json['town'] as String? ?? '',
        nextOccurrence: json['nextOccurrence'] is Map
            ? ServiceOccurrence.fromJson((json['nextOccurrence'] as Map).cast<String, dynamic>())
            : null,
        distanceKm: (json['distanceKm'] as num?)?.toDouble(),
      );

  factory ExperienceListing.fromEventJson(Map<String, dynamic> json) {
    final startsAt = DateTime.tryParse(json['startsAt'] as String? ?? '');
    final endsAt = DateTime.tryParse(json['endsAt'] as String? ?? '');
    final id = json['id'] as String? ?? '';
    return ExperienceListing(
      service: BookableService.fromJson({
        'id': id,
        'name': json['title'] as String? ?? '',
        'description': json['description'] as String? ?? '',
        'type': 'event',
        'priceMinor': json['priceMinor'] ?? 0,
        'currency': json['currency'] ?? 'LKR',
      }),
      vendorName: json['venueName'] as String? ?? '',
      vendorKind: (json['isCommunity'] as bool? ?? false) ? 'community' : 'venue',
      category: json['category'] as String? ?? 'event',
      placeId: json['placeId'] as String? ?? '',
      town: json['regionId'] as String? ?? '',
      nextOccurrence: startsAt == null
          ? null
          : ServiceOccurrence.fromJson({
              'id': id,
              'serviceId': id,
              'startAt': startsAt.toIso8601String(),
              if (endsAt != null) 'endAt': endsAt.toIso8601String(),
              'capacity': 0,
              'remaining': 0,
            }),
      distanceKm: (json['distanceKm'] as num?)?.toDouble(),
    );
  }
}

/// One open time window a service is bookable within on a given weekday
/// (see BookableService.availability — server-computed, this app only
/// consumes the resulting slot list from GET .../availability, never the
/// raw weekly rule).
class BookingSlot {
  final DateTime start;
  final DateTime end;
  final int remaining;
  const BookingSlot({required this.start, required this.end, required this.remaining});

  factory BookingSlot.fromJson(Map<String, dynamic> json) => BookingSlot(
        start: DateTime.tryParse(json['start'] as String? ?? '') ?? DateTime.now(),
        end: DateTime.tryParse(json['end'] as String? ?? '') ?? DateTime.now(),
        remaining: (json['remaining'] as num?)?.toInt() ?? 0,
      );
}

/// A traveller's booking against a [BookableService]. A free booking is
/// confirmed straight away; a paid one starts `awaiting_payment`, holding its
/// seats until [holdExpiresAt], and is confirmed once the gateway reports
/// the payment. The vendor checks the traveller in with the BOOK-XXXX [code]
/// (shown as a QR only once confirmed).
class Booking {
  final String id;
  final String code;
  final String vendorId;
  final String serviceId;
  final String type;
  final String placeId;
  final String startAt;
  final String endAt;
  final int partySize;
  final String status; // awaiting_payment | confirmed | cancelled | completed | no_show | expired
  final String note;
  final String createdAt;
  final String serviceName;
  final String vendorName;
  final int amountMinor;
  final String currency;
  final String paymentStatus; // not_required | pending | paid | refunded | partially_refunded | failed
  final int refundedMinor;
  final String holdExpiresAt;
  final String occurrenceId;
  final int freeCancelHours;
  final int lateCancelRefundPct;
  /// What the traveller was actually charged once paid: the LKR price, or
  /// e.g. USD when PayPal took the payment. 0/'' until paid.
  final int chargeAmountMinor;
  final String chargeCurrency;
  /// The reserve-to-unlock deal this booking carries, if any.
  final BookingDeal? deal;

  const Booking({
    required this.id,
    required this.code,
    required this.vendorId,
    required this.serviceId,
    required this.type,
    required this.placeId,
    required this.startAt,
    required this.endAt,
    this.partySize = 1,
    this.status = 'confirmed',
    this.note = '',
    this.createdAt = '',
    this.serviceName = '',
    this.vendorName = '',
    this.amountMinor = 0,
    this.currency = 'LKR',
    this.paymentStatus = 'not_required',
    this.refundedMinor = 0,
    this.holdExpiresAt = '',
    this.occurrenceId = '',
    this.freeCancelHours = 24,
    this.lateCancelRefundPct = 0,
    this.chargeAmountMinor = 0,
    this.chargeCurrency = '',
    this.deal,
  });

  factory Booking.fromJson(Map<String, dynamic> json) => Booking(
        id: json['id'] as String? ?? '',
        code: json['code'] as String? ?? '',
        vendorId: json['vendorId'] as String? ?? '',
        serviceId: json['serviceId'] as String? ?? '',
        type: json['type'] as String? ?? '',
        placeId: json['placeId'] as String? ?? '',
        startAt: json['startAt'] as String? ?? '',
        endAt: json['endAt'] as String? ?? '',
        partySize: (json['partySize'] as num?)?.toInt() ?? 1,
        status: json['status'] as String? ?? 'confirmed',
        note: json['note'] as String? ?? '',
        createdAt: json['createdAt'] as String? ?? '',
        serviceName: json['serviceName'] as String? ?? '',
        vendorName: json['vendorName'] as String? ?? '',
        amountMinor: (json['amountMinor'] as num?)?.toInt() ?? 0,
        currency: json['currency'] as String? ?? 'LKR',
        paymentStatus: json['paymentStatus'] as String? ?? 'not_required',
        refundedMinor: (json['refundedMinor'] as num?)?.toInt() ?? 0,
        holdExpiresAt: json['holdExpiresAt'] as String? ?? '',
        occurrenceId: json['occurrenceId'] as String? ?? '',
        freeCancelHours: (json['freeCancelHours'] as num?)?.toInt() ?? 24,
        lateCancelRefundPct: (json['lateCancelRefundPct'] as num?)?.toInt() ?? 0,
        chargeAmountMinor: (json['chargeAmountMinor'] as num?)?.toInt() ?? 0,
        chargeCurrency: json['chargeCurrency'] as String? ?? '',
        deal: json['deal'] is Map ? BookingDeal.fromJson((json['deal'] as Map).cast<String, dynamic>()) : null,
      );

  /// Round-trips for LocalStore caching (see BookingsNotifier) — never sent
  /// back to the server, which only ever receives a fresh POST /bookings.
  Map<String, dynamic> toJson() => {
        'id': id, 'code': code, 'vendorId': vendorId, 'serviceId': serviceId, 'type': type,
        'placeId': placeId, 'startAt': startAt, 'endAt': endAt, 'partySize': partySize,
        'status': status, 'note': note, 'createdAt': createdAt,
        'serviceName': serviceName, 'vendorName': vendorName,
        'amountMinor': amountMinor, 'currency': currency, 'paymentStatus': paymentStatus,
        'refundedMinor': refundedMinor, 'holdExpiresAt': holdExpiresAt, 'occurrenceId': occurrenceId,
        'freeCancelHours': freeCancelHours, 'lateCancelRefundPct': lateCancelRefundPct,
        'chargeAmountMinor': chargeAmountMinor, 'chargeCurrency': chargeCurrency,
        if (deal != null) 'deal': deal!.toJson(),
      };

  Booking copyWith({String? status, String? paymentStatus, int? refundedMinor}) => Booking(
        id: id, code: code, vendorId: vendorId, serviceId: serviceId, type: type, placeId: placeId,
        startAt: startAt, endAt: endAt, partySize: partySize, status: status ?? this.status,
        note: note, createdAt: createdAt, serviceName: serviceName, vendorName: vendorName,
        amountMinor: amountMinor, currency: currency, paymentStatus: paymentStatus ?? this.paymentStatus,
        refundedMinor: refundedMinor ?? this.refundedMinor, holdExpiresAt: holdExpiresAt,
        occurrenceId: occurrenceId, freeCancelHours: freeCancelHours, lateCancelRefundPct: lateCancelRefundPct,
        chargeAmountMinor: chargeAmountMinor, chargeCurrency: chargeCurrency, deal: deal,
      );

  bool get isPaid => amountMinor > 0;

  /// Whether the payment was charged in another currency than the price.
  bool get chargedInOtherCurrency => chargeCurrency.isNotEmpty && chargeCurrency != currency && chargeAmountMinor > 0;

  /// An LKR amount of this booking (e.g. a refund) in the currency the
  /// traveller was charged in: the same share of the charge, rounded down,
  /// and exactly the charge for the whole amount. Mirrors the server.
  int inChargeCurrency(int lkrMinor) {
    if (!chargedInOtherCurrency || amountMinor <= 0) return lkrMinor;
    if (lkrMinor >= amountMinor) return chargeAmountMinor;
    return lkrMinor * chargeAmountMinor ~/ amountMinor;
  }

  /// An LKR amount of this booking formatted in the charged currency.
  String moneyLabel(int lkrMinor) =>
      chargedInOtherCurrency ? formatMoney(inChargeCurrency(lkrMinor), chargeCurrency) : formatLkr(lkrMinor);
  bool get awaitingPayment => status == 'awaiting_payment';

  /// Whether the seats are still held for payment right now.
  bool get holdLive {
    final until = DateTime.tryParse(holdExpiresAt);
    return awaitingPayment && until != null && until.isAfter(DateTime.now());
  }

  bool get isUpcoming {
    final end = DateTime.tryParse(endAt) ?? DateTime.tryParse(startAt);
    if (end == null) return false;
    return (status == 'confirmed' || holdLive) && end.isAfter(DateTime.now());
  }
}

/// A traveller-contributed photo for a place (media role "contrib" — see
/// GET /places/{id}/photos, which returns full Media rows server-side).
/// Keeps just what the UI needs: `id` to delete it, `uploadedBy` to gate
/// the delete affordance to whoever posted it, `createdAt` for a relative
/// "2d ago"-style label.
class PlacePhoto {
  final String id;
  final String url;
  // A small (~320px) JPEG derivative for grid tiles — empty for photos
  // uploaded before this existed or if generation failed; fall back to
  // [url] whenever this is empty. The full-screen viewer always uses
  // [url], never this.
  final String thumbUrl;
  // Inline base64 blur placeholder ('data:image/jpeg;base64,...'), shown
  // instantly with no extra network fetch — '' under the same conditions
  // as [thumbUrl].
  final String microThumb;
  final String uploadedBy;
  final String createdAt;

  const PlacePhoto({
    required this.id,
    required this.url,
    this.thumbUrl = '',
    this.microThumb = '',
    required this.uploadedBy,
    required this.createdAt,
  });

  factory PlacePhoto.fromJson(Map<String, dynamic> json) => PlacePhoto(
        id: json['id'] as String? ?? '',
        url: json['url'] as String? ?? '',
        thumbUrl: json['thumbUrl'] as String? ?? '',
        microThumb: json['microThumb'] as String? ?? '',
        uploadedBy: json['uploadedBy'] as String? ?? '',
        createdAt: json['createdAt'] as String? ?? '',
      );
}

/// A group member's real profile, resolved server-side from memberIds
/// (GET /me/group) — replaces the old fake local phone-contacts list.
/// lat/lng are only present when that member has opted into live location
/// sharing and reported a recent position — otherwise null, meaning "don't
/// show a map pin for them right now" rather than a stale/fake one.
class GroupMember {
  final String id;
  final String name;
  final String email;
  final double? lat;
  final double? lng;
  const GroupMember({required this.id, required this.name, required this.email, this.lat, this.lng});

  factory GroupMember.fromJson(Map<String, dynamic> json) => GroupMember(
        id: json['id'] as String,
        name: json['name'] as String,
        email: json['email'] as String,
        lat: (json['lat'] as num?)?.toDouble(),
        lng: (json['lng'] as num?)?.toDouble(),
      );
}

class Group {
  final String name;
  final String code;
  final List<String> memberIds;
  final List<GroupMember> members;
  const Group({
    required this.name,
    required this.code,
    required this.memberIds,
    this.members = const [],
  });

  Group copyWith({String? name, String? code, List<String>? memberIds}) => Group(
        name: name ?? this.name,
        code: code ?? this.code,
        memberIds: memberIds ?? this.memberIds,
        // Resolved members are server-owned — cleared on any local edit
        // until the next successful /me/group pull refreshes them.
        members: const [],
      );

  Map<String, dynamic> toJson() => {'name': name, 'code': code, 'memberIds': memberIds};
  factory Group.fromJson(Map<String, dynamic> json) => Group(
        name: json['name'] as String,
        code: json['code'] as String,
        memberIds: (json['memberIds'] as List).cast<String>(),
        members: [
          for (final m in (json['members'] as List? ?? const []))
            GroupMember.fromJson((m as Map).cast<String, dynamic>())
        ],
      );
}

class VibeTag {
  final String id;
  final String label;
  final String icon;
  final int color; // ARGB
  const VibeTag({required this.id, required this.label, required this.icon, required this.color});
}

class WeatherInfo {
  final String id; // sunny/cloudy/rainy
  final String label;
  final String icon;
  final String temp;
  final String tip;
  const WeatherInfo({
    required this.id,
    required this.label,
    required this.icon,
    required this.temp,
    required this.tip,
  });
}

/// One hour of forecast from GET /weather — see server/internal/weather
/// for the Tomorrow.io fetch and unit conversion (icon is already reduced
/// to the app's existing Sun/CloudSun/CloudRain vocabulary server-side).
class HourlyPoint {
  final DateTime time;
  final double temp;
  final String condition; // sunny | cloudy | rainy
  final String conditionLabel;
  final String icon;
  final int precipProbability;
  final double precipMm;
  final double windSpeed; // km/h
  final double uvIndex;
  final int cloudCover;
  const HourlyPoint({
    required this.time,
    required this.temp,
    required this.condition,
    required this.conditionLabel,
    required this.icon,
    required this.precipProbability,
    required this.precipMm,
    required this.windSpeed,
    required this.uvIndex,
    required this.cloudCover,
  });

  factory HourlyPoint.fromJson(Map<String, dynamic> json) => HourlyPoint(
        time: DateTime.tryParse(json['time'] as String? ?? '')?.toLocal() ?? DateTime.now(),
        temp: (json['temp'] as num?)?.toDouble() ?? 0,
        condition: json['condition'] as String? ?? 'sunny',
        conditionLabel: json['conditionLabel'] as String? ?? '',
        icon: json['icon'] as String? ?? 'Sun',
        precipProbability: (json['precipProbability'] as num?)?.toInt() ?? 0,
        precipMm: (json['precipMm'] as num?)?.toDouble() ?? 0,
        windSpeed: (json['windSpeed'] as num?)?.toDouble() ?? 0,
        uvIndex: (json['uvIndex'] as num?)?.toDouble() ?? 0,
        cloudCover: (json['cloudCover'] as num?)?.toInt() ?? 0,
      );
}

/// Current conditions — the "now" slice of GET /weather.
class WeatherNow {
  final double temp;
  final double feelsLike;
  final int humidity;
  final double windSpeed; // km/h
  final int windDirection; // degrees
  final double uvIndex;
  final double visibility; // km
  final double pressure; // hPa
  final int precipProbability;
  final int cloudCover;
  final String condition;
  final String conditionLabel;
  final String icon;
  const WeatherNow({
    required this.temp,
    required this.feelsLike,
    required this.humidity,
    required this.windSpeed,
    required this.windDirection,
    required this.uvIndex,
    required this.visibility,
    required this.pressure,
    required this.precipProbability,
    required this.cloudCover,
    required this.condition,
    required this.conditionLabel,
    required this.icon,
  });

  factory WeatherNow.fromJson(Map<String, dynamic> json) => WeatherNow(
        temp: (json['temp'] as num?)?.toDouble() ?? 0,
        feelsLike: (json['feelsLike'] as num?)?.toDouble() ?? 0,
        humidity: (json['humidity'] as num?)?.toInt() ?? 0,
        windSpeed: (json['windSpeed'] as num?)?.toDouble() ?? 0,
        windDirection: (json['windDirection'] as num?)?.toInt() ?? 0,
        uvIndex: (json['uvIndex'] as num?)?.toDouble() ?? 0,
        visibility: (json['visibility'] as num?)?.toDouble() ?? 0,
        pressure: (json['pressure'] as num?)?.toDouble() ?? 0,
        precipProbability: (json['precipProbability'] as num?)?.toInt() ?? 0,
        cloudCover: (json['cloudCover'] as num?)?.toInt() ?? 0,
        condition: json['condition'] as String? ?? 'sunny',
        conditionLabel: json['conditionLabel'] as String? ?? '',
        icon: json['icon'] as String? ?? 'Sun',
      );
}

/// Full GET /weather response — real conditions for the Weather screen and
/// the Discover-tab bar, replacing the old hardcoded weatherKinds lookup.
class WeatherSnapshot {
  final WeatherNow now;
  final List<HourlyPoint> hourly;
  final double high;
  final double low;
  final DateTime sunrise;
  final DateTime sunset;
  final DateTime fetchedAt;
  const WeatherSnapshot({
    required this.now,
    required this.hourly,
    required this.high,
    required this.low,
    required this.sunrise,
    required this.sunset,
    required this.fetchedAt,
  });

  factory WeatherSnapshot.fromJson(Map<String, dynamic> json) => WeatherSnapshot(
        now: json['now'] is Map
            ? WeatherNow.fromJson((json['now'] as Map).cast<String, dynamic>())
            : const WeatherNow(
                temp: 0,
                feelsLike: 0,
                humidity: 0,
                windSpeed: 0,
                windDirection: 0,
                uvIndex: 0,
                visibility: 0,
                pressure: 0,
                precipProbability: 0,
                cloudCover: 0,
                condition: 'sunny',
                conditionLabel: '',
                icon: 'Sun',
              ),
        hourly: [
          for (final h in (json['hourly'] as List? ?? const []))
            HourlyPoint.fromJson((h as Map).cast<String, dynamic>())
        ],
        high: (json['high'] as num?)?.toDouble() ?? 0,
        low: (json['low'] as num?)?.toDouble() ?? 0,
        sunrise: DateTime.tryParse(json['sunrise'] as String? ?? '')?.toLocal() ?? DateTime.now(),
        sunset: DateTime.tryParse(json['sunset'] as String? ?? '')?.toLocal() ?? DateTime.now(),
        fetchedAt: DateTime.tryParse(json['fetchedAt'] as String? ?? '')?.toLocal() ?? DateTime.now(),
      );
}

/// A location the traveller has pinned on the Weather screen to swipe to —
/// e.g. checking Arugam Bay's surf weather while physically in Colombo.
/// Persisted locally as spotto_weather_pins; lat/lng come from a real
/// place's own coordinates (see weather_screen.dart's region search), not
/// a separate geocoding step.
class PinnedLocation {
  final String id;
  final String name;
  final double lat;
  final double lng;
  const PinnedLocation({required this.id, required this.name, required this.lat, required this.lng});

  Map<String, dynamic> toJson() => {'id': id, 'name': name, 'lat': lat, 'lng': lng};
  factory PinnedLocation.fromJson(Map<String, dynamic> json) => PinnedLocation(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        lat: (json['lat'] as num?)?.toDouble() ?? 0,
        lng: (json['lng'] as num?)?.toDouble() ?? 0,
      );
}

class TimeSlot {
  final String id; // morning/afternoon/evening
  final String label;
  final String icon;
  final String range;
  const TimeSlot({required this.id, required this.label, required this.icon, required this.range});
}

/// Onboarding result: travel styles (multi-select) + interests. Persisted
/// as spotto_prefs.
class UserPrefs {
  final List<String> styles;
  final List<String> interests;
  const UserPrefs({required this.styles, required this.interests});

  Map<String, dynamic> toJson() => {'styles': styles, 'interests': interests};

  /// Reads the current {'styles': [...]} shape, but falls back to the old
  /// single {'style': '...'} shape so a cached spotto_prefs from before
  /// multi-select still loads instead of throwing.
  factory UserPrefs.fromJson(Map<String, dynamic> json) => UserPrefs(
        styles: json['styles'] is List
            ? (json['styles'] as List).cast<String>()
            : [
                if (json['style'] is String && (json['style'] as String).isNotEmpty)
                  json['style'] as String
              ],
        interests: (json['interests'] as List? ?? const []).cast<String>(),
      );
}
