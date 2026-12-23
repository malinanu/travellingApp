// Onboarding U0–U8: welcome → travel style (req) → interests/tags (req) →
// Sri Lanka areas (opt) → budget tier (opt) → daily pace (opt) → avoided tags
// (opt) → about you (opt) → privacy & permissions (req).
// Saves UserPrefs, Core Engine UserProfile, and preferred SriLankaArea IDs.

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../core/l10n/l10n_provider.dart';
import '../../../core/l10n/language_selector_sheet.dart';
import '../../../core/storage/local_store.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/widgets/pill.dart';
import '../../../core/widgets/spotto_card.dart';
import '../../../core_engine/core_engine.dart';
import '../../../data/catalog/signup_options.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/nearby_alerts_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/signup_options_repository.dart';
import '../inspiration/nearby_alerts_ui.dart';
import 'package:spotto/core/brand.g.dart';

class _OnboardingStepMeta {
  final String code;
  final String title;
  final bool required;

  const _OnboardingStepMeta({
    required this.code,
    required this.title,
    required this.required,
  });
}

const List<_OnboardingStepMeta> _onboardingSteps = [
  _OnboardingStepMeta(code: 'U0', title: 'Welcome', required: true),
  _OnboardingStepMeta(code: 'U1', title: 'How do you travel?', required: true),
  _OnboardingStepMeta(code: 'U2', title: 'What are you into?', required: true),
  _OnboardingStepMeta(code: 'U3', title: 'Where in Sri Lanka?', required: false),
  _OnboardingStepMeta(code: 'U4', title: 'What’s your budget vibe?', required: false),
  _OnboardingStepMeta(code: 'U5', title: 'What’s your travel pace?', required: false),
  _OnboardingStepMeta(code: 'U6', title: 'Anything to avoid?', required: false),
  _OnboardingStepMeta(code: 'U7', title: 'A bit about you', required: false),
  _OnboardingStepMeta(code: 'U8', title: 'Privacy & Permissions', required: true),
];

class OnboardingScreen extends ConsumerStatefulWidget {
  const OnboardingScreen({super.key});

  @override
  ConsumerState<OnboardingScreen> createState() => _OnboardingScreenState();
}

class _OnboardingScreenState extends ConsumerState<OnboardingScreen> {
  static const int _totalSteps = 8; // U1..U8 after welcome U0

  int step = 0;
  final Set<String> styles = {};
  final Set<String> picked = {};
  TagCategory? _activeTagCategory;

  final Set<String> pickedAreas = {};
  SriLankaRegion? _activeRegion;

  BudgetTier? _budgetTier;
  PacePreference? _pace;
  final Set<String> avoidedTags = {};

  final TextEditingController _nameController = TextEditingController();
  final TextEditingController _countryController = TextEditingController();

  bool _shareLocation = false;
  bool _nearbyAlerts = false;
  bool _visibleToGroup = true;
  bool _countVibeVotes = true;
  bool _usageAnalytics = true;
  bool _personalisedOffers = false;
  bool _finishing = false;

  // Validate-before-submit: why Next didn't advance (shown in coral).
  String? _stepError;

  @override
  void dispose() {
    _nameController.dispose();
    _countryController.dispose();
    super.dispose();
  }

  void _next(bool missing, String message, int to) {
    if (missing) {
      HapticFeedback.lightImpact();
      setState(() => _stepError = message);
      return;
    }
    setState(() {
      _stepError = null;
      step = to;
    });
  }

  void _skipStep(int currentStep) {
    setState(() {
      _stepError = null;
      switch (currentStep) {
        case 3:
          pickedAreas.clear();
        case 4:
          _budgetTier = null;
        case 5:
          _pace = null;
        case 6:
          avoidedTags.clear();
        case 7:
          _nameController.clear();
          _countryController.clear();
      }
      step = currentStep + 1;
    });
  }

