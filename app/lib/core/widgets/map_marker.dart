// Marker-icon widgets (places, traveler avatars, location dot, callout banners),
// rasterized to bitmaps for google_maps_flutter via core/widgets/marker_bitmap.dart.

import 'package:flutter/material.dart';
import '../theme/palette.dart';

/// The words drawn into a sponsored map pin. They match the "Sponsored"
/// label on the ad tile (features/traveller/ads/ad_tile.dart); the compact
/// round pin only has room for "Ad". A paid pin is never shown unlabelled
/// (product scope 19.4, build spec section 8).
const kSponsoredPinLabel = 'Sponsored';
const kSponsoredPinShortLabel = 'Ad';

/// The small gold "Ad" / "Sponsored" pill drawn on sponsored pins.
class SponsoredPinBadge extends StatelessWidget {
  const SponsoredPinBadge({super.key, this.label = kSponsoredPinShortLabel});
  final String label;

  @override
  Widget build(BuildContext context) {
    return Container(
      key: const Key('sponsored_pin_label'),
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
      decoration: BoxDecoration(
        color: const Color(0xFF103D3A),
        borderRadius: BorderRadius.circular(5),
        border: Border.all(color: const Color(0xFFFFB300), width: 1.2),
      ),
      child: Text(
        label,
        style: const TextStyle(
          fontSize: 8.5,
          height: 1.1,
          fontWeight: FontWeight.w800,
          color: Colors.white,
          letterSpacing: 0.2,
        ),
      ),
    );
  }
}

/// Spot Popup Banner Callout — renders spots as a sleek small banner
/// (icon/logo circle on the left + spot name text) with indicators for
/// deals, user favorites, and trip calendar stops.
class SpotBannerMarker extends StatelessWidget {
  final String name;
  final Color color;
  final IconData icon;
  final bool hasDeal;
  final bool isFavorite;
  final bool inTripCalendar;
  final bool matchesInterest;
  final bool emphasized;
  final bool isSponsoredMatch;

  const SpotBannerMarker({
    super.key,
    required this.name,
    required this.color,
    required this.icon,
    this.hasDeal = false,
    this.isFavorite = false,
    this.inTripCalendar = false,
    this.matchesInterest = false,
    this.emphasized = true,
    this.isSponsoredMatch = false,
  });

  @override
  Widget build(BuildContext context) {
    final isHighPriority = matchesInterest || isFavorite || inTripCalendar || isSponsoredMatch;
    final opacity = emphasized || isHighPriority ? 1.0 : 0.65;
    final borderColor = isSponsoredMatch
        ? const Color(0xFFFFB300)
        : (inTripCalendar
            ? SpottoColors.accent
            : (isFavorite
                ? Colors.pinkAccent
                : (isHighPriority ? color : Colors.white)));

    return Opacity(
      opacity: opacity,
      child: Container(
        padding: const EdgeInsets.fromLTRB(4, 4, 10, 4),
        decoration: BoxDecoration(
          color: isSponsoredMatch ? const Color(0xFFFFFDF5) : Colors.white,
          borderRadius: BorderRadius.circular(20),
          border: Border.all(
            color: borderColor,
            width: isSponsoredMatch ? 2.5 : (isHighPriority ? 2.0 : 1.5),
          ),
          boxShadow: [
            if (isSponsoredMatch)
              const BoxShadow(
                color: Color(0x66FFB300),
                blurRadius: 14,
                spreadRadius: 2,
                offset: Offset(0, 3),
              )
            else
              const BoxShadow(
                color: Color(0x2E000000),
                blurRadius: 8,
                offset: Offset(0, 3),
              ),
          ],
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            // Icon/logo circle
            Stack(
              alignment: Alignment.center,
              clipBehavior: Clip.none,
              children: [
                Container(
                  width: 28,
                  height: 28,
                  decoration: BoxDecoration(
                    color: isSponsoredMatch ? const Color(0xFFFFB300) : color,
                    shape: BoxShape.circle,
                  ),
                  child: Icon(
                    isSponsoredMatch ? Icons.auto_awesome : icon,
                    color: Colors.white,
                    size: 15,
                  ),
                ),
                if (hasDeal && !isSponsoredMatch)
                  Positioned(
                    top: -2,
                    right: -2,
                    child: Container(
                      width: 10,
                      height: 10,
                      decoration: BoxDecoration(
                        color: const Color(0xFFF6B81E),
                        shape: BoxShape.circle,
                        border: Border.all(color: Colors.white, width: 1.5),
                      ),
                    ),
                  ),
              ],
            ),
            const SizedBox(width: 6),
            // Spot Name text
            Flexible(
              child: Text(
                name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 11.5,
                  fontWeight:
                      isHighPriority ? FontWeight.w800 : FontWeight.w600,
                  color: SpottoColors.ink,
                ),
              ),
            ),
            if (isSponsoredMatch) ...[
              const SizedBox(width: 5),
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
                decoration: BoxDecoration(
                  color: const Color(0xFFFFB300),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: const Text(
                  kSponsoredPinLabel,
                  key: Key('sponsored_pin_label'),
                  style: TextStyle(
                    fontSize: 8.5,
                    fontWeight: FontWeight.w800,
                    color: Colors.white,
                    letterSpacing: 0.2,
                  ),
                ),
              ),
            ] else if (inTripCalendar) ...[
              const SizedBox(width: 4),
              const Icon(Icons.calendar_today_rounded,
                  size: 11, color: SpottoColors.accent),
            ] else if (isFavorite) ...[
              const SizedBox(width: 4),
              const Icon(Icons.favorite, size: 11, color: Colors.pinkAccent),
            ],
          ],
        ),
      ),
    );
  }
}

