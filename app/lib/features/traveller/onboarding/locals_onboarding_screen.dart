// Locals onboarding, U0–U8 (Matching & Onboarding Spec section 4): welcome,
// home/work area (required), company, photo picks, this-or-that, budget,
// food & drink, interests, then "Here's your vibe". One question per screen;
// every screen except U1 can be skipped and skipped answers get the
// server's defaults. All options come from the shared taxonomy
// (spottoTaxonomyProvider), never hard-coded labels.
//
// Before U1 one question asks "Are you living in Sri Lanka or visiting?"
// (two choices, a tap moves on). Living here keeps the flow above.
// Visiting skips the home area: it asks the last day of the trip (optional)
// and trip interests (the visitor chips when the taxonomy has them), then
// the summary, and saves user_kind = visitor.
//
// The answers are saved with PUT /me/match-profile (matchProfileProvider),
// which computes the profile; the slider words on U8 use the same formula
// (match_profile_math.dart). With [editing] the same screens reopen from
// Profile → "Edit your vibe", filled with the user's answers. With
// [onlySteps] only those screens open (Home → "Finish your vibe", or a
// skipped question asked later), also filled with the user's answers.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/brand.g.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/l10n/language_selector_sheet.dart';
import '../../../core/storage/local_store.dart';
import '../../../core/theme/palette.dart';
import '../../../core/utils/analytics_service.dart';
import '../../../core/widgets/pill.dart';
import '../../../data/catalog/match_profile_math.dart';
import '../../../data/catalog/spotto_taxonomy.dart';
import '../../../data/repositories/match_profile_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/spotto_taxonomy_repository.dart';

typedef OnboardingLatLng = ({double lat, double lng});

/// The device position for "Use my location" (asks for permission); null
/// when denied or unavailable. Overridable in tests.
final onboardingLocationProvider = Provider<Future<OnboardingLatLng?> Function()>(
  (ref) => () async {
    final (pos, _) = await bestEffortPosition();
    return pos == null ? null : (lat: pos.latitude, lng: pos.longitude);
  },
);

/// U6 Food chips in the spec's on-screen order (labels from the taxonomy).
const _dietaryOrder = [
  'diet_vegetarian',
  'diet_vegan',
  'diet_halal',
  'diet_gluten_free',
  'diet_no_beef',
  'diet_no_pork',
];

const _companyIcons = {
  'comp_solo': Icons.person_outline,
  'comp_couple': Icons.favorite_border,
  'comp_friends': Icons.groups_outlined,
  'comp_family_kids': Icons.family_restroom,
  'comp_colleagues': Icons.work_outline,
  'comp_large_group': Icons.celebration_outlined,
};

/// Visitor interest chips (trip layer spec). U7 shows the ones the loaded
/// taxonomy has to a visitor; without any, the usual chips.
const kVisitorInterestChipIds = [
  'int_heritage_temples',
  'int_wildlife',
  'int_beaches',
  'int_hiking',
  'int_surfing',
  'int_tea_country',
  'int_viewpoints',
  'int_markets',
  'int_culture_shows',
  'int_wellness_ayurveda',
  'int_food_trails',
];

/// The U7 chips for a visitor: the visitor chips present in [chips], in
/// their taxonomy order, or all of [chips] when none is present.
List<InterestChip> visitorInterestChips(List<InterestChip> chips) {
  final visitor = [
    for (final c in chips)
      if (kVisitorInterestChipIds.contains(c.id)) c,
  ];
  return visitor.isEmpty ? chips : visitor;
}

/// U4 pairs: slider, left label, right label (spec copy).
const _pairQuestions = kThisOrThatPairs;

/// Placeholder gradients for the U3 tiles until real photos exist.
const _tileGradients = [
  [Color(0xFFF59E5B), Color(0xFF8E3B6B)], // beach bar sunset
  [Color(0xFF2C3E70), Color(0xFF8A4FBF)], // rooftop night
  [Color(0xFFE8A33D), Color(0xFF9C5B1C)], // rice & curry
  [Color(0xFF3B2F2F), Color(0xFFD9822B)], // kottu stall
  [Color(0xFF8D6E63), Color(0xFF3E2723)], // coffee café
  [Color(0xFF5D1F2E), Color(0xFFE0A458)], // candlelit
  [Color(0xFF1B263B), Color(0xFFB5179E)], // live band
  [Color(0xFF240046), Color(0xFF00B4D8)], // dance floor
  [Color(0xFF7CB342), Color(0xFF33691E)], // garden brunch
  [Color(0xFFFFB74D), Color(0xFF4DB6AC)], // family play area
  [Color(0xFF1E5631), Color(0xFF0B6F86)], // sports bar
  [Color(0xFFA5D6A7), Color(0xFF0E8C8A)], // healthy bowl
];

