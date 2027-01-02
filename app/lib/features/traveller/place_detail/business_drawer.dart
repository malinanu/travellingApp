// Spot detail bottom sheet — port of BusinessDrawer.jsx: illustration
// header, stats, deal claim, vibe voting, artisan check-in, menu, actions.

import 'dart:async';
import 'package:cached_network_image/cached_network_image.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import '../../../core/utils/vibe_matching.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_riverpod/legacy.dart';
import 'package:geolocator/geolocator.dart';
import 'package:go_router/go_router.dart';
import 'package:image_picker/image_picker.dart';
import 'package:intl/intl.dart';
import 'package:qr_flutter/qr_flutter.dart';
import 'package:url_launcher/url_launcher.dart';
import 'package:video_player/video_player.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/api/api_client.dart';
import '../../../core/api/upload_service.dart';
import '../../../core/l10n/app_strings.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/theme/palette.dart';
import '../discover/events_sheet.dart';
import '../../../core/utils/debounced_saver.dart';
import '../../../core/utils/money.dart';
import '../../../core/utils/review_subratings.dart';
import '../../../core/widgets/illustration.dart';
import '../../../core/widgets/pill.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../core/widgets/progressive_image.dart';
import '../../../core/widgets/sheet_scaffold.dart';
import '../../../core/widgets/spotto_icons.dart';
import '../../../core/widgets/stat_chip.dart';
import '../../../core/widgets/verified_badge.dart';
import '../../../data/catalog/app_options.dart' as data;
import '../../../data/models/models.dart';
import '../../../data/repositories/content_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../stories/story_paywall.dart' show StoryResultRow;
import '../../../data/vendor_categories.dart';
import '../bookings/booking_payment.dart';
import 'google_place_contact.dart';
import 'google_place_photo.dart';
import 'loyalty_card.dart';
import '../vibe/ask_again_prompts.dart';
import '../vibe/finish_vibe.dart';

/// Shared cap for both the review-photo picker and the traveller-photo
/// picker (see _ReviewComposerPageState._pickPhoto and
/// _TravellerPhotosState._add) — kept as one constant so the two limits
/// can't silently drift apart.
const kMaxPhotosPerUpload = 5;

/// Google Maps search query for a place — lat/lng is unambiguous and needs
/// no town/region data, unlike a "place name + town" string, which needs
/// the right town for every place.
String _mapsQuery(Place place) {
  if (place.lat != 0 || place.lng != 0) {
    return '${place.lat},${place.lng}';
  }
  final locality = place.region.isNotEmpty ? place.region : 'Sri Lanka';
  return Uri.encodeComponent('${place.name}, $locality');
}

/// Prefetches the place detail, bookable services, and reviews into Riverpod's
/// cache so the business drawer opens without waiting on cold fetches.
void prefetchBusinessDrawer(WidgetRef ref, String placeId) {
  ref.read(placeDetailsProvider(placeId));
  ref.read(placeServicesProvider(placeId));
  ref.read(placeReviewsProvider(placeId));
  ref.read(placeEventsListProvider(placeId));
}

/// Opens a place's detail sheet. [source] says where the traveller found it
/// (map, list, guide...) and is counted as a profile view for the vendor's
/// analytics.
Future<void> showBusinessDrawer(BuildContext context, Place place, {PlaceEventSource source = PlaceEventSource.map}) {
  final container = ProviderScope.containerOf(context, listen: false);
  container.read(placeDetailsProvider(place.id));
  container.read(placeServicesProvider(place.id));
  container.read(placeReviewsProvider(place.id));
  container.read(placeEventsListProvider(place.id));
  logPlaceEvent(context, place.id, PlaceEventKind.profileView, source);
  final closed = showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (context) => DraggableScrollableSheet(
      initialChildSize: 0.72,
      maxChildSize: 0.95,
      minChildSize: 0.5,
      expand: false,
      builder: (context, controller) => SheetScaffold(
        child: SingleChildScrollView(
          controller: controller,
          child: BusinessDrawerBody(place: place),
        ),
      ),
    ),
  );
  // Ask-again P2 once the list shows again. Not awaited: callers that wait
  // for the sheet to close shouldn't wait for this prompt too.
  unawaited(
    closed.then((_) async {
      if (context.mounted) await maybeAskMoreLikeThis(context, container, place, source: source);
    }).catchError((Object e) => debugPrint('more-like-this prompt: ${describeError(e)}')),
  );
  return closed;
}

class BusinessDrawerBody extends ConsumerWidget {
  final Place place;
  const BusinessDrawerBody({super.key, required this.place});

  Widget _storyRow(TextTheme text, IconData icon, String label, String value) => Padding(
        padding: const EdgeInsets.only(bottom: 6),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(icon, size: 15, color: SpottoColors.accent),
            const SizedBox(width: 8),
            Expanded(
              child: Text.rich(
                TextSpan(
                  children: [
                    TextSpan(text: '$label: ', style: text.bodySmall?.copyWith(fontWeight: FontWeight.w800)),
                    TextSpan(text: value, style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft)),
                  ],
                ),
              ),
            ),
          ],
        ),
      );

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final claimedCode = ref.watch(claimsProvider)[place.id];

    // Live Google Places details (wheelchair/price level; phone and
    // website only on tap, see _ContactLinks) —
    // fetched lazily per-place and cached server-side; only overrides a
    // field when it actually has something the list-derived `place` didn't,
    // and never blocks the sheet on a slow/failed fetch.
    final details = ref.watch(placeDetailsProvider(place.id)).value;
    final contact = (details != null && !details.contact.isEmpty) ? details.contact : place.contact;
    // Phone/website the vendor hasn't entered that Google may have, looked
    // up live only on tap (google_place_contact.dart).
    final googleContact = details?.googleContact ?? const <String>[];
    final wheelchairAccessible = details?.wheelchairAccessible ?? place.wheelchairAccessible;
    final priceLevel = (details != null && details.priceLevel.isNotEmpty) ? details.priceLevel : place.priceLevel;
    final favorites = ref.watch(favoritesProvider);
    final isFavorite = favorites.contains(place.id);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // illustration header
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 6, 16, 0),
          child: ClipRRect(
            borderRadius: BorderRadius.circular(22),
            child: SizedBox(
              height: 170,
              child: Stack(
                fit: StackFit.expand,
                children: [
                  // Real uploaded cover photo when the vendor has one, else
                  // fall back to the illustration. Same thumb-only tier as
                  // the spots-list card — there's no viewer for covers, so
                  // the ~320px thumbnail is plenty even at this larger size.
                  if (place.cover.isNotEmpty)
                    ProgressiveImage(
                      url: resolveMediaUrl(place.coverThumb.isNotEmpty ? place.coverThumb : place.cover),
                      microThumb: place.coverMicro,
                      fit: BoxFit.cover,
                      errorBuilder: (_) => Illustration(kind: place.photo),
                    )
                  else if (place.gallery.isEmpty)
                    // No photo of its own yet: Google's, live and credited,
                    // fetched only now that the card is open.
                    GooglePlacePhotoHeader(placeId: place.id, illustrationKind: place.photo)
                  else
                    Illustration(kind: place.photo),
                  // Bottom scrim so the white name/subtitle stays readable
                  // over a photographic cover.
                  if (place.cover.isNotEmpty)
                    const DecoratedBox(
                      decoration: BoxDecoration(
                        gradient: LinearGradient(
                          begin: Alignment.topCenter,
                          end: Alignment.bottomCenter,
                          colors: [Colors.transparent, Colors.black54],
                        ),
                      ),
                    ),
                  Positioned(
                    left: 16,
                    bottom: 12,
                    right: 16,
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(place.name, style: text.titleLarge?.copyWith(color: Colors.white)),
                        Text(
                          [place.type, place.distance, priceLevel].where((s) => s.isNotEmpty).join(' · '),
                          style: text.bodyMedium?.copyWith(color: Colors.white.withValues(alpha: 0.9)),
                        ),
                        if (place.verified) ...[
                          const SizedBox(height: 6),
                          const VerifiedBadge(),
                        ],
                      ],
                    ),
                  ),
                  Positioned(
                    left: 12,
                    top: 12,
                    child: PressScale(
                      onTap: () => _showReportSheet(
                        context,
                        ref,
                        targetType: 'place',
                        targetId: place.id,
                        placeId: place.id,
                        title: place.name,
                      ),
                      child: Container(
                        padding: const EdgeInsets.all(8),
                        decoration: BoxDecoration(
                          color: Colors.black.withValues(alpha: 0.45),
                          shape: BoxShape.circle,
                        ),
                        child: const Icon(Icons.flag_outlined, size: 16, color: Colors.white),
                      ),
                    ),
                  ),
                  Positioned(
                    right: 12,
                    top: 12,
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                      decoration: BoxDecoration(color: Colors.white, borderRadius: BorderRadius.circular(999)),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          const Icon(Icons.star, size: 16, color: SpottoColors.sun),
                          const SizedBox(width: 4),
                          Text(place.rating.toStringAsFixed(1), style: text.labelLarge),
                          Text(' (${place.reviews})', style: text.labelSmall),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
        // A skipped onboarding question, asked here when it fits (at most
        // one per session and per day; usually nothing).
        VibeQuestionPrompt(key: ValueKey('vibe_prompt_${place.id}'), place: place),
        // Uploaded gallery photos + a tappable promo-video thumbnail.
        if (place.gallery.isNotEmpty || place.promoVideo.isNotEmpty)
          SizedBox(
            height: 88,
            child: ListView(
              scrollDirection: Axis.horizontal,
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 0),
              children: [
                if (place.promoVideo.isNotEmpty)
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    child: PressScale(
                      onTap: () => showDialog<void>(
                        context: context,
                        builder: (_) => _PromoVideoDialog(url: resolveMediaUrl(place.promoVideo)),
                      ),
                      child: Container(
                        width: 118,
                        height: 88,
                        decoration: BoxDecoration(color: Colors.black87, borderRadius: BorderRadius.circular(12)),
                        child: const Center(child: Icon(Icons.play_circle_fill, color: Colors.white, size: 34)),
                      ),
                    ),
                  ),
                for (final (i, url) in place.gallery.indexed)
                  Padding(
                    padding: const EdgeInsets.only(right: 8),
                    // Thumb-tier for the tile itself (no blur placeholder —
                    // a lower-traffic 88px strip); tapping still escalates
                    // to the real full-resolution images in the viewer.
                    child: PressScale(
                      onTap: () => showDialog<void>(
                        context: context,
                        builder: (_) => _PhotoViewerDialog(
                          urls: [for (final g in place.gallery) resolveMediaUrl(g)],
                          initialIndex: i,
                        ),
                      ),
                      child: ProgressiveImage(
                        url: resolveMediaUrl(
                          i < place.galleryThumbs.length && place.galleryThumbs[i].isNotEmpty
                              ? place.galleryThumbs[i]
                              : url,
                        ),
                        width: 118,
                        height: 88,
                        fit: BoxFit.cover,
                        borderRadius: BorderRadius.circular(12),
                        errorBuilder: (_) => const SizedBox(width: 118, height: 88),
                      ),
                    ),
                  ),
              ],
            ),
          ),
        Padding(
          padding: const EdgeInsets.all(16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              // stat chips — WiFi only means something once a vendor has
              // actually entered it (score 0 is the "never set" default,
              // meaningless for e.g. a public landmark), so it's hidden
              // rather than showing a misleading "0.0".
              Row(
                children: [
                  if (place.wifi.score > 0) ...[
                    Expanded(
                      child: StatChip(
                        icon: Icons.wifi,
                        value: '${place.wifi.score}',
                        label: '${place.wifi.speed} · ${place.wifi.label}',
                      ),
                    ),
                    const SizedBox(width: 10),
                  ],
                  Expanded(
                    child: _HoursStat(hours: place.hours, openNow: place.openNow),
                  ),
                ],
              ),
              const SizedBox(height: 14),

              // full street address, tappable to the same maps query used
              // by the Directions button below.
              if (place.address.isNotEmpty) ...[
                PressScale(
                  scale: 0.98,
                  onTap: () => launchUrl(
                    Uri.parse('https://www.google.com/maps/search/?api=1&query=${_mapsQuery(place)}'),
                    mode: LaunchMode.externalApplication,
                  ),
                  child: Row(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      const Icon(Icons.place_outlined, size: 16, color: SpottoColors.muted),
                      const SizedBox(width: 6),
                      Expanded(
                        child: Text(place.address, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                      ),
                    ],
                  ),
                ),
                const SizedBox(height: 10),
              ],

              // wheelchair accessibility, when known from live Places details
              if (wheelchairAccessible != null) ...[
                Row(
                  children: [
                    Icon(
                      wheelchairAccessible ? Icons.accessible : Icons.not_accessible,
                      size: 16,
                      color: SpottoColors.muted,
                    ),
                    const SizedBox(width: 6),
                    Text(
                      wheelchairAccessible ? 'Wheelchair accessible' : 'Not wheelchair accessible',
                      style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                    ),
                  ],
                ),
                const SizedBox(height: 10),
              ],

              // deal claim
              if (place.isSponsored) ...[
                Padding(
                  padding: const EdgeInsets.only(bottom: 10),
                  child: Row(
                    children: [
                      Container(
                        padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 3),
                        decoration: BoxDecoration(
                          color: SpottoColors.sun.withValues(alpha: 0.2),
                          borderRadius: BorderRadius.circular(999),
                          border: Border.all(color: SpottoColors.sun),
                        ),
                        child: Text(
                          'Sponsored',
                          style: text.labelSmall?.copyWith(
                            color: SpottoColors.ink,
                            fontWeight: FontWeight.w800,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ],
              if ((place.deal.active || place.deal.upcoming) && _dealCardVisible(ref, place)) ...[
                _DealCard(place: place, claimedCode: claimedCode),
                const SizedBox(height: 14),
              ],
              // loyalty card (stamps scanned like a coupon; hidden when the
              // place offers none)
              LoyaltyCardSection(key: ValueKey('loyalty_${place.id}'), placeId: place.id),

              // upcoming events at this venue/host
              _PlaceEventsSection(place: place),

              // real booking (session/table/stay — see placeServicesProvider)
              _BookingSection(place: place),

              // vibe check
              _VibeCheck(place: place),
              const SizedBox(height: 14),

              // artisan quest check-in
              if (place.artisan) ...[_CheckInButton(place: place), const SizedBox(height: 14)],

              // tags
              Wrap(spacing: 8, runSpacing: 8, children: [
                for (final t in place.tags) FactTagPill(label: t, verified: place.verifiedTags.contains(t)),
              ]),
              const SizedBox(height: 14),
              Text(place.blurb, style: text.bodyLarge),
              if (place.special.isNotEmpty ||
                  place.popularFor.isNotEmpty ||
                  place.targetCustomer.isNotEmpty ||
                  place.priceRange.isNotEmpty ||
                  place.reservationNote.isNotEmpty) ...[
                const SizedBox(height: 12),
                Container(
                  width: double.infinity,
                  padding: const EdgeInsets.all(14),
                  decoration: BoxDecoration(
                    color: SpottoColors.sand,
                    borderRadius: BorderRadius.circular(16),
                  ),
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      if (place.special.isNotEmpty)
                        _storyRow(text, Icons.auto_awesome_outlined, 'Special', place.special),
                      if (place.popularFor.isNotEmpty)
                        _storyRow(text, Icons.local_fire_department_outlined, 'Popular for', place.popularFor),
                      if (place.targetCustomer.isNotEmpty)
                        _storyRow(text, Icons.groups_outlined, 'Great for', place.targetCustomer),
                      if (place.priceRange.isNotEmpty || place.reservationNote.isNotEmpty)
                        Padding(
                          padding: const EdgeInsets.only(top: 4),
                          child: Wrap(
                            spacing: 8,
                            runSpacing: 6,
                            children: [
                              if (place.priceRange.isNotEmpty) Pill(label: 'Price ${place.priceRange}'),
                              if (place.reservationNote.isNotEmpty) Pill(label: place.reservationNote),
                            ],
                          ),
                        ),
                    ],
                  ),
                ),
              ],

              // paid and free guides about this place
              _PlaceGuides(place: place),

              // traveller-contributed photos
              const SizedBox(height: 18),
              _TravellerPhotos(place: place),

              // menu
              if (place.menu.isNotEmpty) ...[
                const SizedBox(height: 18),
                Text('Menu', style: text.titleMedium),
                const SizedBox(height: 8),
                for (final section in place.menu) ...[
                  Text(section.name, style: text.labelMedium?.copyWith(color: SpottoColors.accent)),
                  const SizedBox(height: 6),
                  for (final item in section.items)
                    Padding(
                      padding: const EdgeInsets.only(bottom: 10),
                      child: Row(
                        children: [
                          ClipRRect(
                            borderRadius: BorderRadius.circular(12),
                            child: item.img.isNotEmpty
                                ? Image(
                                    image: CachedNetworkImageProvider(resolveMediaUrl(item.img)),
                                    width: 40,
                                    height: 40,
                                    fit: BoxFit.cover,
                                    errorBuilder: (_, _, _) => _MenuIconTile(icon: item.icon),
                                  )
                                : _MenuIconTile(icon: item.icon),
                          ),
                          const SizedBox(width: 12),
                          Expanded(
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.start,
                              children: [
                                Text(item.name, style: text.bodyLarge),
                                Text(item.desc, style: text.bodySmall),
                              ],
                            ),
                          ),
                          Text('Rs ${item.price}', style: text.labelLarge),
                        ],
                      ),
                    ),
                  const SizedBox(height: 6),
                ],
              ],

              const SizedBox(height: 18),
              _ReviewsSection(place: place),

              if (!contact.isEmpty || googleContact.isNotEmpty) ...[
                const SizedBox(height: 18),
                _ContactLinks(placeId: place.id, contact: contact, googleFields: googleContact),
              ],

              // bottom actions
              const SizedBox(height: 18),
              Row(
                children: [
                  Expanded(
                    child: FilledButton.icon(
                      style: FilledButton.styleFrom(
                        backgroundColor: SpottoColors.ink,
                        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(16)),
                      ),
                      onPressed: () {
                        ref.read(placeEventsProvider).log(place.id, PlaceEventKind.directions, PlaceEventSource.drawer);
                        launchUrl(
                          Uri.parse('https://www.google.com/maps/search/?api=1&query=${_mapsQuery(place)}'),
                          mode: LaunchMode.externalApplication,
                        );
                      },
                      icon: const Icon(Icons.near_me, size: 17),
                      label: const Text('Directions'),
                    ),
                  ),
                  const SizedBox(width: 8),
                  FilledButton.icon(
                    style: FilledButton.styleFrom(
                      backgroundColor: SpottoColors.accent,
                      shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(16)),
                    ),
                    onPressed: () {
                      final trip = ref.read(tripProvider);
                      showDialog(
                        context: context,
                        builder: (ctx) => AlertDialog(
                          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(20)),
                          title: Text('Add to ${trip.name}'),
                          content: Column(
                            mainAxisSize: MainAxisSize.min,
                            crossAxisAlignment: CrossAxisAlignment.start,
                            children: [
                              Text('Select a day for ${place.name}:'),
                              const SizedBox(height: 12),
                              for (var i = 0; i < trip.days.length; i++)
                                ListTile(
                                  dense: true,
                                  leading: const Icon(Icons.calendar_today_rounded, color: SpottoColors.accent),
                                  title: Text('Day ${i + 1} (${trip.days[i].stops.length} stops)'),
                                  onTap: () {
                                    ref.read(tripProvider.notifier).addPlaceStop(i, place);
                                    Navigator.pop(ctx);
                                    ScaffoldMessenger.of(context).showSnackBar(
                                      SnackBar(content: Text('Added ${place.name} to Day ${i + 1} of your trip!')),
                                    );
                                  },
                                ),
                            ],
                          ),
                        ),
                      );
                    },
                    icon: const Icon(Icons.calendar_today_rounded, size: 17),
                    label: const Text('Add to Trip'),
                  ),
                  const SizedBox(width: 8),
                  PressScale(
                    scale: 0.95,
                    onTap: () {
                      ref.read(favoritesProvider.notifier).toggle(place.id);
                      ScaffoldMessenger.of(context).showSnackBar(
                        SnackBar(content: Text(isFavorite ? 'Removed from bookmarks' : 'Saved to bookmarks')),
                      );
                    },
                    child: Container(
                      width: 48,
                      height: 48,
                      decoration: BoxDecoration(
                        color: isFavorite ? SpottoColors.accentTint : SpottoColors.sand,
                        borderRadius: BorderRadius.circular(16),
                      ),
                      child: Icon(
                        isFavorite ? Icons.bookmark : Icons.bookmark_outline,
                        size: 19,
                        color: SpottoColors.ink,
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 24),
            ],
          ),
        ),
      ],
    );
  }
}

