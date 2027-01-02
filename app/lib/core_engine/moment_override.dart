// Core Engine 7/9: Moment overrides + 'Something else' (text & voice).
//
// Manages user-triggered overrides on top of MomentPredictor, parses free-form
// text or voice transcripts into canonical taxonomy tags + Moment, and renders
// the SomethingElseSheet quick-override bottom sheet.
//
// Every override is "Just now" (spec section 9): it lasts 3 hours from when
// it was set, survives an app restart (kept in LocalStore) and then clears
// itself. Profile fields a typed or spoken request changes (budget, company,
// dietary, energy) ride along as [MomentOverrideState.fields]; see
// override_memory.dart for the chips, the per-session tracking and the
// "make it your usual?" banner.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/storage/local_store.dart';
import '../core/theme/palette.dart';
import '../core/widgets/press_scale.dart';
import '../core/widgets/sheet_scaffold.dart';
import '../data/catalog/sri_lanka_areas.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import '../data/repositories/repositories.dart';
import 'engine_events.dart';
import 'moment_predictor.dart';
import 'override_memory.dart';
import 'speech_input.dart';
import 'voice_search.dart';

/// How a [MomentOverrideState] was initiated.
enum MomentOverrideSource {
  preset,
  text,
  voice,
}

/// Immutable state representing a user's active override on the predicted Moment.
class MomentOverrideState {
  final Moment? activeMoment;
  final String? customQuery;
  final List<String> intentTags;
  final MomentOverrideSource? source;
  final DateTime? createdAt;

  /// When this Just-now override ends ([createdAt] + 3 hours).
  final DateTime? expiresAt;

  /// Profile fields changed just for now (budget, company, dietary, energy).
  final List<FieldOverride> fields;

  const MomentOverrideState({
    this.activeMoment,
    this.customQuery,
    this.intentTags = const [],
    this.source,
    this.createdAt,
    this.expiresAt,
    this.fields = const [],
  });

  static const empty = MomentOverrideState();

  bool get hasOverride => activeMoment != null;

  /// Whether the override still applies at [now].
  bool isActiveAt(DateTime now) => hasOverride && (expiresAt == null || now.isBefore(expiresAt!));

  MomentOverrideState copyWith({
    Moment? activeMoment,
    String? customQuery,
    List<String>? intentTags,
    MomentOverrideSource? source,
    DateTime? createdAt,
    DateTime? expiresAt,
    List<FieldOverride>? fields,
  }) {
    return MomentOverrideState(
      activeMoment: activeMoment ?? this.activeMoment,
      customQuery: customQuery ?? this.customQuery,
      intentTags: intentTags ?? this.intentTags,
      source: source ?? this.source,
      createdAt: createdAt ?? this.createdAt,
      expiresAt: expiresAt ?? this.expiresAt,
      fields: fields ?? this.fields,
    );
  }

  Map<String, dynamic> toJson() => {
    if (activeMoment != null) 'moment': activeMoment!.toJson(),
    'query': ?customQuery,
    'tags': intentTags,
    'source': ?source?.name,
    'createdAt': ?createdAt?.millisecondsSinceEpoch,
    'expiresAt': ?expiresAt?.millisecondsSinceEpoch,
    'fields': [for (final f in fields) f.toJson()],
  };

  static MomentOverrideState fromJson(Map<String, dynamic> j) {
    DateTime? at(Object? v) => v is num ? DateTime.fromMillisecondsSinceEpoch(v.toInt()) : null;
    final m = j['moment'];
    final src = j['source'];
    return MomentOverrideState(
      activeMoment: m is Map ? Moment.fromJson(m.cast<String, dynamic>()) : null,
      customQuery: j['query'] as String?,
      intentTags: [
        for (final t in (j['tags'] as List? ?? const []))
          if (t is String) t,
      ],
      source: MomentOverrideSource.values.where((v) => v.name == src).firstOrNull,
      createdAt: at(j['createdAt']),
      expiresAt: at(j['expiresAt']),
      fields: [
        for (final f in (j['fields'] as List? ?? const []))
          if (f is Map) FieldOverride.fromJson(f.cast<String, dynamic>()),
      ],
    );
  }
}

