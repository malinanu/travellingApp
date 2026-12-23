// On-device speech-to-text for "+ Something else" (spec section 9).
//
// The sheet talks to [SpeechRecognizer], never to the plugin directly, so
// widget tests can swap in a fake. [SpeechToTextRecognizer] is the real one,
// backed by the speech_to_text package (Android SpeechRecognizer / iOS
// SFSpeechRecognizer).

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:speech_to_text/speech_recognition_error.dart';
import 'package:speech_to_text/speech_recognition_result.dart';
import 'package:speech_to_text/speech_to_text.dart';

/// Whether speech input can be used right now.
enum SpeechAvailability {
  ready,

  /// The person said no to the microphone or speech recognition.
  permissionDenied,

  /// The device has no speech recognition service.
  unavailable,
}

/// Why a listening session ended without a usable transcript.
enum SpeechFailure {
  /// Heard nothing, or nothing it could turn into words.
  noMatch,
  permissionDenied,
  other,
}

/// Small seam over the platform speech recogniser.
abstract class SpeechRecognizer {
  /// Asks for permission the first time and starts the service.
  Future<SpeechAvailability> initialize();

  /// Locale IDs the device can recognise, e.g. `en_US`, `si_LK`.
  Future<List<String>> localeIds();

  /// Starts listening. [onResult] gets live partial text, then the final
  /// text with `isFinal: true`. [onDone] fires once listening has stopped
  /// (silence, [stop], or an error). [onError] fires before [onDone] when it
  /// stopped on an error.
  Future<void> listen({
    required String? localeId,
    required void Function(String text, bool isFinal) onResult,
    required void Function() onDone,
    required void Function(SpeechFailure failure) onError,
  });

  /// Stops listening and delivers the final result.
  Future<void> stop();

  /// Stops listening and drops the result.
  Future<void> cancel();
}

/// Picks the recognition locale for "+ Something else".
///
/// English first: `en_LK`, then `en_US`, then any English. Sinhala (`si_LK`)
/// only when [preferSinhala] is set and the device supports it. Returns null
/// to let the device use its default.
String? pickSpeechLocale(List<String> available, {bool preferSinhala = false}) {
  String norm(String id) => id.replaceAll('-', '_').toLowerCase();
  final byNorm = {for (final id in available) norm(id): id};
  if (preferSinhala && byNorm.containsKey('si_lk')) return byNorm['si_lk'];
  for (final want in const ['en_lk', 'en_us']) {
    if (byNorm.containsKey(want)) return byNorm[want];
  }
  for (final id in available) {
    if (norm(id).startsWith('en')) return id;
  }
  return null;
}

/// Whether the device can recognise Sinhala (`si_LK`).
bool supportsSinhala(List<String> available) =>
    available.any((id) => id.replaceAll('-', '_').toLowerCase() == 'si_lk');

/// The real recogniser, backed by the speech_to_text plugin.
class SpeechToTextRecognizer implements SpeechRecognizer {
  SpeechToTextRecognizer({SpeechToText? speech}) : _speech = speech ?? SpeechToText();

  final SpeechToText _speech;
  bool _ready = false;
  bool _deviceLacksSpeech = false;
  void Function(String, bool)? _onResult;
  void Function()? _onDone;
  void Function(SpeechFailure)? _onError;
  bool _doneSent = false;

  @override
  Future<SpeechAvailability> initialize() async {
    if (_ready) return SpeechAvailability.ready;
    if (_deviceLacksSpeech) return SpeechAvailability.unavailable;
    try {
      _ready = await _speech.initialize(onError: _handleError, onStatus: _handleStatus);
    } catch (_) {
      _ready = false;
    }
    if (_ready) return SpeechAvailability.ready;
    // initialize() is false both when permission was refused and when the
    // device has no recogniser; the permission check tells them apart.
    var permitted = false;
    try {
      permitted = await _speech.hasPermission;
    } catch (_) {}
    if (permitted) {
      _deviceLacksSpeech = true;
      return SpeechAvailability.unavailable;
    }
    return SpeechAvailability.permissionDenied;
  }

  @override
  Future<List<String>> localeIds() async {
    if (!_ready) return const [];
    try {
      final locales = await _speech.locales();
      return [for (final l in locales) l.localeId];
    } catch (_) {
      return const [];
    }
  }

  @override
  Future<void> listen({
    required String? localeId,
    required void Function(String text, bool isFinal) onResult,
    required void Function() onDone,
    required void Function(SpeechFailure failure) onError,
  }) async {
    _onResult = onResult;
    _onDone = onDone;
    _onError = onError;
    _doneSent = false;
    await _speech.listen(
      onResult: _handleResult,
      listenOptions: SpeechListenOptions(
        localeId: localeId,
        partialResults: true,
        listenMode: ListenMode.search,
        cancelOnError: true,
        // Stops by itself after a short silence.
        pauseFor: const Duration(seconds: 3),
        listenFor: const Duration(seconds: 30),
      ),
    );
  }

  @override
  Future<void> stop() => _speech.stop();

  @override
  Future<void> cancel() async {
    _onResult = null;
    _onDone = null;
    _onError = null;
    await _speech.cancel();
  }

  void _handleResult(SpeechRecognitionResult r) {
    _onResult?.call(r.recognizedWords, r.finalResult);
    if (r.finalResult) _sendDone();
  }

  void _handleStatus(String status) {
    if (status == SpeechToText.doneStatus) _sendDone();
  }

  void _handleError(SpeechRecognitionError e) {
    final msg = e.errorMsg;
    final failure = msg.contains('permission')
        ? SpeechFailure.permissionDenied
        : (msg == 'error_no_match' || msg == 'error_speech_timeout')
            ? SpeechFailure.noMatch
            : SpeechFailure.other;
    _onError?.call(failure);
    _sendDone();
  }

  void _sendDone() {
    if (_doneSent) return;
    _doneSent = true;
    _onDone?.call();
  }
}

/// The app's speech recogniser. Override in tests with a fake.
final speechRecognizerProvider = Provider<SpeechRecognizer>((ref) => SpeechToTextRecognizer());