class LocalsOnboardingScreen extends ConsumerStatefulWidget {
  /// Reopened from the profile: starts at U1 with the saved answers, Skip
  /// keeps an answer as it is, and U8 saves and closes.
  final bool editing;

  /// Finish your vibe: just these question screens (1–7), in order, then
  /// the U8 summary, which saves and closes. Answers are kept like
  /// [editing].
  final List<int>? onlySteps;

  /// U7 chips (int_*) to show already picked, on top of the saved answer
  /// (ask-again P2 opens U7 with the chip for the results just seen).
  final List<String> pickInterests;

  const LocalsOnboardingScreen({super.key, this.editing = false, this.onlySteps, this.pickInterests = const []});

  @override
  ConsumerState<LocalsOnboardingScreen> createState() => _LocalsOnboardingScreenState();
}

class _LocalsOnboardingScreenState extends ConsumerState<LocalsOnboardingScreen> {
  static const _lastQuestion = 7; // U7; U8 is the summary
  static const _summaryStep = 8;

  /// "Living here or visiting?" (before U1) and a visitor's last day. Not
  /// server question IDs: they are never sent as skipped.
  static const _kindStep = 20;
  static const _datesStep = 21;

  late int _step;

  /// kUserKindLocal / kUserKindVisitor; null until the first question is
  /// answered on a first run.
  String? _userKind;

  /// A visitor's last day (YYYY-MM-DD), or null.
  String? _visitUntil;

  String? _homeArea;
  String? _workArea;
  bool _worksFromHome = false;
  OnboardingLatLng? _location;
  bool _locating = false;
  String? _locationNote;

  final List<String> _company = [];
  final List<String> _tiles = [];
  final Map<String, String> _pairs = {};
  int? _budget;
  final Set<String> _dietary = {};
  bool _noRestrictions = false;
  String? _alcohol;
  final List<String> _interests = [];

  /// Questions (and parts) the user skipped in this run.
  final Set<String> _skipped = {};

  /// U0 "Skip for now": U1, then straight home.
  bool _quick = false;
  bool _saving = false;
  String? _error;

  @override
  void initState() {
    super.initState();
    if (_editing) {
      final profile = ref.read(matchProfileProvider);
      _userKind = profile.userKind;
      final until = profile.visitUntil;
      _visitUntil = until == null ? null : visitDateString(until);
      _prefill(profile.answers);
    }
    for (final id in widget.pickInterests) {
      if (!_interests.contains(id)) _interests.add(id);
    }
    _step = _editing ? _sequence.first : 0;
    WidgetsBinding.instance.addPostFrameCallback((_) => _log('shown'));
  }

  void _prefill(MatchAnswers a) {
    _homeArea = a.homeArea;
    _worksFromHome = a.workArea == '';
    _workArea = (a.workArea?.isEmpty ?? true) ? null : a.workArea;
    _company.addAll(a.company ?? const []);
    _tiles.addAll(a.photoTiles ?? const []);
    _pairs.addAll(a.thisOrThat);
    _budget = a.budgetTier;
    _dietary.addAll(a.dietary ?? const []);
    _noRestrictions = a.dietary != null && a.dietary!.isEmpty;
    _alcohol = a.alcohol;
    _interests.addAll(a.interests ?? const []);
  }

  String get _stepId => switch (_step) {
    _kindStep => 'kind',
    _datesStep => 'visit_dates',
    _ => 'U$_step',
  };

  /// Reopened with the saved answers (Edit your vibe, or Finish your vibe).
  bool get _editing => widget.editing || widget.onlySteps != null;

  bool get _visitor => _userKind == kUserKindVisitor;

  /// This run asks "Living here or visiting?" (not Finish your vibe).
  bool get _asksKind => _sequence.contains(_kindStep);

  /// The question screens this run shows, in order (U8 follows the last).
  /// Finish your vibe asks only its steps (never U1 for a visitor). A full
  /// run starts with the living-here-or-visiting question; a local then
  /// gets U1–U7, a visitor their last day and U7 (U2–U6 too when editing,
  /// in case they answered them later).
  List<int> get _sequence {
    final only = [
      for (final s in {...?widget.onlySteps})
        if (s >= 1 && s <= _lastQuestion && !(_visitor && s == 1)) s,
    ]..sort();
    if (only.isNotEmpty) return only;
    if (!_visitor) return [_kindStep, for (var i = 1; i <= _lastQuestion; i++) i];
    return [
      _kindStep,
      _datesStep,
      if (_editing) ...[for (var i = 2; i < _lastQuestion; i++) i],
      _lastQuestion,
    ];
  }

  bool get _atFirstEditStep => _editing && _step == _sequence.first;

  int get _nextStep {
    final i = _sequence.indexOf(_step);
    return i < 0 || i == _sequence.length - 1 ? _summaryStep : _sequence[i + 1];
  }

