// Full-width sponsored tile: an image or a short muted video, a
// "Sponsored" label, the headline, and the nearest venue that has the
// offer. Brand campaigns open a sheet of participating venues, nearest
// first; a venue or offer ad opens that venue directly.
//
// An impression counts once at least half the tile has been on screen for
// a second. Video plays muted only while visible, loops twice, and never
// plays when the system asks for reduced motion.

import 'dart:async';

import 'package:cached_network_image/cached_network_image.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';
import 'package:video_player/video_player.dart';
import 'package:visibility_detector/visibility_detector.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../data/models/ads.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/ads_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../place_detail/business_drawer.dart';
import 'package:spotto/core/brand.g.dart';
import 'package:spotto/core/widgets/sheet_scaffold.dart';

class AdTile extends ConsumerStatefulWidget {
  const AdTile({super.key, required this.ad, this.compact = false});

  final Ad ad;

  /// A shorter layout for search results (no media aspect box).
  final bool compact;

  @override
  ConsumerState<AdTile> createState() => _AdTileState();
}

class _AdTileState extends ConsumerState<AdTile> {
  Timer? _impressionTimer;
  bool _visible = false;
  VideoPlayerController? _video;
  bool _videoReady = false;
  bool _initializing = false;
  bool _muted = true;
  int _loops = 0;
  bool _videoViewLogged = false;
  late final String _serveKey = '${widget.ad.campaignId}-${identityHashCode(this)}';

  Ad get ad => widget.ad;

  @override
  void dispose() {
    _impressionTimer?.cancel();
    _video?.removeListener(_onVideoTick);
    _video?.dispose();
    super.dispose();
  }

  void _onVisibility(VisibilityInfo info) {
    if (!mounted) return;
    final visible = info.visibleFraction >= 0.5;
    if (visible == _visible) return;
    _visible = visible;
    if (visible) {
      _impressionTimer ??= Timer(const Duration(seconds: 1), () {
        if (_visible) ref.read(adEventsProvider).log(ad.campaignId, AdEventKind.impression, serveKey: _serveKey);
        _impressionTimer = null;
      });
      _startVideo();
    } else {
      _impressionTimer?.cancel();
      _impressionTimer = null;
      _video?.pause();
    }
  }

  bool get _mayPlayVideo =>
      ad.creative.isVideo && !widget.compact && !MediaQuery.disableAnimationsOf(context) && _loops < 2;

  Future<void> _startVideo() async {
    if (!_mayPlayVideo || _initializing) return;
    if (_video == null) {
      _initializing = true;
      final c = VideoPlayerController.networkUrl(Uri.parse(ad.creative.mediaUrl),
          videoPlayerOptions: VideoPlayerOptions(mixWithOthers: true));
      _video = c;
      try {
        await c.initialize();
        await c.setVolume(0);
        c.addListener(_onVideoTick);
        if (!mounted) {
          c.dispose();
          return;
        }
        setState(() => _videoReady = true);
      } catch (_) {
        // A video that won't load just shows its cover image.
        _video?.dispose();
        _video = null;
        return;
      } finally {
        _initializing = false;
      }
    }
    if (_visible && _videoReady) await _video!.play();
  }

  void _onVideoTick() {
    final c = _video;
    if (c == null || !c.value.isInitialized) return;
    final dur = c.value.duration;
    final pos = c.value.position;
    if (!_videoViewLogged && dur > Duration.zero && pos >= dur * 0.5) {
      _videoViewLogged = true;
      ref.read(adEventsProvider).log(ad.campaignId, AdEventKind.videoView, serveKey: _serveKey);
    }
    if (dur > Duration.zero && pos >= dur && !c.value.isPlaying) {
      _loops++;
      if (_loops < 2) {
        c.seekTo(Duration.zero).then((_) => c.play());
      }
    }
  }

  void _toggleMute() {
    final c = _video;
    if (c == null || !_videoReady) return;
    setState(() => _muted = !_muted);
    c.setVolume(_muted ? 0 : 1);
    if (!c.value.isPlaying) {
      _loops = 0;
      c.seekTo(Duration.zero).then((_) => c.play());
    }
  }

  void _onTap() => openAd(context, ref, ad);

