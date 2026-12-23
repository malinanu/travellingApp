// Core Engine 7/9: Moment overrides + 'Something else' (text & voice).
//
// Manages user-triggered overrides on top of MomentPredictor, parses free-form
// text or voice transcripts into canonical taxonomy tags + Moment, and renders
// the SomethingElseSheet quick-override bottom sheet.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/theme/palette.dart';
import '../core/widgets/press_scale.dart';
import '../core/widgets/sheet_scaffold.dart';
import '../data/catalog/tag_taxonomy.dart';
import '../data/models/core_engine_models.dart';
import 'moment_predictor.dart';
import 'speech_input.dart';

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

  const MomentOverrideState({
    this.activeMoment,
    this.customQuery,
    this.intentTags = const [],
    this.source,
    this.createdAt,
  });

  static const empty = MomentOverrideState();

  bool get hasOverride => activeMoment != null;

  MomentOverrideState copyWith({
    Moment? activeMoment,
    String? customQuery,
    List<String>? intentTags,
    MomentOverrideSource? source,
    DateTime? createdAt,
  }) {
    return MomentOverrideState(
      activeMoment: activeMoment ?? this.activeMoment,
      customQuery: customQuery ?? this.customQuery,
      intentTags: intentTags ?? this.intentTags,
      source: source ?? this.source,
      createdAt: createdAt ?? this.createdAt,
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
  'sunset': ['sunset', 'scenic-viewpoint'],
  'sundowner': ['sunset', 'nightlife'],
  'drinks': ['nightlife'],
  'bar': ['nightlife'],
  'party': ['nightlife', 'social'],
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
  'spa': ['ayurveda-wellness'],
  'massage': ['ayurveda-wellness'],
  'ayurveda': ['ayurveda-wellness'],
  'yoga': ['ayurveda-wellness'],
  'tea': ['tea-experience'],
  'hike': ['hiking'],
  'trek': ['hiking'],
  'safari': ['safari'],
  'wildlife': ['safari'],
  'rain': ['cafe', 'ayurveda-wellness', 'quiet'],
  'indoor': ['cafe', 'quiet'],
  'romantic': ['romantic', 'sunset'],
  'date': ['romantic'],
  'family': ['family-friendly'],
  'kids': ['family-friendly'],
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
    final hints = _keywordTagHints[token];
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

/// Riverpod notifier managing the active [MomentOverrideState].
class MomentOverrideNotifier extends Notifier<MomentOverrideState> {
  @override
  MomentOverrideState build() => MomentOverrideState.empty;

  void applyPreset(Moment preset) {
    state = MomentOverrideState(
      activeMoment: preset,
      customQuery: preset.title,
      intentTags: preset.tags,
      source: MomentOverrideSource.preset,
      createdAt: DateTime.now(),
    );
  }

  void applyCustomText(String query, {String areaId = 'island', String? timeSlot}) {
    final trimmed = query.trim();
    if (trimmed.isEmpty) return;
    final moment = buildCustomMomentFromQuery(
      trimmed,
      areaId: areaId,
      timeSlot: timeSlot,
      source: MomentOverrideSource.text,
    );
    state = MomentOverrideState(
      activeMoment: moment,
      customQuery: trimmed,
      intentTags: moment.tags,
      source: MomentOverrideSource.text,
      createdAt: DateTime.now(),
    );
  }

  void applyVoiceTranscript(String transcript, {String areaId = 'island', String? timeSlot}) {
    final trimmed = transcript.trim();
    if (trimmed.isEmpty) return;
    final moment = buildCustomMomentFromQuery(
      trimmed,
      areaId: areaId,
      timeSlot: timeSlot,
      source: MomentOverrideSource.voice,
    );
    state = MomentOverrideState(
      activeMoment: moment,
      customQuery: trimmed,
      intentTags: moment.tags,
      source: MomentOverrideSource.voice,
      createdAt: DateTime.now(),
    );
  }

  void clear() {
    state = MomentOverrideState.empty;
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

  const SomethingElseResult({
    required Moment this.moment,
    required MomentOverrideSource this.source,
    this.query,
  }) : isCleared = false;

  const SomethingElseResult.cleared()
      : moment = null,
        source = null,
        query = null,
        isCleared = true;
}

/// Shown when a typed or spoken request parses to nothing usable (spec 9).
const kSomethingElseNotUnderstood = "Didn't quite get that. Try picking a chip?";

/// Spec 9 copy for the "+ Something else" field.
const kSomethingElsePlaceholder = "Tell us what you're in the mood for…";
const kSomethingElseExamples = [
  'cheap beers and live music, 4 of us',
  'quiet café to work, AC please',
  'fancy dinner for our anniversary',
];

const kSpeechPermissionDeniedMessage =
    'Microphone access is off, so voice is unavailable. You can still type, or allow it in Settings.';
const kSpeechUnavailableMessage = "Voice input isn't available on this device. You can still type.";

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

  const SomethingElseSheet({
    super.key,
    this.currentOverride = MomentOverrideState.empty,
    this.presets = const [],
    this.areaId = 'island',
    this.timeSlot,
    this.speechRecognizer,
    this.appInSinhala = false,
  });

  @override
  State<SomethingElseSheet> createState() => _SomethingElseSheetState();
}

class _SomethingElseSheetState extends State<SomethingElseSheet> {
  late final TextEditingController _controller;
  SpeechRecognizer? _recognizer;
  bool _isListening = false;
  bool _voiceUsed = false;
  List<String> _detectedTags = const [];

  /// Spec 9: shown when the text parses to nothing usable.
  bool _notUnderstood = false;

  /// Null until the mic is first tapped.
  SpeechAvailability? _speechAvailability;
  List<String> _speechLocales = const [];
  bool _speakSinhala = false;

  @override
  void initState() {
    super.initState();
    _controller = TextEditingController(text: widget.currentOverride.customQuery ?? '');
    _detectedTags = parseIntentTagsFromText(_controller.text);
  }

  @override
  void dispose() {
    if (_isListening) _recognizer?.cancel();
    _controller.dispose();
    super.dispose();
  }

  bool get _micDisabled =>
      _speechAvailability == SpeechAvailability.permissionDenied ||
      _speechAvailability == SpeechAvailability.unavailable;

  bool get _offerSinhala => widget.appInSinhala && supportsSinhala(_speechLocales);

  void _setText(String value) {
    _controller.value = TextEditingValue(
      text: value,
      selection: TextSelection.collapsed(offset: value.length),
    );
  }

  Future<void> _handleMicTap() async {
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
    setState(() {
      _isListening = false;
      final heard = _controller.text.trim();
      if (heard.isEmpty) {
        if (!_micDisabled) _notUnderstood = true;
        return;
      }
      _voiceUsed = true;
      _detectedTags = parseIntentTagsFromText(heard);
      _notUnderstood = _detectedTags.isEmpty;
    });
  }

  void _submitText() {
    final query = _controller.text.trim();
    if (query.isEmpty) return;
    if (_isListening) _recognizer?.cancel();
    final tags = parseIntentTagsFromText(query);
    if (tags.isEmpty) {
      // Nothing usable: keep the current results and stay on the sheet.
      setState(() {
        _isListening = false;
        _detectedTags = const [];
        _notUnderstood = true;
      });
      return;
    }
    final source = _voiceUsed ? MomentOverrideSource.voice : MomentOverrideSource.text;
    final moment = buildCustomMomentFromQuery(
      query,
      areaId: widget.areaId,
      timeSlot: widget.timeSlot,
      source: source,
    );
    Navigator.of(context).pop(
      SomethingElseResult(moment: moment, source: source, query: query),
    );
  }

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final presets = widget.presets.isNotEmpty ? widget.presets : kQuickOverridePresets;
    final bottomInset = MediaQuery.viewInsetsOf(context).bottom;
    final micHidden = _speechAvailability == SpeechAvailability.unavailable;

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
                    'Looking for something else?',
                    style: text.titleMedium?.copyWith(
                      color: SpottoColors.ink,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ),
                if (widget.currentOverride.hasOverride)
                  TextButton(
                    key: const Key('something_else_clear'),
                    onPressed: () =>
                        Navigator.of(context).pop(const SomethingElseResult.cleared()),
                    child: const Text('Reset'),
                  ),
              ],
            ),
            const SizedBox(height: 4),
            Text(
              'Pick a quick vibe, type what you feel like, or tap the mic.',
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            const SizedBox(height: 14),
            // Text + Voice input bar
            Container(
              decoration: BoxDecoration(
                color: Colors.white,
                borderRadius: BorderRadius.circular(16),
                border: Border.all(
                  color: _isListening ? SpottoColors.accent : SpottoColors.line,
                  width: _isListening ? 1.5 : 1.0,
                ),
              ),
              child: Row(
                children: [
                  Expanded(
                    child: TextField(
                      key: const Key('something_else_text_field'),
                      controller: _controller,
                      textInputAction: TextInputAction.search,
                      onChanged: (val) => setState(() {
                        _voiceUsed = false;
                        _notUnderstood = false;
                        _detectedTags = parseIntentTagsFromText(val);
                      }),
                      onSubmitted: (_) => _submitText(),
                      decoration: InputDecoration(
                        hintText: _isListening ? 'Listening…' : kSomethingElsePlaceholder,
                        border: InputBorder.none,
                        contentPadding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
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
                      onPressed: _micDisabled ? null : _handleMicTap,
                      icon: Icon(
                        _micDisabled
                            ? Icons.mic_off_rounded
                            : _isListening
                                ? Icons.mic_rounded
                                : Icons.mic_none_rounded,
                        color: _micDisabled
                            ? SpottoColors.muted
                            : _isListening
                                ? SpottoColors.coral
                                : SpottoColors.accent,
                      ),
                    ),
                  Padding(
                    padding: const EdgeInsets.only(right: 6),
                    child: FilledButton(
                      key: const Key('something_else_apply_button'),
                      onPressed: _controller.text.trim().isEmpty ? null : _submitText,
                      style: FilledButton.styleFrom(
                        backgroundColor: SpottoColors.accent,
                        padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
                        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(12)),
                      ),
                      child: const Text('Go'),
                    ),
                  ),
                ],
              ),
            ),
            const SizedBox(height: 6),
            Text(
              key: const Key('something_else_examples'),
              kSomethingElseExamples.map((e) => '"$e"').join(' · '),
              style: text.bodySmall?.copyWith(color: SpottoColors.muted),
            ),
            if (!_isListening && _offerSinhala && !_micDisabled)
              Padding(
                padding: const EdgeInsets.only(top: 6),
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
            if (_micDisabled) ...[
              const SizedBox(height: 6),
              Text(
                key: const Key('something_else_speech_message'),
                _speechAvailability == SpeechAvailability.permissionDenied
                    ? kSpeechPermissionDeniedMessage
                    : kSpeechUnavailableMessage,
                style: text.bodySmall?.copyWith(color: SpottoColors.muted),
              ),
            ],
            if (_notUnderstood) ...[
              const SizedBox(height: 6),
              Text(
                key: const Key('something_else_not_understood'),
                kSomethingElseNotUnderstood,
                style: text.bodySmall?.copyWith(
                  color: SpottoColors.coral,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ],
            if (_detectedTags.isNotEmpty) ...[
              const SizedBox(height: 8),
              Wrap(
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
                        style: text.labelSmall?.copyWith(
                          color: SpottoColors.accent,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                ],
              ),
            ],
            const SizedBox(height: 16),
            Text(
              'QUICK OVERRIDES',
              style: text.labelSmall?.copyWith(
                color: SpottoColors.muted,
                fontWeight: FontWeight.w700,
                letterSpacing: 0.8,
              ),
            ),
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                for (final preset in presets)
                  PressScale(
                    key: Key('something_else_preset_${preset.id}'),
                    scale: 0.96,
                    onTap: () => Navigator.of(context).pop(
                      SomethingElseResult(
                        moment: preset,
                        source: MomentOverrideSource.preset,
                        query: preset.title,
                      ),
                    ),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
                      decoration: BoxDecoration(
                        color: widget.currentOverride.activeMoment?.id == preset.id
                            ? SpottoColors.accentTint
                            : Colors.white,
                        borderRadius: BorderRadius.circular(999),
                        border: Border.all(
                          color: widget.currentOverride.activeMoment?.id == preset.id
                              ? SpottoColors.accent
                              : SpottoColors.line,
                        ),
                      ),
                      child: Text(
                        preset.title,
                        style: text.labelMedium?.copyWith(
                          color: SpottoColors.ink,
                          fontWeight: FontWeight.w600,
                        ),
                      ),
                    ),
                  ),
              ],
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
    ),
  );
}