class PlacePinMarker extends StatelessWidget {
  final Color color;
  final IconData icon;
  final bool hasDeal;
  final bool emphasized;
  // Small badge showing the place's current live vibe reading (the
  // category's primary relevant dimension — see relevantVibeDimensions),
  // null when there's no real sample yet so an unrated place shows no
  // badge rather than implying data that doesn't exist.
  final IconData? vibeIcon;

  /// A paid pin: gets the "Ad" badge drawn into the bitmap.
  final bool isSponsored;

  /// Spotlights: a pulsing halo behind the pin for a place with a live
  /// offer ([hasDeal]) or music on tonight ([music]). The map swaps
  /// [frame] 0..2 to animate it; markers are bitmaps, so each frame is one.
  final bool music;
  final int frame;

  const PlacePinMarker({
    super.key,
    required this.color,
    required this.icon,
    required this.hasDeal,
    required this.emphasized,
    this.vibeIcon,
    this.isSponsored = false,
    this.music = false,
    this.frame = 1,
  });

  static const _dealGlow = Color(0xFFF6B81E);
  static const _musicGlow = Color(0xFF7C5CFF);

  @override
  Widget build(BuildContext context) {
    final spotlight = hasDeal || music;
    final size = emphasized || spotlight ? 42.0 : 36.0;
    final glow = music ? _musicGlow : _dealGlow;
    // Halo grows and fades across the three frames, like a ripple.
    final spread = 5.0 + frame * 5.0;
    return Opacity(
      opacity: emphasized || spotlight ? 1.0 : 0.55,
      child: Stack(
        alignment: Alignment.center,
        clipBehavior: Clip.none,
        children: [
          if (spotlight)
            Positioned(
              left: -spread,
              top: -spread,
              right: -spread,
              bottom: -spread,
              child: DecoratedBox(
                decoration: BoxDecoration(
                  shape: BoxShape.circle,
                  color: glow.withValues(alpha: 0.34 - frame * 0.09),
                  border: Border.all(color: glow.withValues(alpha: 0.75 - frame * 0.2), width: 2),
                ),
              ),
            ),
          Container(
            width: size,
            height: size,
            decoration: BoxDecoration(
              color: color,
              shape: BoxShape.circle,
              border: Border.all(color: Colors.white, width: 2.5),
              boxShadow: const [
                BoxShadow(
                  color: Color(0x33000000),
                  blurRadius: 6,
                  offset: Offset(0, 3),
                ),
              ],
            ),
            child: Icon(icon, color: Colors.white, size: size * 0.48),
          ),
          if (hasDeal)
            Positioned(
              top: -4,
              right: -4,
              child: Container(
                width: 19,
                height: 19,
                alignment: Alignment.center,
                decoration: BoxDecoration(
                  color: _dealGlow,
                  shape: BoxShape.circle,
                  border: Border.all(color: Colors.white, width: 2),
                ),
                child: const Icon(Icons.percent_rounded, size: 11, color: Colors.white),
              ),
            ),
          if (music)
            Positioned(
              // The note bobs with the halo.
              top: -5.0 - frame * 2.0,
              left: -4,
              child: Container(
                width: 19,
                height: 19,
                alignment: Alignment.center,
                decoration: BoxDecoration(
                  color: _musicGlow,
                  shape: BoxShape.circle,
                  border: Border.all(color: Colors.white, width: 2),
                ),
                child: const Icon(Icons.music_note_rounded, size: 12, color: Colors.white),
              ),
            ),
          if (vibeIcon != null)
            Positioned(
              bottom: -1,
              right: -1,
              child: Container(
                width: 16,
                height: 16,
                alignment: Alignment.center,
                decoration: BoxDecoration(
                  color: Colors.white,
                  shape: BoxShape.circle,
                  border: Border.all(color: color, width: 1.5),
                ),
                child: Icon(vibeIcon, size: 9, color: color),
              ),
            ),
          if (isSponsored)
            const Positioned(
              bottom: -4,
              left: -6,
              child: SponsoredPinBadge(),
            ),
        ],
      ),
    );
  }
}

