// Sponsored content served by GET /ads: one creative (image or short
// video) plus the venues it sends people to, nearest first. A brand
// campaign (a beer or an energy drink, say) lists every bar or restaurant
// that carries it; a venue or offer campaign has just the advertiser.

/// Where an ad is shown. Values match the server's placements.
enum AdPlacement {
  spotsFeed('spots_feed'),
  search('search'),
  discover('discover');

  const AdPlacement(this.wire);
  final String wire;
}

class AdCreative {
  final String id;
  final String kind; // image | video
  final String mediaUrl;
  final String posterUrl;
  final String headline;
  final String body;
  final String cta;
  final int durationS;

  const AdCreative({
    required this.id,
    required this.kind,
    required this.mediaUrl,
    this.posterUrl = '',
    this.headline = '',
    this.body = '',
    this.cta = 'View',
    this.durationS = 0,
  });

  bool get isVideo => kind == 'video';

  /// The still image to draw: the photo, or the video's cover frame.
  String get imageUrl => isVideo ? posterUrl : mediaUrl;

  factory AdCreative.fromJson(Map<String, dynamic> j) => AdCreative(
        id: j['id'] as String? ?? '',
        kind: j['kind'] as String? ?? 'image',
        mediaUrl: j['mediaUrl'] as String? ?? '',
        posterUrl: j['posterUrl'] as String? ?? '',
        headline: j['headline'] as String? ?? '',
        body: j['body'] as String? ?? '',
        cta: j['cta'] as String? ?? 'View',
        durationS: (j['durationS'] as num?)?.toInt() ?? 0,
      );
}

class AdVenue {
  final String vendorId;
  final String name;
  final String town;
  final String offerNote;
  final String placeId;
  final double lat;
  final double lng;
  final double? distanceKm;
  final String deal;
  final bool? openNow;

  const AdVenue({
    required this.vendorId,
    required this.name,
    this.town = '',
    this.offerNote = '',
    this.placeId = '',
    this.lat = 0,
    this.lng = 0,
    this.distanceKm,
    this.deal = '',
    this.openNow,
  });

  /// The offer to show: the brand's note for this venue, else its own deal.
  String get offerLine => offerNote.isNotEmpty ? offerNote : deal;

  String? get distanceLabel {
    final d = distanceKm;
    if (d == null) return null;
    return d < 1 ? '${(d * 1000).round()} m' : '${d.toStringAsFixed(1)} km';
  }

  factory AdVenue.fromJson(Map<String, dynamic> j) => AdVenue(
        vendorId: j['vendorId'] as String? ?? '',
        name: j['name'] as String? ?? '',
        town: j['town'] as String? ?? '',
        offerNote: j['offerNote'] as String? ?? '',
        placeId: j['placeId'] as String? ?? '',
        lat: (j['lat'] as num?)?.toDouble() ?? 0,
        lng: (j['lng'] as num?)?.toDouble() ?? 0,
        distanceKm: (j['distanceKm'] as num?)?.toDouble(),
        deal: j['deal'] as String? ?? '',
        openNow: j['openNow'] as bool?,
      );
}

class Ad {
  final String campaignId;
  final String objective; // vendor | offer | brand
  final String advertiserName;
  final String placement;
  final AdCreative creative;
  final String? offerId;
  final List<AdVenue> venues;
  final AdVenue? nearestVenue;

  const Ad({
    required this.campaignId,
    required this.objective,
    required this.advertiserName,
    required this.placement,
    required this.creative,
    this.offerId,
    this.venues = const [],
    this.nearestVenue,
  });

  bool get isBrand => objective == 'brand';

  /// Where a tap goes: the nearest venue, else the first one.
  AdVenue? get target => nearestVenue ?? (venues.isEmpty ? null : venues.first);

  factory Ad.fromJson(Map<String, dynamic> j) {
    final venues = ((j['venues'] as List?) ?? const [])
        .whereType<Map>()
        .map((v) => AdVenue.fromJson(v.cast<String, dynamic>()))
        .toList();
    final nearest = j['nearestVenue'] is Map ? AdVenue.fromJson((j['nearestVenue'] as Map).cast<String, dynamic>()) : null;
    return Ad(
      campaignId: j['campaignId'] as String? ?? '',
      objective: j['objective'] as String? ?? 'vendor',
      advertiserName: j['advertiserName'] as String? ?? '',
      placement: j['placement'] as String? ?? '',
      creative: AdCreative.fromJson(((j['creative'] as Map?) ?? const {}).cast<String, dynamic>()),
      offerId: j['offerId'] as String?,
      venues: venues,
      nearestVenue: nearest,
    );
  }
}
