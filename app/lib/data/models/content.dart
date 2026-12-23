// Travel content ("Stories"): audio guides and audiobooks, blog posts,
// travel guides, itineraries and tips, written in the Command Center and
// read from the public GET /content API (server/internal/http/content.go).

import 'dart:math' as math;

/// A JSON list field, or empty when it's missing or not a list (an `as
/// List?` cast would throw on the wrong type instead).
List<Object?> _list(Object? v) => v is List ? v : const [];

/// The kinds of post, in the order the Stories tab offers them.
enum ContentKind {
  audio('audio', 'Audio', 'Audio guide'),
  blog('blog', 'Blogs', 'Blog'),
  guide('guide', 'Guides', 'Travel guide'),
  itinerary('itinerary', 'Itineraries', 'Itinerary'),
  tip('tip', 'Tips', 'Tip');

  const ContentKind(this.id, this.plural, this.label);

  /// The API's `type` value.
  final String id;

  /// Filter chip label.
  final String plural;

  /// Label on a single post.
  final String label;

  static ContentKind fromId(String? id) =>
      ContentKind.values.firstWhere((k) => k.id == id, orElse: () => ContentKind.blog);
}

/// A point in an audio guide listeners can jump to. It runs until the next
/// chapter starts.
class ContentChapter {
  final String title;
  final int startSec;

  /// Photo of the spot this part describes (a signed "/media/raw/…" path),
  /// or ''. Shown while it plays, so a listener walking faster or slower
  /// than the narration can see where in the guide they are.
  final String imageUrl;
  const ContentChapter({required this.title, required this.startSec, this.imageUrl = ''});

  factory ContentChapter.fromJson(Map<String, dynamic> json) => ContentChapter(
        title: json['title'] as String? ?? '',
        startSec: (json['startSec'] as num?)?.toInt() ?? 0,
        imageUrl: json['imageUrl'] as String? ?? '',
      );
}

/// One line of an audio guide's transcript, timed in seconds.
class TranscriptLine {
  final double start;
  final double end;
  final String text;
  const TranscriptLine({required this.start, required this.end, required this.text});

  factory TranscriptLine.fromJson(Map<String, dynamic> json) => TranscriptLine(
        start: (json['start'] as num?)?.toDouble() ?? 0,
        end: (json['end'] as num?)?.toDouble() ?? 0,
        text: (json['text'] as String? ?? '').trim(),
      );
}

/// What's said in an audio guide, transcribed by Gemini on the server and
/// checked by its publisher. Only finished transcripts reach the app.
class ContentTranscript {
  /// Language code, e.g. "en".
  final String language;
  final List<TranscriptLine> lines;
  const ContentTranscript({this.language = '', required this.lines});

  /// Null when there's nothing to show.
  static ContentTranscript? fromJson(Object? json) {
    if (json is! Map<String, dynamic>) return null;
    final lines = [
      for (final v in _list(json['segments']))
        if (v is Map<String, dynamic>) TranscriptLine.fromJson(v),
    ]..removeWhere((l) => l.text.isEmpty);
    if (lines.isEmpty) return null;
    return ContentTranscript(language: json['language'] as String? ?? '', lines: lines);
  }
}

/// One stop of an itinerary day: a Spotto place ([placeId] set) or a named
/// point, optionally at a time of day ("09:30").
class ItineraryStop {
  final String placeId;
  final String name;
  final double? lat;
  final double? lng;
  final String time;
  final String note;
  const ItineraryStop({
    this.placeId = '',
    required this.name,
    this.lat,
    this.lng,
    this.time = '',
    this.note = '',
  });

  factory ItineraryStop.fromJson(Map<String, dynamic> json) => ItineraryStop(
        placeId: json['placeId'] as String? ?? '',
        name: json['name'] as String? ?? '',
        lat: (json['lat'] as num?)?.toDouble(),
        lng: (json['lng'] as num?)?.toDouble(),
        time: json['time'] as String? ?? '',
        note: json['note'] as String? ?? '',
      );

  /// Minutes since midnight, or null when there's no (valid) time.
  int? get minutes {
    final m = RegExp(r'^(\d{1,2}):(\d{2})$').firstMatch(time);
    if (m == null) return null;
    final h = int.parse(m.group(1)!), min = int.parse(m.group(2)!);
    if (h > 23 || min > 59) return null;
    return h * 60 + min;
  }
}