/// One parsed "Day: range" entry from a Place's `hours` string, e.g.
/// `"Monday: Open 24 hours, Tuesday: Open 24 hours, ..."`.
class _DayHours {
  final String day;
  final String range;
  const _DayHours(this.day, this.range);
}

const _weekdayNames = ['Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];

/// Parses the comma-separated `"Day: range"` hours string. Returns an empty
/// list (never throws) for any shape it doesn't recognize, so the caller
/// can fall back to showing the raw string.
List<_DayHours> _parseHours(String raw) {
  final out = <_DayHours>[];
  for (final part in raw.split(', ')) {
    final idx = part.indexOf(': ');
    if (idx == -1) continue;
    out.add(_DayHours(part.substring(0, idx).trim(), part.substring(idx + 2).trim()));
  }
  return out;
}

/// The Open/Closed stat chip, collapsed to a single line instead of dumping
/// all 7 days — "Open 24 hours every day" when every day matches, otherwise
/// today's range, with the full week available on tap only when the days
/// actually differ (nothing to expand when they're all the same).
class _HoursStat extends StatefulWidget {
  final String hours;
  final bool openNow;
  const _HoursStat({required this.hours, required this.openNow});

  @override
  State<_HoursStat> createState() => _HoursStatState();
}

class _HoursStatState extends State<_HoursStat> {
  bool _expanded = false;

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final days = _parseHours(widget.hours);
    final ranges = days.map((d) => d.range).toSet();
    final expandable = ranges.length > 1;

    String summary;
    if (days.isEmpty) {
      summary = widget.hours;
    } else if (!expandable) {
      summary = ranges.first;
    } else {
      final todayName = _weekdayNames[(DateTime.now().weekday - 1) % 7];
      final today = days.firstWhere((d) => d.day == todayName, orElse: () => days.first);
      summary = 'Today: ${today.range}';
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        PressScale(
          onTap: expandable ? () => setState(() => _expanded = !_expanded) : null,
          child: StatChip(
            icon: Icons.schedule,
            value: widget.openNow ? 'Open' : 'Closed',
            label: summary,
            iconColor: widget.openNow ? SpottoColors.accent2 : SpottoColors.muted,
          ),
        ),
        if (expandable) ...[
          const SizedBox(height: 4),
          Center(
            child: Text(
              _expanded ? 'Hide full week ▴' : 'Full week ▾',
              style: text.labelSmall?.copyWith(color: SpottoColors.muted),
            ),
          ),
        ],
        if (_expanded)
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Column(
              children: [
                for (final d in days)
                  Padding(
                    padding: const EdgeInsets.symmetric(vertical: 2),
                    child: Row(
                      mainAxisAlignment: MainAxisAlignment.spaceBetween,
                      children: [
                        Text(d.day, style: text.bodySmall),
                        Text(d.range, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                      ],
                    ),
                  ),
              ],
            ),
          ),
      ],
    );
  }
}

/// Matches the server's own enforcement (vibeCheckinGeofenceMeters in
/// traveller.go) — this copy is only for UI gating (show/hide the tappable
/// bars); the server is what actually enforces it on submit.
const kVibeCheckinGeofenceMeters = 150.0;

/// data.vibes filtered to the dimensions meaningful for a place's category
/// (see relevantVibeDimensions) — e.g. a beach bar shows Loud + Crowded
/// only, no meaningless Productive slider.
List<VibeTag> _relevantVibes(String categoryId) {
  final relevant = relevantVibeDimensions(categoryId);
  return [
    for (final v in data.vibes)
      if (relevant.contains(v.id)) v,
  ];
}

/// Reads one dimension's value out of a VibeAggregate/VibeCheckin by the
/// shared vibe id (see data.vibes) — keeps _VibeCheck's build method from
/// hardcoding a productive/loud/crowded switch three times over.
double _vibeAverageFor(VibeAggregate v, String id) => switch (id) {
  'productive' => v.productive,
  'loud' => v.loud,
  'crowded' => v.crowded,
  _ => 0,
};
int? _vibeMineFor(VibeCheckin? v, String id) => switch (id) {
  'productive' => v?.productive,
  'loud' => v?.loud,
  'crowded' => v?.crowded,
  _ => null,
};

class _VibeCheck extends ConsumerStatefulWidget {
  final Place place;
  const _VibeCheck({required this.place});

  @override
  ConsumerState<_VibeCheck> createState() => _VibeCheckState();
}

typedef VibeCheck = _VibeCheck;

class _VibeCheckState extends ConsumerState<_VibeCheck> {
  // Tapping a vibe segment used to fire an immediate network POST per tap —
  // three dimensions rated in one visit meant three separate round-trips,
  // even though the server's endpoint always accepted a full 3-dimension
  // snapshot in one call. Taps are now purely local (instant, no network,
  // any 1-5 value on any dimension in any order) and only reach the server
  // as one combined request, debounced ~1s after the last tap and always
  // forced on dispose() (the card closing) — see _setDraft/_flush below.
  int? _draftProductive, _draftLoud, _draftCrowded;
  bool _dirty = false;
  // Seed the drafts from the provider's last-known `mine` exactly once, on
  // the first build — never again, so a later unrelated provider update
  // (e.g. this same place rated from another screen) can't clobber an
  // in-progress local draft mid-session.
  bool _seeded = false;
  // dispose() can't ref.watch — these remember the latest values a build()
  // saw, for a flush that might not run until the widget is going away.
  LatLngAt? _lastDevicePos;
  VibeAggregate? _lastVibe;
  late final DebouncedSaver _saver;

  @override
  void initState() {
    super.initState();
    _saver = DebouncedSaver(save: _flush, delay: const Duration(milliseconds: 1500));
    // devicePositionProvider is cached for the whole app session, not
    // re-checked on its own — without this, a traveller who was out of
    // range (or had location denied) when they last resolved a position
    // would stay stuck seeing the same stale "too far away"/"enable
    // location" state every time they reopen a place's drawer, even after
    // actually walking into range or granting permission. Re-checking
    // once per drawer open (not on every rebuild — initState runs once
    // per widget instance) keeps that cheap: bestEffortPosition tries the
    // OS's cached last-known position first, which resolves in <5ms.
    Future.microtask(() {
      if (mounted) ref.invalidate(devicePositionProvider);
    });
  }

  @override
  void dispose() {
    if (_dirty) _saver.flush(); // fire-and-forget — widget is going away regardless
    _saver.dispose();
    super.dispose();
  }

  int? _draftFor(String vibeId) => switch (vibeId) {
    'productive' => _draftProductive,
    'loud' => _draftLoud,
    'crowded' => _draftCrowded,
    _ => null,
  };

  void _setDraft(String vibeId, int value) {
    HapticFeedback.selectionClick();
    setState(() {
      switch (vibeId) {
        case 'productive':
          _draftProductive = value;
        case 'loud':
          _draftLoud = value;
        case 'crowded':
          _draftCrowded = value;
      }
      _dirty = true;
    });
    _saver.schedule();
  }

  Future<void> _flush() async {
    if (!_dirty) return;
    final pos = _lastDevicePos ?? (lat: widget.place.lat, lng: widget.place.lng);
    try {
      await ref
          .read(vibeCheckInsProvider.notifier)
          .rate(
            widget.place.id,
            productive: _draftProductive ?? 0,
            loud: _draftLoud ?? 0,
            crowded: _draftCrowded ?? 0,
            previousMine: null, // irrelevant — all 3 dimensions are always explicit now
            currentVibe: _lastVibe ?? const VibeAggregate(),
            lat: pos.lat,
            lng: pos.lng,
          );
      _dirty = false;
    } catch (e) {
      // Best-effort — matches _DealCardState._trackView's fire-and-forget
      // convention elsewhere in this file. Only surface an error if the
      // card is still open to see it; a dispose()-triggered flush has
      // nothing left to show it to.
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
      }
    }
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;

    // GET /places/{id} is the only response that includes the caller's own
    // latest check-in (myVibe) — the bulk list this sheet was opened from
    // never does, same reasoning as the contact/wheelchair/priceLevel
    // overrides above in BusinessDrawerBody. Falls back to the list-derived
    // place while that detail fetch is still in flight.
    final details = ref.watch(placeDetailsProvider(widget.place.id)).value;
    final serverVibe = details?.vibe ?? widget.place.vibe;
    final serverMine = details?.myVibe ?? widget.place.myVibe;

    // A session override exists once the traveller has actually rated this
    // place here — see VibeCheckInsNotifier's doc comment.
    final override = ref.watch(vibeCheckInsProvider)[widget.place.id];
    final vibe = override?.vibe ?? serverVibe;
    final mine = override?.mine ?? serverMine;
    _lastVibe = vibe;
    if (!_seeded) {
      _draftProductive = _vibeMineFor(mine, 'productive');
      _draftLoud = _vibeMineFor(mine, 'loud');
      _draftCrowded = _vibeMineFor(mine, 'crowded');
      _seeded = true;
    }

    final devicePosAsync = ref.watch(devicePositionProvider);
    final resolved = devicePosAsync.value;
    final devicePos = resolved?.$1;
    final locationResult = resolved?.$2;
    _lastDevicePos = devicePos;
    // devicePositionProvider always eventually resolves to a real position
    // or the fallback point — it never stays null forever — so
    // "still loading" and "resolved but too far away" are two genuinely
    // different states that deserve different copy, not the same disabled
    // segments + "Rate this once you're here." for both.
    final resolvingLocation = devicePosAsync.isLoading && resolved == null;
    // Gate on an actual granted position, not just "resolved" — resolved
    // is also true when permission was denied/location services are off,
    // in which case devicePos is the fallback point, not the
    // traveller's real position, and must never count toward the geofence
    // or be sent as the check-in's lat/lng.
    final granted = locationResult == DeviceLocationResult.granted;
    final locationDenied = !resolvingLocation && !granted;
    final withinGeofence = kDebugMode ||
        granted &&
        devicePos != null &&
        Geolocator.distanceBetween(devicePos.lat, devicePos.lng, widget.place.lat, widget.place.lng) <=
            kVibeCheckinGeofenceMeters;

    final prefs = ref.watch(prefsProvider);
    final vibeMatch = calculateVibeMatch(place: widget.place, prefs: prefs);

    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(color: SpottoColors.sand, borderRadius: BorderRadius.circular(16)),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Icon(Icons.monitor_heart_outlined, size: 14, color: SpottoColors.muted),
              const SizedBox(width: 5),
              Text('CURRENT VIBE', style: text.labelSmall?.copyWith(color: SpottoColors.muted, letterSpacing: 0.6)),
              const SizedBox(width: 8),
              Flexible(
                child: Container(
                  padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 2),
                  decoration: BoxDecoration(
                    color: vibeMatch.color.withValues(alpha: 0.12),
                    borderRadius: BorderRadius.circular(6),
                  ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(vibeMatch.icon, size: 11, color: vibeMatch.color),
                    const SizedBox(width: 4),
                    Flexible(
                      child: Text(
                        '${vibeMatch.percentage}% Match · ${vibeMatch.badgeLabel}',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(fontSize: 10, fontWeight: FontWeight.w800, color: vibeMatch.color),
                      ),
                    ),
                  ],
                ),
              ),
              ),
              const Spacer(),
              if (vibe.sampleSize > 0)
                Text(
                  '${vibe.sampleSize} ${vibe.sampleSize == 1 ? 'person' : 'people'}',
                  style: text.labelSmall?.copyWith(color: SpottoColors.muted),
                ),
            ],
          ),
          const SizedBox(height: 12),
          Row(
            children: [
              // Only show dimensions meaningful for this place's category
              // (e.g. "productive" doesn't mean anything for a beach bar) —
              // see relevantVibeDimensions.
              for (final (i, v) in _relevantVibes(widget.place.categoryId).indexed) ...[
                if (i > 0) const SizedBox(width: 8),
                Expanded(
                  child: _VibeCard(
                    label: v.label,
                    icon: spottoIcon(v.icon),
                    color: Color(v.color),
                    average: _vibeAverageFor(vibe, v.id),
                    mine: _draftFor(v.id),
                    enabled: withinGeofence,
                    onTap: (!granted && !kDebugMode) ? null : (value) => _setDraft(v.id, value),
                  ),
                ),
              ],
            ],
          ),
          if (!withinGeofence) ...[
            const SizedBox(height: 8),
            if (resolvingLocation)
              Text(
                'Finding your location…',
                style: text.labelSmall?.copyWith(color: SpottoColors.muted, fontStyle: FontStyle.italic),
              )
            else if (locationDenied)
              GestureDetector(
                onTap: () async {
                  if (locationResult == DeviceLocationResult.deniedForever) {
                    await Geolocator.openAppSettings();
                  } else {
                    ref.invalidate(devicePositionProvider);
                  }
                },
                child: Text(
                  locationResult == DeviceLocationResult.deniedForever
                      ? 'Location is off — tap to enable it in Settings.'
                      : 'Enable location to rate this spot — tap to try again.',
                  style: text.labelSmall?.copyWith(
                    color: SpottoColors.accent,
                    fontStyle: FontStyle.italic,
                    decoration: TextDecoration.underline,
                  ),
                ),
              )
            else
              Text(
                "Rate this once you're here.",
                style: text.labelSmall?.copyWith(color: SpottoColors.muted, fontStyle: FontStyle.italic),
              ),
          ],
        ],
      ),
    );
  }
}