/// Keyword-to-canonical-tag hints for natural-language text/voice queries.
const Map<String, List<String>> _keywordTagHints = {
  'coffee': ['cafe'],
  'espresso': ['cafe'],
  'latte': ['cafe'],
  'cafe': ['cafe'],
  'work': ['coworking', 'quiet'],
  'laptop': ['coworking'],
  'wifi': ['coworking'],
  'wi-fi': ['coworking'],
  'study': ['coworking', 'quiet'],
  'quiet': ['quiet'],
  'calm': ['quiet'],
  'chill': ['beach-lounging', 'quiet'],
  'surf': ['surf'],
  'waves': ['surf'],
  'beach': ['beach-lounging'],
  'swim': ['beach-lounging'],
  'sunset': ['sunset', 'viewpoint'],
  'view': ['viewpoint'],
  'sundowner': ['sunset', 'nightlife'],
  'drink': ['nightlife', 'craft-cocktails'],
  'drinking': ['nightlife', 'craft-cocktails'],
  'beer': ['nightlife', 'craft-cocktails'],
  'wine': ['craft-cocktails'],
  'cocktail': ['craft-cocktails'],
  'pub': ['nightlife', 'craft-cocktails'],
  'bar': ['nightlife', 'craft-cocktails'],
  'club': ['nightlife'],
  'nightlife': ['nightlife'],
  'party': ['nightlife', 'social'],
  'friend': ['social'],
  'mates': ['social'],
  'group': ['social'],
  'gang': ['social'],
  'music': ['live-music', 'nightlife'],
  'curry': ['rice-and-curry', 'local-food'],
  'local': ['local-food'],
  'street': ['local-food'],
  'food': ['local-food'],
  'seafood': ['seafood'],
  'fish': ['seafood'],
  'temple': ['heritage-temple'],
  'culture': ['heritage-temple'],
  'history': ['heritage-temple', 'architecture'],
  'spa': ['yoga-wellness'],
  'massage': ['yoga-wellness'],
  'ayurveda': ['yoga-wellness'],
  'yoga': ['yoga-wellness'],
  'tea': ['ceylon-tea'],
  'hike': ['hiking'],
  'trek': ['hiking'],
  'safari': ['safari'],
  'wildlife': ['safari'],
  'rain': ['cafe', 'yoga-wellness', 'quiet'],
  'indoor': ['cafe', 'quiet'],
  'romantic': ['romantic', 'sunset'],
  'anniversary': ['romantic'],
  'fancy': ['fine-dining', 'luxury'],
  'cheap': ['backpacker'],
  'budget': ['backpacker'],
  'date': ['romantic'],
  'family': ['family-friendly'],
  'kids': ['family-friendly'],
  'breakfast': ['specialty-coffee'],
  'brunch': ['specialty-coffee'],
};

/// Parses a free-form text or voice query into canonical [TagTaxonomyConfig] IDs.
List<String> parseIntentTagsFromText(String rawText) {
  final cleaned = rawText.trim().toLowerCase();
  if (cleaned.isEmpty) return const [];

  final found = <String>[];
  final seen = <String>{};

  void addTag(String raw) {
    final norm = TagTaxonomyConfig.normalizeId(raw);
    if (norm != null && seen.add(norm)) {
      found.add(norm);
    }
  }

  // First try resolving the whole phrase directly.
  addTag(cleaned);

  // Tokenize words and bigrams.
  final tokens = cleaned
      .replaceAll(RegExp(r'[^a-z0-9\s-]'), ' ')
      .split(RegExp(r'\s+'))
      .where((t) => t.isNotEmpty)
      .toList();

  for (var i = 0; i < tokens.length; i++) {
    final token = tokens[i];
    addTag(token);
    final hints = _keywordTagHints[token] ?? _keywordTagHints[_singular(token)];
    if (hints != null) {
      for (final h in hints) {
        addTag(h);
      }
    }
    if (i + 1 < tokens.length) {
      addTag('$token-${tokens[i + 1]}');
    }
  }

  return List<String>.unmodifiable(found);
}

/// "drinks" -> "drink", "friends" -> "friend"; short words stay as they are.
String _singular(String w) => w.length > 3 && w.endsWith('s') && !w.endsWith('ss') ? w.substring(0, w.length - 1) : w;

/// A request's words, lower case, without punctuation.
List<String> queryWords(String q) => q
    .toLowerCase()
    .replaceAll(RegExp('[éèêë]'), 'e')
    .replaceAll(RegExp(r'[^a-z0-9\s-]'), ' ').split(RegExp(r'\s+')).where((w) => w.isNotEmpty).toList();

const _kCategoryWords = {
  'dinner': {'restaurants'},
  'lunch': {'restaurants'},
  'breakfast': {'restaurants', 'coffee'},
  'brunch': {'restaurants', 'coffee'},
  'supper': {'restaurants'},
  'eat': {'restaurants'},
  'eating': {'restaurants'},
  'dine': {'restaurants'},
  'dining': {'restaurants'},
  'food': {'restaurants'},
  'meal': {'restaurants'},
  'hungry': {'restaurants'},
  'restaurant': {'restaurants'},
  'seafood': {'restaurants'},
  'curry': {'restaurants'},
  'kottu': {'restaurants'},
  'coffee': {'coffee'},
  'cafe': {'coffee'},
  'drink': {'bars', 'nightlife'},
  'drinking': {'bars', 'nightlife'},
  'bar': {'bars', 'nightlife'},
  'pub': {'bars', 'nightlife'},
  'cocktail': {'bars', 'nightlife'},
  'beer': {'bars', 'nightlife'},
  'wine': {'bars', 'nightlife'},
  'club': {'nightlife'},
  'nightlife': {'nightlife'},
  'music': {'live-music'},
};

/// Vendor categories a typed or spoken request asks for ("a dinner place"
/// is any restaurant, tagged or not; "drinks" is any bar).
Set<String> categoriesForQuery(String query) => {
      for (final w in queryWords(query)) ...?(_kCategoryWords[w] ?? _kCategoryWords[_singular(w)]),
    };

/// A place a request asks to search around ("dinner in Colombo").
typedef SearchArea = ({String name, double lat, double lng});

/// Short or everyday words that are also an area's alias, never read as a
/// place on their own.
const _kNotAPlace = {'ab', 'una', 'fort', 'airport', 'bia', 'hiri', 'batti'};

