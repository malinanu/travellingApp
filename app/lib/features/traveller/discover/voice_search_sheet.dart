// The voice conversation that opens when someone speaks into the mic on
// "+ Something else" (with Voice search on). Spotto reads each question
// aloud, listens for the answer on its own, and shows the places it found.
// The only control is the same mic, shown again when it didn't hear them.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/analytics/place_events.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/sheet_scaffold.dart';
import '../../../core_engine/moment_override.dart';
import '../../../core_engine/speech_input.dart';
import '../../../core_engine/todays_plan.dart';
import '../../../core_engine/voice_search.dart';
import '../../../data/repositories/repositories.dart';
import '../place_detail/business_drawer.dart';

enum _VoiceStage { thinking, speaking, listening, heardNothing, results }

const kVoiceHeardNothing = "I didn't catch that. Tap the mic and try again.";
const kVoiceNoPlaces = "I couldn't find a good match nearby. Try saying it another way.";

class VoiceSearchSheet extends ConsumerStatefulWidget {
  /// What they first said into the mic.
  final String firstUtterance;
  final SpeechRecognizer recognizer;
  final bool appInSinhala;

  const VoiceSearchSheet({
    super.key,
    required this.firstUtterance,
    required this.recognizer,
    this.appInSinhala = false,
  });

  @override
  ConsumerState<VoiceSearchSheet> createState() => _VoiceSearchSheetState();
}

class _VoiceSearchSheetState extends ConsumerState<VoiceSearchSheet> {
  final _turns = <VoiceTurn>[];
  _VoiceStage _stage = _VoiceStage.thinking;
  String _heard = '';
  String _summary = '';
  List<VibeMatch> _matches = const [];
  bool _listening = false;
  bool _closing = false;
  LatLngAt? _origin;
  bool _originLoaded = false;
  late final VoiceSpeaker _speaker;

  @override
  void initState() {
    super.initState();
    _speaker = ref.read(voiceSpeakerProvider);
    _turns.add(VoiceTurn.user(widget.firstUtterance));
    unawaited(_send());
  }

  @override
  void dispose() {
    _closing = true;
    unawaited(_speaker.stop());
    if (_listening) unawaited(widget.recognizer.cancel());
    super.dispose();
  }

  bool get _live => mounted && !_closing;

  Future<void> _send() async {
    setState(() => _stage = _VoiceStage.thinking);
    try {
      if (!_originLoaded) {
        _origin = await ref.read(voiceSearchOriginProvider)();
        _originLoaded = true;
      }
      final reply = await ref.read(voiceTurnSenderProvider)(
        List.unmodifiable(_turns),
        at: _origin,
        sinhala: widget.appInSinhala,
      );
      if (!_live) return;
      if (reply.isQuestion) {
        setState(() {
          _turns.add(VoiceTurn.assistant(reply.question));
          _stage = _VoiceStage.speaking;
        });
        await _speaker.speak(reply.question, sinhala: widget.appInSinhala);
        if (_live) await _listen();
        return;
      }
      setState(() {
        _summary = reply.matches.isEmpty ? kVoiceNoPlaces : reply.summary;
        _matches = reply.matches;
        _stage = reply.matches.isEmpty ? _VoiceStage.heardNothing : _VoiceStage.results;
      });
      await _speaker.speak(_summary, sinhala: widget.appInSinhala);
      // Places found: close and show them on the map (numbered pins and a
      // small card) instead of a long list over it.
      if (_live && context.mounted && reply.matches.isNotEmpty) {
        _closing = true;
        Navigator.of(context).pop(VoiceSearchOutcome.results(voiceFallbackQuery(_turns), reply.matches,
            label: reply.label, area: reply.area));
      }
    } catch (_) {
      // Signed out, switched off, offline or the AI failed: hand back what
      // they said so the plain search runs instead.
      if (mounted && !_closing) {
        _closing = true;
        Navigator.of(context).pop(VoiceSearchOutcome.fallback(voiceFallbackQuery(_turns)));
      }
    }
  }

  Future<void> _listen() async {
    final recognizer = widget.recognizer;
    if (_listening) {
      await recognizer.stop();
      return;
    }
    final availability = await recognizer.initialize();
    if (!_live) return;
    if (availability != SpeechAvailability.ready) {
      setState(() => _stage = _VoiceStage.heardNothing);
      return;
    }
    final locales = await recognizer.localeIds();
    if (!_live) return;
    setState(() {
      _heard = '';
      _summary = '';
      _listening = true;
      _stage = _VoiceStage.listening;
    });
    try {
      await recognizer.listen(
        localeId: pickSpeechLocale(locales, preferSinhala: widget.appInSinhala),
        onResult: (words, _) {
          if (_live) setState(() => _heard = words);
        },
        onError: (_) {},
        onDone: _doneListening,
      );
    } catch (_) {
      if (_live) {
        setState(() {
          _listening = false;
          _stage = _VoiceStage.heardNothing;
        });
      }
    }
  }

  void _doneListening() {
    if (!_live || !_listening) return;
    _listening = false;
    final answer = _heard.trim();
    if (answer.isEmpty) {
      setState(() => _stage = _VoiceStage.heardNothing);
      return;
    }
    setState(() {
      _turns.add(VoiceTurn.user(answer));
      _heard = '';
    });
    unawaited(_send());
  }

