import 'package:spotto/core_engine/speech_input.dart';

/// Scripted [SpeechRecognizer] for widget tests.
class FakeSpeechRecognizer implements SpeechRecognizer {
  FakeSpeechRecognizer({
    this.availability = SpeechAvailability.ready,
    this.partials = const [],
    this.finalText,
    this.failure,
    this.locales = const ['en_US', 'en_LK'],
    this.holdUntilStopped = false,
  });

  final SpeechAvailability availability;
  final List<String> partials;
  final String? finalText;
  final SpeechFailure? failure;
  final List<String> locales;

  /// Keep "listening" until [stop] is called (tap-to-stop).
  final bool holdUntilStopped;

  int initializeCalls = 0;
  String? lastLocaleId;
  bool cancelled = false;
  void Function(String, bool)? _onResult;
  void Function()? _onDone;

  @override
  Future<SpeechAvailability> initialize() async {
    initializeCalls++;
    return availability;
  }

  @override
  Future<List<String>> localeIds() async => locales;

  @override
  Future<void> listen({
    required String? localeId,
    required void Function(String text, bool isFinal) onResult,
    required void Function() onDone,
    required void Function(SpeechFailure failure) onError,
  }) async {
    lastLocaleId = localeId;
    _onResult = onResult;
    _onDone = onDone;
    for (final p in partials) {
      onResult(p, false);
    }
    if (holdUntilStopped) return;
    _finish(onError);
  }

  void _finish(void Function(SpeechFailure)? onError) {
    if (failure != null) onError?.call(failure!);
    if (finalText != null) _onResult?.call(finalText!, true);
    _onDone?.call();
  }

  @override
  Future<void> stop() async => _finish(null);

  @override
  Future<void> cancel() async => cancelled = true;
}