  int get _prevStep {
    if (_step == _summaryStep) return _sequence.last;
    final i = _sequence.indexOf(_step);
    return i <= 0 ? 0 : _sequence[i - 1];
  }

  void _log(String action) => AnalyticsService.instance.logEvent(
    AnalyticsEvent.onboardingStep,
    properties: {
      'step': _stepId,
      'action': action,
      'mode': widget.onlySteps != null ? 'finish' : (widget.editing ? 'edit' : 'first_run'),
    },
  );

  void _goTo(int step) {
    setState(() {
      _error = null;
      _step = step;
    });
    _log('shown');
  }

  void _continue() {
    _log('answered');
    final q = _stepId;
    _skipped.remove(q);
    switch (_step) {
      case 4:
        _skipped.removeAll([OnboardingQuestion.energyPair, OnboardingQuestion.stylePair, OnboardingQuestion.crowdPair]);
        for (final (slider, _, _) in _pairQuestions) {
          if (!_pairs.containsKey(slider)) _skipped.add('U4.$slider');
        }
      case 6:
        _skipped.removeAll([OnboardingQuestion.dietary, OnboardingQuestion.alcohol]);
        if (_dietary.isEmpty && !_noRestrictions) _skipped.add(OnboardingQuestion.dietary);
        if (_alcohol == null) _skipped.add(OnboardingQuestion.alcohol);
    }
    if (_step == 1 && _quick) {
      for (final q in OnboardingQuestion.all.skip(1)) {
        _skipped.add(q);
      }
      _finish();
      return;
    }
    _goTo(_nextStep);
  }

  /// The first question: a tap answers it and moves on.
  void _chooseKind(String kind) {
    _log('answered');
    setState(() => _userKind = kind);
    if (_quick && kind == kUserKindVisitor) {
      // "Skip for now": a visitor has nothing required, so straight home.
      for (final q in OnboardingQuestion.all.skip(1)) {
        _skipped.add(q);
      }
      _finish();
      return;
    }
    _goTo(_nextStep);
  }

  void _skip() {
    _log('skipped');
    if (!_editing) {
      setState(() {
        if (_step != _datesStep) _skipped.add(_stepId);
        switch (_step) {
          case _datesStep:
            _visitUntil = null;
          case 2:
            _company.clear();
          case 3:
            _tiles.clear();
          case 4:
            _pairs.clear();
          case 5:
            _budget = null;
          case 6:
            _dietary.clear();
            _noRestrictions = false;
            _alcohol = null;
          case 7:
            _interests.clear();
        }
      });
    }
    _goTo(_nextStep);
  }

  void _back() {
    _log('back');
    if (_step == 0 || _atFirstEditStep) {
      if (context.canPop()) context.pop();
      return;
    }
    // From the U8 summary after "Skip for now" there is nothing in between.
    _goTo(_prevStep);
  }

  MatchAnswers _answers() {
    // A skipped question sends nothing (the server applies its default);
    // when editing, Skip keeps the answer, so everything is sent.
    List<String>? list(String q, List<String> v) => !_editing && _skipped.contains(q) ? null : List.of(v);
    return MatchAnswers(
      homeArea: _visitor && !_editing ? null : _homeArea,
      workArea: _worksFromHome ? '' : _workArea,
      company: _company.isEmpty ? null : list(OnboardingQuestion.company, _company),
      photoTiles: _tiles.isEmpty ? null : list(OnboardingQuestion.photos, _tiles),
      thisOrThat: Map.of(_pairs),
      budgetTier: _budget,
      dietary: _noRestrictions ? const [] : (_dietary.isEmpty ? null : _dietaryOrderFor(_dietary).toList()),
      alcohol: _alcohol,
      interests: list(OnboardingQuestion.interests, _interests),
    );
  }

  Iterable<String> _dietaryOrderFor(Set<String> picked) => [
    for (final d in _dietaryOrder)
      if (picked.contains(d)) d,
    for (final d in picked)
      if (!_dietaryOrder.contains(d)) d,
  ];

  Future<void> _finish() async {
    if (_saving) return;
    setState(() {
      _saving = true;
      _error = null;
    });
    final notifier = ref.read(matchProfileProvider.notifier);
    final error = await notifier.save(
      answers: _answers(),
      skipped: _editing ? const [] : _skipped.toList(),
      location: _location,
      // Finish your vibe doesn't ask the first question: the server keeps
      // the stored kind and date. Editing a visitor with no date sends "".
      userKind: _asksKind ? _userKind : null,
      visitUntil: _asksKind && _visitor ? (_visitUntil ?? (_editing ? '' : null)) : null,
    );
    if (!mounted) return;
    if (error != null) {
      setState(() {
        _saving = false;
        _error = error;
      });
      return;
    }
    _log('finished');
    if (_editing) {
      if (context.canPop()) {
        context.pop();
      } else {
        context.go(widget.onlySteps != null ? '/t' : '/t/profile');
      }
      return;
    }
    final store = ref.read(localStoreProvider);
    await store.setBool(StoreKeys.onboarded, true);
    if (ref.read(authProvider)) {
      await ref.read(hasSelectedLanguageProvider.notifier).markSelected();
    }
    if (mounted) context.go('/t');
  }