/// One vibe dimension, styled like the old one-tap vote card (solid-color
/// fill once you've rated it, white icon/border) with a 1-5 check-in scale:
/// a 5-segment tappable strip, each segment one point.
class _VibeCard extends StatelessWidget {
  final String label;
  final IconData icon;
  final Color color;
  final double average; // 0-5
  final int? mine; // 0-5 (this session's local draft), or null if never rated
  final bool enabled;
  final ValueChanged<int>? onTap; // drafted value: 1-5 — see _VibeCheckState._setDraft

  const _VibeCard({
    required this.label,
    required this.icon,
    required this.color,
    required this.average,
    required this.mine,
    required this.enabled,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    final isMine = mine != null;
    // Once you've rated, the bar shows YOUR rating (this session's local
    // draft — see _VibeCheckState), not the crowd average, which is a
    // separately-tracked figure that only reconciles once the debounced/
    // on-close flush actually reaches the server. Driving the segment
    // count from `average` even when isMine was the original bug behind
    // "I tap 6 and it shows something else" — `mine` is always immediate,
    // `average` never is.
    final filled = (isMine ? mine!.toDouble() : average).round().clamp(0, 5);
    final segmentOn = isMine ? Colors.white : color;
    final segmentOff = isMine ? Colors.white.withValues(alpha: 0.3) : SpottoColors.ink.withValues(alpha: 0.08);

    return Container(
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: isMine ? color : Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: isMine ? color : SpottoColors.line, width: 1.5),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Icon(icon, size: 18, color: isMine ? Colors.white : color),
          const SizedBox(height: 4),
          Text(
            label,
            style: TextStyle(
              fontSize: 12,
              fontWeight: FontWeight.w800,
              color: isMine ? Colors.white : SpottoColors.ink,
            ),
          ),
          const SizedBox(height: 6),
          LayoutBuilder(
            builder: (context, constraints) {
              void handleTouch(double localX) {
                if (!enabled || onTap == null) return;
                final width = constraints.maxWidth;
                if (width <= 0) return;
                final rating = (localX / width * 5).ceil().clamp(1, 5);
                if (rating != mine) {
                  HapticFeedback.selectionClick();
                  onTap!(rating);
                }
              }

              return GestureDetector(
                behavior: HitTestBehavior.opaque,
                onTapDown: (details) => handleTouch(details.localPosition.dx),
                onHorizontalDragUpdate: (details) => handleTouch(details.localPosition.dx),
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 6),
                  child: Row(
                    children: [
                      for (var i = 1; i <= 5; i++)
                        Expanded(
                          child: Padding(
                            padding: EdgeInsets.only(right: i < 5 ? 2 : 0),
                            child: Container(
                              height: 10,
                              decoration: BoxDecoration(
                                color: i <= filled ? segmentOn : segmentOff,
                                borderRadius: BorderRadius.circular(3),
                              ),
                            ),
                          ),
                        ),
                    ],
                  ),
                ),
              );
            },
          ),
          if (isMine) ...[
            const SizedBox(height: 6),
            Text(
              'You: $mine',
              style: const TextStyle(fontSize: 10, fontWeight: FontWeight.w700, color: Colors.white),
            ),
          ],
        ],
      ),
    );
  }
}

class _CheckInButton extends ConsumerWidget {
  final Place place;
  const _CheckInButton({required this.place});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final didCheckIn = ref.watch(checkInsProvider).contains(CheckInsNotifier.entry(place.id));

    return PressScale(
      scale: 0.98,
      onTap: didCheckIn
          ? null
          : () async {
              final messenger = ScaffoldMessenger.of(context);
              final result = await ref.read(checkInsProvider.notifier).checkIn(place.id);
              final msg = switch (result) {
                CheckInResult.needsSignIn => 'Sign in to save Daily Quest progress.',
                CheckInResult.failed => "Couldn't check in. Please try again.",
                _ => null,
              };
              if (msg != null) messenger.showSnackBar(SnackBar(content: Text(msg)));
            },
      child: Container(
        width: double.infinity,
        padding: const EdgeInsets.symmetric(vertical: 12),
        decoration: BoxDecoration(
          color: didCheckIn ? SpottoColors.accentTint : SpottoColors.sun,
          borderRadius: BorderRadius.circular(16),
        ),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Icon(
              didCheckIn ? Icons.verified_outlined : Icons.explore,
              size: 17,
              color: didCheckIn ? SpottoColors.accent : const Color(0xFF5A3B00),
            ),
            const SizedBox(width: 6),
            Text(
              didCheckIn ? 'Checked in — quest progress saved' : 'Check in for Daily Quest',
              style: TextStyle(
                fontSize: 14,
                fontWeight: FontWeight.w800,
                color: didCheckIn ? SpottoColors.accent : const Color(0xFF5A3B00),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A reserve-to-unlock request: the offer the next booking at a place should
/// unlock and the service to book for it.
typedef ReserveDeal = ({String offerId, String serviceId, String label});

/// Set when a traveller taps "Reserve to unlock" on a deal; the booking
/// section below picks the service and sends the offer with the booking.
/// Keyed by place id, and dropped when the drawer closes.
final reserveDealProvider = StateProvider.autoDispose.family<ReserveDeal?, String>((ref, placeId) => null);

/// "Starts 18:00" for today, "Starts Sat 18:00" within a week, else a date.
String dealStartLabel(AppStrings l10n, DateTime startsAt, {DateTime? now}) {
  final at = startsAt.toLocal();
  final n = now ?? DateTime.now();
  final today = DateTime(n.year, n.month, n.day);
  final day = DateTime(at.year, at.month, at.day);
  final diff = day.difference(today).inDays;
  final hm = DateFormat.Hm().format(at);
  final when = diff == 0 ? hm : diff > 0 && diff < 7 ? '${DateFormat.E().format(at)} $hm' : '${DateFormat.MMMd().format(at)} $hm';
  return l10n.dealStartsAt(when);
}

/// How long a used deal's card keeps showing "Confirmed" after the staff
/// scan (while the traveller is likely still at the venue).
const _confirmedShownFor = Duration(hours: 2);

/// A used deal's card stays hidden, except for a while after the scan,
/// when it shows as confirmed.
bool _dealCardVisible(WidgetRef ref, Place place) {
  final key = dealKey(place);
  if (!ref.watch(redeemedDealsProvider).contains(key)) return true;
  final at = ref.read(redeemedDealsProvider.notifier).confirmedAt(key);
  return at != null && DateTime.now().difference(at) < _confirmedShownFor;
}

class DealCard extends ConsumerStatefulWidget {
  final Place place;
  final String? claimedCode;
  const DealCard({super.key, required this.place, required this.claimedCode});

  @override
  ConsumerState<DealCard> createState() => _DealCardState();
}

typedef _DealCard = DealCard;

class _DealCardState extends ConsumerState<DealCard> {
  bool _expanded = true;
  Timer? _pollTimer;
  bool _polling = false;

  @override
  void initState() {
    super.initState();
    final offerId = widget.place.deal.id;
    if (offerId != null) _trackView(offerId);
    if (widget.claimedCode != null) {
      _startPolling(widget.claimedCode!);
    }
  }

  @override
  void didUpdateWidget(covariant DealCard oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.claimedCode != widget.claimedCode) {
      _stopPolling();
      if (widget.claimedCode != null) {
        _expanded = true;
        _startPolling(widget.claimedCode!);
      }
    }
  }

  @override
  void dispose() {
    _stopPolling();
    super.dispose();
  }

  // Polls the coupon while it's on screen, so the card turns to
  // "Confirmed" moments after staff scan it (no push needed).
  void _startPolling(String code) {
    _stopPolling();
    _pollTimer = Timer.periodic(const Duration(seconds: 2), (_) => _checkStatus(code));
  }

  void _stopPolling() {
    _pollTimer?.cancel();
    _pollTimer = null;
  }

  Future<void> _checkStatus(String code) async {
    if (!mounted || _polling) return;
    _polling = true;
    try {
      // The traveller's own coupon by id; older cached codes fall back to
      // the public status by code.
      final id = ref.read(couponsProvider)[widget.place.id]?.id ?? '';
      final res = await ref.read(apiProvider).dio.get(id.isNotEmpty ? '/me/claims/$id' : '/claims/$code/status');
      if (!mounted) return;
      final status = (res.data as Map?)?['status'] as String?;
      if (status == 'redeemed') {
        _stopPolling();
        _handleRedeemed();
      } else if (status == 'expired') {
        // Its window ended unused: the deal card offers the deal again.
        _stopPolling();
        ref.read(claimsProvider.notifier).removeClaim(widget.place.id);
      }
    } catch (_) {
      // Background poll silently retries next interval
    } finally {
      _polling = false;
    }
  }

  /// Asks the booking section to book the deal's service with this offer
  /// attached; the deal's code comes back with the confirmed booking.
  void _reserveToUnlock() {
    final deal = widget.place.deal;
    final serviceId = deal.serviceId;
    final offerId = deal.id;
    if (serviceId == null || offerId == null) return;
    final services = ref.read(placeServicesProvider(widget.place.id)).value ?? const <BookableService>[];
    if (!services.any((s) => s.id == serviceId)) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(content: Text(ref.read(l10nProvider).dealReserveUnavailable)),
      );
      return;
    }
    HapticFeedback.selectionClick();
    ref.read(reserveDealProvider(widget.place.id).notifier).state = (
      offerId: offerId,
      serviceId: serviceId,
      label: deal.label ?? '',
    );
  }

  /// [scanned]: staff scanned the coupon, so the card shows it confirmed.
  /// A coupon the traveller marked used themselves just goes away.
  void _handleRedeemed({bool scanned = true}) {
    if (!mounted) return;
    HapticFeedback.mediumImpact();
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text('🎉 ${ref.read(l10nProvider).offerUsedPerk}'),
        duration: Duration(seconds: 4),
        behavior: SnackBarBehavior.floating,
      ),
    );
    ref.read(redeemedDealsProvider.notifier).markRedeemed(dealKey(widget.place), confirmed: scanned);
    ref.read(claimsProvider.notifier).removeClaim(widget.place.id);
  }