  @override
  Widget build(BuildContext context) {
    final hidden = ref.watch(hiddenAdsProvider).contains(ad.campaignId);
    if (hidden) return const SizedBox.shrink();
    return VisibilityDetector(
      key: Key('ad_tile_${ad.campaignId}_$_serveKey'),
      onVisibilityChanged: _onVisibility,
      child: PressScale(
        onTap: _onTap,
        child: Container(
          key: const Key('ad_tile'),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(20),
            border: Border.all(color: SpottoColors.line),
            boxShadow: const [BoxShadow(color: Color(0x14103D3A), blurRadius: 14, offset: Offset(0, 4))],
          ),
          clipBehavior: Clip.antiAlias,
          child: widget.compact ? _compact() : _full(),
        ),
      ),
    );
  }

  Widget _full() {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        AspectRatio(
          aspectRatio: 16 / 9,
          child: Stack(
            fit: StackFit.expand,
            children: [
              _media(),
              const Positioned(top: 10, left: 10, child: SponsoredLabel()),
              Positioned(top: 4, right: 4, child: _AdMenu(ad: ad)),
              if (ad.creative.isVideo && _videoReady)
                Positioned(
                  // 8pt of tappable padding around the 28pt button makes a
                  // 44pt finger target; the button itself stays where it was.
                  right: 2,
                  bottom: 2,
                  child: GestureDetector(
                    behavior: HitTestBehavior.opaque,
                    onTap: _toggleMute,
                    child: Padding(
                      padding: const EdgeInsets.all(8),
                      child: Container(
                      padding: const EdgeInsets.all(6),
                      decoration: const BoxDecoration(color: Color(0x8C000000), shape: BoxShape.circle),
                      child: Icon(_muted ? Icons.volume_off_rounded : Icons.volume_up_rounded, size: 16, color: Colors.white),
                    ),
                    ),
                  ),
                )
              else if (ad.creative.isVideo)
                Positioned(
                  right: 10,
                  bottom: 10,
                  child: Container(
                    padding: const EdgeInsets.all(6),
                    decoration: const BoxDecoration(color: Color(0x8C000000), shape: BoxShape.circle),
                    child: const Icon(Icons.play_arrow_rounded, size: 16, color: Colors.white),
                  ),
                ),
            ],
          ),
        ),
        Padding(padding: const EdgeInsets.fromLTRB(14, 12, 12, 13), child: _footer()),
      ],
    );
  }

  Widget _compact() {
    return Padding(
      padding: const EdgeInsets.all(10),
      child: Row(
        children: [
          ClipRRect(
            borderRadius: BorderRadius.circular(12),
            child: SizedBox(width: 84, height: 64, child: _image()),
          ),
          const SizedBox(width: 12),
          Expanded(child: _footer(showMenu: true)),
        ],
      ),
    );
  }

  Widget _media() {
    final c = _video;
    if (c != null && _videoReady) {
      return FittedBox(
        fit: BoxFit.cover,
        clipBehavior: Clip.hardEdge,
        child: SizedBox(width: c.value.size.width, height: c.value.size.height, child: VideoPlayer(c)),
      );
    }
    return _image();
  }

  Widget _image() => ad.creative.imageUrl.isEmpty
      ? Container(color: SpottoColors.accentTint)
      : CachedNetworkImage(
        imageUrl: ad.creative.imageUrl,
        fit: BoxFit.cover,
        placeholder: (_, _) => Container(color: SpottoColors.accentTint),
        errorWidget: (_, _, _) => Container(color: SpottoColors.accentTint),
      );

  Widget _footer({bool showMenu = false}) {
    final text = Theme.of(context).textTheme;
    final venue = ad.target;
    final venueLine = _venueLine(venue);
    return Row(
      children: [
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(children: [
                if (showMenu) ...[const SponsoredLabel(onLight: true), const SizedBox(width: 6)],
                Flexible(
                  child: Text(ad.advertiserName,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: text.labelSmall?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w700)),
                ),
              ]),
              const SizedBox(height: 2),
              Text(
                ad.creative.headline.isNotEmpty ? ad.creative.headline : ad.advertiserName,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: text.titleSmall?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w800),
              ),
              if (venueLine != null || ad.creative.body.isNotEmpty) ...[
                const SizedBox(height: 2),
                venueLine ??
                    Text(ad.creative.body,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft)),
              ],
            ],
          ),
        ),
        const SizedBox(width: 10),
        if (showMenu)
          _AdMenu(ad: ad, dark: true)
        else
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
            decoration: BoxDecoration(color: SpottoColors.accent, borderRadius: BorderRadius.circular(999)),
            child: Text(ad.creative.cta,
                style: text.labelMedium?.copyWith(color: Colors.white, fontWeight: FontWeight.w800)),
          ),
      ],
    );
  }

  /// "At Black Cat Cafe · 2.0 km · 20% off", for brand ads; the distance
  /// and offer for single-venue ads.
  Widget? _venueLine(AdVenue? v) {
    if (v == null) return null;
    final text = Theme.of(context).textTheme;
    final style = text.bodySmall?.copyWith(color: SpottoColors.inkSoft);
    final parts = <String>[
      if (v.distanceLabel != null) v.distanceLabel!,
      if (v.offerLine.isNotEmpty) v.offerLine,
    ];
    if (!ad.isBrand) {
      if (parts.isEmpty) return null;
      return Text(parts.join(' · '), maxLines: 1, overflow: TextOverflow.ellipsis, style: style);
    }
    return Text.rich(
      TextSpan(style: style, children: [
        const TextSpan(text: 'At '),
        TextSpan(text: v.name, style: const TextStyle(fontWeight: FontWeight.w800, color: SpottoColors.ink)),
        if (parts.isNotEmpty) TextSpan(text: ' · ${parts.join(' · ')}'),
      ]),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
    );
  }
}