  Future<void> _useMyLocation(SpottoTaxonomy tx) async {
    setState(() {
      _locating = true;
      _locationNote = null;
    });
    final pos = await ref.read(onboardingLocationProvider)();
    if (!mounted) return;
    final near = pos == null ? null : tx.nearestArea(pos.lat, pos.lng);
    setState(() {
      _locating = false;
      if (near == null) {
        _locationNote = 'We couldn\'t get your location. Pick your area from the list.';
      } else {
        _location = pos;
        _homeArea = near.id;
      }
    });
  }

  Future<void> _pickVisitUntil() async {
    final now = DateTime.now();
    final today = DateTime(now.year, now.month, now.day);
    final last = today.add(const Duration(days: 400));
    var initial = parseVisitDate(_visitUntil) ?? today;
    if (initial.isBefore(today)) initial = today;
    if (initial.isAfter(last)) initial = last;
    final picked = await showDatePicker(
      context: context,
      initialDate: initial,
      firstDate: today,
      lastDate: last,
      helpText: 'Last day in Sri Lanka',
    );
    if (picked == null || !mounted) return;
    setState(() => _visitUntil = visitDateString(picked));
  }

  Future<void> _pickArea(SpottoTaxonomy tx, {required bool work}) async {
    final picked = await showModalBottomSheet<String>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      builder: (_) => _AreaPickerSheet(areas: tx.areas, selected: work ? _workArea : _homeArea),
    );
    if (picked == null || !mounted) return;
    setState(() {
      if (work) {
        _workArea = picked;
        _worksFromHome = false;
      } else {
        _homeArea = picked;
      }
    });
  }

  // ── build ─────────────────────────────────────────────────────────

  @override
  Widget build(BuildContext context) {
    final tx = ref.watch(spottoTaxonomyProvider).value;
    return PopScope(
      canPop: _step == 0 || _atFirstEditStep,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) _back();
      },
      child: Scaffold(
        backgroundColor: SpottoColors.sand,
        body: SafeArea(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(24, 12, 24, 24),
            child: tx == null ? const Center(child: CircularProgressIndicator()) : _body(context, tx),
          ),
        ),
      ),
    );
  }

  Widget _body(BuildContext context, SpottoTaxonomy tx) {
    if (_step == 0) return _welcome(context);
    if (_step == _kindStep) return _kindQuestion(context);
    if (_step == _summaryStep) return _summary(context, tx);
    final (title, subtitle, content, canContinue) = switch (_step) {
      _datesStep => (
        'When does your trip end?',
        'Optional. It helps us plan your days.',
        _datesQuestion(),
        _visitUntil != null,
      ),
      1 => ('Where do you spend most of your time?', null, _areaStep(tx), _homeArea != null),
      2 => (
        'Who do you usually go out with?',
        'Pick up to 3. You can change this every time.',
        _companyStep(tx),
        _company.isNotEmpty,
      ),
      3 => ('Tap the places you\'d love to be right now.', 'Pick at least 3.', _photoStep(tx), _tiles.length >= 3),
      4 => ('Which sounds more like you?', null, _pairsStep(), _pairs.isNotEmpty),
      5 => (
        'What do you usually spend per person when you go out?',
        'Food plus a drink. You can splurge any time.',
        _budgetStep(tx),
        _budget != null,
      ),
      6 => (
        'Anything we should know about food and drink?',
        null,
        _foodStep(tx),
        _dietary.isNotEmpty || _noRestrictions || _alcohol != null,
      ),
      _ => (
        _visitor ? 'What do you want to do on your trip?' : 'What are you into?',
        'Pick as many as you like.',
        _interestsStep(tx),
        true,
      ),
    };
    final text = Theme.of(context).textTheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _header(),
        const SizedBox(height: 16),
        Text(title, style: text.headlineSmall),
        if (subtitle != null) ...[
          const SizedBox(height: 4),
          Text(subtitle, style: text.bodyMedium?.copyWith(color: SpottoColors.muted)),
        ],
        const SizedBox(height: 16),
        Expanded(child: content),
        const SizedBox(height: 12),
        FilledButton(
          onPressed: canContinue ? _continue : null,
          style: FilledButton.styleFrom(minimumSize: const Size.fromHeight(52)),
          child: const Text('Continue'),
        ),
      ],
    );
  }

  Widget _header() {
    // Progress over this run's questions; the first question and U1 are
    // required, so they have no Skip.
    return Row(
      children: [
        IconButton(onPressed: _back, icon: const Icon(Icons.arrow_back_rounded), tooltip: 'Back'),
        const SizedBox(width: 4),
        Expanded(
          child: ClipRRect(
            borderRadius: BorderRadius.circular(999),
            child: LinearProgressIndicator(
              value: (_sequence.indexOf(_step) + 1) / _sequence.length,
              minHeight: 6,
              semanticsLabel: 'Question ${_sequence.indexOf(_step) + 1} of ${_sequence.length}',
              backgroundColor: SpottoColors.line,
              valueColor: const AlwaysStoppedAnimation<Color>(SpottoColors.accent),
            ),
          ),
        ),
        const SizedBox(width: 8),
        SizedBox(
          width: 64,
          child: _step == 1 || _step == _kindStep
              ? null
              : TextButton(onPressed: _skip, child: const Text('Skip')),
        ),
      ],
    );
  }

  // U0
  Widget _welcome(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final lang = ref.watch(appLanguageProvider);
    final signedIn = ref.watch(authProvider);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            ActionChip(
              avatar: Text(lang.flag),
              label: Text(lang.nativeName),
              onPressed: () => showLanguageSelector(context, ref),
            ),
            const Spacer(),
            TextButton(
              onPressed: () {
                _log('skipped');
                _quick = true;
                _goTo(_kindStep);
              },
              child: const Text('Skip for now'),
            ),
          ],
        ),
        const Spacer(),
        Text('Tell us your vibe. We\'ll find your spot.', style: text.displaySmall),
        const SizedBox(height: 12),
        Text(
          'Answer a few quick taps and $kBrandName will show the best places for right now, every time you open the app.',
          style: text.bodyLarge,
        ),
        const Spacer(),
        FilledButton(
          onPressed: () {
            _log('answered');
            _quick = false;
            _goTo(_kindStep);
          },
          style: FilledButton.styleFrom(minimumSize: const Size.fromHeight(52)),
          child: const Text('Let\'s go'),
        ),
        if (!signedIn) ...[
          const SizedBox(height: 8),
          TextButton(onPressed: () => context.go('/t/auth'), child: const Text('I already have an account')),
        ],
      ],
    );
  }

  // Living here or visiting? Two choices and nothing else; a tap moves on.
  Widget _kindQuestion(BuildContext context) {
    final text = Theme.of(context).textTheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _header(),
        const SizedBox(height: 16),
        Text('Are you living in Sri Lanka or visiting?', style: text.headlineSmall),
        const SizedBox(height: 16),
        _ChoiceCard(
          key: const Key('kind-local'),
          icon: Icons.home_outlined,
          label: 'Living here',
          selected: _userKind == kUserKindLocal,
          onTap: () => _chooseKind(kUserKindLocal),
        ),
        const SizedBox(height: 10),
        _ChoiceCard(
          key: const Key('kind-visitor'),
          icon: Icons.flight_takeoff,
          label: 'Visiting',
          selected: _userKind == kUserKindVisitor,
          onTap: () => _chooseKind(kUserKindVisitor),
        ),
      ],
    );
  }

  // A visitor's last day (optional).
  Widget _datesQuestion() {
    final until = parseVisitDate(_visitUntil);
    return ListView(
      children: [
        _AreaField(
          key: const Key('visit-until'),
          label: until == null ? 'Choose your last day' : MaterialLocalizations.of(context).formatMediumDate(until),
          selected: until != null,
          icon: Icons.event_outlined,
          trailingIcon: Icons.calendar_today_outlined,
          onTap: _pickVisitUntil,
        ),
      ],
    );
  }

  // U1
  Widget _areaStep(SpottoTaxonomy tx) {
    final text = Theme.of(context).textTheme;
    final home = _homeArea == null ? null : tx.area(_homeArea!);
    final work = _workArea == null ? null : tx.area(_workArea!);
    return ListView(
      children: [
        Text('Home area', style: text.titleSmall),
        const SizedBox(height: 8),
        OutlinedButton.icon(
          onPressed: _locating ? null : () => _useMyLocation(tx),
          icon: _locating
              ? const SizedBox(width: 16, height: 16, child: CircularProgressIndicator(strokeWidth: 2))
              : const Icon(Icons.my_location),
          label: const Text('Use my location'),
        ),
        const SizedBox(height: 8),
        _AreaField(
          label: home?.name ?? 'Choose your home area',
          selected: home != null,
          onTap: () => _pickArea(tx, work: false),
        ),
        if (_locationNote != null) ...[
          const SizedBox(height: 6),
          Text(_locationNote!, style: text.bodySmall?.copyWith(color: SpottoColors.coral)),
        ],
        const SizedBox(height: 24),
        Text('Work or study area (optional)', style: text.titleSmall),
        const SizedBox(height: 8),
        _AreaField(
          label: _worksFromHome ? 'I work from home' : (work?.name ?? 'Choose an area'),
          selected: work != null,
          enabled: !_worksFromHome,
          onTap: () => _pickArea(tx, work: true),
        ),
        CheckboxListTile(
          value: _worksFromHome,
          contentPadding: EdgeInsets.zero,
          controlAffinity: ListTileControlAffinity.leading,
          title: const Text('I work from home'),
          onChanged: (v) => setState(() {
            _worksFromHome = v ?? false;
            if (_worksFromHome) _workArea = null;
          }),
        ),
      ],
    );
  }

  // U2
  Widget _companyStep(SpottoTaxonomy tx) {
    return ListView(
      children: [
        for (final c in tx.company) ...[
          _ChoiceCard(
            icon: _companyIcons[c.id] ?? Icons.people_outline,
            label: c.label,
            selected: _company.contains(c.id),
            badge: _company.contains(c.id) ? '${_company.indexOf(c.id) + 1}' : null,
            onTap: () => setState(() {
              if (_company.contains(c.id)) {
                _company.remove(c.id);
              } else if (_company.length < 3) {
                _company.add(c.id);
              } else {
                HapticFeedback.lightImpact();
              }
            }),
          ),
          const SizedBox(height: 10),
        ],
      ],
    );
  }

  // U3
  Widget _photoStep(SpottoTaxonomy tx) {
    return GridView.count(
      crossAxisCount: 3,
      mainAxisSpacing: 8,
      crossAxisSpacing: 8,
      childAspectRatio: 0.8,
      children: [
        for (final (i, tile) in tx.photoTiles.indexed)
          _PhotoTile(
            tile: tile,
            colors: _tileGradients[i % _tileGradients.length],
            selected: _tiles.contains(tile.id),
            onTap: () => setState(() => _tiles.contains(tile.id) ? _tiles.remove(tile.id) : _tiles.add(tile.id)),
          ),
      ],
    );
  }

  // U4
  Widget _pairsStep() {
    return ListView(
      children: [
        for (final (slider, left, right) in _pairQuestions) ...[
          Row(
            children: [
              Expanded(child: _pairButton(slider, kPairLeft, left)),
              const SizedBox(width: 10),
              Expanded(child: _pairButton(slider, kPairRight, right)),
            ],
          ),
          Center(
            child: TextButton(
              key: Key('pair-$slider-both'),
              onPressed: () => setState(() => _pairs[slider] = kPairBoth),
              child: Text(
                'Both',
                style: TextStyle(
                  fontWeight: _pairs[slider] == kPairBoth ? FontWeight.w800 : FontWeight.w500,
                  decoration: _pairs[slider] == kPairBoth ? TextDecoration.underline : null,
                ),
              ),
            ),
          ),
          const SizedBox(height: 14),
        ],
      ],
    );
  }

  Widget _pairButton(String slider, String side, String label) {
    final selected = _pairs[slider] == side;
    return _ChoiceCard(
      label: label,
      selected: selected,
      compact: true,
      onTap: () => setState(() => _pairs[slider] = side),
    );
  }

  // U5
  Widget _budgetStep(SpottoTaxonomy tx) {
    return ListView(
      children: [
        for (final b in tx.budgetTiers) ...[
          _ChoiceCard(label: b.rangeLabel, selected: _budget == b.tier, onTap: () => setState(() => _budget = b.tier)),
          const SizedBox(height: 10),
        ],
      ],
    );
  }

  // U6
  Widget _foodStep(SpottoTaxonomy tx) {
    final text = Theme.of(context).textTheme;
    final dietary = [
      for (final id in _dietaryOrder)
        if (tx.label(id) case final label?) (id, label),
      for (final d in tx.dietary)
        if (!_dietaryOrder.contains(d.id)) (d.id, d.label),
    ];
    return ListView(
      children: [
        Text('Food', style: text.titleSmall),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final (id, label) in dietary)
              Pill(
                label: label,
                selected: _dietary.contains(id),
                onTap: () => setState(() {
                  _dietary.contains(id) ? _dietary.remove(id) : _dietary.add(id);
                  if (_dietary.isNotEmpty) _noRestrictions = false;
                }),
              ),
            Pill(
              label: 'No restrictions',
              selected: _noRestrictions,
              onTap: () => setState(() {
                _noRestrictions = !_noRestrictions;
                if (_noRestrictions) _dietary.clear();
              }),
            ),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          'We only show places that fit these. You won\'t see the rest.',
          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
        ),
        const SizedBox(height: 24),
        Text('Do you drink alcohol?', style: text.titleSmall),
        const SizedBox(height: 8),
        Wrap(
          spacing: 8,
          children: [
            for (final (v, label) in const [('yes', 'Yes'), ('sometimes', 'Sometimes'), ('no', 'No')])
              ChoiceChip(label: Text(label), selected: _alcohol == v, onSelected: (_) => setState(() => _alcohol = v)),
          ],
        ),
        const SizedBox(height: 6),
        Text(
          'Choosing No means we won\'t suggest bars or drinks first. You can still find them.',
          style: text.bodySmall?.copyWith(color: SpottoColors.muted),
        ),
      ],
    );
  }

  // U7
  Widget _interestsStep(SpottoTaxonomy tx) {
    return SingleChildScrollView(
      child: Wrap(
        spacing: 8,
        runSpacing: 10,
        children: [
          // Visitors get the trip chips; locals keep the everyday chips
          // (the visitor-only chips are hidden from them).
          for (final chip
              in _visitor ? visitorInterestChips(tx.interestChips) : tx.interestChips.where((c) => !c.isForVisitors))
            Pill(
              label: chip.label,
              selected: _interests.contains(chip.id),
              onTap: () =>
                  setState(() => _interests.contains(chip.id) ? _interests.remove(chip.id) : _interests.add(chip.id)),
            ),
        ],
      ),
    );
  }

  // U8
  Widget _summary(BuildContext context, SpottoTaxonomy tx) {
    final text = Theme.of(context).textTheme;
    final a = _answers();
    final sliders = computeSliders(tx, a.photoTiles ?? const [], a.thisOrThat);
    final until = parseVisitDate(_visitUntil);
    final words = _visitor
        ? (until == null
              ? 'Visiting Sri Lanka'
              : 'Visiting Sri Lanka until ${MaterialLocalizations.of(context).formatMediumDate(until)}')
        : vibeWords(tx, sliders).join(' · ');
    final chips = {for (final c in tx.interestChips) c.id: c.label};
    final into = [for (final id in a.interests ?? const <String>[]) ?chips[id]].take(3).toList();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: IconButton(onPressed: _back, icon: const Icon(Icons.arrow_back_rounded), tooltip: 'Back'),
        ),
        const Spacer(),
        Text('Here\'s your vibe', style: text.headlineMedium),
        const SizedBox(height: 16),
        Container(
          padding: const EdgeInsets.all(20),
          decoration: BoxDecoration(
            color: Colors.white,
            borderRadius: BorderRadius.circular(20),
            boxShadow: const [BoxShadow(color: SpottoColors.inkShadow, blurRadius: 18, offset: Offset(0, 6))],
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                words,
                key: const Key('vibe-words'),
                style: text.titleLarge?.copyWith(color: SpottoColors.accent),
              ),
              if (into.isNotEmpty) ...[
                const SizedBox(height: 10),
                Text('Into: ${into.join(', ')}', key: const Key('vibe-into'), style: text.bodyLarge),
              ],
            ],
          ),
        ),
        if (_error != null) ...[
          const SizedBox(height: 12),
          Text(_error!, style: text.bodyMedium?.copyWith(color: SpottoColors.coral)),
        ],
        const Spacer(),
        FilledButton(
          onPressed: _saving ? null : _finish,
          style: FilledButton.styleFrom(minimumSize: const Size.fromHeight(52)),
          child: _saving
              ? const SizedBox(
                  width: 18,
                  height: 18,
                  child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                )
              : Text(_editing ? 'Save my vibe' : 'Show me places'),
        ),
        const SizedBox(height: 8),
        TextButton(
          onPressed: _saving
              ? null
              : () => _goTo(widget.onlySteps != null ? _sequence.first : (_visitor ? _datesStep : 3)),
          child: const Text('Edit my vibe'),
        ),
      ],
    );
  }
}

