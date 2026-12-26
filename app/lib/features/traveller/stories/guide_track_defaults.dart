// Which language and depth an audio guide opens on: one the traveller asked
// for (a saved guide's track), else the app language and the depth they
// last picked, else English and Standard, else the first track there is.

const kGuideDepthOrder = ['quick', 'standard', 'in_depth'];

/// The language to open [available] in.
String pickGuideLanguage(
  List<String> available, {
  String? requested,
  required String appLanguage,
  String fallback = 'en',
}) {
  if (available.isEmpty) return fallback;
  for (final want in [requested, appLanguage, 'en']) {
    if (want != null && want.isNotEmpty && available.contains(want)) return want;
  }
  return available.first;
}

/// The depth to open [available] at.
String pickGuideDepth(List<String> available, {String? requested, String? lastPicked}) {
  if (available.isEmpty) return 'standard';
  for (final want in [requested, lastPicked, 'standard']) {
    if (want != null && want.isNotEmpty && available.contains(want)) return want;
  }
  return available.first;
}