  Future<void> _handleDismiss() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(ref.read(l10nProvider).dismissOfferTitle),
        content: const Text('Dismiss this claimed offer code? You can reclaim it later if still available.'),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: Text(ref.read(l10nProvider).cancel)),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: SpottoColors.ink),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: Text(ref.read(l10nProvider).dismiss),
          ),
        ],
      ),
    );
    if (confirmed == true && mounted) {
      _stopPolling();
      ref.read(claimsProvider.notifier).removeClaim(widget.place.id);
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Offer dismissed'),
          duration: Duration(seconds: 2),
          behavior: SnackBarBehavior.floating,
        ),
      );
    }
  }

  Future<void> _handleManualUsed() async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (ctx) => AlertDialog(
        title: Text(ref.read(l10nProvider).markAsUsedTitle),
        content: const Text('Have you used this offer at the counter? The offer card will disappear from your app.'),
        actions: [
          TextButton(onPressed: () => Navigator.of(ctx).pop(false), child: Text(ref.read(l10nProvider).cancel)),
          FilledButton(
            style: FilledButton.styleFrom(backgroundColor: SpottoColors.sun, foregroundColor: SpottoColors.ink),
            onPressed: () => Navigator.of(ctx).pop(true),
            child: Text(ref.read(l10nProvider).markAsUsedConfirm),
          ),
        ],
      ),
    );
    if (confirmed == true && mounted) {
      _stopPolling();
      _handleRedeemed(scanned: false);
    }
  }

  Future<void> _trackView(String offerId) async {
    try {
      await ref.read(apiProvider).dio.post('/offers/$offerId/view');
    } catch (_) {
      // Fire-and-forget — a failed view ping shouldn't affect the UI.
    }
  }

  @override
  Widget build(BuildContext context) {
    final place = widget.place;
    final claimedCode = widget.claimedCode;
    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    final claimed = claimedCode != null;

    final coupon = ref.watch(couponsProvider)[place.id];
    final key = dealKey(place);
    if (ref.watch(redeemedDealsProvider).contains(key)) {
      final at = ref.read(redeemedDealsProvider.notifier).confirmedAt(key);
      if (at == null || DateTime.now().difference(at) >= _confirmedShownFor) {
        return const SizedBox.shrink();
      }
      return _ConfirmedDealCard(place: place, confirmedAt: at);
    }

    return AnimatedContainer(
      duration: const Duration(milliseconds: 250),
      curve: Curves.easeInOut,
      padding: EdgeInsets.all(claimed ? (_expanded ? 14 : 10) : 14),
      decoration: BoxDecoration(
        color: claimed ? SpottoColors.ink : const Color(0xFFFDF3D7),
        borderRadius: BorderRadius.circular(18),
        border: Border.all(color: claimed ? SpottoColors.ink : const Color(0xFFF2DCA0), width: 1.5),
        boxShadow: claimed
            ? [
                BoxShadow(
                  color: Colors.black.withValues(alpha: 0.15),
                  blurRadius: 10,
                  offset: const Offset(0, 4),
                ),
              ]
            : null,
      ),
      child: claimed
          ? (_expanded
              ? Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    // Top header with deal tag & collapse button
                    Row(
                      children: [
                        Container(
                          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                          decoration: BoxDecoration(
                            color: SpottoColors.sun,
                            borderRadius: BorderRadius.circular(6),
                          ),
                          child: Text(
                            place.deal.tag ?? 'ACTIVE OFFER',
                            style: text.labelSmall?.copyWith(
                              color: SpottoColors.ink,
                              fontWeight: FontWeight.bold,
                            ),
                          ),
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            place.deal.label ?? '',
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: text.bodySmall?.copyWith(color: SpottoColors.paleTeal),
                          ),
                        ),
                        InkWell(
                          key: const Key('deal_card_collapse_button'),
                          onTap: () => setState(() => _expanded = false),
                          borderRadius: BorderRadius.circular(12),
                          child: Padding(
                            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
                            child: Row(
                              mainAxisSize: MainAxisSize.min,
                              children: [
                                Text(l10n.hideQrCode, style: text.labelSmall?.copyWith(color: SpottoColors.paleTeal)),
                                const SizedBox(width: 2),
                                const Icon(Icons.keyboard_arrow_up_rounded, size: 18, color: SpottoColors.paleTeal),
                              ],
                            ),
                          ),
                        ),
                      ],
                    ),
                    const SizedBox(height: 12),
                    // Middle QR & code block: the QR carries the coupon's
                    // unguessable token (older coupons: the short code),
                    // big enough for a phone camera at the counter.
                    Center(
                      child: Container(
                        key: const Key('deal_card_qr'),
                        padding: const EdgeInsets.all(8),
                        decoration: BoxDecoration(
                          color: Colors.white,
                          borderRadius: BorderRadius.circular(12),
                        ),
                        child: QrImageView(data: coupon?.qrData ?? claimedCode, size: 150, gapless: false),
                      ),
                    ),
                    const SizedBox(height: 10),
                    Text(
                      l10n.showAtCounter,
                      textAlign: TextAlign.center,
                      style: text.labelMedium?.copyWith(color: SpottoColors.paleTeal),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      claimedCode,
                      textAlign: TextAlign.center,
                      style: text.headlineSmall?.copyWith(
                        color: Colors.white,
                        letterSpacing: 2,
                        fontWeight: FontWeight.bold,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      [
                        (coupon?.placeName ?? '').isNotEmpty ? coupon!.placeName : place.name,
                        if (coupon?.expiresAt != null) l10n.couponUseBy(_couponTime(coupon!.expiresAt!)),
                      ].join(' · '),
                      key: const Key('deal_card_venue_expiry'),
                      textAlign: TextAlign.center,
                      style: text.bodySmall?.copyWith(color: Colors.white70),
                    ),
                    const SizedBox(height: 6),
                    Text(
                      l10n.couponShowBeforeBill,
                      textAlign: TextAlign.center,
                      style: text.bodySmall?.copyWith(color: SpottoColors.sun, fontWeight: FontWeight.w700),
                    ),
                    const SizedBox(height: 10),
                    // Bottom action row: "Mark as used" manual fallback & Dismiss
                    Row(
                      children: [
                        TextButton.icon(
                          key: const Key('deal_card_mark_used_button'),
                          onPressed: _handleManualUsed,
                          style: TextButton.styleFrom(
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                            visualDensity: VisualDensity.compact,
                          ),
                          icon: const Icon(Icons.check_circle_outline_rounded, size: 14, color: SpottoColors.sun),
                          label: Text(
                            l10n.markAsUsed,
                            style: text.labelSmall?.copyWith(color: SpottoColors.sun),
                          ),
                        ),
                        const Spacer(),
                        TextButton(
                          key: const Key('deal_card_dismiss_button'),
                          onPressed: _handleDismiss,
                          style: TextButton.styleFrom(
                            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                            visualDensity: VisualDensity.compact,
                          ),
                          child: Text(
                            l10n.dismiss,
                            style: text.labelSmall?.copyWith(color: Colors.white60),
                          ),
                        ),
                      ],
                    ),
                  ],
                )
              : InkWell(
                  key: const Key('deal_card_expand_button'),
                  onTap: () => setState(() => _expanded = true),
                  borderRadius: BorderRadius.circular(14),
                  child: Row(
                    children: [
                      Container(
                        padding: const EdgeInsets.all(6),
                        decoration: BoxDecoration(
                          color: SpottoColors.sun.withValues(alpha: 0.18),
                          borderRadius: BorderRadius.circular(8),
                        ),
                        child: const Icon(Icons.qr_code_2_rounded, size: 20, color: SpottoColors.sun),
                      ),
                      const SizedBox(width: 10),
                      Expanded(
                        child: Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Text(
                              place.deal.label ?? 'Offer Claimed',
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: text.bodyMedium?.copyWith(
                                color: Colors.white,
                                fontWeight: FontWeight.w600,
                              ),
                            ),
                            const SizedBox(height: 2),
                            Text(
                              l10n.tapToShowQr,
                              style: text.labelSmall?.copyWith(color: SpottoColors.paleTeal),
                            ),
                          ],
                        ),
                      ),
                      const SizedBox(width: 8),
                      Container(
                        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                        decoration: BoxDecoration(
                          color: Colors.white.withValues(alpha: 0.12),
                          borderRadius: BorderRadius.circular(6),
                        ),
                        child: Text(
                          claimedCode,
                          style: text.labelSmall?.copyWith(
                            color: SpottoColors.sun,
                            letterSpacing: 1,
                            fontWeight: FontWeight.bold,
                          ),
                        ),
                      ),
                      const SizedBox(width: 4),
                      const Icon(Icons.keyboard_arrow_down_rounded, color: SpottoColors.paleTeal, size: 20),
                    ],
                  ),
                ))
          : Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                      decoration: BoxDecoration(color: SpottoColors.sun, borderRadius: BorderRadius.circular(8)),
                      child: Text(place.deal.tag ?? 'Deal', style: text.labelSmall?.copyWith(color: SpottoColors.ink)),
                    ),
                    const SizedBox(width: 10),
                    Expanded(child: Text(place.deal.label ?? '', style: text.bodyMedium)),
                    if (place.deal.upcoming && place.deal.startsAt != null)
                      Container(
                        key: const Key('deal_card_starts_at'),
                        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                        decoration: BoxDecoration(
                          color: SpottoColors.line,
                          borderRadius: BorderRadius.circular(20),
                        ),
                        child: Text(
                          dealStartLabel(l10n, place.deal.startsAt!),
                          style: text.labelMedium?.copyWith(color: SpottoColors.inkSoft, fontWeight: FontWeight.w700),
                        ),
                      )
                    else if (place.deal.unlocksWithBooking)
                      FilledButton(
                        key: const Key('deal_card_reserve_button'),
                        style: FilledButton.styleFrom(
                          backgroundColor: SpottoColors.sun,
                          foregroundColor: SpottoColors.ink,
                          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
                        ),
                        onPressed: _reserveToUnlock,
                        child: Text(l10n.reserveToUnlock),
                      )
                    else
                    FilledButton(
                      key: const Key('deal_card_claim_button'),
                      style: FilledButton.styleFrom(
                        backgroundColor: SpottoColors.sun,
                        foregroundColor: SpottoColors.ink,
                        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
                      ),
                      onPressed: () async {
                        if (place.deal.reservationRequired) {
                          final proceed = await showDialog<bool>(
                            context: context,
                            builder: (ctx) => AlertDialog(
                              title: const Text('Reservation required'),
                              content: const Text(
                                'This offer unlocks with a reservation. Have you booked or would you like to claim now?',
                              ),
                              actions: [
                                TextButton(
                                  onPressed: () => Navigator.of(ctx).pop(false),
                                  child: const Text('Not yet'),
                                ),
                                FilledButton(
                                  onPressed: () => Navigator.of(ctx).pop(true),
                                  child: const Text('Claim deal'),
                                ),
                              ],
                            ),
                          );
                          if (proceed != true || !context.mounted) return;
                        }
                        final messenger = ScaffoldMessenger.of(context);
                        try {
                          await ref
                              .read(claimsProvider.notifier)
                              .claim(
                                place.id,
                                offerId: place.deal.id,
                                offerLabel: place.deal.label ?? '',
                                offerValue: place.deal.tag ?? '',
                              );
                        } catch (e) {
                          messenger.showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
                        }
                      },
                      child: Text(place.deal.reservationRequired ? 'Reserve & Claim' : 'Claim'),
                    ),
                  ],
                ),
                if ((place.deal.start ?? '').isNotEmpty ||
                    (place.deal.end ?? '').isNotEmpty ||
                    (place.deal.hours ?? '').isNotEmpty ||
                    place.deal.reservationRequired) ...[
                  const SizedBox(height: 6),
                  Wrap(
                    spacing: 8,
                    runSpacing: 4,
                    children: [
                      if ((place.deal.start ?? '').isNotEmpty || (place.deal.end ?? '').isNotEmpty)
                        Text(
                          '${place.deal.start ?? 'Now'} – ${place.deal.end ?? 'Until ended'}',
                          style: text.labelSmall?.copyWith(color: SpottoColors.muted),
                        ),
                      if ((place.deal.hours ?? '').isNotEmpty)
                        Text(
                          l10n.dealDailyHours(place.deal.hours!),
                          key: const Key('deal_card_hours'),
                          style: text.labelSmall?.copyWith(color: SpottoColors.inkSoft, fontWeight: FontWeight.w700),
                        ),
                      if (place.deal.reservationRequired)
                        Text(
                          '· Reservation required',
                          style: text.labelSmall?.copyWith(
                            color: SpottoColors.accent,
                            fontWeight: FontWeight.w700,
                          ),
                        ),
                    ],
                  ),
                ],
                if ((place.deal.terms ?? '').trim().isNotEmpty) ...[
                  const SizedBox(height: 4),
                  Text(
                    'T&Cs: ${place.deal.terms!.trim()}',
                    style: text.labelSmall?.copyWith(color: SpottoColors.muted, fontSize: 11),
                  ),
                ],
              ],
            ),
    );
  }
}

/// "5:00 PM" today, "Tue 5:00 PM" another day, in the phone's 12/24-hour
/// style.
String _couponTime(DateTime at) {
  final now = DateTime.now();
  final hm = DateFormat.jm().format(at);
  final sameDay = at.year == now.year && at.month == now.month && at.day == now.day;
  return sameDay ? hm : '${DateFormat.E().format(at)} $hm';
}

/// A deal card after staff scanned the coupon: the visit is confirmed.
class _ConfirmedDealCard extends ConsumerWidget {
  final Place place;
  final DateTime confirmedAt;
  const _ConfirmedDealCard({required this.place, required this.confirmedAt});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    return Container(
      key: const Key('deal_card_confirmed'),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: const Color(0xFFE7F6EC),
        borderRadius: BorderRadius.circular(18),
        border: Border.all(color: const Color(0xFF9FD8B2), width: 1.5),
      ),
      child: Row(
        children: [
          const Icon(Icons.check_circle_rounded, color: Color(0xFF16803C), size: 28),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                Text(
                  '${l10n.couponConfirmed} · ${DateFormat.jm().format(confirmedAt)}',
                  style: text.titleSmall?.copyWith(color: const Color(0xFF16803C), fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 2),
                Text(
                  place.deal.label ?? '',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: text.bodySmall?.copyWith(color: SpottoColors.ink),
                ),
                Text(l10n.couponConfirmedNote, style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _PlaceEventsSection extends ConsumerWidget {
  final Place place;
  const _PlaceEventsSection({required this.place});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final services = ref.watch(placeServicesProvider(place.id)).value ?? const <BookableService>[];
    final standalone = ref.watch(placeEventsListProvider(place.id)).value ?? const <ExperienceListing>[];
    final events = <BookableService>[
      ...services.where((s) => s.type == 'event'),
      for (final e in standalone) e.service,
    ];
    if (events.isEmpty) return const SizedBox.shrink();
    final text = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(18),
          border: Border.all(color: SpottoColors.line),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                const Icon(Icons.celebration_outlined, size: 18, color: SpottoColors.accent),
                const SizedBox(width: 8),
                Text('Upcoming events', style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800)),
              ],
            ),
            const SizedBox(height: 10),
            for (final ev in events) ...[
              Row(
                children: [
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(ev.name, style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w700)),
                        if (ev.description.isNotEmpty)
                          Text(
                            ev.description,
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                          ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  OutlinedButton(
                    onPressed: () {
                      final dayNum = addEventToTrip(
                        ref,
                        placeId: place.id,
                        name: ev.name,
                        type: 'Event',
                        lat: place.lat,
                        lng: place.lng,
                        cost: ev.priceMinor ~/ 100,
                      );
                      ScaffoldMessenger.of(context).showSnackBar(
                        SnackBar(content: Text('Added "${ev.name}" to Day $dayNum')),
                      );
                    },
                    child: const Text('Add to trip'),
                  ),
                ],
              ),
              if (ev != events.last) const Divider(height: 16),
            ],
          ],
        ),
      ),
    );
  }
}

/// Booking flow — shown when a place has at least one active bookable
/// service (see placeServicesProvider), data-driven rather than gated by
/// category: pick a slot, a date range or a dated occurrence plus party
/// size, see the price, then book. A free booking shows its QR straight
/// away; a paid one opens the payment sheet (see booking_payment.dart).
class _BookingSection extends ConsumerStatefulWidget {
  final Place place;
  const _BookingSection({required this.place});

  @override
  ConsumerState<_BookingSection> createState() => _BookingSectionState();
}

/// Public alias so widget tests can pump the booking section directly.
typedef BookingSection = _BookingSection;

class _BookingSectionState extends ConsumerState<_BookingSection> {
  String? _selectedServiceId;
  DateTime _selectedDate = DateTime.now();
  DateTime? _selectedSlotStart;
  String? _selectedOccurrenceId;
  DateTime? _checkIn;
  DateTime? _checkOut;
  int _partySize = 2;
  bool _submitting = false;
  Booking? _confirmed;
  // The payment gateway the traveller picked; null means the default.
  String? _gateway;

  @override
  Widget build(BuildContext context) {
    final servicesAsync = ref.watch(placeServicesProvider(widget.place.id));
    final reserve = ref.watch(reserveDealProvider(widget.place.id));
    ref.listen(reserveDealProvider(widget.place.id), (prev, next) {
      if (next == null || next == prev) return;
      setState(() {
        _confirmed = null;
        _selectedServiceId = next.serviceId;
        _selectedSlotStart = null;
        _selectedOccurrenceId = null;
      });
      // Bring the booking form into view under the deal card.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        Scrollable.ensureVisible(context, duration: const Duration(milliseconds: 300), alignment: 0.1);
      });
    });
    return servicesAsync.when(
      data: (services) {
        if (services.isEmpty) return const SizedBox.shrink();
        final service = services.firstWhere((s) => s.id == _selectedServiceId, orElse: () => services.first);
        _selectedServiceId ??= service.id;
        if (_partySize < service.partySizeMin) _partySize = service.partySizeMin;
        if (service.type != 'stay' && service.partySizeMax > 0 && _partySize > service.partySizeMax) {
          _partySize = service.partySizeMax;
        }

        final dealFor = reserve != null && reserve.serviceId == service.id ? reserve : null;
        final form = _confirmed != null
              ? BookingQrCard(booking: _confirmed!, onDone: () => setState(() => _confirmed = null))
              : _BookingForm(
                  place: widget.place,
                  services: services,
                  selected: service,
                  onSelectService: (id) => setState(() {
                    _selectedServiceId = id;
                    _selectedSlotStart = null;
                    _selectedOccurrenceId = null;
                  }),
                  selectedDate: _selectedDate,
                  onSelectDate: (d) => setState(() {
                    _selectedDate = d;
                    _selectedSlotStart = null;
                  }),
                  selectedSlotStart: _selectedSlotStart,
                  onSelectSlot: (s) => setState(() => _selectedSlotStart = s),
                  selectedOccurrenceId: _selectedOccurrenceId,
                  onSelectOccurrence: (id) => setState(() => _selectedOccurrenceId = id),
                  checkIn: _checkIn,
                  checkOut: _checkOut,
                  onCheckIn: (d) => setState(() => _checkIn = d),
                  onCheckOut: (d) => setState(() => _checkOut = d),
                  partySize: _partySize,
                  onPartySize: (n) => setState(() => _partySize = n),
                  submitting: _submitting,
                  onSubmit: _submit,
                  gateway: _gateway,
                  onGateway: (g) => setState(() => _gateway = g),
                );
        return Padding(
          padding: const EdgeInsets.only(bottom: 14),
          child: dealFor == null || _confirmed != null
              ? form
              : Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Container(
                      key: const Key('booking_deal_hint'),
                      margin: const EdgeInsets.only(bottom: 8),
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
                      decoration: BoxDecoration(
                        color: SpottoColors.sun.withValues(alpha: 0.18),
                        borderRadius: BorderRadius.circular(12),
                      ),
                      child: Row(
                        children: [
                          const Icon(Icons.local_offer_outlined, size: 18, color: SpottoColors.ink),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text(
                              [if (dealFor.label.isNotEmpty) dealFor.label, ref.watch(l10nProvider).dealReserveHint]
                                  .join('. '),
                              style: Theme.of(context).textTheme.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                            ),
                          ),
                          IconButton(
                            key: const Key('booking_deal_hint_clear'),
                            visualDensity: VisualDensity.compact,
                            icon: const Icon(Icons.close, size: 18),
                            tooltip: ref.watch(l10nProvider).cancel,
                            onPressed: () => ref.read(reserveDealProvider(widget.place.id).notifier).state = null,
                          ),
                        ],
                      ),
                    ),
                    form,
                  ],
                ),
        );
      },
      loading: () => const SizedBox.shrink(),
      error: (_, _) => const SizedBox.shrink(),
    );
  }

  /// [gateway] is the payment method the form showed as chosen (null when
  /// there was no choice to make, so the server uses its default).
  Future<void> _submit(BookableService service, String? gateway) async {
    final messenger = ScaffoldMessenger.of(context);
    final isStay = service.type == 'stay';
    if (isStay) {
      if (_checkIn == null || _checkOut == null) return;
    } else if (service.usesOccurrences) {
      if (_selectedOccurrenceId == null) return;
    } else if (_selectedSlotStart == null) {
      return;
    }
    final reserve = ref.read(reserveDealProvider(widget.place.id));
    final offerId = reserve != null && reserve.serviceId == service.id ? reserve.offerId : null;
    setState(() => _submitting = true);
    try {
      final created = await ref
          .read(bookingsProvider.notifier)
          .create(
            placeId: widget.place.id,
            serviceId: service.id,
            startAt: isStay || service.usesOccurrences ? null : _selectedSlotStart,
            checkIn: isStay ? _checkIn : null,
            checkOut: isStay ? _checkOut : null,
            occurrenceId: service.usesOccurrences ? _selectedOccurrenceId : null,
            partySize: _partySize,
            gateway: service.isFree ? null : gateway,
            offerId: offerId,
          );
      if (!mounted) return;
      setState(() => _submitting = false);
      if (offerId != null) ref.read(reserveDealProvider(widget.place.id).notifier).state = null;
      if (created.booking.status == 'confirmed') {
        _adoptDealCode(created.booking);
        setState(() => _confirmed = created.booking);
        return;
      }
      await showBookingPaymentSheet(context, created.booking, checkout: created.checkout);
      final latest = ref.read(bookingsProvider).where((b) => b.id == created.booking.id).firstOrNull;
      if (mounted && latest != null && latest.status == 'confirmed') {
        _adoptDealCode(latest);
        setState(() => _confirmed = latest);
      }
    } catch (e) {
      if (mounted) setState(() => _submitting = false);
      messenger.showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
    }
  }
}

