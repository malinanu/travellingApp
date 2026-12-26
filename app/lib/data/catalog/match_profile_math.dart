// The onboarding slider formula (Matching & Onboarding Spec section 4, "How
// the answers become the profile"), mirrored from the server's
// internal/matchprofile so the U8 summary can show the vibe words before
// anything is saved. The server recomputes everything on save; its numbers
// are the ones matching uses. Keep the two in step: both are tested with
// the spec's own example (T1, T5, T7, T9 + Both/left/left → 2.9/1.6/1.8).

import 'spotto_taxonomy.dart';

/// The three vibe sliders, in the spec's order.
const kVibeSliders = ['energy', 'style', 'crowd'];

/// U4 answers.
const kPairLeft = 'left';
const kPairRight = 'right';
const kPairBoth = 'both';

/// The U4 "Which sounds more like you?" pairs: slider, left, right.
const kThisOrThatPairs = [
  ('energy', 'A quiet corner', 'A buzzing crowd'),
  ('style', 'Rice & curry spot', 'Fancy restaurant'),
  ('crowd', 'Local favourite', 'International crowd'),
];

/// Skip defaults (spec section 2 and the "skipped all of onboarding" case).
const kDefaultSlider = 3.0;
const kDefaultBudgetTier = 2;
const kDefaultCompany = 'comp_friends';
const kDefaultAlcohol = 'sometimes';

/// U4 value of an answer: left 1, right 5, Both 3; null when unanswered.
double? pairValue(String? answer) => switch (answer) {
  kPairLeft => 1,
  kPairRight => 5,
  kPairBoth => 3,
  _ => null,
};

/// 0.6 × this-or-that + 0.4 × photo average when both exist, whichever one
/// exists otherwise, else 3.0; rounded to a tenth and kept within 1–5.
double sliderValue(double? thisOrThat, double? photoAvg) {
  final double v;
  if (thisOrThat != null && photoAvg != null) {
    v = 0.6 * thisOrThat + 0.4 * photoAvg;
  } else {
    v = thisOrThat ?? photoAvg ?? kDefaultSlider;
  }
  final rounded = (v * 10).round() / 10;
  return rounded.clamp(1.0, 5.0).toDouble();
}

/// Average of one slider over the picked tiles; null if none is known.
double? photoAverage(SpottoTaxonomy tx, String slider, Iterable<String> tileIds) {
  final tiles = {for (final t in tx.photoTiles) t.id: t};
  var sum = 0.0;
  var n = 0;
  for (final id in tileIds) {
    final t = tiles[id];
    if (t == null) continue;
    sum += switch (slider) {
      'energy' => t.energy,
      'style' => t.style,
      'crowd' => t.crowd,
      _ => 0,
    };
    n++;
  }
  return n == 0 ? null : sum / n;
}

/// The three slider values for these answers. [thisOrThat] maps a slider
/// ID to its U4 answer.
Map<String, double> computeSliders(SpottoTaxonomy tx, Iterable<String> tileIds, Map<String, String> thisOrThat) => {
  for (final s in kVibeSliders) s: sliderValue(pairValue(thisOrThat[s]), photoAverage(tx, s, tileIds)),
};

/// The U8 words for the sliders, e.g. ["Easy buzz", "Casual", "Local favourites"].
List<String> vibeWords(SpottoTaxonomy tx, Map<String, double> sliders) => [
  for (final s in kVibeSliders) tx.sliderWord(s, sliders[s] ?? kDefaultSlider),
];