class _AreaField extends StatelessWidget {
  final String label;
  final bool selected;
  final bool enabled;
  final IconData icon;
  final IconData trailingIcon;
  final VoidCallback onTap;

  const _AreaField({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
    this.enabled = true,
    this.icon = Icons.place_outlined,
    this.trailingIcon = Icons.search,
  });

  @override
  Widget build(BuildContext context) {
    return Material(
      color: Colors.white,
      borderRadius: BorderRadius.circular(14),
      child: InkWell(
        borderRadius: BorderRadius.circular(14),
        onTap: enabled ? onTap : null,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 16),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(14),
            border: Border.all(color: selected ? SpottoColors.accent : SpottoColors.line),
          ),
          child: Row(
            children: [
              Icon(icon, color: SpottoColors.accent),
              const SizedBox(width: 12),
              Expanded(
                child: Text(
                  label,
                  style: TextStyle(
                    fontWeight: selected ? FontWeight.w700 : FontWeight.w500,
                    color: enabled ? SpottoColors.ink : SpottoColors.muted,
                  ),
                ),
              ),
              Icon(trailingIcon, color: SpottoColors.muted),
            ],
          ),
        ),
      ),
    );
  }
}

/// Searchable list of taxonomy areas; pops with the picked area ID.
class _AreaPickerSheet extends StatefulWidget {
  final List<TaxonomyArea> areas;
  final String? selected;