class AvatarPinMarker extends StatelessWidget {
  final String initial;
  final Color color;

  const AvatarPinMarker({
    super.key,
    required this.initial,
    required this.color,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      width: 36,
      height: 36,
      alignment: Alignment.center,
      decoration: BoxDecoration(
        color: color,
        shape: BoxShape.circle,
        border: Border.all(color: Colors.white, width: 2.5),
        boxShadow: const [
          BoxShadow(
            color: Color(0x33000000),
            blurRadius: 6,
            offset: Offset(0, 3),
          ),
        ],
      ),
      child: Text(
        initial,
        style: const TextStyle(
          color: Colors.white,
          fontWeight: FontWeight.w800,
          fontSize: 14,
        ),
      ),
    );
  }
}

class CurrentLocationDot extends StatelessWidget {
  const CurrentLocationDot({super.key});

  @override
  Widget build(BuildContext context) {
    return Stack(
      alignment: Alignment.center,
      children: [
        Container(
          width: 26,
          height: 26,
          decoration: BoxDecoration(
            color: SpottoColors.accent.withValues(alpha: 0.25),
            shape: BoxShape.circle,
          ),
        ),
        Container(
          width: 14,
          height: 14,
          decoration: BoxDecoration(
            color: SpottoColors.accent,
            shape: BoxShape.circle,
            border: Border.all(color: Colors.white, width: 2.5),
            boxShadow: const [
              BoxShadow(
                color: Color(0x44000000),
                blurRadius: 4,
                offset: Offset(0, 2),
              ),
            ],
          ),
        ),
      ],
    );
  }
}

class GooglePlacePinMarker extends StatelessWidget {
  final String name;
  final String category;
  final VoidCallback onTap;

  const GooglePlacePinMarker({
    super.key,
    required this.name,
    required this.category,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    return GestureDetector(
      onTap: onTap,
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(16),
          border: Border.all(color: const Color(0xFF4285F4), width: 1.5),
          boxShadow: const [
            BoxShadow(
                color: Color(0x22000000), blurRadius: 6, offset: Offset(0, 2)),
          ],
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 18,
              height: 18,
              decoration: const BoxDecoration(
                color: Color(0xFF4285F4),
                shape: BoxShape.circle,
              ),
              child: const Icon(Icons.place_rounded,
                  color: Colors.white, size: 11),
            ),
            const SizedBox(width: 5),
            Flexible(
              child: Text(
                name,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: const TextStyle(
                    fontSize: 10.5,
                    fontWeight: FontWeight.w700,
                    color: SpottoColors.ink),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// A today's-plan match on the map: a pill with the match %, pointing down
/// at the spot. The best deal is gold and says so ("94% · Best deal").
class VibePinMarker extends StatelessWidget {
  final int percent;
  final bool bestDeal;

  /// "Best deal", in the app's language.
  final String bestDealLabel;

  /// The plan's separate sponsored slot: a gold-edged pill with the
  /// "Sponsored" label next to the %, never the plain ranked look.
  final bool sponsored;

  const VibePinMarker({
    super.key,
    required this.percent,
    this.bestDeal = false,
    this.bestDealLabel = 'Best deal',
    this.sponsored = false,
  });

  @override
  Widget build(BuildContext context) {
    final bg = bestDeal && !sponsored ? SpottoColors.sun : Colors.white;
    return Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Container(
          padding: EdgeInsets.fromLTRB(12, 6, sponsored ? 6 : 12, 6),
          decoration: BoxDecoration(
            color: bg,
            borderRadius: BorderRadius.circular(999),
            border: sponsored ? Border.all(color: const Color(0xFFFFB300), width: 2) : null,
            boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 6, offset: Offset(0, 2))],
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                bestDeal && !sponsored ? '$percent% · $bestDealLabel' : '$percent%',
                maxLines: 1,
                style: const TextStyle(fontSize: 14, fontWeight: FontWeight.w800, color: SpottoColors.ink),
              ),
              if (sponsored) ...[
                const SizedBox(width: 6),
                const SponsoredPinBadge(label: kSponsoredPinLabel),
              ],
            ],
          ),
        ),
        CustomPaint(size: const Size(12, 7), painter: _PinTailPainter(bg)),
      ],
    );
  }
}

class _PinTailPainter extends CustomPainter {
  final Color color;
  const _PinTailPainter(this.color);

  @override
  void paint(Canvas canvas, Size size) {
    final path = Path()
      ..moveTo(0, 0)
      ..lineTo(size.width, 0)
      ..lineTo(size.width / 2, size.height)
      ..close();
    canvas.drawPath(path, Paint()..color = color);
  }

  @override
  bool shouldRepaint(_PinTailPainter old) => old.color != color;
}