/// The Sri Lankan town or area [query] names (Admin > Areas, else the
/// bundled list), longest name first, or null when it names none.
SearchArea? areaNamedIn(String query) {
  final words = queryWords(query);
  for (var n = 3; n >= 1; n--) {
    for (var i = 0; i + n <= words.length; i++) {
      final phrase = words.sublist(i, i + n).join(' ');
      if (n == 1 && _kNotAPlace.contains(phrase)) continue;
      final a = SriLankaAreas.resolve(phrase);
      if (a != null && a.lat.isFinite && a.lng.isFinite && (a.lat != 0 || a.lng != 0)) {
        return (name: a.name, lat: a.lat, lng: a.lng);
      }
    }
  }
  return null;
}

/// Whether the phone alone can make sense of [query]: it names a vibe, a
/// kind of place or a town. Only when none of these is there does the
/// sheet say it didn't understand.
bool queryIsUnderstood(String query) =>
    parseIntentTagsFromText(query).isNotEmpty || categoriesForQuery(query).isNotEmpty || areaNamedIn(query) != null;

/// Words that name what a request is for, as a short title.
const _kLabelWords = {
  'dinner': 'Dinner',
  'supper': 'Dinner',
  'lunch': 'Lunch',
  'breakfast': 'Breakfast',
  'brunch': 'Brunch',
  'drink': 'Drinks',
  'drinking': 'Drinks',
  'beer': 'Drinks',
  'bar': 'Drinks',
  'pub': 'Drinks',
  'cocktail': 'Cocktails',
  'wine': 'Wine',
  'coffee': 'Coffee',
  'cafe': 'Coffee',
  'seafood': 'Seafood',
  'kottu': 'Kottu',
  'curry': 'Rice and curry',
  'food': 'Food',
  'eat': 'Food',
  'restaurant': 'Food',
  'surf': 'Surfing',
  'surfing': 'Surfing',
  'beach': 'Beach time',
  'sunset': 'Sunset',
  'music': 'Live music',
  'club': 'Nightlife',
  'nightlife': 'Nightlife',
  'spa': 'Spa',
  'massage': 'Spa',
  'yoga': 'Yoga',
  'hike': 'Hiking',
  'hiking': 'Hiking',
  'temple': 'Temples',
  'tea': 'Tea',
};

const _kFriendWords = {'friend', 'mates', 'group', 'gang'};

/// A short title for a request the phone read itself ("can you suggest a
/// place me and my friends can have a drink" -> "Drinks with friends",
/// "find a dinner place in Colombo" -> "Dinner in Colombo"), or null when
/// nothing in it names what it's for.
String? shortLabelFor(String query, {SearchArea? area}) {
  final words = queryWords(query);
  String? what;
  for (final w in words) {
    what = _kLabelWords[w] ?? _kLabelWords[_singular(w)];
    if (what != null) break;
  }
  final friends = words.any((w) => _kFriendWords.contains(_singular(w)));
  final place = area ?? areaNamedIn(query);
  if (what == null) return place == null ? null : 'Around ${place.name}';
  return [what, if (friends) 'with friends', if (place != null) 'in ${place.name}'].join(' ');
}

/// Builds a custom [Moment] from a user's text or voice query.
Moment buildCustomMomentFromQuery(
  String query, {
  String areaId = 'island',
  String? timeSlot,
  MomentOverrideSource source = MomentOverrideSource.text,
}) {
  final trimmed = query.trim();
  final tags = parseIntentTagsFromText(trimmed);
  final slot = MomentTimeSlots.resolve(timeSlot: timeSlot);
  final title = trimmed.isEmpty
      ? 'Custom Vibe'
      : trimmed[0].toUpperCase() + trimmed.substring(1);

  return Moment(
    id: 'override_${source.name}_${trimmed.hashCode.abs()}',
    title: title,
    subtitle: tags.isNotEmpty
        ? tags
            .take(3)
            .map((id) => TagTaxonomyConfig.resolve(id)?.label ?? id)
            .join(' · ')
        : 'Custom ${source == MomentOverrideSource.voice ? 'voice' : 'text'} request',
    areaId: areaId,
    tags: tags,
    bestTimeSlots: [slot],
    relevanceScore: 1.0,
    metadata: {
      'timeSlot': slot,
      'overrideSource': source.name,
      'rawQuery': trimmed,
    },
  );
}