class ItineraryDay {
  final String title;
  final List<ItineraryStop> stops;
  const ItineraryDay({required this.title, required this.stops});

  factory ItineraryDay.fromJson(Map<String, dynamic> json) => ItineraryDay(
        title: json['title'] as String? ?? '',
        stops: [
          for (final s in _list(json['stops']))
            if (s is Map<String, dynamic>) ItineraryStop.fromJson(s),
        ],
      );
}

/// A Spotto place linked from a post (a guide's places, an itinerary's
/// stops), as the API summarises it.
class ContentPlace {
  final String id;
  final String name;
  final String category;
  final double lat;
  final double lng;
  final String cover;
  const ContentPlace({
    required this.id,
    required this.name,
    this.category = '',
    this.lat = 0,
    this.lng = 0,
    this.cover = '',
  });

  factory ContentPlace.fromJson(Map<String, dynamic> json) => ContentPlace(
        id: json['id'] as String? ?? '',
        name: json['name'] as String? ?? '',
        category: json['category'] as String? ?? '',
        lat: (json['lat'] as num?)?.toDouble() ?? 0,
        lng: (json['lng'] as num?)?.toDouble() ?? 0,
        cover: json['cover'] as String? ?? '',
      );
}

class AudioVariant {
  final String id;
  final String language;
  final String depth; // 'quick' | 'standard' | 'in_depth'
  final String audioUrl;
  final int audioSeconds;
  final String readLaterText;
  final bool isAiVoice;

  const AudioVariant({
    required this.id,
    required this.language,
    this.depth = 'standard',
    this.audioUrl = '',
    this.audioSeconds = 0,
    this.readLaterText = '',
    this.isAiVoice = false,
  });

  factory AudioVariant.fromJson(Map<String, dynamic> json) => AudioVariant(
        id: json['id'] as String? ?? '',
        language: (json['language'] as String? ?? '').toLowerCase(),
        depth: (json['depth'] as String? ?? 'standard').toLowerCase(),
        audioUrl: json['audioUrl'] as String? ?? '',
        audioSeconds: (json['audioSeconds'] as num?)?.toInt() ?? 0,
        readLaterText: json['readLaterText'] as String? ?? '',
        isAiVoice: json['isAiVoice'] as bool? ?? false,
      );
}

class ContentItem {
  final String id;
  final ContentKind kind;
  final String slug;
  final String title;
  final String summary;

  /// Markdown. Empty in list responses.
  final String body;

  /// Signed "/media/raw/…" paths (see resolveMediaUrl), or ''.
  final String coverUrl;
  final String audioUrl;
  final int audioSeconds;
  final List<ContentChapter> chapters;
  final List<String> placeIds;
  final List<ItineraryDay> days;
  final List<String> tags;
  final String regionId;
  final String regionName;
  final double? regionLat;
  final double? regionLng;
  final String language;
  final String authorName;
  final DateTime? publishedAt;

  /// Linked places — only on a single post (GET /content/{id}).
  final List<ContentPlace> places;

  /// An audio post's transcript — only on a single post, once it's made.
  final ContentTranscript? transcript;

  /// Approved language/depth audio tracks on an audio guide.
  final List<AudioVariant> audioVariants;

  /// Unlock price in minor units (0 = free) and its currency.
  final int priceMinor;
  final String currency;

  /// A paid post this user hasn't unlocked: the server withholds its audio,
  /// tracks, chapters' images and most of the text. [previewUrl] (relative
  /// to the API) plays the free preview.
  final bool locked;

  /// A paid post this user has unlocked.
  final bool owned;
  final String previewUrl;
  final int previewSeconds;

  /// The price in US cents at today's rate (0 when unknown), for visitors.
  final int approxUsdMinor;

  bool get isPaid => priceMinor > 0;

