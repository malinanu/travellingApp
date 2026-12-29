// Live Google photo for a spot that has no photo of its own yet.
//
// Google's Places terms don't let Spotto keep Google photos, so this asks
// the server for one only when the spot's card is open, shows it straight
// from Google's short-lived address and credits its author. Nothing goes to
// disk: Image.network keeps it in Flutter's memory cache only, and the
// image is dropped from that cache when the card closes. Map pins, lists
// and prefetching never call this.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:url_launcher/url_launcher.dart';

import '../../../core/widgets/illustration.dart';
import '../../../data/repositories/repositories.dart';

class GooglePhotoAuthor {
  final String name;
  final String uri;
  const GooglePhotoAuthor({required this.name, required this.uri});

  factory GooglePhotoAuthor.fromJson(Map<String, dynamic> j) =>
      GooglePhotoAuthor(name: (j['name'] as String?) ?? '', uri: (j['uri'] as String?) ?? '');
}

class GooglePlacePhoto {
  final String url;
  final List<GooglePhotoAuthor> authors;
  final String source;
  const GooglePlacePhoto({required this.url, required this.authors, required this.source});

  factory GooglePlacePhoto.fromJson(Map<String, dynamic> j) => GooglePlacePhoto(
        url: (j['url'] as String?) ?? '',
        authors: [
          for (final a in (j['authors'] as List? ?? const []))
            GooglePhotoAuthor.fromJson((a as Map).cast<String, dynamic>()),
        ].where((a) => a.name.isNotEmpty).toList(),
        source: (j['source'] as String?)?.isNotEmpty == true ? j['source'] as String : 'Google Maps',
      );
}

/// Asks the server for the spot's live Google photo. autoDispose, so the
/// answer is gone as soon as the card closes; null when there is none (no
/// Google place, the daily limit is reached, or the lookup failed).
final googlePlacePhotoProvider = FutureProvider.autoDispose.family<GooglePlacePhoto?, String>((ref, placeId) async {
  try {
    final res = await ref.read(apiProvider).dio.get('/places/$placeId/google-photo');
    final photo = GooglePlacePhoto.fromJson((res.data as Map).cast<String, dynamic>());
    final uri = Uri.tryParse(photo.url);
    return uri != null && uri.scheme == 'https' ? photo : null;
  } catch (_) {
    return null;
  }
});

/// The card header for a spot without its own photo: the live Google photo
/// with its credit, or [Illustration] while it loads and when there is none.
class GooglePlacePhotoHeader extends ConsumerStatefulWidget {
  final String placeId;
  final String illustrationKind;
  const GooglePlacePhotoHeader({super.key, required this.placeId, required this.illustrationKind});

  @override
  ConsumerState<GooglePlacePhotoHeader> createState() => _GooglePlacePhotoHeaderState();
}

class _GooglePlacePhotoHeaderState extends ConsumerState<GooglePlacePhotoHeader> {
  String? _shownUrl;

  @override
  void dispose() {
    // Keep nothing once the card closes.
    final url = _shownUrl;
    if (url != null) NetworkImage(url).evict();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final fallback = Illustration(kind: widget.illustrationKind);
    final photo = ref.watch(googlePlacePhotoProvider(widget.placeId)).value;
    if (photo == null) return fallback;
    _shownUrl = photo.url;
    return Stack(
      fit: StackFit.expand,
      children: [
        Image.network(
          photo.url,
          fit: BoxFit.cover,
          gaplessPlayback: true,
          errorBuilder: (_, _, _) => fallback,
          frameBuilder: (_, child, frame, sync) => sync || frame != null ? child : fallback,
        ),
        // Same bottom scrim as an uploaded cover, so the white name stays
        // readable.
        const DecoratedBox(
          decoration: BoxDecoration(
            gradient: LinearGradient(
              begin: Alignment.topCenter,
              end: Alignment.bottomCenter,
              colors: [Colors.transparent, Colors.black54],
            ),
          ),
        ),
        Positioned(top: 8, right: 8, child: GooglePhotoCredit(photo: photo)),
      ],
    );
  }
}

/// "Photo: (author) · Google Maps", as Google's terms ask. Tapping it opens
/// the author's Google Maps profile when Google gives one.
class GooglePhotoCredit extends StatelessWidget {
  final GooglePlacePhoto photo;
  const GooglePhotoCredit({super.key, required this.photo});

  @override
  Widget build(BuildContext context) {
    final author = photo.authors.isNotEmpty ? photo.authors.first : null;
    final label = author == null ? photo.source : 'Photo: ${author.name} · ${photo.source}';
    final link = author == null ? null : Uri.tryParse(author.uri);
    final canOpen = link != null && link.scheme == 'https';
    final chip = Container(
      constraints: const BoxConstraints(maxWidth: 230),
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
      decoration: BoxDecoration(color: Colors.black54, borderRadius: BorderRadius.circular(8)),
      child: Text(
        label,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: TextStyle(
          color: Colors.white,
          fontSize: 11,
          fontWeight: FontWeight.w600,
          decoration: canOpen ? TextDecoration.underline : null,
          decorationColor: Colors.white70,
        ),
      ),
    );
    if (!canOpen) return Semantics(label: label, child: chip);
    return Semantics(
      label: label,
      link: true,
      child: GestureDetector(
        behavior: HitTestBehavior.opaque,
        onTap: () => launchUrl(link, mode: LaunchMode.externalApplication),
        child: chip,
      ),
    );
  }
}