extension on _BookingSectionState {
  /// A confirmed reserve-to-unlock booking carries the deal's code; keep it
  /// with the place's claims so the deal card shows it like a claimed deal.
  void _adoptDealCode(Booking booking) {
    final code = booking.deal?.code ?? '';
    if (code.isEmpty) return;
    ref.read(claimsProvider.notifier).adopt(widget.place.id, code);
  }
}

/// Nights between two picked dates, at least 1.
int _nights(DateTime? checkIn, DateTime? checkOut) {
  if (checkIn == null || checkOut == null) return 1;
  final n = DateTime(checkOut.year, checkOut.month, checkOut.day)
      .difference(DateTime(checkIn.year, checkIn.month, checkIn.day))
      .inDays;
  return n < 1 ? 1 : n;
}

/// The service's price as shown before booking ("LKR 4,500 per person").
String servicePriceLine(AppStrings l10n, BookableService s) {
  if (s.isFree) return l10n.priceFree;
  final amount = formatLkr(s.priceMinor);
  return switch (s.pricingMode) {
    'per_person' => l10n.pricePerPerson(amount),
    'per_night' => l10n.pricePerNight(amount),
    _ => l10n.pricePerBooking(amount),
  };
}

class _BookingForm extends ConsumerWidget {
  final Place place;
  final List<BookableService> services;
  final BookableService selected;
  final ValueChanged<String> onSelectService;
  final DateTime selectedDate;
  final ValueChanged<DateTime> onSelectDate;
  final DateTime? selectedSlotStart;
  final ValueChanged<DateTime> onSelectSlot;
  final String? selectedOccurrenceId;
  final ValueChanged<String> onSelectOccurrence;
  final DateTime? checkIn;
  final DateTime? checkOut;
  final ValueChanged<DateTime> onCheckIn;
  final ValueChanged<DateTime> onCheckOut;
  final int partySize;
  final ValueChanged<int> onPartySize;
  final bool submitting;
  final Future<void> Function(BookableService, String? gateway) onSubmit;
  final String? gateway;
  final ValueChanged<String> onGateway;

  const _BookingForm({
    required this.place,
    required this.services,
    required this.selected,
    required this.onSelectService,
    required this.selectedDate,
    required this.onSelectDate,
    required this.selectedSlotStart,
    required this.onSelectSlot,
    required this.selectedOccurrenceId,
    required this.onSelectOccurrence,
    required this.checkIn,
    required this.checkOut,
    required this.onCheckIn,
    required this.onCheckOut,
    required this.partySize,
    required this.onPartySize,
    required this.submitting,
    required this.onSubmit,
    this.gateway,
    required this.onGateway,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l10n = ref.watch(l10nProvider);
    final text = Theme.of(context).textTheme;
    final isStay = selected.type == 'stay';
    final isRental = selected.type == 'rental';
    final canSubmit = isStay
        ? (checkIn != null && checkOut != null)
        : selected.usesOccurrences
        ? selectedOccurrenceId != null
        : selectedSlotStart != null;
    final total = selected.quote(partySize: partySize, nights: _nights(checkIn, checkOut));
    // Ways to pay this total; the picker only shows when there's a choice.
    final optionsAsync = selected.isFree || total <= 0 ? null : ref.watch(paymentOptionsProvider(total));
    final options = optionsAsync?.value ?? const <PaymentOption>[];
    // Wait for the options of this total, so what's sent is what's shown.
    final optionsLoading = optionsAsync != null && optionsAsync.isLoading;
    final chosen = options.where((o) => o.gateway == gateway).firstOrNull ?? options.firstOrNull;

    final partyLabel = isRental
        ? l10n.quantityLabel
        : isStay
        ? l10n.guestsLabel
        : l10n.partySizeLabel;
    final priceText = servicePriceLine(l10n, selected);
    final summary = _bookingSummary(l10n);
    var step = 0;

    return Container(
      padding: const EdgeInsets.fromLTRB(16, 16, 16, 14),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(20),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // ── Header: what you're booking and what it costs ──
          Row(
            children: [
              Container(
                width: 40,
                height: 40,
                decoration: const BoxDecoration(color: SpottoColors.accentTint, shape: BoxShape.circle),
                child: Icon(_bookingIcon(selected.type), size: 20, color: SpottoColors.accent),
              ),
              const SizedBox(width: 12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      l10n.bookingTitle(selected.type),
                      style: text.titleMedium?.copyWith(fontWeight: FontWeight.w800),
                    ),
                    if (services.length == 1 && selected.name.trim().isNotEmpty)
                      Text(
                        selected.name,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w600),
                      ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 5),
                decoration: BoxDecoration(
                  color: selected.isFree ? SpottoColors.accent2.withValues(alpha: 0.14) : SpottoColors.sand,
                  borderRadius: BorderRadius.circular(999),
                ),
                child: Text(
                  priceText,
                  key: const Key('booking_price_line'),
                  style: text.labelMedium?.copyWith(
                    fontWeight: FontWeight.w800,
                    color: selected.isFree ? SpottoColors.accent2 : SpottoColors.ink,
                  ),
                ),
              ),
            ],
          ),
          if (services.length > 1) ...[
            const SizedBox(height: 12),
            Wrap(
              spacing: 6,
              runSpacing: 6,
              children: [
                for (final s in services)
                  ChoiceChip(
                    label: Text(s.name, style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w700)),
                    selected: s.id == selected.id,
                    onSelected: (_) => onSelectService(s.id),
                  ),
              ],
            ),
          ],
          if (selected.priceLabel.isNotEmpty) ...[
            const SizedBox(height: 8),
            Text(
              selected.priceLabel,
              style: text.bodySmall?.copyWith(color: SpottoColors.muted, fontWeight: FontWeight.w600),
            ),
          ],
          if (selected.meetingPointNote.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  const Icon(Icons.place_outlined, size: 14, color: SpottoColors.muted),
                  const SizedBox(width: 4),
                  Expanded(
                    child: Text(
                      '${l10n.meetingPointLabel}: ${selected.meetingPointNote}',
                      style: text.bodySmall?.copyWith(fontWeight: FontWeight.w600),
                    ),
                  ),
                ],
              ),
            ),
          const SizedBox(height: 14),
          const Divider(height: 1, color: SpottoColors.line),

          // ── 1. How many ──
          _BookingStep(
            number: ++step,
            label: partyLabel,
            trailing: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                _RoundIconButton(
                  icon: Icons.remove_circle_outline,
                  tooltip: 'One fewer',
                  onTap: partySize > (isStay ? 1 : selected.partySizeMin) ? () => onPartySize(partySize - 1) : null,
                ),
                SizedBox(
                  width: 34,
                  child: Text(
                    '$partySize',
                    textAlign: TextAlign.center,
                    style: text.titleMedium?.copyWith(fontWeight: FontWeight.w800),
                  ),
                ),
                _RoundIconButton(
                  key: const Key('booking_party_plus'),
                  icon: Icons.add_circle_outline,
                  tooltip: 'One more',
                  onTap: partySize < (isStay ? 20 : selected.partySizeMax) ? () => onPartySize(partySize + 1) : null,
                ),
              ],
            ),
          ),

          // ── 2. When ──
          if (isStay) ...[
            _BookingStep(number: ++step, label: l10n.dateLabel),
            Row(
              children: [
                Expanded(
                  child: _DateButton(
                    label: l10n.checkInLabel,
                    emptyLabel: l10n.selectDateLabel,
                    value: checkIn,
                    onTap: () async {
                      final picked = await showDatePicker(
                        context: context,
                        initialDate: DateTime.now().add(const Duration(days: 1)),
                        firstDate: DateTime.now(),
                        lastDate: DateTime.now().add(const Duration(days: 365)),
                      );
                      if (picked != null) onCheckIn(picked);
                    },
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: _DateButton(
                    label: l10n.checkOutLabel,
                    emptyLabel: l10n.selectDateLabel,
                    value: checkOut,
                    onTap: () async {
                      final picked = await showDatePicker(
                        context: context,
                        initialDate: (checkIn ?? DateTime.now()).add(const Duration(days: 1)),
                        firstDate: checkIn ?? DateTime.now(),
                        lastDate: DateTime.now().add(const Duration(days: 366)),
                      );
                      if (picked != null) onCheckOut(picked);
                    },
                  ),
                ),
              ],
            ),
          ] else if (selected.usesOccurrences) ...[
            _BookingStep(number: ++step, label: l10n.dateLabel),
            _OccurrencePicker(
              place: place,
              service: selected,
              selected: selectedOccurrenceId,
              onSelect: onSelectOccurrence,
            ),
          ] else ...[
            _BookingStep(number: ++step, label: l10n.dateLabel),
            SizedBox(
              height: 58,
              child: ListView.separated(
                scrollDirection: Axis.horizontal,
                itemCount: 14,
                separatorBuilder: (_, _) => const SizedBox(width: 8),
                itemBuilder: (context, i) {
                  final d = DateTime.now().add(Duration(days: i));
                  final on = d.year == selectedDate.year && d.month == selectedDate.month && d.day == selectedDate.day;
                  final top = i == 0
                      ? l10n.todayLabel
                      : i == 1
                      ? l10n.tomorrowLabel
                      : DateFormat.E().format(d);
                  return PressScale(
                    onTap: () => onSelectDate(d),
                    child: AnimatedContainer(
                      duration: const Duration(milliseconds: 150),
                      constraints: const BoxConstraints(minWidth: 58),
                      padding: const EdgeInsets.symmetric(horizontal: 10),
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: on ? SpottoColors.accent : Colors.white,
                        borderRadius: BorderRadius.circular(14),
                        border: Border.all(color: on ? SpottoColors.accent : SpottoColors.line),
                      ),
                      child: Column(
                        mainAxisAlignment: MainAxisAlignment.center,
                        children: [
                          Text(
                            top,
                            style: TextStyle(
                              fontSize: 11,
                              fontWeight: FontWeight.w700,
                              color: on ? Colors.white : SpottoColors.muted,
                            ),
                          ),
                          const SizedBox(height: 2),
                          Text(
                            DateFormat.MMMd().format(d),
                            style: TextStyle(
                              fontSize: 13.5,
                              fontWeight: FontWeight.w800,
                              color: on ? Colors.white : SpottoColors.ink,
                            ),
                          ),
                        ],
                      ),
                    ),
                  );
                },
              ),
            ),
            _BookingStep(number: ++step, label: l10n.timeLabel),
            _SlotPicker(
              place: place,
              service: selected,
              date: selectedDate,
              selected: selectedSlotStart,
              onSelect: onSelectSlot,
            ),
          ],

          // ── Payment ──
          const SizedBox(height: 16),
          if (selected.isFree)
            Container(
              key: const Key('booking_no_payment'),
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
              decoration: BoxDecoration(
                color: SpottoColors.accent2.withValues(alpha: 0.10),
                borderRadius: BorderRadius.circular(12),
              ),
              child: Row(
                children: [
                  const Icon(Icons.check_circle_outline, size: 18, color: SpottoColors.accent2),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      l10n.noPaymentNeeded,
                      style: text.bodySmall?.copyWith(fontWeight: FontWeight.w700, color: SpottoColors.ink),
                    ),
                  ),
                ],
              ),
            )
          else ...[
            Row(
              children: [
                Text(l10n.totalLabel, style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w800)),
                const Spacer(),
                Text(
                  formatLkr(total),
                  key: const Key('booking_total'),
                  style: text.titleMedium?.copyWith(fontWeight: FontWeight.w800),
                ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              [
                l10n.freeCancellationUntil(selected.freeCancelHours),
                if (selected.lateCancelRefundPct > 0)
                  l10n.lateCancelRefund(selected.lateCancelRefundPct)
                else
                  l10n.lateCancelNoRefund,
              ].join('. '),
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            if (options.length > 1) ...[
              const SizedBox(height: 12),
              Text(l10n.payWithLabel, style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w800)),
              const SizedBox(height: 6),
              for (final o in options)
                _PaymentOptionTile(option: o, selected: o.gateway == chosen?.gateway, onTap: () => onGateway(o.gateway)),
              if (chosen != null && chosen.converted)
                Text(
                  l10n.chargedInCurrency(chosen.chargeCurrency),
                  key: const Key('booking_fx_note'),
                  style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                ),
            ],
          ],

          // ── Summary + action ──
          const SizedBox(height: 12),
          if (summary != null)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  const Icon(Icons.event_note_outlined, size: 16, color: SpottoColors.muted),
                  const SizedBox(width: 6),
                  Expanded(
                    child: Text(
                      summary,
                      key: const Key('booking_summary'),
                      style: text.bodySmall?.copyWith(fontWeight: FontWeight.w700),
                    ),
                  ),
                ],
              ),
            ),
          SizedBox(
            width: double.infinity,
            height: 50,
            child: FilledButton(
              key: const Key('booking_submit'),
              style: FilledButton.styleFrom(shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(14))),
              onPressed: canSubmit && !submitting && !optionsLoading
                  ? () => onSubmit(selected, options.length > 1 ? chosen?.gateway : null)
                  : null,
              child: Text(
                submitting
                    ? l10n.bookingInProgress
                    : selected.isFree
                    ? l10n.bookFree
                    : l10n.bookAndPay(
                        chosen != null && chosen.converted
                            ? formatMoney(chosen.chargeAmountMinor, chosen.chargeCurrency)
                            : formatLkr(total),
                      ),
                style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w800),
              ),
            ),
          ),
          if (!canSubmit && !isStay && !selected.usesOccurrences)
            Padding(
              padding: const EdgeInsets.only(top: 6),
              child: Center(
                child: Text(l10n.pickTimeHint, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
              ),
            ),
        ],
      ),
    );
  }

  /// "Mon, Dec 7 · 3:30 PM · 2 people"-style recap once a time is chosen.
  String? _bookingSummary(AppStrings l10n) {
    if (selected.type == 'stay') {
      if (checkIn == null || checkOut == null) return null;
      return '${DateFormat.MMMd().format(checkIn!)} – ${DateFormat.MMMd().format(checkOut!)} · $partySize';
    }
    if (selectedSlotStart == null) return null;
    final s = selectedSlotStart!.toLocal();
    return '${DateFormat.MMMEd().format(s)} · ${DateFormat.jm().format(s)} · ${l10n.partySizeLabel}: $partySize';
  }
}

IconData _bookingIcon(String type) => switch (type) {
  'table' => Icons.restaurant_outlined,
  'stay' => Icons.bed_outlined,
  'rental' => Icons.two_wheeler_outlined,
  'experience' || 'event' => Icons.confirmation_number_outlined,
  _ => Icons.event_available_outlined,
};

/// A numbered step heading in the booking card ("1  Party size").
class _BookingStep extends StatelessWidget {
  final int number;
  final String label;
  final Widget? trailing;
  const _BookingStep({required this.number, required this.label, this.trailing});

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: EdgeInsets.only(top: 14, bottom: trailing == null ? 8 : 0),
      child: Row(
        children: [
          Container(
            width: 22,
            height: 22,
            alignment: Alignment.center,
            decoration: const BoxDecoration(color: SpottoColors.ink, shape: BoxShape.circle),
            child: Text(
              '$number',
              style: const TextStyle(fontSize: 11.5, fontWeight: FontWeight.w800, color: Colors.white),
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              label,
              style: Theme.of(context).textTheme.bodyMedium?.copyWith(fontWeight: FontWeight.w800),
            ),
          ),
          ?trailing,
        ],
      ),
    );
  }
}

