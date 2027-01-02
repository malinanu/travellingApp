// Conversational voice search: the traveller speaks, Spotto asks at most a
// few short questions out loud, then shows matching places.
//
// Speech-to-text and text-to-speech both run on the phone. Each turn is one
// call to POST /api/v1/voice-search/turn, where one small AI text call
// decides whether to ask another question or search. The server caps the
// number of questions (admin App config > Voice search, default 3), so the
// app just follows its lead.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_tts/flutter_tts.dart';

import '../core/remote_config/remote_app_config.dart';
import '../data/repositories/repositories.dart';
import 'moment_override.dart';
import 'todays_plan.dart';

const kVoiceSearchTurnPath = '/api/v1/voice-search/turn';

/// One line of the conversation.
class VoiceTurn {
  /// `user` or `assistant`.
  final String role;
  final String text;

  const VoiceTurn.user(this.text) : role = 'user';
  const VoiceTurn.assistant(this.text) : role = 'assistant';

  bool get isUser => role == 'user';

  Map<String, dynamic> toJson() => {'role': role, 'text': text};
}

/// The server's answer to one turn: another question, or the places found.
class VoiceSearchReply {
  final bool isQuestion;
  final String question;
  final int questionNumber;
  final int maxQuestions;
  final String summary;
  final List<VibeMatch> matches;

  /// A short title for the plan chip ("Dinner in Colombo"); empty when the
  /// server gave none.
  final String label;

  /// The town the search was centred on, when they named one.
  final SearchArea? area;

  const VoiceSearchReply.question(this.question, {this.questionNumber = 1, this.maxQuestions = 3})
      : isQuestion = true,
        summary = '',
        matches = const [],
        label = '',
        area = null;

  const VoiceSearchReply.results(this.summary, this.matches, {this.maxQuestions = 3, this.label = '', this.area})
      : isQuestion = false,
        question = '',
        questionNumber = 0;

  /// Throws on a malformed body.
  factory VoiceSearchReply.fromJson(Object? body) {
    final m = body as Map;
    final maxQ = (m['maxQuestions'] as num?)?.toInt() ?? 3;
    if (m['action'] == 'ask') {
      final q = (m['question'] as String?)?.trim() ?? '';
      if (q.isEmpty) throw const FormatException('voice search: empty question');
      return VoiceSearchReply.question(q,
          questionNumber: (m['questionNumber'] as num?)?.toInt() ?? 1, maxQuestions: maxQ);
    }
    if (m['action'] == 'search') {
      return VoiceSearchReply.results(
        (m['summary'] as String?)?.trim() ?? '',
        parseServerMatches(m['match']),
        maxQuestions: maxQ,
        label: (m['label'] as String?)?.trim() ?? '',
        area: _areaFromJson(m['area']),
      );
    }
    throw FormatException('voice search: unknown action ${m['action']}');
  }
}

SearchArea? _areaFromJson(Object? v) {
  if (v is! Map) return null;
  final name = v['name'];
  final lat = v['lat'];
  final lng = v['lng'];
  if (name is! String || name.trim().isEmpty || lat is! num || lng is! num) return null;
  final la = lat.toDouble(), ln = lng.toDouble();
  if (!la.isFinite || !ln.isFinite || la.abs() > 90 || ln.abs() > 180 || (la == 0 && ln == 0)) return null;
  return (name: name.trim(), lat: la, lng: ln);
}

/// Sends the conversation so far; returns the next step.
typedef VoiceTurnSender = Future<VoiceSearchReply> Function(
  List<VoiceTurn> turns, {
  LatLngAt? at,
  bool sinhala,
});

/// Calls the server; overridable in tests.
final voiceTurnSenderProvider = Provider<VoiceTurnSender>((ref) {
  final api = ref.watch(apiProvider);
  return (turns, {at, sinhala = false}) async {
    final res = await api.dio.post(kVoiceSearchTurnPath, data: {
      'turns': [for (final t in turns) t.toJson()],
      if (at != null && at.lat.isFinite && at.lng.isFinite) ...{'lat': at.lat, 'lng': at.lng},
      'language': sinhala ? 'si' : 'en',
    });
    return VoiceSearchReply.fromJson(res.data);
  };
});