/// Built-in quick-override preset chips shown in [SomethingElseSheet].
final List<Moment> kQuickOverridePresets = [
  Moment(
    id: 'preset_quiet_coffee',
    title: 'Quiet Coffee & Wi-Fi',
    subtitle: 'Calm spot to focus or read',
    areaId: 'island',
    tags: const ['cafe', 'coworking', 'quiet'],
    bestTimeSlots: const [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
    relevanceScore: 1.0,
  ),
  Moment(
    id: 'preset_sunset_drinks',
    title: 'Sunset Drinks',
    subtitle: 'Golden hour ocean views & cocktails',
    areaId: 'island',
    tags: const ['sunset', 'beach-lounging', 'nightlife'],
    bestTimeSlots: const [MomentTimeSlots.evening],
    relevanceScore: 1.0,
  ),
  Moment(
    id: 'preset_local_food',
    title: 'Local Street Food',
    subtitle: 'Authentic rice & curry or kottu',
    areaId: 'island',
    tags: const ['local-food', 'rice-and-curry'],
    bestTimeSlots: const [MomentTimeSlots.afternoon, MomentTimeSlots.evening],
    relevanceScore: 1.0,
  ),
  Moment(
    id: 'preset_surf_beach',
    title: 'Surf & Beach',
    subtitle: 'Waves, boards, and coastal chill',
    areaId: 'island',
    tags: const ['surf', 'beach-lounging'],
    bestTimeSlots: const [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
    relevanceScore: 1.0,
  ),
  Moment(
    id: 'preset_culture_temples',
    title: 'Culture & Temples',
    subtitle: 'Heritage architecture and quiet walks',
    areaId: 'island',
    tags: const ['heritage-temple', 'architecture'],
    bestTimeSlots: const [MomentTimeSlots.morning, MomentTimeSlots.afternoon],
    relevanceScore: 1.0,
  ),
  Moment(
    id: 'preset_rainy_indoor',
    title: 'Rainy Day Indoor',
    subtitle: 'Tea lounges, spas, and cozy spots',
    areaId: 'island',
    tags: const ['ayurveda-wellness', 'tea-experience', 'cafe', 'quiet'],
    bestTimeSlots: const [MomentTimeSlots.morning, MomentTimeSlots.afternoon, MomentTimeSlots.evening],
    relevanceScore: 1.0,
  ),
];

const kMomentOverrideKey = 'spotto_moment_override';

/// Riverpod notifier managing the active [MomentOverrideState]. Each new
/// override lasts [kJustNowDuration]; it is kept on the device so a restart
/// doesn't lose it, and cleared when the time is up.
class MomentOverrideNotifier extends Notifier<MomentOverrideState> {
  Timer? _timer;
  LocalStore get _store => ref.read(localStoreProvider);
  DateTime _now() => ref.read(overrideClockProvider)();

  @override
  MomentOverrideState build() {
    ref.onDispose(() => _timer?.cancel());
    final saved = _store.getJson(kMomentOverrideKey);
    if (saved == null) return MomentOverrideState.empty;
    final s = MomentOverrideState.fromJson(saved);
    if (!s.isActiveAt(_now()) || s.expiresAt == null) {
      unawaited(_store.remove(kMomentOverrideKey));
      return MomentOverrideState.empty;
    }
    _schedule(s.expiresAt);
    return s;
  }

  /// Sets a new Just-now override. Re-applying the one already active (e.g.
  /// today's plan restoring it after a restart) keeps its original end time
  /// and isn't counted as another use.
  void _set(MomentOverrideState next, {bool restore = false}) {
    final now = _now();
    final cur = state;
    if (cur.isActiveAt(now) && cur.activeMoment?.id == next.activeMoment?.id && cur.customQuery == next.customQuery) {
      return;
    }
    final s = next.copyWith(createdAt: now, expiresAt: now.add(kJustNowDuration));
    state = s;
    unawaited(_store.setJson(kMomentOverrideKey, s.toJson()));
    _schedule(s.expiresAt);
    if (!restore && s.fields.isNotEmpty) ref.read(overrideSessionProvider.notifier).recordUse(s.fields);
    if (!restore) _logSet(s);
  }

  /// Event log (engine_events.dart): a typed or spoken "Something else"
  /// with what it was parsed into, and the Just-now field changes it made.
  void _logSet(MomentOverrideState s) {
    final fields = [for (final f in s.fields) f.toJson()];
    final source = s.source;
    if ((source == MomentOverrideSource.text || source == MomentOverrideSource.voice) && s.customQuery != null) {
      logEngineEvent(ref, EngineEventKind.somethingElseQuery, data: {
        'text': s.customQuery,
        'source': source!.name,
        'parsed': {'momentId': s.activeMoment?.id, 'tags': s.intentTags, 'fields': fields},
      });
    }
    if (fields.isNotEmpty) {
      logEngineEvent(ref, EngineEventKind.overrideSet, data: {'source': source?.name, 'fields': fields});
    }
  }

  void _schedule(DateTime? at) {
    _timer?.cancel();
    _timer = null;
    if (at == null) return;
    final wait = at.difference(_now());
    _timer = Timer(wait.isNegative ? Duration.zero : wait, expireIfDue);
  }

  /// Clears the override once its 3 hours are up (also called when the app
  /// comes back to the foreground, as timers don't run in the background).
  void expireIfDue() {
    if (!ref.mounted) return;
    final until = state.expiresAt;
    if (state.hasOverride && until != null && !_now().isBefore(until)) clear(reason: 'expired');
  }

  void applyPreset(Moment preset, {bool restore = false}) {
    _set(
      MomentOverrideState(
        activeMoment: preset,
        customQuery: preset.title,
        intentTags: preset.tags,
        source: MomentOverrideSource.preset,
      ),
      restore: restore,
    );
  }

  void applyCustomText(String query, {String areaId = 'island', String? timeSlot, bool restore = false}) {
    _applyQuery(query, MomentOverrideSource.text, areaId: areaId, timeSlot: timeSlot, restore: restore);
  }

  void applyVoiceTranscript(String transcript, {String areaId = 'island', String? timeSlot}) {
    _applyQuery(transcript, MomentOverrideSource.voice, areaId: areaId, timeSlot: timeSlot);
  }

  void _applyQuery(String query, MomentOverrideSource source,
      {required String areaId, String? timeSlot, bool restore = false}) {
    final trimmed = query.trim();
    if (trimmed.isEmpty) return;
    final moment = buildCustomMomentFromQuery(
      trimmed,
      areaId: areaId,
      timeSlot: timeSlot,
      source: source,
    );
    _set(
      MomentOverrideState(
        activeMoment: moment,
        customQuery: trimmed,
        intentTags: moment.tags,
        source: source,
        fields: parseFieldOverrides(trimmed, activeBudgetTier: profileBudgetTier(ref)),
      ),
      restore: restore,
    );
  }

  /// Drops one field change (its chip's ✕); the rest of the override stays.
  void removeField(String key) {
    if (!state.fields.any((f) => f.key == key)) return;
    logEngineEvent(ref, EngineEventKind.overrideRemoved, data: {
      'fields': [for (final f in state.fields) if (f.key == key) f.toJson()],
      'reason': 'removed',
    });
    final s = MomentOverrideState(
      activeMoment: state.activeMoment,
      customQuery: state.customQuery,
      intentTags: state.intentTags,
      source: state.source,
      createdAt: state.createdAt,
      expiresAt: state.expiresAt,
      fields: [for (final f in state.fields) if (f.key != key) f],
    );
    state = s;
    unawaited(_store.setJson(kMomentOverrideKey, s.toJson()));
  }

  /// Ends the override. [reason] is for the event log: 'cleared' by the
  /// traveller, or 'expired' after its 3 hours.
  void clear({String reason = 'cleared'}) {
    if (state.fields.isNotEmpty) {
      logEngineEvent(ref, EngineEventKind.overrideRemoved,
          data: {'fields': [for (final f in state.fields) f.toJson()], 'reason': reason});
    }
    _timer?.cancel();
    _timer = null;
    state = MomentOverrideState.empty;
    unawaited(_store.remove(kMomentOverrideKey));
  }
}

final momentOverrideProvider =
    NotifierProvider<MomentOverrideNotifier, MomentOverrideState>(MomentOverrideNotifier.new);

/// Result returned when the user picks or submits an override in [SomethingElseSheet].
class SomethingElseResult {
  final Moment? moment;
  final MomentOverrideSource? source;
  final String? query;
  final bool isCleared;

  /// They spoke with the voice conversation on: [query] is what they said,
  /// and the caller should carry on the conversation from it.
  final bool startsConversation;

  /// The AI search already ran on what they typed: its places, short title
  /// and the town it searched around. Null when the phone read the words
  /// itself (AI search off, signed out, offline).
  final VoiceSearchReply? searchReply;

  const SomethingElseResult({
    required Moment this.moment,
    required MomentOverrideSource this.source,
    this.query,
    this.searchReply,
  })  : isCleared = false,
        startsConversation = false;

  const SomethingElseResult.cleared()
      : moment = null,
        source = null,
        query = null,
        isCleared = true,
        startsConversation = false,
        searchReply = null;

  const SomethingElseResult.conversation(String this.query)
      : moment = null,
        source = MomentOverrideSource.voice,
        isCleared = false,
        startsConversation = true,
        searchReply = null;
}

/// Shown when a typed or spoken request parses to nothing usable (spec 9).
const kSomethingElseNotUnderstood = "Didn't quite get that. Try picking a chip?";

/// The sheet's heading and its field's first hint.
const kSomethingElseTitle = 'What do you feel like?';
const kSomethingElsePlaceholder = 'Type or say it…';

/// Shown one after another in the empty field, as ideas of what to ask.
const kSomethingElseExamples = [
  'dinner in Colombo',
  'drinks with friends tonight',
  'quiet café to work, AC please',
  'fancy dinner for our anniversary',
];

/// How long each example stays in the empty field.
const kSomethingElseHintEvery = Duration(seconds: 3);

const kSomethingElseSearching = 'Finding places…';

const kSpeechPermissionDeniedMessage =
    'Microphone access is off, so voice is unavailable. You can still type, or allow it in Settings.';
const kSpeechUnavailableMessage = "Voice input isn't available on this device. You can still type.";

/// A small picture for each quick pick, so the row reads at a glance.
const _kPresetEmoji = {
  'preset_quiet_coffee': '☕',
  'preset_sunset_drinks': '🌅',
  'preset_local_food': '🍛',
  'preset_surf_beach': '🏄',
  'preset_culture_temples': '🛕',
  'preset_rainy_indoor': '🌧️',
};

/// Modal bottom sheet allowing the traveller to override their current Moment
/// via quick-override chips, free-form text, or voice input.
class SomethingElseSheet extends StatefulWidget {
  final MomentOverrideState currentOverride;
  final List<Moment> presets;
  final String areaId;
  final String? timeSlot;

  /// Speech-to-text behind the mic button. Null uses the device recogniser.
  final SpeechRecognizer? speechRecognizer;

  /// The app is in Sinhala: offer Sinhala speech if the device supports it.
  final bool appInSinhala;

  /// When on, what they say into the mic starts a voice conversation
  /// instead of filling the text box (see voice_search.dart).
  final bool voiceConversation;

  /// The AI search for what they type (voice_search.dart); null reads the
  /// words on the phone only.
  final TypedVibeSearch? textSearch;

  const SomethingElseSheet({
    super.key,
    this.currentOverride = MomentOverrideState.empty,
    this.presets = const [],
    this.areaId = 'island',
    this.timeSlot,
    this.speechRecognizer,
    this.appInSinhala = false,
    this.voiceConversation = false,
    this.textSearch,
  });

  @override
  State<SomethingElseSheet> createState() => _SomethingElseSheetState();
}

class _SomethingElseSheetState extends State<SomethingElseSheet> {
  late final TextEditingController _controller;
  final FocusNode _focus = FocusNode();
  SpeechRecognizer? _recognizer;
  bool _isListening = false;
  bool _voiceUsed = false;
  List<String> _detectedTags = const [];

  /// Spec 9: shown when the text parses to nothing usable.
  bool _notUnderstood = false;

  /// The AI search is running on what they typed.
  bool _searching = false;

  /// Null until the mic is first tapped.
  SpeechAvailability? _speechAvailability;
  List<String> _speechLocales = const [];
  bool _speakSinhala = false;

  /// Which hint the empty field shows: 0 is the placeholder, then the
  /// examples in turn.
  int _hint = 0;
  Timer? _hintTimer;

  @override
  void initState() {
    super.initState();
    _controller = TextEditingController(text: widget.currentOverride.customQuery ?? '');
    _detectedTags = parseIntentTagsFromText(_controller.text);
    _focus.addListener(() {
      if (mounted) setState(() {});
    });
    _hintTimer = Timer.periodic(kSomethingElseHintEvery, (_) {
      if (!mounted || _controller.text.isNotEmpty || _isListening) return;
      setState(() => _hint = (_hint + 1) % (kSomethingElseExamples.length + 1));
    });
  }

  @override
  void dispose() {
    _hintTimer?.cancel();
    if (_isListening) _recognizer?.cancel();
    _controller.dispose();
    _focus.dispose();
    super.dispose();
  }

  bool get _micDisabled =>
      _speechAvailability == SpeechAvailability.permissionDenied ||
      _speechAvailability == SpeechAvailability.unavailable;

  bool get _offerSinhala => widget.appInSinhala && supportsSinhala(_speechLocales);

  String get _hintText {
    if (_isListening) return 'Listening…';
    if (_hint == 0) return kSomethingElsePlaceholder;
    return 'Try "${kSomethingElseExamples[_hint - 1]}"';
  }

  void _setText(String value) {
    _controller.value = TextEditingValue(
      text: value,
      selection: TextSelection.collapsed(offset: value.length),
    );
  }

  Future<void> _handleMicTap() async {
    if (_searching) return;
    final recognizer = _recognizer ??= widget.speechRecognizer ?? SpeechToTextRecognizer();
    if (_isListening) {
      await recognizer.stop();
      return;
    }
    final availability = await recognizer.initialize();
    if (!mounted) return;
    if (availability != SpeechAvailability.ready) {
      setState(() => _speechAvailability = availability);
      return;
    }
    if (_speechAvailability == null) {
      _speechLocales = await recognizer.localeIds();
      if (!mounted) return;
    }
    final localeId = pickSpeechLocale(_speechLocales, preferSinhala: _speakSinhala && _offerSinhala);
    setState(() {
      _speechAvailability = availability;
      _isListening = true;
      _notUnderstood = false;
    });
    try {
      await recognizer.listen(
        localeId: localeId,
        onResult: (words, isFinal) {
          if (!mounted) return;
          // Live partial text in the field while they speak.
          setState(() => _setText(words));
        },
        onError: (failure) {
          if (!mounted) return;
          setState(() {
            if (failure == SpeechFailure.permissionDenied) {
              _speechAvailability = SpeechAvailability.permissionDenied;
            }
          });
        },
        onDone: _finishListening,
      );
    } catch (_) {
      if (mounted) setState(() => _isListening = false);
    }
  }

  /// Listening stopped: parse the final words exactly like typed text.
  void _finishListening() {
    if (!mounted || !_isListening) return;
    final spoken = _controller.text.trim();
    if (widget.voiceConversation && spoken.isNotEmpty) {
      _isListening = false;
      Navigator.of(context).pop(SomethingElseResult.conversation(spoken));
      return;
    }
    setState(() {
      _isListening = false;
      final heard = _controller.text.trim();
      if (heard.isEmpty) {
        if (!_micDisabled) _notUnderstood = true;
        return;
      }
      _voiceUsed = true;
      _detectedTags = parseIntentTagsFromText(heard);
      _notUnderstood = !queryIsUnderstood(heard);
    });
  }

  Future<void> _submitText() async {
    final query = _controller.text.trim();
    if (query.isEmpty || _searching) return;
    if (_isListening) _recognizer?.cancel();
    unawaited(HapticFeedback.selectionClick());
    final source = _voiceUsed ? MomentOverrideSource.voice : MomentOverrideSource.text;
    Moment moment() => buildCustomMomentFromQuery(
          query,
          areaId: widget.areaId,
          timeSlot: widget.timeSlot,
          source: source,
        );

    // The AI search reads plain sentences ("find a dinner place in Colombo")
    // and finds the places in one go.
    final search = widget.textSearch;
    if (search != null) {
      setState(() {
        _isListening = false;
        _searching = true;
        _notUnderstood = false;
      });
      try {
        final reply = await search(query, sinhala: _speakSinhala && widget.appInSinhala);
        if (!mounted) return;
        Navigator.of(context).pop(
          SomethingElseResult(moment: moment(), source: source, query: query, searchReply: reply),
        );
        return;
      } catch (_) {
        // Offline, signed out or the AI failed: read the words on the phone.
        if (!mounted) return;
        setState(() => _searching = false);
      }
    }

    if (!queryIsUnderstood(query)) {
      // Nothing usable: keep the current results and stay on the sheet.
      setState(() {
        _isListening = false;
        _detectedTags = const [];
        _notUnderstood = true;
      });
      return;
    }
    Navigator.of(context).pop(SomethingElseResult(moment: moment(), source: source, query: query));
  }

  void _pickPreset(Moment preset) {
    unawaited(HapticFeedback.selectionClick());
    Navigator.of(context).pop(
      SomethingElseResult(moment: preset, source: MomentOverrideSource.preset, query: preset.title),
    );
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final presets = widget.presets.isNotEmpty ? widget.presets : kQuickOverridePresets;
    final bottomInset = MediaQuery.viewInsetsOf(context).bottom;
    final micHidden = _speechAvailability == SpeechAvailability.unavailable;
    final calm = MediaQuery.disableAnimationsOf(context);
    final quick = calm ? Duration.zero : const Duration(milliseconds: 160);
    final active = _isListening || _focus.hasFocus;
    final hasText = _controller.text.trim().isNotEmpty;

    // One short line under the field: what's happening, or what went wrong.
    Widget? status;
    if (_searching) {
      status = Row(
        key: const Key('something_else_searching'),
        children: [
          const SizedBox(
            width: 14,
            height: 14,
            child: CircularProgressIndicator(strokeWidth: 2, color: SpottoColors.accent),
          ),
          const SizedBox(width: 8),
          Text(kSomethingElseSearching, style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft)),
        ],
      );
    } else if (_micDisabled) {
      status = Text(
        key: const Key('something_else_speech_message'),
        _speechAvailability == SpeechAvailability.permissionDenied
            ? kSpeechPermissionDeniedMessage
            : kSpeechUnavailableMessage,
        style: text.bodySmall?.copyWith(color: SpottoColors.muted),
      );
    } else if (_notUnderstood) {
      status = Text(
        key: const Key('something_else_not_understood'),
        kSomethingElseNotUnderstood,
        style: text.bodySmall?.copyWith(color: SpottoColors.coral, fontWeight: FontWeight.w600),
      );
    } else if (_detectedTags.isNotEmpty) {
      status = Wrap(
        key: const Key('something_else_detected'),
        spacing: 6,
        runSpacing: 6,
        children: [
          for (final tagId in _detectedTags.take(4))
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
              decoration: BoxDecoration(
                color: SpottoColors.accentTint,
                borderRadius: BorderRadius.circular(999),
              ),
              child: Text(
                TagTaxonomyConfig.resolve(tagId)?.label ?? tagId,
                style: text.labelSmall?.copyWith(color: SpottoColors.accent, fontWeight: FontWeight.w600),
              ),
            ),
        ],
      );
    }

    return SheetScaffold(
      padding: EdgeInsets.fromLTRB(20, 8, 20, 20 + bottomInset),
      child: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    kSomethingElseTitle,
                    style: text.titleLarge?.copyWith(
                      color: SpottoColors.ink,
                      fontWeight: FontWeight.w800,
                      letterSpacing: -0.3,
                    ),
                  ),
                ),
                if (widget.currentOverride.hasOverride)
                  TextButton(
                    key: const Key('something_else_clear'),
                    onPressed: () => Navigator.of(context).pop(const SomethingElseResult.cleared()),
                    style: TextButton.styleFrom(visualDensity: VisualDensity.compact),
                    child: const Text('Reset'),
                  ),
              ],
            ),
            const SizedBox(height: 12),
            // One rounded box: what they type or say, the mic and send.
            AnimatedContainer(
              duration: quick,
              curve: Curves.easeOut,
              decoration: BoxDecoration(
                color: active ? Colors.white : SpottoColors.sand,
                borderRadius: BorderRadius.circular(26),
                border: Border.all(
                  color: _isListening
                      ? SpottoColors.coral
                      : active
                          ? SpottoColors.accent
                          : SpottoColors.line,
                  width: active ? 1.5 : 1.0,
                ),
                boxShadow: active
                    ? const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 14, offset: Offset(0, 4))]
                    : const [],
              ),
              padding: const EdgeInsets.fromLTRB(4, 4, 6, 4),
              child: Row(
                // A long request wraps onto more lines; the mic and send
                // stay by its last line.
                crossAxisAlignment: CrossAxisAlignment.end,
                children: [
                  const Padding(
                    padding: EdgeInsets.fromLTRB(10, 0, 0, 14),
                    child: Icon(Icons.search_rounded, size: 20, color: SpottoColors.muted),
                  ),
                  Expanded(
                    child: TextField(
                      key: const Key('something_else_text_field'),
                      controller: _controller,
                      focusNode: _focus,
                      enabled: !_searching,
                      // Grows with what they type or say (live words while
                      // listening), up to 5 lines, then scrolls inside.
                      minLines: 1,
                      maxLines: 5,
                      keyboardType: TextInputType.text,
                      textInputAction: TextInputAction.search,
                      textCapitalization: TextCapitalization.sentences,
                      onChanged: (val) => setState(() {
                        _voiceUsed = false;
                        _notUnderstood = false;
                        _detectedTags = parseIntentTagsFromText(val);
                      }),
                      onSubmitted: (_) => _submitText(),
                      style: text.bodyLarge?.copyWith(color: SpottoColors.ink),
                      decoration: InputDecoration(
                        hintText: _hintText,
                        hintStyle: text.bodyLarge?.copyWith(color: SpottoColors.muted),
                        border: InputBorder.none,
                        isDense: true,
                        contentPadding: const EdgeInsets.fromLTRB(8, 12, 4, 12),
                      ),
                    ),
                  ),
                  if (!micHidden)
                    IconButton(
                      key: const Key('something_else_mic_button'),
                      tooltip: _micDisabled
                          ? 'Voice unavailable'
                          : _isListening
                              ? 'Stop listening'
                              : 'Speak your request',
                      onPressed: _micDisabled || _searching ? null : _handleMicTap,
                      icon: Icon(
                        _micDisabled
                            ? Icons.mic_off_rounded
                            : _isListening
                                ? Icons.graphic_eq_rounded
                                : Icons.mic_none_rounded,
                        color: _micDisabled
                            ? SpottoColors.muted
                            : _isListening
                                ? SpottoColors.coral
                                : SpottoColors.accent,
                      ),
                    ),
                  // Send: a round arrow, lit once there's something to send.
                  Padding(
                    padding: const EdgeInsets.only(bottom: 2),
                    child: Tooltip(
                      message: 'Search',
                      child: Material(
                        color: hasText || _searching ? SpottoColors.accent : SpottoColors.line,
                        shape: const CircleBorder(),
                        child: InkWell(
                          key: const Key('something_else_apply_button'),
                          customBorder: const CircleBorder(),
                          onTap: hasText && !_searching ? _submitText : null,
                          child: SizedBox(
                            width: 40,
                            height: 40,
                            child: Center(
                              child: _searching
                                  ? const SizedBox(
                                      width: 18,
                                      height: 18,
                                      child: CircularProgressIndicator(strokeWidth: 2.2, color: Colors.white),
                                    )
                                  : const Icon(Icons.arrow_upward_rounded, size: 22, color: Colors.white),
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            ),
            if (!_isListening && _offerSinhala && !_micDisabled)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Wrap(
                  spacing: 6,
                  children: [
                    ChoiceChip(
                      key: const Key('something_else_speech_en'),
                      label: const Text('English'),
                      selected: !_speakSinhala,
                      onSelected: (_) => setState(() => _speakSinhala = false),
                    ),
                    ChoiceChip(
                      key: const Key('something_else_speech_si'),
                      label: const Text('සිංහල'),
                      selected: _speakSinhala,
                      onSelected: (_) => setState(() => _speakSinhala = true),
                    ),
                  ],
                ),
              ),
            AnimatedSize(
              duration: quick,
              curve: Curves.easeOut,
              alignment: Alignment.topLeft,
              child: status == null
                  ? const SizedBox(width: double.infinity)
                  : Padding(
                      padding: const EdgeInsets.fromLTRB(6, 10, 6, 0),
                      child: SizedBox(width: double.infinity, child: status),
                    ),
            ),
            const SizedBox(height: 16),
            // Quick picks: one swipeable row, each with its own picture.
            SizedBox(
              height: 40,
              child: ListView.separated(
                key: const Key('something_else_presets'),
                scrollDirection: Axis.horizontal,
                clipBehavior: Clip.none,
                itemCount: presets.length,
                separatorBuilder: (_, _) => const SizedBox(width: 8),
                itemBuilder: (_, i) {
                  final preset = presets[i];
                  final on = widget.currentOverride.activeMoment?.id == preset.id;
                  final emoji = _kPresetEmoji[preset.id];
                  return PressScale(
                    key: Key('something_else_preset_${preset.id}'),
                    scale: 0.94,
                    onTap: () => _pickPreset(preset),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 14),
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        color: on ? SpottoColors.accentTint : Colors.white,
                        borderRadius: BorderRadius.circular(999),
                        border: Border.all(color: on ? SpottoColors.accent : SpottoColors.line),
                      ),
                      child: Text(
                        emoji == null ? preset.title : '$emoji  ${preset.title}',
                        style: text.labelLarge?.copyWith(color: SpottoColors.ink, fontWeight: FontWeight.w600),
                      ),
                    ),
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Opens [SomethingElseSheet] and returns the chosen [SomethingElseResult], or
/// `null` if dismissed.
Future<SomethingElseResult?> showSomethingElseSheet(
  BuildContext context, {
  MomentOverrideState currentOverride = MomentOverrideState.empty,
  String areaId = 'island',
  String? timeSlot,
  SpeechRecognizer? speechRecognizer,
  bool appInSinhala = false,
  bool voiceConversation = false,
  TypedVibeSearch? textSearch,
}) {
  return showModalBottomSheet<SomethingElseResult>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (_) => SomethingElseSheet(
      currentOverride: currentOverride,
      areaId: areaId,
      timeSlot: timeSlot,
      speechRecognizer: speechRecognizer,
      appInSinhala: appInSinhala,
      voiceConversation: voiceConversation,
      textSearch: textSearch,
    ),
  );
}