class SponsoredLabel extends StatelessWidget {
  const SponsoredLabel({super.key, this.onLight = false});
  final bool onLight;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(
        color: onLight ? SpottoColors.accentTint : const Color(0x8C000000),
        borderRadius: BorderRadius.circular(999),
      ),
      child: Text(
        'Sponsored',
        style: TextStyle(
          fontSize: 10.5,
          fontWeight: FontWeight.w700,
          color: onLight ? SpottoColors.accent : Colors.white,
        ),
      ),
    );
  }
}

class _AdMenu extends ConsumerWidget {
  const _AdMenu({required this.ad, this.dark = false});
  final Ad ad;
  final bool dark;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return PopupMenuButton<String>(
      key: const Key('ad_menu'),
      tooltip: 'Ad options',
      icon: Icon(Icons.more_horiz_rounded, color: dark ? SpottoColors.muted : Colors.white,
          shadows: dark ? null : const [Shadow(color: Color(0x99000000), blurRadius: 6)]),
      onSelected: (v) {
        if (v == 'hide') {
          ref.read(hiddenAdsProvider.notifier).hide(ad.campaignId);
          ScaffoldMessenger.maybeOf(context)?.showSnackBar(
            const SnackBar(content: Text("Ad hidden. You won't see it again.")),
          );
        } else if (v == 'why') {
          showDialog<void>(
            context: context,
            builder: (ctx) => AlertDialog(
              title: const Text('Why am I seeing this?'),
              content: Text(
                '${ad.advertiserName} paid to show this ad on $kBrandName. '
                'Ads are chosen by your area${ad.placement == AdPlacement.search.wire ? ' and what you searched for' : ''}, '
                'never by your personal details. You see each ad at most a few times a day.',
              ),
              actions: [TextButton(onPressed: () => Navigator.pop(ctx), child: const Text('Got it'))],
            ),
          );
        }
      },
      itemBuilder: (_) => const [
        PopupMenuItem(value: 'hide', child: Text('Hide this ad')),
        PopupMenuItem(value: 'why', child: Text('Why am I seeing this?')),
      ],
    );
  }
}

/// What a tap on an ad does: brand campaigns show their venues, nearest
/// first; venue and offer ads open the venue.
Future<void> openAd(BuildContext context, WidgetRef ref, Ad ad) async {
  final events = ref.read(adEventsProvider);
  events.log(ad.campaignId, AdEventKind.click);
  if (ad.isBrand && ad.venues.length > 1) {
    await showAdVenuesSheet(context, ad);
    return;
  }
  final target = ad.target;
  if (target == null) return;
  events.log(ad.campaignId, AdEventKind.venueClick, vendorId: target.vendorId);
  await openAdVenue(context, target);
}

/// Opens a venue's business drawer, loading the place if this device
/// hasn't got it yet; falls back to directions in the maps app.
Future<void> openAdVenue(BuildContext context, AdVenue venue) async {
  final container = ProviderScope.containerOf(context, listen: false);
  Place? place;
  if (venue.placeId.isNotEmpty) {
    place = container.read(placesProvider).where((p) => p.id == venue.placeId).firstOrNull;
    if (place == null) {
      try {
        final res = await container.read(apiProvider).dio.get('/places/${venue.placeId}');
        place = Place.fromJson((res.data as Map).cast<String, dynamic>());
      } catch (_) {}
    }
  }
  if (!context.mounted) return;
  if (place != null) {
    await showBusinessDrawer(context, place, source: PlaceEventSource.list);
  } else if (venue.lat != 0 || venue.lng != 0) {
    await openDirections(venue);
  }
}

Future<void> openDirections(AdVenue v) => launchUrl(
      Uri.parse('https://www.google.com/maps/dir/?api=1&destination=${v.lat},${v.lng}'),
      mode: LaunchMode.externalApplication,
    );