  String get _statusText => switch (_stage) {
        _VoiceStage.thinking => 'Thinking…',
        _VoiceStage.speaking => '',
        _VoiceStage.listening => _heard.isEmpty ? 'Listening…' : _heard,
        _VoiceStage.heardNothing => _summary.isNotEmpty ? _summary : kVoiceHeardNothing,
        _VoiceStage.results => _summary,
      };

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final maxListHeight = MediaQuery.sizeOf(context).height * 0.45;
    final showMic = _stage == _VoiceStage.listening || _stage == _VoiceStage.heardNothing;
    return SheetScaffold(
      padding: const EdgeInsets.fromLTRB(20, 4, 20, 20),
      child: SafeArea(
        top: false,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text('Voice search',
                style: text.titleLarge?.copyWith(fontWeight: FontWeight.w800, color: SpottoColors.ink)),
            const SizedBox(height: 12),
            for (final t in _turns) _Bubble(turn: t),
            if (_statusText.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  _statusText,
                  key: const Key('voice_search_status'),
                  style: text.bodyMedium?.copyWith(
                    color: _stage == _VoiceStage.results ? SpottoColors.ink : SpottoColors.muted,
                    fontWeight: _stage == _VoiceStage.results ? FontWeight.w600 : null,
                  ),
                ),
              ),
            if (_stage == _VoiceStage.thinking)
              const Padding(
                padding: EdgeInsets.only(top: 12),
                child: LinearProgressIndicator(minHeight: 2),
              ),
            if (showMic)
              Padding(
                padding: const EdgeInsets.only(top: 12),
                child: Center(
                  child: IconButton.filled(
                    key: const Key('voice_search_mic'),
                    tooltip: _listening ? 'Stop listening' : 'Speak',
                    iconSize: 28,
                    style: IconButton.styleFrom(
                      backgroundColor: _listening ? SpottoColors.coral : SpottoColors.accent,
                    ),
                    onPressed: _listen,
                    icon: Icon(_listening ? Icons.stop_rounded : Icons.mic_rounded),
                  ),
                ),
              ),
            if (_stage == _VoiceStage.results && _matches.isNotEmpty)
              ConstrainedBox(
                constraints: BoxConstraints(maxHeight: maxListHeight),
                // Own Material so the rows' tap ripples show on the sheet.
                child: Material(
                  type: MaterialType.transparency,
                  child: ListView.separated(
                    key: const Key('voice_search_results'),
                    shrinkWrap: true,
                    padding: const EdgeInsets.only(top: 8),
                    itemCount: _matches.length,
                    separatorBuilder: (_, _) => const Divider(height: 1, color: SpottoColors.line),
                    itemBuilder: (context, i) => _MatchRow(match: _matches[i]),
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }
}

class _Bubble extends StatelessWidget {
  final VoiceTurn turn;
  const _Bubble({required this.turn});

  @override
  Widget build(BuildContext context) {
    final user = turn.isUser;
    return Align(
      alignment: user ? Alignment.centerRight : Alignment.centerLeft,
      child: Container(
        margin: const EdgeInsets.symmetric(vertical: 3),
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        constraints: BoxConstraints(maxWidth: MediaQuery.sizeOf(context).width * 0.75),
        decoration: BoxDecoration(
          color: user ? SpottoColors.accentTint : Colors.white,
          borderRadius: BorderRadius.circular(14),
          border: Border.all(color: SpottoColors.line),
        ),
        child: Text(turn.text, style: const TextStyle(color: SpottoColors.ink)),
      ),
    );
  }
}

class _MatchRow extends StatelessWidget {
  final VibeMatch match;
  const _MatchRow({required this.match});

  @override
  Widget build(BuildContext context) {
    final place = match.place;
    final why = match.reasons.isNotEmpty ? match.reasons.first : place.type;
    final km = match.distanceKm < 1
        ? '${(match.distanceKm * 1000).round()} m'
        : '${match.distanceKm.toStringAsFixed(1)} km';
    return ListTile(
      contentPadding: EdgeInsets.zero,
      title: Text(place.name,
          style: const TextStyle(fontWeight: FontWeight.w700, color: SpottoColors.ink),
          maxLines: 1,
          overflow: TextOverflow.ellipsis),
      subtitle: Text(
        [if (why.isNotEmpty) why, '$km away'].join(' · '),
        maxLines: 2,
        overflow: TextOverflow.ellipsis,
        style: const TextStyle(color: SpottoColors.muted),
      ),
      trailing: Text('${match.percent}%',
          style: const TextStyle(fontWeight: FontWeight.w800, color: SpottoColors.accent)),
      onTap: () => showBusinessDrawer(context, place, source: PlaceEventSource.search),
    );
  }
}

/// How a voice conversation ended.
class VoiceSearchOutcome {
  /// Everything they said, in order.
  final String query;

  /// The places found; empty when the conversation couldn't run and
  /// [query] should go to the plain search instead.
  final List<VibeMatch> matches;

  /// A short title for the plan chip, and the town searched around when
  /// they named one (both from the server).
  final String label;
  final SearchArea? area;

  const VoiceSearchOutcome.results(this.query, this.matches, {this.label = '', this.area});
  const VoiceSearchOutcome.fallback(this.query)
      : matches = const [],
        label = '',
        area = null;

  bool get hasResults => matches.isNotEmpty;
}

/// Opens the voice conversation. Returns the places it found (to show on
/// the map), the words to run as a plain search when it couldn't run, or
/// null when it was closed.
Future<VoiceSearchOutcome?> showVoiceSearchSheet(
  BuildContext context, {
  required String firstUtterance,
  required SpeechRecognizer recognizer,
  bool appInSinhala = false,
}) {
  return showModalBottomSheet<VoiceSearchOutcome>(
    context: context,
    isScrollControlled: true,
    backgroundColor: Colors.transparent,
    builder: (_) => VoiceSearchSheet(
      firstUtterance: firstUtterance,
      recognizer: recognizer,
      appInSinhala: appInSinhala,
    ),
  );
}