/// A typed request ("find a dinner place in Colombo") sent to the same AI
/// search in one go, with no follow-up questions (mode "text"). Throws when
/// it can't run (signed out, switched off, offline): the sheet then falls
/// back to reading the words on the phone.
typedef TypedVibeSearch = Future<VoiceSearchReply> Function(String text, {bool sinhala});

/// Null when the AI search is off for this traveller (signed out, or the
/// admin's voice search flag is off); overridable in tests.
final typedVibeSearchProvider = Provider<TypedVibeSearch?>((ref) {
  if (!ref.watch(voiceConversationAvailableProvider)) return null;
  final api = ref.watch(apiProvider);
  final origin = ref.watch(voiceSearchOriginProvider);
  return (text, {sinhala = false}) async {
    final at = await origin();
    final res = await api.dio.post(kVoiceSearchTurnPath, data: {
      'turns': [VoiceTurn.user(text.trim()).toJson()],
      if (at != null && at.lat.isFinite && at.lng.isFinite) ...{'lat': at.lat, 'lng': at.lng},
      'language': sinhala ? 'si' : 'en',
      'mode': 'text',
    });
    final reply = VoiceSearchReply.fromJson(res.data);
    if (reply.isQuestion) throw const FormatException('typed search: the server asked a question');
    return reply;
  };
});

/// Where to search from: the device if location is on, else the map's
/// centre, else nowhere (the server then uses its default).
final voiceSearchOriginProvider = Provider<Future<LatLngAt?> Function()>((ref) {
  return () async {
    try {
      final (pos, result) = await ref.read(devicePositionProvider.future);
      if (result == DeviceLocationResult.granted) return pos;
    } catch (_) {
      // Fall through to the map centre.
    }
    return ref.read(mapCenterProvider);
  };
});

/// Reads text aloud. A seam over flutter_tts so widget tests can fake it.
abstract class VoiceSpeaker {
  /// Speaks [text] and completes when it has finished (or failed).
  Future<void> speak(String text, {bool sinhala = false});

  Future<void> stop();
}

/// The real speaker, backed by the phone's own text-to-speech.
class FlutterTtsSpeaker implements VoiceSpeaker {
  FlutterTts? _tts;
  bool? _sinhala;

  Future<FlutterTts> _ready(bool sinhala) async {
    final tts = _tts ??= FlutterTts();
    if (_sinhala != sinhala) {
      _sinhala = sinhala;
      await tts.awaitSpeakCompletion(true);
      try {
        // Not every phone has a Sinhala voice; then the default voice reads it.
        if (sinhala && await tts.isLanguageAvailable('si-LK') == true) {
          await tts.setLanguage('si-LK');
        } else {
          await tts.setLanguage('en-US');
        }
      } catch (_) {}
    }
    return tts;
  }

  @override
  Future<void> speak(String text, {bool sinhala = false}) async {
    if (text.trim().isEmpty) return;
    try {
      final tts = await _ready(sinhala);
      await tts.speak(text);
    } catch (_) {
      // Speaking is a nicety: the words are on screen too.
    }
  }

  @override
  Future<void> stop() async {
    try {
      await _tts?.stop();
    } catch (_) {}
  }
}

final voiceSpeakerProvider = Provider<VoiceSpeaker>((ref) {
  final speaker = FlutterTtsSpeaker();
  ref.onDispose(speaker.stop);
  return speaker;
});

/// Whether the mic in "+ Something else" starts a conversation (signed in
/// and the admin's Voice search switch on). When false, the mic only fills
/// the text box, as before.
final voiceConversationAvailableProvider = Provider<bool>(
  (ref) => ref.watch(authProvider) && ref.watch(remoteAppConfigProvider).flagOn(AppFlags.voiceSearch),
);

/// The words to fall back on when the conversation can't run: everything
/// the traveller said, in order.
String voiceFallbackQuery(List<VoiceTurn> turns) =>
    [for (final t in turns) if (t.isUser) t.text.trim()].where((t) => t.isNotEmpty).join(', ');