class _RoundIconButton extends StatelessWidget {
  final IconData icon;
  final String tooltip;
  final VoidCallback? onTap;
  const _RoundIconButton({super.key, required this.icon, required this.tooltip, required this.onTap});

  @override
  Widget build(BuildContext context) {
    return IconButton(
      tooltip: tooltip,
      onPressed: onTap,
      icon: Icon(icon, size: 26),
      color: SpottoColors.accent,
      disabledColor: SpottoColors.line,
      visualDensity: VisualDensity.compact,
    );
  }
}

/// One payment method in the booking form: its name and what it charges.
class _PaymentOptionTile extends StatelessWidget {
  final PaymentOption option;
  final bool selected;
  final VoidCallback onTap;
  const _PaymentOptionTile({required this.option, required this.selected, required this.onTap});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Padding(
      padding: const EdgeInsets.only(bottom: 6),
      child: InkWell(
        key: Key('payment_option_${option.gateway}'),
        borderRadius: BorderRadius.circular(12),
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(12),
            border: Border.all(color: selected ? SpottoColors.accent : SpottoColors.line, width: selected ? 2 : 1),
          ),
          child: Row(
            children: [
              Icon(
                selected ? Icons.radio_button_checked : Icons.radio_button_off,
                size: 20,
                color: selected ? SpottoColors.accent : SpottoColors.muted,
              ),
              const SizedBox(width: 10),
              Expanded(child: Text(option.displayName, style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w700))),
              Text(
                formatMoney(option.chargeAmountMinor, option.chargeCurrency),
                style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w800),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _DateButton extends StatelessWidget {
  final String label;
  final String emptyLabel;
  final DateTime? value;
  final VoidCallback onTap;
  const _DateButton({required this.label, required this.emptyLabel, required this.value, required this.onTap});

  @override
  Widget build(BuildContext context) {
    return PressScale(
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 10),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(10),
          border: Border.all(color: SpottoColors.line),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              label,
              style: const TextStyle(fontSize: 10.5, fontWeight: FontWeight.w700, color: SpottoColors.muted),
            ),
            Text(
              value == null ? emptyLabel : DateFormat.yMMMd().format(value!),
              style: const TextStyle(fontSize: 13, fontWeight: FontWeight.w800),
            ),
          ],
        ),
      ),
    );
  }
}

class _SlotPicker extends ConsumerWidget {
  final Place place;
  final BookableService service;
  final DateTime date;
  final DateTime? selected;
  final ValueChanged<DateTime> onSelect;
  const _SlotPicker({
    required this.place,
    required this.service,
    required this.date,
    required this.selected,
    required this.onSelect,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l10n = ref.watch(l10nProvider);
    final dateStr =
        '${date.year.toString().padLeft(4, '0')}-${date.month.toString().padLeft(2, '0')}-${date.day.toString().padLeft(2, '0')}';
    final async = ref.watch(
      serviceAvailabilityProvider((placeId: place.id, serviceId: service.id, query: 'date=$dateStr')),
    );
    return async.when(
      data: (data) {
        final slots = [
          for (final s in (data['slots'] as List? ?? const []))
            BookingSlot.fromJson((s as Map).cast<String, dynamic>()),
        ];
        if (slots.isEmpty) {
          return Text(
            l10n.noAvailabilityThisDay,
            style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: SpottoColors.muted),
          );
        }
        return LayoutBuilder(
          builder: (context, box) {
            // Three equal columns on phones, four when there's room.
            final cols = box.maxWidth >= 360 ? 4 : 3;
            const gap = 8.0;
            final w = (box.maxWidth - gap * (cols - 1)) / cols;
            return Wrap(
              spacing: gap,
              runSpacing: gap,
              children: [
                for (final slot in slots)
                  PressScale(
                    onTap: slot.remaining > 0 ? () => onSelect(slot.start) : null,
                    child: AnimatedContainer(
                      duration: const Duration(milliseconds: 150),
                      width: w,
                      height: 42,
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: selected == slot.start
                            ? SpottoColors.accent
                            : (slot.remaining > 0 ? Colors.white : SpottoColors.line.withValues(alpha: 0.4)),
                        borderRadius: BorderRadius.circular(12),
                        border: Border.all(color: selected == slot.start ? SpottoColors.accent : SpottoColors.line),
                      ),
                      child: Text(
                        DateFormat.jm().format(slot.start.toLocal()),
                        style: TextStyle(
                          fontSize: 13,
                          fontWeight: FontWeight.w700,
                          color: selected == slot.start
                              ? Colors.white
                              : (slot.remaining > 0 ? SpottoColors.ink : SpottoColors.muted),
                        ),
                      ),
                    ),
                  ),
              ],
            );
          },
        );
      },
      loading: () => const SizedBox(
        height: 32,
        child: Center(child: SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))),
      ),
      error: (_, _) => Text(
        l10n.couldNotLoadAvailability,
        style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: SpottoColors.muted),
      ),
    );
  }
}

/// Dated occurrences of an experience or event, as chips: date, time and
/// how many places are left.
class _OccurrencePicker extends ConsumerWidget {
  final Place place;
  final BookableService service;
  final String? selected;
  final ValueChanged<String> onSelect;
  const _OccurrencePicker({required this.place, required this.service, required this.selected, required this.onSelect});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final l10n = ref.watch(l10nProvider);
    final async = ref.watch(serviceAvailabilityProvider((placeId: place.id, serviceId: service.id, query: '')));
    return async.when(
      data: (data) {
        final occurrences = [
          for (final o in (data['occurrences'] as List? ?? const []))
            ServiceOccurrence.fromJson((o as Map).cast<String, dynamic>()),
        ];
        if (occurrences.isEmpty) {
          return Text(
            l10n.noUpcomingDates,
            style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: SpottoColors.muted),
          );
        }
        return Wrap(
          spacing: 6,
          runSpacing: 6,
          children: [
            for (final o in occurrences)
              ChoiceChip(
                key: Key('occurrence_${o.id}'),
                selected: selected == o.id,
                onSelected: o.remaining > 0 ? (_) => onSelect(o.id) : null,
                label: Text(
                  '${DateFormat.MMMEd().format(o.start)} · ${DateFormat.Hm().format(o.start)}'
                  ' · ${l10n.spotsLeft(o.remaining)}',
                  style: const TextStyle(fontSize: 12, fontWeight: FontWeight.w700),
                ),
              ),
          ],
        );
      },
      loading: () => const SizedBox(
        height: 32,
        child: Center(child: SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))),
      ),
      error: (_, _) => Text(
        l10n.couldNotLoadAvailability,
        style: const TextStyle(fontSize: 12.5, fontWeight: FontWeight.w600, color: SpottoColors.muted),
      ),
    );
  }
}

/// Tappable phone/website/social row — only the fields the vendor actually
/// filled in are shown, plus Call/Website for a Google-listed spot whose
/// vendor left them empty ([googleFields]). Those two are looked up live
/// from Google on the first tap only, kept in this card's memory while it
/// is open and never stored, because Google's terms don't allow keeping
/// them. The vendor's own phone and website always win.
class _ContactLinks extends ConsumerStatefulWidget {
  final String placeId;
  final ContactInfo contact;
  final List<String> googleFields;
  const _ContactLinks({required this.placeId, required this.contact, this.googleFields = const []});

  @override
  ConsumerState<_ContactLinks> createState() => _ContactLinksState();
}

class _ContactLinksState extends ConsumerState<_ContactLinks> {
  /// The one live Google lookup for this open card; reset after a failure
  /// so a later tap can try again.
  Future<GooglePlaceContact?>? _lookup;
  GooglePlaceContact? _google;
  String? _busyField;

  Future<void> _open(String url) => launchUrl(Uri.parse(url), mode: LaunchMode.externalApplication);

  static String _phoneUrl(String v) => 'tel:${v.replaceAll(RegExp(r'[^0-9+]'), '')}';
  static String _webUrl(String v) => v.startsWith('http') ? v : 'https://$v';

  Future<void> _tapGoogle(String field, PlaceEventKind kind) async {
    if (_busyField != null) return;
    logPlaceEvent(context, widget.placeId, kind, PlaceEventSource.drawer);
    setState(() => _busyField = field);
    final lookup = _lookup ??= fetchGooglePlaceContact(ref, widget.placeId);
    final g = await lookup;
    if (!mounted) return;
    setState(() {
      _busyField = null;
      _google = g;
      if (g == null) _lookup = null;
    });
    final value = g == null ? '' : (field == 'phone' ? g.phone : g.website);
    if (value.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text(
            g == null
                ? "We couldn't load this right now. Please try again."
                : field == 'phone'
                    ? 'No phone number is listed for this spot.'
                    : 'No website is listed for this spot.',
          ),
        ),
      );
      return;
    }
    await _open(field == 'phone' ? _phoneUrl(value) : _webUrl(value));
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final chips = <Widget>[];

    Widget chip(IconData icon, String label, VoidCallback onTap, {bool busy = false}) => PressScale(
          scale: 0.96,
          onTap: onTap,
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
            decoration: BoxDecoration(color: SpottoColors.sand, borderRadius: BorderRadius.circular(14)),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                busy
                    ? const SizedBox(
                        width: 16,
                        height: 16,
                        child: CircularProgressIndicator(strokeWidth: 2, color: SpottoColors.ink),
                      )
                    : Icon(icon, size: 16, color: SpottoColors.ink),
                const SizedBox(width: 6),
                Text(label, style: text.labelMedium?.copyWith(color: SpottoColors.ink)),
              ],
            ),
          ),
        );

    void addChip(String? value, IconData icon, String label, PlaceEventKind kind, String Function(String) toUrl) {
      if (value == null || value.isEmpty) return;
      chips.add(
        chip(icon, label, () {
          logPlaceEvent(context, widget.placeId, kind, PlaceEventSource.drawer);
          _open(toUrl(value));
        }),
      );
    }

    // A Google field keeps its chip until a lookup shows Google has nothing
    // for it.
    void addGoogleChip(String field, IconData icon, String label, PlaceEventKind kind) {
      if (!widget.googleFields.contains(field)) return;
      final g = _google;
      if (g != null && (field == 'phone' ? g.phone : g.website).isEmpty) return;
      chips.add(chip(icon, label, () => _tapGoogle(field, kind), busy: _busyField == field));
    }

    final c = widget.contact;
    if (c.phone != null && c.phone!.isNotEmpty) {
      addChip(c.phone, Icons.call_outlined, 'Call', PlaceEventKind.call, _phoneUrl);
    } else {
      addGoogleChip('phone', Icons.call_outlined, 'Call', PlaceEventKind.call);
    }
    if (c.website != null && c.website!.isNotEmpty) {
      addChip(c.website, Icons.language, 'Website', PlaceEventKind.website, _webUrl);
    } else {
      addGoogleChip('website', Icons.language, 'Website', PlaceEventKind.website);
    }
    addChip(
      c.instagram,
      Icons.camera_alt_outlined,
      'Instagram',
      PlaceEventKind.social,
      (v) => v.startsWith('http') ? v : 'https://instagram.com/${v.replaceAll('@', '')}',
    );
    addChip(
      c.facebook,
      Icons.groups_outlined,
      'Facebook',
      PlaceEventKind.social,
      (v) => v.startsWith('http') ? v : 'https://facebook.com/$v',
    );

    if (chips.isEmpty) return const SizedBox.shrink();
    return Wrap(spacing: 8, runSpacing: 8, children: chips);
  }
}

/// Reviews: existing list (rating + text) plus a form to submit or edit
/// your own. Ratings of 1-2 count against the vendor for the admin map's
/// red-flag threshold — this is the real write path behind that feature.
/// Public alias so widget tests can pump the reviews section directly.
typedef ReviewsSection = _ReviewsSection;

class _ReviewsSection extends ConsumerWidget {
  final Place place;
  const _ReviewsSection({required this.place});

  /// How many reviews show inline before "See all reviews".
  static const _inlineCount = 3;

  Future<void> _openComposer(BuildContext context, int rating) async {
    final posted = await Navigator.of(context).push<bool>(
      MaterialPageRoute(
        fullscreenDialog: true,
        builder: (_) => ReviewComposerPage(place: place, initialRating: rating),
      ),
    );
    if (posted == true && context.mounted) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Thanks! Your review is posted.')));
    }
  }

  void _report(BuildContext context, WidgetRef ref, Review r) => _showReportSheet(
    context,
    ref,
    targetType: 'review',
    targetId: r.id,
    placeId: place.id,
    title: 'review',
  );

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final text = Theme.of(context).textTheme;
    final reviewsAsync = ref.watch(placeReviewsProvider(place.id));
    final subRatings = ref.watch(placeDetailsProvider(place.id)).value?.subRatings ?? place.subRatings;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Reviews', style: text.titleMedium),
        const SizedBox(height: 12),
        reviewsAsync.when(
          data: (reviews) => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (reviews.isNotEmpty) ...[
                _RatingSummary(reviews: reviews),
                const SizedBox(height: 12),
              ],
              if (subRatings.isNotEmpty) ...[
                _SubRatingsBreakdown(subRatings: subRatings),
                const SizedBox(height: 12),
              ],
              _RateAndReviewCard(onRate: (i) => _openComposer(context, i)),
              const SizedBox(height: 16),
              if (reviews.isEmpty)
                Text('No reviews yet. Be the first to share how it went.',
                    style: text.bodySmall?.copyWith(color: SpottoColors.muted))
              else ...[
                for (final r in reviews.take(_inlineCount)) ...[
                  _ReviewTile(review: r, onReport: () => _report(context, ref, r)),
                  const Divider(height: 24, color: SpottoColors.line),
                ],
                if (reviews.length > _inlineCount)
                  SizedBox(
                    width: double.infinity,
                    child: OutlinedButton(
                      key: const Key('reviews_see_all'),
                      onPressed: () => Navigator.of(context).push(
                        MaterialPageRoute<void>(
                          builder: (_) => _AllReviewsPage(
                            place: place,
                            onReport: (r) => _report(context, ref, r),
                          ),
                        ),
                      ),
                      child: Text('See all ${reviews.length} reviews'),
                    ),
                  ),
              ],
            ],
          ),
          loading: () => const Padding(
            padding: EdgeInsets.symmetric(vertical: 12),
            child: Center(child: CircularProgressIndicator(strokeWidth: 2)),
          ),
          error: (_, _) => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _RateAndReviewCard(onRate: (i) => _openComposer(context, i)),
              const SizedBox(height: 12),
              Row(
                children: [
                  Expanded(
                    child: Text("Couldn't load reviews.",
                        style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                  ),
                  TextButton(
                    key: const Key('reviews_retry'),
                    onPressed: () => ref.invalidate(placeReviewsProvider(place.id)),
                    child: const Text('Try again'),
                  ),
                ],
              ),
            ],
          ),
        ),
      ],
    );
  }
}

/// Google Maps-style summary: the average on the left, a 5→1 bar chart of
/// how the ratings split on the right.
class _RatingSummary extends StatelessWidget {
  final List<Review> reviews;
  const _RatingSummary({required this.reviews});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final counts = List<int>.filled(6, 0);
    for (final r in reviews) {
      if (r.rating >= 1 && r.rating <= 5) counts[r.rating]++;
    }
    final total = counts.skip(1).fold<int>(0, (a, b) => a + b);
    final avg = total == 0 ? 0.0 : [for (var i = 1; i <= 5; i++) i * counts[i]].reduce((a, b) => a + b) / total;
    final maxCount = counts.skip(1).fold<int>(1, (a, b) => b > a ? b : a);