  const _AreaPickerSheet({required this.areas, this.selected});

  @override
  State<_AreaPickerSheet> createState() => _AreaPickerSheetState();
}

class _AreaPickerSheetState extends State<_AreaPickerSheet> {
  String _query = '';

  @override
  Widget build(BuildContext context) {
    final q = _query.trim().toLowerCase();
    final areas = [
      for (final a in widget.areas)
        if (q.isEmpty || a.name.toLowerCase().contains(q)) a,
    ];
    return SizedBox(
      height: MediaQuery.sizeOf(context).height * 0.75,
      child: Padding(
        padding: EdgeInsets.only(bottom: MediaQuery.viewInsetsOf(context).bottom),
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: TextField(
                autofocus: false,
                decoration: const InputDecoration(prefixIcon: Icon(Icons.search), hintText: 'Search areas'),
                onChanged: (v) => setState(() => _query = v),
              ),
            ),
            Expanded(
              child: ListView(
                children: [
                  for (final a in areas)
                    ListTile(
                      title: Text(a.name),
                      trailing: a.id == widget.selected ? const Icon(Icons.check, color: SpottoColors.accent) : null,
                      onTap: () => Navigator.of(context).pop(a.id),
                    ),
                  if (areas.isEmpty)
                    const Padding(
                      padding: EdgeInsets.all(24),
                      child: Text('No area matches that. Try another name.', textAlign: TextAlign.center),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _ChoiceCard extends StatelessWidget {
  final IconData? icon;
  final String label;
  final bool selected;
  final String? badge;
  final bool compact;
  final VoidCallback onTap;

  const _ChoiceCard({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
    this.icon,
    this.badge,
    this.compact = false,
  });

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      selected: selected,
      child: Material(
        color: selected ? SpottoColors.accentTint : Colors.white,
        borderRadius: BorderRadius.circular(16),
        child: InkWell(
          borderRadius: BorderRadius.circular(16),
          onTap: onTap,
          child: Container(
            constraints: BoxConstraints(minHeight: compact ? 64 : 60),
            padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 14),
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(16),
              border: Border.all(color: selected ? SpottoColors.accent : SpottoColors.line, width: selected ? 2 : 1),
            ),
            child: Row(
              mainAxisAlignment: compact ? MainAxisAlignment.center : MainAxisAlignment.start,
              children: [
                if (icon != null) ...[Icon(icon, color: SpottoColors.accent), const SizedBox(width: 14)],
                Flexible(
                  child: Text(
                    label,
                    textAlign: compact ? TextAlign.center : TextAlign.start,
                    style: const TextStyle(fontWeight: FontWeight.w700, color: SpottoColors.ink),
                  ),
                ),
                if (!compact) const Spacer(),
                if (badge != null)
                  CircleAvatar(
                    radius: 12,
                    backgroundColor: SpottoColors.accent,
                    child: Text(
                      badge!,
                      style: const TextStyle(color: Colors.white, fontSize: 12, fontWeight: FontWeight.w800),
                    ),
                  )
                else if (selected && !compact)
                  const Icon(Icons.check_circle, color: SpottoColors.accent),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// A U3 tile. Until real photos exist it is a gradient with what the photo
/// will show as its caption.
class _PhotoTile extends StatelessWidget {
  final PhotoTile tile;
  final List<Color> colors;
  final bool selected;
  final VoidCallback onTap;

  const _PhotoTile({required this.tile, required this.colors, required this.selected, required this.onTap});

  @override
  Widget build(BuildContext context) {
    final image = tile.image;
    return Semantics(
      button: true,
      selected: selected,
      label: tile.shows,
      child: GestureDetector(
        key: Key('tile-${tile.id}'),
        onTap: onTap,
        child: AnimatedContainer(
          duration: const Duration(milliseconds: 150),
          decoration: BoxDecoration(
            borderRadius: BorderRadius.circular(14),
            border: Border.all(color: selected ? SpottoColors.sun : Colors.transparent, width: 3),
            gradient: LinearGradient(colors: colors, begin: Alignment.topLeft, end: Alignment.bottomRight),
            image: image == null || image.isEmpty
                ? null
                : DecorationImage(image: NetworkImage(image), fit: BoxFit.cover),
          ),
          child: Stack(
            children: [
              if (image == null || image.isEmpty)
                Positioned(
                  left: 8,
                  right: 8,
                  bottom: 8,
                  child: ExcludeSemantics(
                    child: Text(
                      tile.shows,
                      maxLines: 3,
                      overflow: TextOverflow.ellipsis,
                      style: const TextStyle(
                        color: Colors.white,
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        height: 1.2,
                      ),
                    ),
                  ),
                ),
              if (selected)
                const Positioned(
                  top: 6,
                  right: 6,
                  child: CircleAvatar(
                    radius: 12,
                    backgroundColor: SpottoColors.sun,
                    child: Icon(Icons.check, size: 16, color: SpottoColors.ink),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}