  UserProfile _buildUserProfile(List<String> normalizedPreferred, List<String> normalizedAvoided) {
    final tagWeights = <String, double>{
      for (final tagId in normalizedPreferred) tagId: 1.0,
    };
    for (final areaId in pickedAreas) {
      final area = SriLankaAreas.byId(areaId);
      if (area == null) continue;
      for (final sigTag in area.signatureTags) {
        tagWeights.putIfAbsent(sigTag, () => 0.4);
      }
    }
    final displayName = _nameController.text.trim();
    final homeCountry = _countryController.text.trim();
    return UserProfile(
      id: 'local_traveller',
      displayName: displayName,
      homeCountry: homeCountry.isEmpty ? null : homeCountry,
      travelStyles: styles.toList(),
      preferredTags: normalizedPreferred,
      avoidedTags: normalizedAvoided,
      budgetTier: _budgetTier ?? BudgetTier.midRange,
      pace: _pace ?? PacePreference.balanced,
      tagWeights: tagWeights,
      updatedAt: DateTime.now().toUtc(),
    );
  }

  Future<void> _finish() async {
    if (_finishing) return;
    setState(() => _finishing = true);

    // Keeps interests the taxonomy doesn't know (added by an admin after
    // this app shipped) instead of dropping them; see normalizeInterestIds.
    final normalizedPreferred = normalizeInterestIds(picked);
    final normalizedAvoided = TagTaxonomyConfig.normalizeAll(avoidedTags);
    final prefs = UserPrefs(styles: styles.toList(), interests: normalizedPreferred);
    final userProfile = _buildUserProfile(normalizedPreferred, normalizedAvoided);

    final privacy = {
      'shareLocation': _shareLocation,
      'usageAnalytics': _usageAnalytics,
      'visibleToGroup': _visibleToGroup,
      'countVibeVotes': _countVibeVotes,
      'personalisedOffers': _personalisedOffers,
    };
    final store = ref.read(localStoreProvider);
    await store.setBool(StoreKeys.onboarded, true);
    await store.setJson(StoreKeys.userProfile, userProfile.toJson());
    await store.setJsonList(StoreKeys.preferredAreas, pickedAreas.toList());

    if (!ref.read(authProvider)) {
      // Onboarding comes before sign-in on a first launch: keep the answers
      // on the device and send them once there's an account (see
      // AuthNotifier._adoptSession). '/t' then leads to sign-in.
      ref.read(prefsProvider.notifier).saveLocal(prefs);
      await store.setJson(StoreKeys.pendingPrivacy, privacy);
      if (mounted) context.go('/t');
      return;
    }
    try {
      ref.read(prefsProvider.notifier).save(prefs);
      await ref.read(hasSelectedLanguageProvider.notifier).markSelected();
      await ref.read(apiProvider).dio.put('/me/privacy', data: privacy);
      await ref.read(meProvider.notifier).refresh();
    } catch (_) {
      // Preferences are saved locally even if offline.
    }
    if (mounted) {
      if (Navigator.of(context).canPop()) {
        Navigator.of(context).pop();
      } else {
        final signedIn = ref.read(authProvider);
        context.go(signedIn ? '/t' : '/t/auth');
      }
    }
  }