  const ContentItem({
    required this.id,
    required this.kind,
    this.slug = '',
    required this.title,
    this.summary = '',
    this.body = '',
    this.coverUrl = '',
    this.audioUrl = '',
    this.audioSeconds = 0,
    this.chapters = const [],
    this.placeIds = const [],
    this.days = const [],
    this.tags = const [],
    this.regionId = '',
    this.regionName = '',
    this.regionLat,
    this.regionLng,
    this.language = 'en',
    this.authorName = '',
    this.publishedAt,
    this.places = const [],
    this.transcript,
    this.audioVariants = const [],
    this.priceMinor = 0,
    this.currency = 'LKR',
    this.locked = false,
    this.owned = false,
    this.previewUrl = '',
    this.previewSeconds = 0,
    this.approxUsdMinor = 0,
  });

  factory ContentItem.fromJson(Map<String, dynamic> json) {
    List<T> list<T>(String key, T Function(Map<String, dynamic>) parse) => [
          for (final v in _list(json[key]))
            if (v is Map<String, dynamic>) parse(v),
        ];
    List<String> strings(String key) => [
          for (final v in _list(json[key]))
            if (v is String) v,
        ];
    return ContentItem(
      id: json['id'] as String? ?? '',
      kind: ContentKind.fromId(json['type'] as String?),
      slug: json['slug'] as String? ?? '',
      title: json['title'] as String? ?? '',
      summary: json['summary'] as String? ?? '',
      body: json['body'] as String? ?? '',
      coverUrl: json['coverUrl'] as String? ?? '',
      audioUrl: json['audioUrl'] as String? ?? '',
      audioSeconds: (json['audioSeconds'] as num?)?.toInt() ?? 0,
      chapters: list('chapters', ContentChapter.fromJson),
      placeIds: strings('placeIds'),
      days: list('days', ItineraryDay.fromJson),
      tags: strings('tags'),
      regionId: json['regionId'] as String? ?? '',
      regionName: json['regionName'] as String? ?? '',
      regionLat: (json['regionLat'] as num?)?.toDouble(),
      regionLng: (json['regionLng'] as num?)?.toDouble(),
      language: (json['language'] as String? ?? 'en').toLowerCase(),
      authorName: json['authorName'] as String? ?? '',
      publishedAt: DateTime.tryParse(json['publishedAt'] as String? ?? ''),
      places: list('places', ContentPlace.fromJson),
      transcript: ContentTranscript.fromJson(json['transcript']),
      audioVariants: list('audioVariants', AudioVariant.fromJson),
      priceMinor: (json['priceMinor'] as num?)?.toInt() ?? 0,
      currency: json['currency'] as String? ?? 'LKR',
      locked: json['locked'] as bool? ?? false,
      owned: json['owned'] as bool? ?? false,
      previewUrl: json['previewUrl'] as String? ?? '',
      previewSeconds: (json['previewSeconds'] as num?)?.toInt() ?? 0,
      approxUsdMinor: (json['approxUsdMinor'] as num?)?.toInt() ?? 0,
    );
  }

  /// All available languages for this audio guide (primary + approved variants).
  List<String> get availableLanguages {
    final seen = <String>{};
    final out = <String>[];
    if (audioUrl.isNotEmpty) {
      final base = language.isEmpty ? 'en' : language;
      if (seen.add(base)) out.add(base);
    }
    for (final v in audioVariants) {
      if (v.language.isNotEmpty && seen.add(v.language)) out.add(v.language);
    }
    return out;
  }

  /// Available depths for [lang] in display order (quick, standard, in_depth).
  List<String> availableDepthsFor(String lang) {
    final hasBase = audioUrl.isNotEmpty && (language.isEmpty ? 'en' : language) == lang;
    final depths = <String>{
      if (hasBase) 'standard',
      for (final v in audioVariants)
        if (v.language == lang) v.depth,
    };
    const order = ['quick', 'standard', 'in_depth'];
    return [for (final d in order) if (depths.contains(d)) d];
  }

  /// Resolves the matching [AudioVariant] for [language] + [depth], or null if
  /// the primary track should be used.
  AudioVariant? resolveVariant({required String language, required String depth}) {
    for (final v in audioVariants) {
      if (v.language == language && v.depth == depth) return v;
    }
    for (final v in audioVariants) {
      if (v.language == language) return v;
    }
    return null;
  }