    return Row(
      key: const Key('reviews_summary'),
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        Expanded(
          flex: 3,
          child: Column(
            children: [
              for (var star = 5; star >= 1; star--)
                Padding(
                  padding: const EdgeInsets.symmetric(vertical: 2),
                  child: Row(
                    children: [
                      SizedBox(
                        width: 12,
                        child: Text('$star', style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
                      ),
                      const SizedBox(width: 6),
                      Expanded(
                        child: ClipRRect(
                          borderRadius: BorderRadius.circular(4),
                          child: LinearProgressIndicator(
                            value: counts[star] / maxCount,
                            minHeight: 8,
                            backgroundColor: SpottoColors.ink.withValues(alpha: 0.07),
                            valueColor: const AlwaysStoppedAnimation<Color>(SpottoColors.sun),
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(width: 20),
        Column(
          children: [
            Text(avg.toStringAsFixed(1),
                style: text.displaySmall?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.ink)),
            _Stars(value: avg, size: 16),
            const SizedBox(height: 4),
            Text(total == 1 ? '1 review' : '$total reviews',
                style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
          ],
        ),
      ],
    );
  }
}

/// Read-only stars with half-star support.
class _Stars extends StatelessWidget {
  final double value;
  final double size;
  const _Stars({required this.value, this.size = 14});

  @override
  Widget build(BuildContext context) {
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        for (var i = 1; i <= 5; i++)
          Icon(
            value >= i
                ? Icons.star_rounded
                : value >= i - 0.5
                ? Icons.star_half_rounded
                : Icons.star_outline_rounded,
            size: size,
            color: SpottoColors.sun,
          ),
      ],
    );
  }
}

/// "Rate and review" row: five big empty stars. Tapping one opens the full
/// review screen with that rating already picked, like Google Maps.
class _RateAndReviewCard extends StatelessWidget {
  final ValueChanged<int> onRate;
  const _RateAndReviewCard({required this.onRate});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 10),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(16),
        border: Border.all(color: SpottoColors.line),
      ),
      child: Column(
        children: [
          Text('Rate and review', style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800)),
          const SizedBox(height: 2),
          Text('Share your experience to help others',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
          const SizedBox(height: 6),
          Row(
            mainAxisAlignment: MainAxisAlignment.center,
            children: [
              for (var i = 1; i <= 5; i++)
                IconButton(
                  key: Key('review_star_$i'),
                  tooltip: _ratingWords[i],
                  onPressed: () => onRate(i),
                  icon: const Icon(Icons.star_outline_rounded, size: 36, color: SpottoColors.muted),
                ),
            ],
          ),
        ],
      ),
    );
  }
}

const _ratingWords = ['', 'Terrible', 'Poor', 'Okay', 'Good', 'Excellent'];

/// Full-screen review editor, opened from the stars in [_RateAndReviewCard].
class ReviewComposerPage extends ConsumerStatefulWidget {
  final Place place;
  final int initialRating;
  const ReviewComposerPage({super.key, required this.place, required this.initialRating});

  @override
  ConsumerState<ReviewComposerPage> createState() => _ReviewComposerPageState();
}

class _ReviewComposerPageState extends ConsumerState<ReviewComposerPage> {
  late int _rating = widget.initialRating.clamp(1, 5);
  final Map<String, int> _subRatings = {};
  final _textController = TextEditingController();
  final List<_PickedImage> _photos = [];
  bool _submitting = false;

  @override
  void dispose() {
    _textController.dispose();
    super.dispose();
  }

  Future<void> _pickPhoto() async {
    final remaining = kMaxPhotosPerUpload - _photos.length;
    if (remaining <= 0) return;
    final files = await ImagePicker().pickMultiImage(maxWidth: 1600, imageQuality: 85, limit: remaining);
    if (files.isEmpty) return;
    final picked = <_PickedImage>[];
    var rejected = false;
    for (final f in files) {
      final contentType = mimeForUpload(f.mimeType, f.name);
      if (contentType == null) {
        rejected = true;
        continue;
      }
      picked.add(_PickedImage(await f.readAsBytes(), contentType));
    }
    if (mounted && rejected) {
      ScaffoldMessenger.of(context).showSnackBar(const SnackBar(content: Text('Unsupported image type.')));
    }
    if (picked.isNotEmpty) setState(() => _photos.addAll(picked));
  }

  Future<void> _submit() async {
    if (_submitting) return;
    setState(() => _submitting = true);
    final messenger = ScaffoldMessenger.of(context);
    final navigator = Navigator.of(context);
    try {
      final reviewId = await submitReview(
        ref,
        widget.place.id,
        _rating,
        _textController.text.trim(),
        subRatings: _subRatings,
      );
      for (final photo in _photos) {
        await ref
            .read(uploadServiceProvider)
            .upload(
              bytes: photo.bytes,
              contentType: photo.contentType,
              ownerType: 'review',
              ownerId: reviewId,
              role: 'review',
            );
      }
      if (_photos.isNotEmpty) ref.invalidate(placeReviewsProvider(widget.place.id));
      navigator.pop(true);
    } catch (e) {
      messenger.showSnackBar(SnackBar(content: Text(ApiClient.errorMessage(e))));
      if (mounted) setState(() => _submitting = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final catId = widget.place.categoryId.isNotEmpty ? widget.place.categoryId : widget.place.type;
    final dimensions = subRatingDimensionsForCategory(catId);

    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(
        backgroundColor: SpottoColors.sand,
        leading: IconButton(tooltip: 'Close', icon: const Icon(Icons.close), onPressed: () => Navigator.of(context).pop()),
        title: Text(widget.place.name, maxLines: 1, overflow: TextOverflow.ellipsis),
      ),
      body: SafeArea(
        child: Column(
          children: [
            Expanded(
              child: ListView(
                padding: const EdgeInsets.fromLTRB(20, 8, 20, 20),
                children: [
                  // Overall rating
                  Row(
                    mainAxisAlignment: MainAxisAlignment.center,
                    children: [
                      for (var i = 1; i <= 5; i++)
                        IconButton(
                          key: Key('composer_star_$i'),
                          tooltip: '$i ${i == 1 ? 'star' : 'stars'}',
                          onPressed: () => setState(() => _rating = i),
                          icon: Icon(
                            i <= _rating ? Icons.star_rounded : Icons.star_outline_rounded,
                            size: 44,
                            color: i <= _rating ? SpottoColors.sun : SpottoColors.muted,
                          ),
                        ),
                    ],
                  ),
                  Center(
                    child: Text(
                      _ratingWords[_rating],
                      key: const Key('composer_rating_word'),
                      style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800),
                    ),
                  ),
                  const SizedBox(height: 22),

                  // Review text
                  TextField(
                    key: const Key('composer_text'),
                    controller: _textController,
                    minLines: 4,
                    maxLines: 8,
                    maxLength: 2000,
                    textCapitalization: TextCapitalization.sentences,
                    decoration: InputDecoration(
                      hintText: 'Share details of your own experience at this place',
                      filled: true,
                      fillColor: Colors.white,
                      border: OutlineInputBorder(borderRadius: BorderRadius.circular(14)),
                    ),
                  ),
                  const SizedBox(height: 8),

                  // Photos
                  Wrap(
                    spacing: 8,
                    runSpacing: 8,
                    children: [
                      for (var i = 0; i < _photos.length; i++)
                        Stack(
                          children: [
                            ClipRRect(
                              borderRadius: BorderRadius.circular(12),
                              child: Image.memory(_photos[i].bytes, width: 72, height: 72, fit: BoxFit.cover),
                            ),
                            Positioned(
                              right: 2,
                              top: 2,
                              child: PressScale(
                                onTap: () => setState(() => _photos.removeAt(i)),
                                child: Container(
                                  decoration: const BoxDecoration(color: Colors.black54, shape: BoxShape.circle),
                                  padding: const EdgeInsets.all(3),
                                  child: const Icon(Icons.close, size: 12, color: Colors.white),
                                ),
                              ),
                            ),
                          ],
                        ),
                      if (_photos.length < kMaxPhotosPerUpload)
                        OutlinedButton.icon(
                          key: const Key('composer_add_photo'),
                          onPressed: _pickPhoto,
                          icon: const Icon(Icons.add_a_photo_outlined, size: 18),
                          label: const Text('Add photos'),
                        ),
                    ],
                  ),

                  // Optional detail ratings
                  if (dimensions.isNotEmpty) ...[
                    const SizedBox(height: 24),
                    Text('Tell us more (optional)', style: text.titleSmall?.copyWith(fontWeight: FontWeight.w800)),
                    const SizedBox(height: 8),
                    for (final dim in dimensions)
                      Padding(
                        padding: const EdgeInsets.symmetric(vertical: 4),
                        child: Row(
                          children: [
                            Icon(dim.icon, size: 18, color: SpottoColors.muted),
                            const SizedBox(width: 8),
                            Expanded(child: Text(dim.label, style: text.bodyMedium)),
                            for (var i = 1; i <= 5; i++)
                              GestureDetector(
                                behavior: HitTestBehavior.opaque,
                                onTap: () => setState(() {
                                  if (_subRatings[dim.id] == i) {
                                    _subRatings.remove(dim.id);
                                  } else {
                                    _subRatings[dim.id] = i;
                                  }
                                }),
                                child: Padding(
                                  padding: const EdgeInsets.all(3),
                                  child: Icon(
                                    i <= (_subRatings[dim.id] ?? 0) ? Icons.star_rounded : Icons.star_outline_rounded,
                                    color: i <= (_subRatings[dim.id] ?? 0) ? SpottoColors.sun : SpottoColors.muted,
                                    size: 24,
                                  ),
                                ),
                              ),
                          ],
                        ),
                      ),
                  ],
                ],
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(20, 8, 20, 12),
              child: SizedBox(
                width: double.infinity,
                height: 50,
                child: FilledButton(
                  key: const Key('composer_post'),
                  onPressed: _submitting ? null : _submit,
                  child: Text(_submitting ? 'Posting…' : 'Post'),
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Every review for a place, newest first.
class _AllReviewsPage extends ConsumerWidget {
  final Place place;
  final ValueChanged<Review> onReport;
  const _AllReviewsPage({required this.place, required this.onReport});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final reviews = ref.watch(placeReviewsProvider(place.id)).value ?? const <Review>[];
    return Scaffold(
      backgroundColor: SpottoColors.sand,
      appBar: AppBar(backgroundColor: SpottoColors.sand, title: Text(place.name)),
      body: ListView.separated(
        padding: const EdgeInsets.all(20),
        itemCount: reviews.length + 1,
        separatorBuilder: (_, _) => const Divider(height: 28, color: SpottoColors.line),
        itemBuilder: (context, i) => i == 0
            ? _RatingSummary(reviews: reviews)
            : _ReviewTile(review: reviews[i - 1], onReport: () => onReport(reviews[i - 1])),
      ),
    );
  }
}

class _SubRatingsBreakdown extends StatelessWidget {
  final List<PlaceSubRating> subRatings;
  const _SubRatingsBreakdown({required this.subRatings});

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Container(
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: SpottoColors.sand,
        borderRadius: BorderRadius.circular(16),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (var i = 0; i < subRatings.length; i++) ...[
            if (i > 0) const SizedBox(height: 8),
            Row(
              children: [
                SizedBox(
                  width: 96,
                  child: Text(
                    subRatingLabel(subRatings[i].dimension),
                    style: text.labelMedium?.copyWith(fontWeight: FontWeight.w700),
                    overflow: TextOverflow.ellipsis,
                  ),
                ),
                Expanded(
                  child: ClipRRect(
                    borderRadius: BorderRadius.circular(4),
                    child: LinearProgressIndicator(
                      value: (subRatings[i].avg / 5.0).clamp(0.0, 1.0),
                      minHeight: 7,
                      backgroundColor: SpottoColors.ink.withValues(alpha: 0.08),
                      valueColor: const AlwaysStoppedAnimation<Color>(SpottoColors.accent),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                Text(
                  subRatings[i].avg.toStringAsFixed(1),
                  style: text.labelMedium?.copyWith(fontWeight: FontWeight.w800),
                ),
              ],
            ),
          ],
        ],
      ),
    );
  }
}

/// One review, Google Maps style: avatar, name, stars and age, then the
/// text (folded after a few lines), detail ratings and photos.
class _ReviewTile extends StatefulWidget {
  final Review review;
  final VoidCallback? onReport;
  const _ReviewTile({required this.review, this.onReport});

  @override
  State<_ReviewTile> createState() => _ReviewTileState();
}

class _ReviewTileState extends State<_ReviewTile> {
  bool _expanded = false;

  @override
  Widget build(BuildContext context) {
    final review = widget.review;
    final text = Theme.of(context).textTheme;
    final name = (review.travellerName ?? '').trim().isEmpty ? 'Guest' : review.travellerName!.trim();
    final age = _timeAgo(review.createdAt);
    final long = review.text.length > 220;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            CircleAvatar(
              radius: 17,
              backgroundColor: SpottoColors.accentTint,
              child: Text(
                name.characters.first.toUpperCase(),
                style: const TextStyle(fontWeight: FontWeight.w800, color: SpottoColors.accent),
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Text(
                name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: text.bodyMedium?.copyWith(fontWeight: FontWeight.w800),
              ),
            ),
            if (widget.onReport != null)
              IconButton(
                tooltip: 'Report review',
                visualDensity: VisualDensity.compact,
                onPressed: widget.onReport,
                icon: const Icon(Icons.more_vert, size: 18, color: SpottoColors.muted),
              ),
          ],
        ),
        const SizedBox(height: 6),
        Row(
          children: [
            _Stars(value: review.rating.toDouble(), size: 15),
            if (age.isNotEmpty) ...[
              const SizedBox(width: 8),
              Text(age, style: text.labelSmall?.copyWith(color: SpottoColors.muted)),
            ],
          ],
        ),
        if (review.text.isNotEmpty) ...[
          const SizedBox(height: 6),
          Text(
            review.text,
            maxLines: _expanded ? null : 4,
            overflow: _expanded ? TextOverflow.visible : TextOverflow.ellipsis,
            style: text.bodyMedium,
          ),
          if (long && !_expanded)
            GestureDetector(
              onTap: () => setState(() => _expanded = true),
              child: Padding(
                padding: const EdgeInsets.only(top: 2),
                child: Text('More',
                    style: text.bodySmall?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.accent)),
              ),
            ),
        ],
        if (review.subRatings.isNotEmpty) ...[
          const SizedBox(height: 8),
          Wrap(
            spacing: 6,
            runSpacing: 4,
            children: [
              for (final entry in review.subRatings.entries)
                Container(
                  padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
                  decoration: BoxDecoration(color: SpottoColors.sand, borderRadius: BorderRadius.circular(8)),
                  child: Text(
                    '${subRatingLabel(entry.key)} ${entry.value}/5',
                    style: text.labelSmall?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w700),
                  ),
                ),
            ],
          ),
        ],
        if (review.photos.isNotEmpty) ...[
          const SizedBox(height: 8),
          Builder(
            builder: (context) {
              // The grid shows the small thumbnail derivative (falling back
              // to the full image for photos uploaded before thumbnails
              // existed); the full-screen viewer always uses the original.
              final fullUrls = [for (final p in review.photos) resolveMediaUrl(p.url)];
              final thumbUrls = [
                for (final p in review.photos) resolveMediaUrl(p.thumbUrl.isNotEmpty ? p.thumbUrl : p.url),
              ];
              return SizedBox(
                height: 96,
                child: ListView(
                  scrollDirection: Axis.horizontal,
                  children: [
                    for (final (i, url) in thumbUrls.indexed)
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: GestureDetector(
                          onTap: () => showDialog<void>(
                            context: context,
                            builder: (_) => _PhotoViewerDialog(urls: fullUrls, initialIndex: i),
                          ),
                          child: ProgressiveImage(
                            url: url,
                            microThumb: review.photos[i].microThumb,
                            width: 96,
                            height: 96,
                            fit: BoxFit.cover,
                            borderRadius: BorderRadius.circular(12),
                            errorBuilder: (_) => Container(width: 96, height: 96, color: SpottoColors.sand),
                          ),
                        ),
                      ),
                  ],
                ),
              );
            },
          ),
        ],
      ],
    );
  }
}

/// Short relative-time label for a photo's createdAt — no existing helper
/// in this file to reuse, and simple enough not to warrant pulling in intl
/// just for this. Falls back to the ISO string's date slice once it's old
/// enough that "40d ago" stops being a useful unit.
String _timeAgo(String iso) {
  final parsed = DateTime.tryParse(iso);
  if (parsed == null) return '';
  final diff = DateTime.now().toUtc().difference(parsed.toUtc());
  if (diff.inMinutes < 1) return 'Just now';
  if (diff.inMinutes < 60) return '${diff.inMinutes}m ago';
  if (diff.inHours < 24) return '${diff.inHours}h ago';
  if (diff.inDays < 7) return '${diff.inDays}d ago';
  if (diff.inDays < 30) return '${(diff.inDays / 7).floor()}w ago';
  return iso.length >= 10 ? iso.substring(0, 10) : iso;
}

/// The tappable "add a photo" tile shared by the empty state and the grid —
/// sizes to whatever its parent gives it (a fixed SizedBox in the empty
/// state, a GridView cell otherwise).
class _AddPhotoTile extends StatelessWidget {
  final bool uploading;
  final VoidCallback onTap;
  const _AddPhotoTile({required this.uploading, required this.onTap});

  @override
  Widget build(BuildContext context) {
    return PressScale(
      onTap: uploading ? null : onTap,
      child: Container(
        decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(14)),
        child: Center(
          child: uploading
              ? const SizedBox(
                  width: 20,
                  height: 20,
                  child: CircularProgressIndicator(strokeWidth: 2.5, color: SpottoColors.accent),
                )
              : const Icon(Icons.add_a_photo_outlined, color: SpottoColors.accent, size: 24),
        ),
      ),
    );
  }
}

/// Traveller-contributed photos for a spot: a grid of uploaded photos (so
/// nothing's hidden off-screen the way a horizontal strip could) plus an
/// "Add" tile that picks and uploads to R2 (role contrib). Each photo shows
/// a relative "posted X ago" label, and carries a delete control when it's
/// one the signed-in traveller posted themselves.
class _TravellerPhotos extends ConsumerStatefulWidget {
  final Place place;
  const _TravellerPhotos({required this.place});

  @override
  ConsumerState<_TravellerPhotos> createState() => _TravellerPhotosState();
}

class _TravellerPhotosState extends ConsumerState<_TravellerPhotos> {
  bool _uploading = false;
  String? _deletingId;

  Future<void> _add() async {
    if (_uploading) return;
    final current = ref.read(placePhotosProvider(widget.place.id)).value ?? const <PlacePhoto>[];
    final remaining = kMaxPhotosPerUpload - current.length;
    if (remaining <= 0) return;
    final files = await ImagePicker().pickMultiImage(maxWidth: 1600, imageQuality: 85, limit: remaining);
    if (files.isEmpty) return;
    setState(() => _uploading = true);
    var anyRejected = false;
    var anyFailed = false;
    try {
      for (final file in files) {
        final contentType = mimeForUpload(file.mimeType, file.name);
        if (contentType == null) {
          anyRejected = true;
          continue;
        }
        try {
          final bytes = await file.readAsBytes();
          await ref
              .read(uploadServiceProvider)
              .upload(
                bytes: bytes,
                contentType: contentType,
                ownerType: 'place',
                ownerId: widget.place.id,
                role: 'contrib',
              );
        } catch (e, st) {
          logFailure('photos: upload place photo (place=${widget.place.id})', e, stack: st);
          anyFailed = true;
        }
      }
      ref.invalidate(placePhotosProvider(widget.place.id));
    } finally {
      if (mounted) setState(() => _uploading = false);
    }
    if (anyRejected) _snack('Unsupported image type.');
    if (anyFailed) _snack("Some photos didn't upload. Please try again.");
  }

  Future<void> _delete(PlacePhoto photo) async {
    if (_deletingId != null) return;
    setState(() => _deletingId = photo.id);
    try {
      await ref.read(uploadServiceProvider).delete(photo.id);
      ref.invalidate(placePhotosProvider(widget.place.id));
    } catch (e) {
      _snack(ApiClient.errorMessage(e));
    } finally {
      if (mounted) setState(() => _deletingId = null);
    }
  }

  void _snack(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(message)));
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final photos = ref.watch(placePhotosProvider(widget.place.id)).value ?? const <PlacePhoto>[];
    final urls = [for (final p in photos) resolveMediaUrl(p.url)];
    // Grid tiles load the small thumbnail (falling back to the full image
    // for photos uploaded before thumbnails existed); the full-screen
    // viewer always opens the full-resolution `urls` above.
    final thumbUrls = [for (final p in photos) resolveMediaUrl(p.thumbUrl.isNotEmpty ? p.thumbUrl : p.url)];
    final myId = ref.watch(meProvider)?['id'] as String?;
    final canAddMore = photos.length < kMaxPhotosPerUpload;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Guest photos', style: text.titleMedium),
        const SizedBox(height: 8),
        if (photos.isEmpty)
          Row(
            children: [
              SizedBox(
                width: 84,
                height: 84,
                child: _AddPhotoTile(uploading: _uploading, onTap: _add),
              ),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  'No photos yet — be the first to share one.',
                  style: text.bodySmall?.copyWith(color: SpottoColors.muted),
                ),
              ),
            ],
          )
        else
          GridView.builder(
            shrinkWrap: true,
            physics: const NeverScrollableScrollPhysics(),
            itemCount: photos.length + (canAddMore ? 1 : 0),
            gridDelegate: const SliverGridDelegateWithFixedCrossAxisCount(
              crossAxisCount: 3,
              crossAxisSpacing: 8,
              mainAxisSpacing: 8,
              childAspectRatio: 1,
            ),
            itemBuilder: (context, index) {
              if (canAddMore && index == 0) {
                return _AddPhotoTile(uploading: _uploading, onTap: _add);
              }
              final i = canAddMore ? index - 1 : index;
              final photo = photos[i];
              final isMine = myId != null && myId.isNotEmpty && photo.uploadedBy == myId;
              return GestureDetector(
                onTap: () => showDialog<void>(
                  context: context,
                  builder: (_) => _PhotoViewerDialog(urls: urls, initialIndex: i),
                ),
                child: Stack(
                  children: [
                    Positioned.fill(
                      child: ProgressiveImage(
                        url: thumbUrls[i],
                        microThumb: photo.microThumb,
                        fit: BoxFit.cover,
                        borderRadius: BorderRadius.circular(14),
                        errorBuilder: (_) => Container(color: SpottoColors.sand),
                      ),
                    ),
                    if (_timeAgo(photo.createdAt).isNotEmpty)
                      Positioned(
                        left: 4,
                        bottom: 4,
                        child: Container(
                          padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
                          decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(6)),
                          child: Text(
                            _timeAgo(photo.createdAt),
                            style: const TextStyle(color: Colors.white, fontSize: 9, fontWeight: FontWeight.w700),
                          ),
                        ),
                      ),
                    if (isMine)
                      Positioned(
                        right: 4,
                        top: 4,
                        child: GestureDetector(
                          onTap: () => _delete(photo),
                          child: Container(
                            padding: const EdgeInsets.all(3),
                            decoration: const BoxDecoration(color: Colors.black54, shape: BoxShape.circle),
                            child: _deletingId == photo.id
                                ? const SizedBox(
                                    width: 12,
                                    height: 12,
                                    child: CircularProgressIndicator(strokeWidth: 1.5, color: Colors.white),
                                  )
                                : const Icon(Icons.close, size: 14, color: Colors.white),
                          ),
                        ),
                      )
                    else
                      Positioned(
                        right: 4,
                        top: 4,
                        child: GestureDetector(
                          onTap: () => _showReportSheet(
                            context,
                            ref,
                            targetType: 'photo',
                            targetId: photo.id,
                            placeId: widget.place.id,
                            title: 'photo',
                          ),
                          child: Container(
                            padding: const EdgeInsets.all(3),
                            decoration: const BoxDecoration(color: Colors.black54, shape: BoxShape.circle),
                            child: const Icon(Icons.flag_outlined, size: 12, color: Colors.white),
                          ),
                        ),
                      ),
                  ],
                ),
              );
            },
          ),
      ],
    );
  }
}