  Widget _buildStepHeader(BuildContext context) {
    final meta = _onboardingSteps[step];
    final text = Theme.of(context).textTheme;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Row(
          children: [
            IconButton(
              onPressed: () => setState(() {
                _stepError = null;
                step = step - 1;
              }),
              icon: const Icon(Icons.arrow_back_rounded),
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints(minWidth: 36, minHeight: 36),
              tooltip: 'Back',
            ),
            const SizedBox(width: 6),
            Text(
              '${meta.code} · Step $step of $_totalSteps',
              style: text.labelMedium?.copyWith(
                color: SpottoColors.accent,
                fontWeight: FontWeight.w800,
              ),
            ),
            const Spacer(),
            Container(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
              decoration: BoxDecoration(
                color: meta.required ? SpottoColors.accentTint : SpottoColors.sand,
                borderRadius: BorderRadius.circular(999),
                border: Border.all(
                  color: meta.required ? SpottoColors.accent.withValues(alpha: 0.35) : SpottoColors.line,
                ),
              ),
              child: Text(
                meta.required ? 'Required' : 'Optional',
                style: text.labelSmall?.copyWith(
                  color: meta.required ? SpottoColors.accent : SpottoColors.muted,
                  fontWeight: FontWeight.w700,
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 8),
        ClipRRect(
          borderRadius: BorderRadius.circular(999),
          child: LinearProgressIndicator(
            value: step / _totalSteps,
            minHeight: 5,
            backgroundColor: SpottoColors.line,
            valueColor: const AlwaysStoppedAnimation<Color>(SpottoColors.accent),
          ),
        ),
        const SizedBox(height: 16),
      ],
    );
  }

  Widget _buildOptionalFooter(String nextLabel) {
    return Row(
      children: [
        Expanded(
          child: OutlinedButton(
            onPressed: () => _skipStep(step),
            child: const Text('Skip'),
          ),
        ),
        const SizedBox(width: 12),
        Expanded(
          flex: 2,
          child: FilledButton(
            onPressed: () => _next(false, '', step + 1),
            child: Text(nextLabel),
          ),
        ),
      ],
    );
  }

  IconData iconForTagCategory(TagCategory category) => switch (category) {
        TagCategory.activity => Icons.explore_outlined,
        TagCategory.vibe => Icons.auto_awesome_outlined,
        TagCategory.food => Icons.restaurant_outlined,
        TagCategory.stay => Icons.hotel_outlined,
        TagCategory.transport => Icons.directions_outlined,
      };

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    final currentLang = ref.watch(appLanguageProvider);
    final lang = currentLang.code;
    final options = ref.watch(signupOptionsProvider);

    Widget toggleRow(
      String title,
      String sub,
      IconData icon, {
      required bool value,
      required ValueChanged<bool> onChanged,
    }) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 8),
        child: Row(
          children: [
            Container(
              width: 36,
              height: 36,
              decoration: BoxDecoration(
                color: SpottoColors.accentTint,
                borderRadius: BorderRadius.circular(10),
              ),
              child: Icon(icon, size: 20, color: SpottoColors.accent),
            ),
            const SizedBox(width: 12),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(title, style: text.titleSmall),
                  Text(sub, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                ],
              ),
            ),
            Switch(
              value: value,
              activeTrackColor: SpottoColors.accent,
              onChanged: onChanged,
            ),
          ],
        ),
      );
    }

    Widget buildBody() {
      return switch (step) {
        // U0: Welcome (required)
        0 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Spacer(),
              Align(
                alignment: Alignment.topRight,
                child: InkWell(
                  onTap: () => showLanguageSelector(context, ref),
                  borderRadius: BorderRadius.circular(20),
                  child: Container(
                    padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                    decoration: BoxDecoration(
                      color: SpottoColors.accentTint,
                      borderRadius: BorderRadius.circular(20),
                    ),
                    child: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(currentLang.flag, style: const TextStyle(fontSize: 16)),
                        const SizedBox(width: 6),
                        Text(
                          currentLang.nativeName,
                          style: const TextStyle(
                            color: SpottoColors.accent,
                            fontSize: 13,
                            fontWeight: FontWeight.w700,
                          ),
                        ),
                        const Icon(Icons.arrow_drop_down, color: SpottoColors.accent, size: 18),
                      ],
                    ),
                  ),
                ),
              ),
              const Spacer(),
              Text('Ayubowan 👋', style: text.displaySmall),
              const SizedBox(height: 8),
              Text(
                'Let’s tune $kBrandName to how you travel. A few quick questions.',
                style: text.bodyLarge,
              ),
              const Spacer(),
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: () => setState(() => step = 1),
                  child: Text(l10n.getStarted),
                ),
              ),
            ],
          ),

        // U1: Travel style (required)
        1 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('How do you travel?', style: text.headlineSmall),
              const SizedBox(height: 4),
              Text('Pick as many as fit.', style: text.bodyMedium),
              const SizedBox(height: 12),
              Expanded(
                child: ListView(
                  children: [
                    for (final s in options.travelStyles) ...[
                      SpottoCard(
                        onTap: () => setState(() {
                          styles.contains(s.slug) ? styles.remove(s.slug) : styles.add(s.slug);
                          if (styles.isNotEmpty) _stepError = null;
                        }),
                        color: styles.contains(s.slug) ? SpottoColors.accentTint : Colors.white,
                        child: Row(
                          children: [
                            Icon(s.iconData, color: SpottoColors.accent),
                            const SizedBox(width: 14),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(s.labelFor(lang), style: text.titleMedium),
                                  if (s.blurbFor(lang).isNotEmpty) Text(s.blurbFor(lang), style: text.bodySmall),
                                ],
                              ),
                            ),
                            if (styles.contains(s.slug))
                              const Icon(Icons.check_circle, color: SpottoColors.accent),
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),
                    ],
                  ],
                ),
              ),
              if (_stepError != null) ...[
                Text(
                  _stepError!,
                  style: text.bodySmall?.copyWith(color: SpottoColors.coral, fontWeight: FontWeight.w600),
                ),
                const SizedBox(height: 8),
              ],
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: () => _next(styles.isEmpty, 'Pick at least one travel style', 2),
                  child: Text(l10n.next),
                ),
              ),
            ],
          ),

        // U2: Interests / Canonical Tags (required)
        2 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('What are you into?', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('Pick a few — we’ll surface matching spots.', style: text.bodyMedium),
              const SizedBox(height: 12),
              SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Row(
                  children: [
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: Pill(
                        label: 'All',
                        selected: _activeTagCategory == null,
                        onTap: () => setState(() => _activeTagCategory = null),
                      ),
                    ),
                    for (final cat in options.interestCategories)
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: Pill(
                          label: cat.label,
                          icon: iconForTagCategory(cat),
                          selected: _activeTagCategory == cat,
                          onTap: () => setState(() => _activeTagCategory = cat),
                        ),
                      ),
                  ],
                ),
              ),
              const SizedBox(height: 12),
              Expanded(
                child: SingleChildScrollView(
                  child: FieldGlow(
                    error: _stepError != null,
                    message: _stepError,
                    radius: 14,
                    outline: true,
                    child: Padding(
                      padding: const EdgeInsets.all(6),
                      child: Wrap(
                        spacing: 10,
                        runSpacing: 10,
                        children: [
                          for (final tag in options.interestsIn(_activeTagCategory))
                            Pill(
                              label: tag.labelFor(lang),
                              icon: tag.iconData,
                              selected: picked.contains(tag.slug),
                              onTap: () => setState(() {
                                picked.contains(tag.slug) ? picked.remove(tag.slug) : picked.add(tag.slug);
                                if (picked.isNotEmpty) _stepError = null;
                              }),
                            ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 12),
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: () => _next(picked.isEmpty, 'Pick at least one interest', 3),
                  child: Text(l10n.next),
                ),
              ),
            ],
          ),

        // U3: Sri Lanka Areas (optional)
        3 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('Where in Sri Lanka?', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('Select areas you plan to visit, or skip for all of Sri Lanka.', style: text.bodyMedium),
              const SizedBox(height: 12),
              SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Row(
                  children: [
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: Pill(
                        label: 'All regions',
                        selected: _activeRegion == null,
                        onTap: () => setState(() => _activeRegion = null),
                      ),
                    ),
                    for (final region in SriLankaRegion.values)
                      Padding(
                        padding: const EdgeInsets.only(right: 8),
                        child: Pill(
                          label: region.label,
                          selected: _activeRegion == region,
                          onTap: () => setState(() => _activeRegion = region),
                        ),
                      ),
                  ],
                ),
              ),
              const SizedBox(height: 12),
              Expanded(
                child: SingleChildScrollView(
                  child: Wrap(
                    spacing: 10,
                    runSpacing: 10,
                    children: [
                      for (final area in _activeRegion == null
                          ? SriLankaAreas.all
                          : SriLankaAreas.byRegion(_activeRegion!))
                        Pill(
                          label: area.name,
                          icon: Icons.place_outlined,
                          selected: pickedAreas.contains(area.id),
                          onTap: () => setState(() {
                            pickedAreas.contains(area.id)
                                ? pickedAreas.remove(area.id)
                                : pickedAreas.add(area.id);
                          }),
                        ),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 12),
              _buildOptionalFooter(l10n.next),
            ],
          ),

        // U4: Budget Tier (optional)
        4 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('What’s your budget vibe?', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('Helps rank stays, cafés, and experiences in your range.', style: text.bodyMedium),
              const SizedBox(height: 16),
              Expanded(
                child: ListView(
                  children: [
                    for (final option in const [
                      (
                        tier: BudgetTier.budget,
                        label: 'Budget-friendly',
                        blurb: 'Hostels, rice & curry spots, and local gems.',
                        icon: Icons.savings_outlined,
                      ),
                      (
                        tier: BudgetTier.midRange,
                        label: 'Mid-range',
                        blurb: 'Boutique cafés, surf camps, and comfortable stays.',
                        icon: Icons.account_balance_wallet_outlined,
                      ),
                      (
                        tier: BudgetTier.luxury,
                        label: 'Luxury',
                        blurb: 'Design villas, fine dining, and private experiences.',
                        icon: Icons.diamond_outlined,
                      ),
                    ]) ...[
                      SpottoCard(
                        onTap: () => setState(() => _budgetTier = option.tier),
                        color: _budgetTier == option.tier ? SpottoColors.accentTint : Colors.white,
                        child: Row(
                          children: [
                            Icon(option.icon, color: SpottoColors.accent),
                            const SizedBox(width: 14),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(option.label, style: text.titleMedium),
                                  Text(option.blurb, style: text.bodySmall),
                                ],
                              ),
                            ),
                            if (_budgetTier == option.tier)
                              const Icon(Icons.check_circle, color: SpottoColors.accent),
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),
                    ],
                  ],
                ),
              ),
              _buildOptionalFooter(l10n.next),
            ],
          ),

        // U5: Daily Pace (optional)
        5 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('What’s your travel pace?', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('Sets how many stops we suggest per day.', style: text.bodyMedium),
              const SizedBox(height: 16),
              Expanded(
                child: ListView(
                  children: [
                    for (final option in const [
                      (
                        pace: PacePreference.relaxed,
                        label: 'Relaxed',
                        blurb: 'Slow mornings, one or two anchor spots a day.',
                        icon: Icons.self_improvement_outlined,
                      ),
                      (
                        pace: PacePreference.balanced,
                        label: 'Balanced',
                        blurb: 'A mix of planned highlights and spontaneous time.',
                        icon: Icons.balance_outlined,
                      ),
                      (
                        pace: PacePreference.packed,
                        label: 'Packed',
                        blurb: 'Dawn patrol to sunset — fit as much in as possible.',
                        icon: Icons.bolt_outlined,
                      ),
                    ]) ...[
                      SpottoCard(
                        onTap: () => setState(() => _pace = option.pace),
                        color: _pace == option.pace ? SpottoColors.accentTint : Colors.white,
                        child: Row(
                          children: [
                            Icon(option.icon, color: SpottoColors.accent),
                            const SizedBox(width: 14),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(option.label, style: text.titleMedium),
                                  Text(option.blurb, style: text.bodySmall),
                                ],
                              ),
                            ),
                            if (_pace == option.pace)
                              const Icon(Icons.check_circle, color: SpottoColors.accent),
                          ],
                        ),
                      ),
                      const SizedBox(height: 12),
                    ],
                  ],
                ),
              ),
              _buildOptionalFooter(l10n.next),
            ],
          ),

        // U6: Avoided Tags (optional)
        6 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('Anything to avoid?', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('We’ll down-rank spots with these vibes or crowds.', style: text.bodyMedium),
              const SizedBox(height: 16),
              Expanded(
                child: SingleChildScrollView(
                  child: Wrap(
                    spacing: 10,
                    runSpacing: 10,
                    children: [
                      for (final tag in [
                        ...TagTaxonomyConfig.byCategory(TagCategory.vibe),
                        ...TagTaxonomyConfig.byCategory(TagCategory.activity)
                            .where((t) => t.id == 'nightlife'),
                      ])
                        Pill(
                          label: tag.label,
                          icon: Icons.block_outlined,
                          selected: avoidedTags.contains(tag.id),
                          onTap: () => setState(() {
                            avoidedTags.contains(tag.id)
                                ? avoidedTags.remove(tag.id)
                                : avoidedTags.add(tag.id);
                          }),
                        ),
                    ],
                  ),
                ),
              ),
              const SizedBox(height: 12),
              _buildOptionalFooter(l10n.next),
            ],
          ),

        // U7: About You (optional)
        7 => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('A bit about you', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text('Optional — helps personalize greetings and local context.', style: text.bodyMedium),
              const SizedBox(height: 20),
              TextField(
                controller: _nameController,
                textCapitalization: TextCapitalization.words,
                decoration: const InputDecoration(
                  labelText: 'First name or nickname',
                  hintText: 'e.g. Maya',
                  prefixIcon: Icon(Icons.person_outline),
                ),
              ),
              const SizedBox(height: 14),
              TextField(
                controller: _countryController,
                textCapitalization: TextCapitalization.words,
                decoration: const InputDecoration(
                  labelText: 'Home country',
                  hintText: 'e.g. Netherlands, UK, Sri Lanka',
                  prefixIcon: Icon(Icons.public_outlined),
                ),
              ),
              const Spacer(),
              _buildOptionalFooter(l10n.next),
            ],
          ),

        // U8: Privacy & Permissions (required)
        _ => Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildStepHeader(context),
              Text('Privacy & Permissions', style: text.headlineSmall),
              const SizedBox(height: 6),
              Text(
                'Control how your data is shared. You can change these anytime in Profile.',
                style: text.bodyMedium?.copyWith(color: SpottoColors.muted),
              ),
              const SizedBox(height: 16),
              Expanded(
                child: ListView(
                  children: [
                    toggleRow(
                      'Share live location',
                      'Other opted-in travellers nearby can see you on the map',
                      Icons.place_outlined,
                      value: _shareLocation,
                      onChanged: (v) => setState(() => _shareLocation = v),
                    ),
                    const Divider(height: 1),
                    toggleRow(
                      'Nearby saved-place alerts',
                      "A heads-up when you're close to a place you saved",
                      Icons.notifications_active_outlined,
                      value: _nearbyAlerts,
                      onChanged: (v) async {
                        if (v) {
                          await enableNearbyAlertsFlow(context, ref);
                          if (mounted) {
                            setState(() => _nearbyAlerts = ref.read(nearbyAlertsProvider).enabled);
                          }
                        } else {
                          ref.read(nearbyAlertsProvider.notifier).disable();
                          setState(() => _nearbyAlerts = false);
                        }
                      },
                    ),
                    const Divider(height: 1),
                    toggleRow(
                      'Visible to group',
                      'Appear in the group member list',
                      Icons.group_outlined,
                      value: _visibleToGroup,
                      onChanged: (v) => setState(() => _visibleToGroup = v),
                    ),
                    const Divider(height: 1),
                    toggleRow(
                      'Count my vibe votes',
                      'Include your votes in public vibe stats',
                      Icons.monitor_heart_outlined,
                      value: _countVibeVotes,
                      onChanged: (v) => setState(() => _countVibeVotes = v),
                    ),
                    const Divider(height: 1),
                    toggleRow(
                      'Usage analytics',
                      'Anonymous stats, including your rough area (about 1 km) when you use the map',
                      Icons.insights_outlined,
                      value: _usageAnalytics,
                      onChanged: (v) => setState(() => _usageAnalytics = v),
                    ),
                    const Divider(height: 1),
                    toggleRow(
                      'Personalised offers',
                      'Deals matched to your travel style',
                      Icons.campaign_outlined,
                      value: _personalisedOffers,
                      onChanged: (v) => setState(() => _personalisedOffers = v),
                    ),
                  ],
                ),
              ),
              const SizedBox(height: 12),
              SizedBox(
                width: double.infinity,
                child: FilledButton(
                  onPressed: _finishing ? null : _finish,
                  child: _finishing
                      ? const SizedBox(
                          width: 18,
                          height: 18,
                          child: CircularProgressIndicator(strokeWidth: 2, color: Colors.white),
                        )
                      : Text(l10n.getStarted),
                ),
              ),
            ],
          ),
      };
    }

    return Scaffold(
      body: SafeArea(
        child: Padding(
          padding: const EdgeInsets.all(24),
          child: buildBody(),
        ),
      ),
    );
  }
}
