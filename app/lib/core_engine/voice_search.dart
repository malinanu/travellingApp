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

  const VoiceSearchReply.question(this.question, {this.questionNumber = 1, this.maxQuestions = 3})
      : isQuestion = true,
        summary = '',
        matches = const [];

  const VoiceSearchReply.results(this.summary, this.matches, {this.maxQuestions = 3})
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
      );
    }
    throw FormatException('voice search: unknown action ${m['action']}');
  }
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