/// The venues in a brand campaign, nearest first, with the offer at each.
Future<void> showAdVenuesSheet(BuildContext context, Ad ad) {
  return showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    // The sheet closes before a venue opens, so venues open from the
    // context underneath it.
    builder: (_) => AdVenuesSheet(ad: ad, parentContext: context),
  );
}

class AdVenuesSheet extends ConsumerWidget {
  const AdVenuesSheet({super.key, required this.ad, required this.parentContext});
  final Ad ad;
  final BuildContext parentContext;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final venues = ad.venues;
    final nearestId = ad.nearestVenue?.vendorId;
    return DraggableScrollableSheet(
      expand: false,
      initialChildSize: 0.62,
      minChildSize: 0.4,
      maxChildSize: 0.92,
      builder: (context, scroll) => Container(
        decoration: const BoxDecoration(
          color: SpottoColors.sand,
          borderRadius: BorderRadius.vertical(top: Radius.circular(28)),
        ),
        child: ListView(
          controller: scroll,
          padding: const EdgeInsets.fromLTRB(16, 10, 16, 24),
          children: [
            const SheetHandle(),
            const SizedBox(height: 14),
            ClipRRect(
              borderRadius: BorderRadius.circular(16),
              child: AspectRatio(
                aspectRatio: 16 / 9,
                child: ad.creative.imageUrl.isEmpty
                    ? Container(color: SpottoColors.accentTint)
                    : CachedNetworkImage(imageUrl: ad.creative.imageUrl, fit: BoxFit.cover),
              ),
            ),
            const SizedBox(height: 12),
            Row(children: [
              const SponsoredLabel(onLight: true),
              const SizedBox(width: 8),
              Expanded(
                child: Text(ad.advertiserName,
                    style: text.labelMedium?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w700)),
              ),
            ]),
            const SizedBox(height: 4),
            Text(ad.creative.headline.isNotEmpty ? ad.creative.headline : ad.advertiserName,
                style: text.titleLarge?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w800)),
            if (ad.creative.body.isNotEmpty) ...[
              const SizedBox(height: 4),
              Text(ad.creative.body, style: text.bodyMedium?.copyWith(color: SpottoColors.inkSoft)),
            ],
            const SizedBox(height: 18),
            Text('Where to find it', style: text.titleSmall?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w800)),
            const SizedBox(height: 8),
            for (final v in venues)
              Padding(
                padding: const EdgeInsets.only(bottom: 8),
                child: _VenueRow(ad: ad, venue: v, nearest: v.vendorId == nearestId, parentContext: parentContext),
              ),
          ],
        ),
      ),
    );
  }
}

class _VenueRow extends ConsumerWidget {
  const _VenueRow({required this.ad, required this.venue, required this.nearest, required this.parentContext});
  final Ad ad;
  final AdVenue venue;
  final bool nearest;
  final BuildContext parentContext;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final meta = <String>[
      if (venue.distanceLabel != null) venue.distanceLabel!,
      if (venue.town.isNotEmpty) venue.town,
      if (venue.openNow != null) venue.openNow! ? 'Open now' : 'Closed',
    ];
    return Container(
      key: Key('ad_venue_${venue.vendorId}'),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: nearest ? SpottoColors.accent : SpottoColors.line, width: nearest ? 1.6 : 1),
      ),
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                if (nearest)
                  Text('NEAREST TO YOU',
                      style: text.labelSmall?.copyWith(color: SpottoColors.accent, fontWeight: FontWeight.w800, letterSpacing: 0.4)),
                Text(venue.name, style: text.titleSmall?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w800)),
                if (meta.isNotEmpty)
                  Text(meta.join(' · '), style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                if (venue.offerLine.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(top: 2),
                    child: Text(venue.offerLine,
                        style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft, fontWeight: FontWeight.w700)),
                  ),
              ],
            ),
          ),
          IconButton(
            tooltip: 'Directions',
            icon: const Icon(Icons.directions_rounded, color: SpottoColors.accent),
            onPressed: venue.lat == 0 && venue.lng == 0
                ? null
                : () {
                    ref.read(adEventsProvider).log(ad.campaignId, AdEventKind.venueClick, vendorId: venue.vendorId);
                    openDirections(venue);
                  },
          ),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: SpottoColors.accent, visualDensity: VisualDensity.compact),
            onPressed: () {
              ref.read(adEventsProvider).log(ad.campaignId, AdEventKind.venueClick, vendorId: venue.vendorId);
              Navigator.of(context).pop();
              if (parentContext.mounted) openAdVenue(parentContext, venue);
            },
            child: const Text('View'),
          ),
        ],
      ),
    );
  }
}