/// Fallback icon tile shown for a menu item that has no uploaded photo.
class _MenuIconTile extends StatelessWidget {
  final String icon;
  const _MenuIconTile({required this.icon});

  @override
  Widget build(BuildContext context) {
    return Container(
      width: 40,
      height: 40,
      decoration: BoxDecoration(color: SpottoColors.accentTint, borderRadius: BorderRadius.circular(12)),
      child: Icon(spottoIcon(icon), size: 20, color: SpottoColors.accent),
    );
  }
}

/// A photo the traveller picked for a review, held in memory (with its MIME
/// type) until the review is posted and the bytes are uploaded to R2.
class _PickedImage {
  final Uint8List bytes;
  final String contentType;
  const _PickedImage(this.bytes, this.contentType);
}

/// Plays a vendor's promo video (an R2 URL) in-app in a dialog.
class _PromoVideoDialog extends StatefulWidget {
  final String url;
  const _PromoVideoDialog({required this.url});

  @override
  State<_PromoVideoDialog> createState() => _PromoVideoDialogState();
}

class _PromoVideoDialogState extends State<_PromoVideoDialog> {
  late final VideoPlayerController _controller;
  bool _ready = false;
  bool _failed = false;

  @override
  void initState() {
    super.initState();
    _controller = VideoPlayerController.networkUrl(Uri.parse(widget.url))
      ..initialize()
          .then((_) {
            if (!mounted) return;
            setState(() => _ready = true);
            _controller.play();
          })
          .catchError((Object e) {
            debugPrint('media: video failed to load: ${describeError(e)}');
            if (mounted) setState(() => _failed = true);
          });
    _controller.addListener(() {
      if (mounted) setState(() {});
    });
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Dialog(
      backgroundColor: Colors.black,
      insetPadding: const EdgeInsets.all(16),
      child: Stack(
        alignment: Alignment.center,
        children: [
          if (_failed)
            const Padding(
              padding: EdgeInsets.all(40),
              child: Text("Couldn't play this video.", style: TextStyle(color: Colors.white)),
            )
          else if (_ready)
            AspectRatio(
              aspectRatio: _controller.value.aspectRatio == 0 ? 16 / 9 : _controller.value.aspectRatio,
              child: GestureDetector(
                onTap: () => setState(() => _controller.value.isPlaying ? _controller.pause() : _controller.play()),
                child: Stack(
                  alignment: Alignment.center,
                  children: [
                    VideoPlayer(_controller),
                    if (!_controller.value.isPlaying)
                      const Icon(Icons.play_circle_fill, color: Colors.white70, size: 56),
                  ],
                ),
              ),
            )
          else
            const Padding(
              padding: EdgeInsets.all(40),
              child: CircularProgressIndicator(color: Colors.white),
            ),
          Positioned(
            right: 4,
            top: 4,
            child: IconButton(
              tooltip: 'Close',
              icon: const Icon(Icons.close, color: Colors.white),
              onPressed: () => Navigator.of(context).pop(),
            ),
          ),
        ],
      ),
    );
  }
}

/// Full-screen swipeable photo viewer — opened by tapping any thumbnail in
/// a review's or a spot's traveller-contributed photo strip. Same full-
/// screen Dialog shape as _PromoVideoDialog above (black background, close
/// button top-right), with a PageView of photos in place of a single video
/// plus a page counter since there's more than one photo to swipe through.
class _PhotoViewerDialog extends StatefulWidget {
  final List<String> urls;
  final int initialIndex;
  const _PhotoViewerDialog({required this.urls, required this.initialIndex});

  @override
  State<_PhotoViewerDialog> createState() => _PhotoViewerDialogState();
}

class _PhotoViewerDialogState extends State<_PhotoViewerDialog> {
  late final PageController _controller;
  late int _index;
  double _dragOffset = 0;

  @override
  void initState() {
    super.initState();
    _index = widget.initialIndex;
    _controller = PageController(initialPage: widget.initialIndex);
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _onDragEnd(DragEndDetails details) {
    final flungFast = (details.primaryVelocity ?? 0).abs() > 800;
    if (_dragOffset.abs() > 120 || flungFast) {
      Navigator.of(context).pop();
    } else {
      setState(() => _dragOffset = 0);
    }
  }

  @override
  Widget build(BuildContext context) {
    final size = MediaQuery.of(context).size;
    // Fades the backdrop out as the photo is dragged down, so the dismiss
    // gesture reads as "pulling the photo away" rather than a hard cut.
    final dragProgress = (_dragOffset.abs() / 400).clamp(0.0, 1.0);
    return GestureDetector(
      onVerticalDragUpdate: (details) => setState(() => _dragOffset += details.delta.dy),
      onVerticalDragEnd: _onDragEnd,
      child: Dialog(
        backgroundColor: Colors.black.withValues(alpha: 1 - dragProgress * 0.7),
        insetPadding: EdgeInsets.zero,
        child: Transform.translate(
          offset: Offset(0, _dragOffset),
          child: SizedBox(
            width: size.width,
            height: size.height,
            child: Stack(
              alignment: Alignment.center,
              children: [
                PageView.builder(
                  controller: _controller,
                  itemCount: widget.urls.length,
                  onPageChanged: (i) => setState(() => _index = i),
                  itemBuilder: (_, i) => InteractiveViewer(
                    child: Center(
                      child: Image.network(
                        widget.urls[i],
                        fit: BoxFit.contain,
                        errorBuilder: (_, _, _) =>
                            const Text("Couldn't load this photo.", style: TextStyle(color: Colors.white)),
                        loadingBuilder: (_, child, progress) =>
                            progress == null ? child : const CircularProgressIndicator(color: Colors.white),
                      ),
                    ),
                  ),
                ),
                if (widget.urls.length > 1)
                  Positioned(
                    bottom: 24,
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
                      decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(20)),
                      child: Text(
                        '${_index + 1} / ${widget.urls.length}',
                        style: const TextStyle(color: Colors.white, fontSize: 12, fontWeight: FontWeight.w700),
                      ),
                    ),
                  ),
                Positioned(
                  right: 4,
                  top: 4,
                  child: IconButton(
                    tooltip: 'Close',
                    icon: const Icon(Icons.close, color: Colors.white),
                    onPressed: () => Navigator.of(context).pop(),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

Future<void> _showReportSheet(
  BuildContext context,
  WidgetRef ref, {
  required String targetType,
  required String targetId,
  String placeId = '',
  required String title,
}) async {
  const reasons = [
    ('wrong_info', 'Wrong information'),
    ('closed', 'Permanently closed'),
    ('inappropriate', 'Inappropriate content'),
    ('spam', 'Spam or misleading'),
  ];
  var selected = 'wrong_info';
  final detailsCtrl = TextEditingController();
  var sending = false;

  await showModalBottomSheet<void>(
    context: context,
    isScrollControlled: true,
    showDragHandle: true,
    builder: (ctx) => StatefulBuilder(
      builder: (ctx, setState) => Padding(
        padding: EdgeInsets.fromLTRB(20, 0, 20, MediaQuery.of(ctx).viewInsets.bottom + 24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text('Report $title', style: Theme.of(ctx).textTheme.titleMedium?.copyWith(fontWeight: FontWeight.w800)),
            const SizedBox(height: 10),
            for (final (code, label) in reasons)
              RadioListTile<String>(
                dense: true,
                contentPadding: EdgeInsets.zero,
                value: code,
                groupValue: selected,
                title: Text(label),
                onChanged: sending ? null : (v) => setState(() => selected = v ?? selected),
              ),
            TextField(
              controller: detailsCtrl,
              maxLines: 2,
              maxLength: 500,
              decoration: const InputDecoration(
                hintText: 'Optional details…',
                border: OutlineInputBorder(),
              ),
            ),
            const SizedBox(height: 10),
            SizedBox(
              width: double.infinity,
              child: FilledButton(
                onPressed: sending
                    ? null
                    : () async {
                        setState(() => sending = true);
                        try {
                          await submitContentReport(
                            ref,
                            targetType: targetType,
                            targetId: targetId,
                            placeId: placeId,
                            reason: selected,
                            details: detailsCtrl.text,
                          );
                          if (ctx.mounted) Navigator.pop(ctx);
                          if (context.mounted) {
                            ScaffoldMessenger.of(context).showSnackBar(
                              const SnackBar(content: Text('Thanks — your report has been submitted.')),
                            );
                          }
                        } catch (e, st) {
                          logFailure('reports: send content report ($targetType $targetId)', e, stack: st);
                          setState(() => sending = false);
                          if (context.mounted) {
                            ScaffoldMessenger.of(context).showSnackBar(
                              SnackBar(content: Text("Couldn't send your report. ${userMessage(e)}")),
                            );
                          }
                        }
                      },
                child: Text(sending ? 'Submitting…' : 'Submit report'),
              ),
            ),
          ],
        ),
      ),
    ),
  );
  detailsCtrl.dispose();
}

/// "Audio guides & stories" about this place, when any are published.
class _PlaceGuides extends ConsumerWidget {
  const _PlaceGuides({required this.place});
  final Place place;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final items = ref.watch(placeStoriesProvider(place.id)).value ?? const [];
    if (items.isEmpty) return const SizedBox.shrink();
    return Padding(
      key: const Key('place_guides'),
      padding: const EdgeInsets.only(top: 18),
      child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
        Text('Audio guides & stories', style: Theme.of(context).textTheme.titleMedium),
        const SizedBox(height: 4),
        for (final item in items.take(5))
          StoryResultRow(
            item: item,
            onTap: () => GoRouter.of(context).push('/story/${Uri.encodeComponent(item.id)}'),
          ),
      ]),
    );
  }
}