  /// Returns a shallow copy with [audioUrl] and [audioSeconds] overridden by [v].
  ContentItem withVariant(AudioVariant v) => ContentItem(
        id: id,
        kind: kind,
        slug: slug,
        title: title,
        summary: summary,
        body: body,
        coverUrl: coverUrl,
        audioUrl: v.audioUrl.isNotEmpty ? v.audioUrl : audioUrl,
        audioSeconds: v.audioSeconds > 0 ? v.audioSeconds : audioSeconds,
        chapters: chapters,
        placeIds: placeIds,
        days: days,
        tags: tags,
        regionId: regionId,
        regionName: regionName,
        regionLat: regionLat,
        regionLng: regionLng,
        language: v.language,
        authorName: authorName,
        publishedAt: publishedAt,
        places: places,
        transcript: transcript,
        audioVariants: audioVariants,
      );

  int get stopCount => days.fold(0, (n, d) => n + d.stops.length);

  /// Whether any chapter has a photo (the player then shows them).
  bool get hasChapterPhotos => chapters.any((c) => c.imageUrl.isNotEmpty);

  /// Where chapter [i] ends, in seconds: the next one's start, or the end of
  /// the recording (0 when its length isn't known).
  int chapterEndSec(int i) => i + 1 < chapters.length ? chapters[i + 1].startSec : audioSeconds;

  /// Chapter [i]'s photo, else the post's cover ('' when neither).
  String chapterImage(int i) =>
      i >= 0 && i < chapters.length && chapters[i].imageUrl.isNotEmpty ? chapters[i].imageUrl : coverUrl;

  /// The chapter playing at [sec] seconds: the last one started by then, or
  /// -1 before the first.
  int chapterAt(double sec) {
    var at = -1;
    for (var i = 0; i < chapters.length; i++) {
      if (chapters[i].startSec <= sec + 0.05) at = i;
    }
    return at;
  }

  /// The linked place [id], when the post carries it.
  ContentPlace? place(String id) {
    for (final p in places) {
      if (p.id == id) return p;
    }
    return null;
  }
}

/// Straight-line km between two points.
double contentDistanceKm(double lat1, double lng1, double lat2, double lng2) {
  const r = 6371.0;
  double rad(double d) => d * math.pi / 180;
  final dLat = rad(lat2 - lat1), dLng = rad(lng2 - lng1);
  final h = math.pow(math.sin(dLat / 2), 2) +
      math.cos(rad(lat1)) * math.cos(rad(lat2)) * math.pow(math.sin(dLng / 2), 2);
  return 2 * r * math.asin(math.sqrt(h));
}

/// Splits posts into those about a town within [radiusKm] of the traveller
/// (nearest town first) and the rest (in the order given, newest first).
/// Posts without a town are never "near".
({List<ContentItem> near, List<ContentItem> rest}) splitNearby(
  List<ContentItem> items, {
  required double lat,
  required double lng,
  double radiusKm = 40,
}) {
  final near = <(ContentItem, double)>[];
  final rest = <ContentItem>[];
  for (final item in items) {
    final rLat = item.regionLat, rLng = item.regionLng;
    final km = rLat == null || rLng == null ? null : contentDistanceKm(lat, lng, rLat, rLng);
    if (km != null && km <= radiusKm) {
      near.add((item, km));
    } else {
      rest.add(item);
    }
  }
  // Stable: posts about the same town keep their newest-first order.
  final indexed = [for (var i = 0; i < near.length; i++) (i, near[i])];
  indexed.sort((a, b) {
    final c = a.$2.$2.compareTo(b.$2.$2);
    return c != 0 ? c : a.$1.compareTo(b.$1);
  });
  return (near: [for (final e in indexed) e.$2.$1], rest: rest);
}

/// "12 min", "1 h 05 min" for an audio length; '' when unknown.
String formatListenLength(int seconds) {
  if (seconds <= 0) return '';
  final mins = (seconds / 60).round();
  if (mins < 60) return '${math.max(mins, 1)} min';
  return '${mins ~/ 60} h ${(mins % 60).toString().padLeft(2, '0')} min';
}

/// 754 → "12:34", 3723 → "1:02:03".
String formatClock(Duration d) {
  final s = d.inSeconds < 0 ? 0 : d.inSeconds;
  final h = s ~/ 3600, m = (s % 3600) ~/ 60, sec = (s % 60).toString().padLeft(2, '0');
  return h > 0 ? '$h:${m.toString().padLeft(2, '0')}:$sec' : '$m:$sec';
}
