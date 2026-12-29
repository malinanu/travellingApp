// Traveller profile — port of Profile.jsx: details, travel style, interests,
// notifications, account rows + sub-pages, logout.

import 'package:cached_network_image/cached_network_image.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:image_picker/image_picker.dart';

import '../../../core/api/api_client.dart';
import '../../../core/api/upload_service.dart';
import '../../../core/theme/palette.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/utils/debounced_saver.dart';
import '../../../core/widgets/press_scale.dart';
import '../../../core/widgets/pill.dart';
import '../../../data/catalog/signup_options.dart';
import '../../../data/catalog/tag_taxonomy.dart';
import '../../../data/models/models.dart';
import '../../../data/repositories/repositories.dart';
import '../../../data/repositories/signup_options_repository.dart';
import 'payment_methods_screen.dart';
import 'profile_subpages.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/l10n/language_selector_sheet.dart';

const _danger = Color(0xFFE11D48);
const _saved = Color(0xFF16A34A);

class ProfileScreen extends ConsumerStatefulWidget {
  const ProfileScreen({super.key});

  @override
  ConsumerState<ProfileScreen> createState() => _ProfileScreenState();
}

class _ProfileScreenState extends ConsumerState<ProfileScreen> {
  String? _sub; // security | privacy | help
  bool _uploadingAvatar = false;
  final _name = TextEditingController();
  final _email = TextEditingController();
  // The name last copied in from /me — lets a fresher /me replace it while
  // the field is unedited, and keeps auto-save from sending it back.
  String _filledName = '';
  String? _nameError;
  late Set<String> _styles;
  late List<String> _interests;
  final Map<String, bool> _notif = {'deals': true, 'quest': true, 'group': true, 'email': false};
  bool _savedFlash = false;
  // Auto-save: debounced while editing, plus an immediate flush() wired to
  // the Name field losing focus and to the header's manual "Save" pill
  // (kept as a fallback) — see DebouncedSaver's own doc comment.
  late final _saver = DebouncedSaver(save: () async => _save());

  @override
  void initState() {
    super.initState();
    final prefs = ref.read(prefsProvider);
    _styles = {
      ...(prefs?.styles ?? const ['nomad']),
    };
    _interests = normalizeInterestIds(prefs?.interests ?? const []);
    final me = ref.read(meProvider);
    _name.text = _filledName = me?['name'] as String? ?? '';
    _email.text = me?['email'] as String? ?? '';
  }

  @override
  void dispose() {
    _saver.dispose();
    _name.dispose();
    _email.dispose();
    super.dispose();
  }

  void _save() {
    ref.read(prefsProvider.notifier).save(UserPrefs(styles: _styles.toList(), interests: _interests));
    // Email isn't editable server-side yet (handleUpdateMe has no email
    // field — changing it would need a verification flow), so only name
    // round-trips here; the field stays display-only for email. Only sent
    // once the user has actually changed it, so saving a style toggle can't
    // write back a name that is out of date (e.g. renamed on another device
    // while this screen still shows the saved /me).
    final name = _name.text.trim();
    if (name.isEmpty) {
      // Required: never save a blank name; glow the field instead.
      if (_nameError == null) setState(() => _nameError = 'Enter your name');
    } else if (name != _filledName.trim()) {
      final messenger = ScaffoldMessenger.of(context);
      final api = ref.read(apiProvider).dio;
      () async {
        try {
          await api.put('/me', data: {'name': name});
        } catch (e) {
          messenger.showSnackBar(SnackBar(content: Text("Couldn't save your name. ${ApiClient.errorMessage(e)}")));
        }
      }();
      _filledName = name;
    }
    setState(() => _savedFlash = true);
    Future.delayed(const Duration(milliseconds: 1800), () {
      if (mounted) setState(() => _savedFlash = false);
    });
  }

  Future<void> _pickAvatar() async {
    if (_uploadingAvatar) return;
    final userId = ref.read(meProvider)?['id'] as String? ?? '';
    if (userId.isEmpty) return;
    final XFile? file;
    try {
      file = await ImagePicker().pickImage(source: ImageSource.gallery, maxWidth: 1024, imageQuality: 85);
    } catch (e, st) {
      // Usually photo access turned off for the app in Settings.
      logFailure('profile: open photo picker', e, stack: st);
      _snack("Couldn't open your photos. Please allow photo access in Settings and try again.");
      return;
    }
    if (file == null) return;
    final contentType = mimeForUpload(file.mimeType, file.name);
    if (contentType == null) {
      _snack('Unsupported image type.');
      return;
    }
    setState(() => _uploadingAvatar = true);
    try {
      final bytes = await file.readAsBytes();
      await ref
          .read(uploadServiceProvider)
          .upload(bytes: bytes, contentType: contentType, ownerType: 'user', ownerId: userId, role: 'avatar');
      await ref.read(meProvider.notifier).refresh();
    } catch (e, st) {
      logFailure('profile: avatar upload', e, stack: st);
      _snack("Couldn't upload your photo. ${userMessage(e)}");
    } finally {
      if (mounted) setState(() => _uploadingAvatar = false);
    }
  }

  void _snack(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(message)));
  }

  @override
  Widget build(BuildContext context) {
    switch (_sub) {
      case 'security':
        return SecurityPage(onBack: () => setState(() => _sub = null));
      case 'privacy':
        return PrivacyPage(onBack: () => setState(() => _sub = null));
      case 'help':
        return HelpPage(onBack: () => setState(() => _sub = null));
    }

    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    final currentLang = ref.watch(appLanguageProvider);
    final avatarUrl = ref.watch(meProvider)?['avatarUrl'] as String? ?? '';
    // initState fills the controllers from whatever meProvider had then —
    // nothing yet, or the /me saved on the device. When a fresher /me
    // arrives, take its values, but leave a name the user has started
    // editing alone.
    ref.listen<Map<String, dynamic>?>(meProvider, (prev, next) {
      if (next == null) return;
      final name = next['name'] as String? ?? '';
      final email = next['email'] as String? ?? '';
      final takeName = _name.text == _filledName && name != _filledName;
      if (!takeName && email == _email.text) return;
      setState(() {
        if (takeName) _name.text = _filledName = name;
        _email.text = email;
      });
    });
    // Same async-timing issue as name/email above: prefsProvider may still
    // be un-hydrated (from MeNotifier.refresh()) when initState ran.
    ref.listen<UserPrefs?>(prefsProvider, (prev, next) {
      if (prev == null && next != null) {
        setState(() {
          _styles = {...next.styles};
          _interests = normalizeInterestIds(next.interests);
        });
      }
    });
    final name = _name.text.trim();
    final initials = name.split(' ').where((w) => w.isNotEmpty).map((w) => w[0]).take(2).join().toUpperCase();
    // Badge shows the first selected style — a small simplification rather
    // than redesigning the pill to list several.
    final options = ref.watch(signupOptionsProvider);
    final lang = currentLang.code;
    final styleObj = options.travelStyle(_styles.firstOrNull);

    return Scaffold(
      backgroundColor: SpottoColors.sand,
      body: SafeArea(
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
              child: Row(
                children: [
                  circleButton(Icons.chevron_left, () => context.pop()),
                  Expanded(
                    child: Center(child: Text(l10n.profile, style: text.titleMedium?.copyWith(fontSize: 17))),
                  ),
                  PressScale(
                    scale: 0.95,
                    onTap: _saver.flush,
                    child: Container(
                      height: 40,
                      padding: const EdgeInsets.symmetric(horizontal: 16),
                      decoration: BoxDecoration(
                        color: _savedFlash ? _saved : SpottoColors.accent,
                        borderRadius: BorderRadius.circular(999),
                      ),
                      child: Row(
                        children: [
                          if (_savedFlash) ...[
                            const Icon(Icons.check, size: 15, color: Colors.white),
                            const SizedBox(width: 5),
                          ],
                          Text(
                            _savedFlash ? l10n.saved : l10n.save,
                            style: const TextStyle(fontSize: 13.5, fontWeight: FontWeight.w800, color: Colors.white),
                          ),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
            Expanded(
              child: ListView(
                padding: const EdgeInsets.fromLTRB(20, 6, 20, 40),
                children: [
                  // hero
                  Column(
                    children: [
                      PressScale(
                        scale: 0.97,
                        onTap: _pickAvatar,
                        child: SizedBox(
                          width: 100,
                          height: 96,
                          child: Stack(
                            children: [
                              Container(
                                width: 92,
                                height: 92,
                                alignment: Alignment.center,
                                clipBehavior: Clip.antiAlias,
                                decoration: const BoxDecoration(
                                  shape: BoxShape.circle,
                                  gradient: LinearGradient(
                                    begin: Alignment.topLeft,
                                    end: Alignment.bottomRight,
                                    colors: [SpottoColors.accent, SpottoColors.accent2],
                                  ),
                                  boxShadow: [
                                    BoxShadow(
                                      color: Color(0x660B6F86),
                                      blurRadius: 30,
                                      offset: Offset(0, 14),
                                      spreadRadius: -12,
                                    ),
                                  ],
                                ),
                                child: avatarUrl.isNotEmpty
                                    ? Image(
                                        image: CachedNetworkImageProvider(resolveMediaUrl(avatarUrl)),
                                        width: 92,
                                        height: 92,
                                        fit: BoxFit.cover,
                                        errorBuilder: (_, _, _) => Text(
                                          initials.isEmpty ? 'LM' : initials,
                                          style: const TextStyle(
                                            fontSize: 32,
                                            fontWeight: FontWeight.w800,
                                            color: Colors.white,
                                          ),
                                        ),
                                      )
                                    : Text(
                                        initials.isEmpty ? 'LM' : initials,
                                        style: const TextStyle(
                                          fontSize: 32,
                                          fontWeight: FontWeight.w800,
                                          color: Colors.white,
                                        ),
                                      ),
                              ),
                              if (_uploadingAvatar)
                                Container(
                                  width: 92,
                                  height: 92,
                                  decoration: const BoxDecoration(shape: BoxShape.circle, color: Colors.black38),
                                  child: const Center(
                                    child: SizedBox(
                                      width: 22,
                                      height: 22,
                                      child: CircularProgressIndicator(strokeWidth: 2.5, color: Colors.white),
                                    ),
                                  ),
                                ),
                              Positioned(
                                right: 0,
                                bottom: 0,
                                child: Container(
                                  width: 32,
                                  height: 32,
                                  decoration: BoxDecoration(
                                    color: Colors.white,
                                    shape: BoxShape.circle,
                                    border: Border.all(color: SpottoColors.accentTint, width: 1.5),
                                    boxShadow: const [
                                      BoxShadow(color: Color(0x33103D3A), blurRadius: 10, offset: Offset(0, 3)),
                                    ],
                                  ),
                                  child: const Icon(Icons.photo_camera_outlined, size: 15, color: SpottoColors.accent),
                                ),
                              ),
                            ],
                          ),
                        ),
                      ),
                      const SizedBox(height: 12),
                      Text(name.isEmpty ? 'Hi there' : name, style: text.headlineSmall?.copyWith(fontSize: 21)),
                      const SizedBox(height: 6),
                      Container(
                        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 4),
                        decoration: BoxDecoration(
                          color: SpottoColors.accentTint,
                          borderRadius: BorderRadius.circular(999),
                        ),
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            if (styleObj != null) ...[
                              Icon(styleObj.iconData, size: 13, color: SpottoColors.accent),
                              const SizedBox(width: 5),
                            ],
                            Text(
                              styleObj?.labelFor(lang) ?? 'Local',
                              style: const TextStyle(
                                fontSize: 12.5,
                                fontWeight: FontWeight.w800,
                                color: SpottoColors.accent,
                              ),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ),
                  const SizedBox(height: 24),

                  sectionCard(context, 'Your details', [
                    Focus(
                      onFocusChange: (hasFocus) {
                        if (!hasFocus) _saver.flush();
                      },
                      child: profField(
                        context,
                        'Name',
                        _name,
                        Icons.person_outline,
                        error: _nameError,
                        onChanged: () {
                          setState(() {
                            if (_name.text.trim().isNotEmpty) _nameError = null;
                          });
                          _saver.schedule();
                        },
                      ),
                    ),
                    const SizedBox(height: 14),
                    profField(
                      context,
                      'Email',
                      _email,
                      Icons.mail_outline,
                      readOnly: true,
                      helperText: 'Contact support to change your email',
                    ),
                  ]),
                  const SizedBox(height: 22),

                  sectionCard(context, l10n.travelStyle, [
                    GridView.count(
                      shrinkWrap: true,
                      physics: const NeverScrollableScrollPhysics(),
                      crossAxisCount: 2,
                      mainAxisSpacing: 10,
                      crossAxisSpacing: 10,
                      childAspectRatio: 3.1,
                      children: [
                        for (final s in options.travelStyles)
                          PressScale(
                            scale: 0.98,
                            onTap: () {
                              setState(() {
                                _styles.contains(s.slug) ? _styles.remove(s.slug) : _styles.add(s.slug);
                              });
                              _saver.schedule();
                            },
                            child: Container(
                              padding: const EdgeInsets.symmetric(horizontal: 12),
                              decoration: BoxDecoration(
                                color: _styles.contains(s.slug) ? SpottoColors.accent : SpottoColors.sand,
                                borderRadius: BorderRadius.circular(16),
                              ),
                              child: Row(
                                children: [
                                  Icon(
                                    s.iconData,
                                    size: 18,
                                    color: _styles.contains(s.slug) ? Colors.white : SpottoColors.ink,
                                  ),
                                  const SizedBox(width: 10),
                                  Expanded(
                                    child: Text(
                                      s.labelFor(lang),
                                      maxLines: 1,
                                      overflow: TextOverflow.ellipsis,
                                      style: TextStyle(
                                        fontSize: 13,
                                        fontWeight: FontWeight.w800,
                                        color: _styles.contains(s.slug) ? Colors.white : SpottoColors.ink,
                                      ),
                                    ),
                                  ),
                                ],
                              ),
                            ),
                          ),
                      ],
                    ),
                    const SizedBox(height: 10),
                    Center(
                      child: TextButton.icon(
                        // Reopens the locals onboarding (U1–U7) with the
                        // saved answers (spec: Profile → My vibe).
                        onPressed: () => context.push('/t/vibe'),
                        icon: const Icon(Icons.auto_awesome_outlined, size: 16, color: SpottoColors.accent),
                        label: const Text(
                          'Edit your vibe',
                          style: TextStyle(
                            color: SpottoColors.accent,
                            fontWeight: FontWeight.w700,
                            fontSize: 13,
                          ),
                        ),
                      ),
                    ),
                  ]),
                  const SizedBox(height: 22),

                  sectionCard(context, l10n.interests, [
                    InterestsPicker(
                      options: options,
                      selected: _interests,
                      languageCode: lang,
                      onToggle: (slug) {
                        setState(() => _interests.contains(slug) ? _interests.remove(slug) : _interests.add(slug));
                        _saver.schedule();
                      },
                    ),
                  ]),
                  const SizedBox(height: 22),

                  sectionCard(context, l10n.notifications, [
                    for (final (i, n) in const [
                      (
                        k: 'deals',
                        icon: Icons.local_offer_outlined,
                        title: 'Deal alerts near me',
                        sub: 'When a perk is within walking distance',
                      ),
                      (
                        k: 'quest',
                        icon: Icons.explore_outlined,
                        title: 'Daily quest reminders',
                        sub: "Nudge me to finish the day's quest",
                      ),
                      (
                        k: 'group',
                        icon: Icons.group_outlined,
                        title: 'Group activity',
                        sub: 'When friends check in nearby',
                      ),
                      (
                        k: 'email',
                        icon: Icons.mail_outline,
                        title: 'Email updates',
                        sub: 'Occasional tips, new spots & news',
                      ),
                    ].indexed) ...[
                      if (i > 0) const Divider(height: 1),
                      Padding(
                        padding: const EdgeInsets.symmetric(vertical: 10),
                        child: Row(
                          children: [
                            iconTile(n.icon),
                            const SizedBox(width: 12),
                            Expanded(
                              child: Column(
                                crossAxisAlignment: CrossAxisAlignment.start,
                                children: [
                                  Text(n.title, style: text.titleSmall),
                                  Text(n.sub, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
                                ],
                              ),
                            ),
                            Switch(
                              value: _notif[n.k] ?? false,
                              activeTrackColor: SpottoColors.accent,
                              onChanged: (v) => setState(() => _notif[n.k] = v),
                            ),
                          ],
                        ),
                      ),
                    ],
                  ]),

                  const SizedBox(height: 22),

                  sectionCard(context, l10n.account, [
                    profRow(
                      context,
                      Icons.language_rounded,
                      l10n.language,
                      sub: '${currentLang.flag} ${currentLang.nativeName}',
                      onTap: () => showLanguageSelector(context, ref),
                    ),
                    const Divider(height: 1),
                    profRow(
                      context,
                      Icons.event_available_outlined,
                      l10n.myBookings,
                      sub: l10n.myBookingsSubtitle,
                      onTap: () => context.push('/t/bookings'),
                    ),
                    const Divider(height: 1),
                    profRow(
                      context,
                      Icons.headphones_rounded,
                      'My guides',
                      sub: 'Audio guides and stories you unlocked',
                      onTap: () => context.push('/t/library'),
                    ),
                    const Divider(height: 1),
                    profRow(
                      context,
                      Icons.lock_outline,
                      l10n.passwordAndSecurity,
                      sub: l10n.passwordAndSecuritySubtitle,
                      onTap: () => setState(() => _sub = 'security'),
                    ),
                    const Divider(height: 1),
                    profRow(
                      context,
                      Icons.credit_card,
                      l10n.savedPayment,
                      sub: _savedCardLabel(ref.watch(paymentMethodsProvider).value),
                      onTap: () => Navigator.push(
                          context, MaterialPageRoute(builder: (_) => const PaymentMethodsScreen())),
                    ),
                    const Divider(height: 1),
                    profRow(
                      context,
                      Icons.verified_user_outlined,
                      l10n.privacy,
                      sub: l10n.privacySubtitle,
                      onTap: () => setState(() => _sub = 'privacy'),
                    ),
                    const Divider(height: 1),
                    profRow(context, Icons.help_outline, l10n.helpAndSupport, onTap: () => setState(() => _sub = 'help')),
                  ]),
                  const SizedBox(height: 22),

                  sectionCard(context, null, [
                    profRow(
                      context,
                      Icons.logout,
                      l10n.logOut,
                      danger: true,
                      onTap: () {
                        ref.read(authProvider.notifier).signOut();
                        context.go('/t/auth');
                      },
                    ),
                  ]),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }

  /// The default saved card (or the first one), or a prompt to add one —
  /// nothing while the cards are still loading.
  static String? _savedCardLabel(List<PaymentCard>? cards) {
    if (cards == null) return null;
    if (cards.isEmpty) return 'Add a card';
    final card = cards.firstWhere((c) => c.isDefault, orElse: () => cards.first);
    return '${card.brand} ·· ${card.last4}';
  }
}

// ── shared profile building blocks (also used by the sub-pages) ──

Widget circleButton(IconData icon, VoidCallback onTap) => PressScale(
  scale: 0.9,
  onTap: onTap,
  child: Container(
    width: 40,
    height: 40,
    decoration: const BoxDecoration(
      color: Colors.white,
      shape: BoxShape.circle,
      boxShadow: [BoxShadow(color: Color(0x14103D3A), blurRadius: 8, offset: Offset(0, 2))],
    ),
    child: Icon(icon, size: 22, color: SpottoColors.ink),
  ),
);

Widget iconTile(IconData icon, {bool danger = false}) => Container(
  width: 36,
  height: 36,
  decoration: BoxDecoration(
    color: danger ? _danger.withValues(alpha: 0.1) : SpottoColors.accentTint,
    borderRadius: BorderRadius.circular(12),
  ),
  child: Icon(icon, size: 18, color: danger ? _danger : SpottoColors.accent),
);

Widget sectionCard(BuildContext context, String? title, List<Widget> children) {
  final text = Theme.of(context).textTheme;
  return Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      if (title != null)
        Padding(
          padding: const EdgeInsets.only(left: 4, bottom: 8),
          child: Text(
            title.toUpperCase(),
            style: text.labelSmall?.copyWith(color: SpottoColors.muted, letterSpacing: 0.6),
          ),
        ),
      Container(
        width: double.infinity,
        padding: const EdgeInsets.all(16),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(24),
          boxShadow: const [
            BoxShadow(color: Color(0x33103D3A), blurRadius: 14, offset: Offset(0, 2), spreadRadius: -8),
          ],
        ),
        child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: children),
      ),
    ],
  );
}

Widget profField(
  BuildContext context,
  String label,
  TextEditingController controller,
  IconData icon, {
  VoidCallback? onChanged,
  bool obscure = false,
  bool readOnly = false,
  String? helperText,
  // Validate-before-submit (core/utils/required_fields.dart): a non-null
  // [error] makes the field glow red with the message under it.
  String? error,
  Key? glowKey,
  FocusNode? focusNode,
  TextInputType? keyboardType,
}) {
  final text = Theme.of(context).textTheme;
  return Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      Text(label, style: text.labelMedium?.copyWith(color: SpottoColors.inkSoft)),
      const SizedBox(height: 6),
      FieldGlow(
        key: glowKey,
        error: error != null,
        message: error,
        child: TextField(
          controller: controller,
          focusNode: focusNode,
          obscureText: obscure,
          readOnly: readOnly,
          keyboardType: keyboardType,
          onChanged: onChanged == null ? null : (_) => onChanged(),
          decoration: InputDecoration(
            fillColor: readOnly ? SpottoColors.line.withValues(alpha: 0.4) : SpottoColors.sand,
            prefixIcon: Icon(icon, size: 17, color: SpottoColors.muted),
            helperText: error == null ? helperText : null,
            error: inputError(error != null),
          ),
        ),
      ),
    ],
  );
}

Widget profRow(
  BuildContext context,
  IconData icon,
  String title, {
  String? sub,
  VoidCallback? onTap,
  bool danger = false,
}) {
  final text = Theme.of(context).textTheme;
  return PressScale(
    onTap: onTap,
    child: Padding(
      padding: const EdgeInsets.symmetric(vertical: 12),
      child: Row(
        children: [
          iconTile(icon, danger: danger),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(title, style: text.titleSmall?.copyWith(color: danger ? _danger : null)),
                if (sub != null) Text(sub, style: text.bodySmall?.copyWith(color: SpottoColors.muted)),
              ],
            ),
          ),
          if (!danger) const Icon(Icons.chevron_right, size: 18, color: SpottoColors.muted),
        ],
      ),
    ),
  );
}

/// How many interests a category shows before "View more".
const kInterestsCollapsedCount = 8;

/// Profile > Interests: one tab per category (no "All"), a few chips each,
/// and "View more" for the rest. The tab row scrolls sideways and fades at
/// the edge that has more, so a cut-off tab reads as "swipe for more".
class InterestsPicker extends StatefulWidget {
  const InterestsPicker({
    super.key,
    required this.options,
    required this.selected,
    required this.languageCode,
    required this.onToggle,
  });

  final SignupOptions options;
  final List<String> selected;
  final String languageCode;
  final ValueChanged<String> onToggle;

  @override
  State<InterestsPicker> createState() => _InterestsPickerState();
}

class _InterestsPickerState extends State<InterestsPicker> {
  TagCategory? _category;
  bool _expanded = false;

  @override
  Widget build(BuildContext context) {
    final categories = widget.options.interestCategories;
    if (categories.isEmpty) return const SizedBox.shrink();
    final category = categories.contains(_category) ? _category! : categories.first;
    final items = widget.options.interestsIn(category);
    final shown = _expanded ? items : items.take(kInterestsCollapsedCount).toList();
    final hidden = items.length - shown.length;
    int picked(TagCategory c) => widget.options.interestsIn(c).where((o) => widget.selected.contains(o.slug)).length;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        EdgeFadeScroll(
          key: const Key('profile_interest_tabs'),
          child: Row(
            children: [
              for (final cat in categories)
                Padding(
                  padding: const EdgeInsets.only(right: 8),
                  child: Pill(
                    key: Key('profile_interest_tab_${cat.name}'),
                    label: picked(cat) > 0 ? '${cat.label} · ${picked(cat)}' : cat.label,
                    icon: iconForTagCategory(cat),
                    selected: cat == category,
                    onTap: () => setState(() {
                      _category = cat;
                      _expanded = false;
                    }),
                  ),
                ),
            ],
          ),
        ),
        const SizedBox(height: 12),
        Wrap(
          spacing: 8,
          runSpacing: 8,
          children: [
            for (final it in shown)
              PressScale(
                scale: 0.95,
                onTap: () => widget.onToggle(it.slug),
                child: Container(
                  padding: const EdgeInsets.fromLTRB(10, 8, 14, 8),
                  decoration: BoxDecoration(
                    color: widget.selected.contains(it.slug) ? SpottoColors.accent : SpottoColors.sand,
                    borderRadius: BorderRadius.circular(999),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        it.iconData,
                        size: 15,
                        color: widget.selected.contains(it.slug) ? Colors.white : SpottoColors.ink,
                      ),
                      const SizedBox(width: 6),
                      Flexible(
                        child: Text(
                          it.labelFor(widget.languageCode),
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 13,
                            fontWeight: FontWeight.w700,
                            color: widget.selected.contains(it.slug) ? Colors.white : SpottoColors.ink,
                          ),
                        ),
                      ),
                    ],
                  ),
                ),
              ),
          ],
        ),
        if (hidden > 0 || _expanded && items.length > kInterestsCollapsedCount)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: TextButton(
              key: const Key('profile_interests_more'),
              onPressed: () => setState(() => _expanded = !_expanded),
              style: TextButton.styleFrom(padding: const EdgeInsets.symmetric(horizontal: 4)),
              child: Text(
                _expanded ? 'Show less' : 'View more ($hidden)',
                style: const TextStyle(color: SpottoColors.accent, fontWeight: FontWeight.w700, fontSize: 13),
              ),
            ),
          ),
      ],
    );
  }
}

/// A sideways scroll row that fades out at whichever edge has more to see.
class EdgeFadeScroll extends StatefulWidget {
  const EdgeFadeScroll({super.key, required this.child, this.fade = 28});
  final Widget child;
  final double fade;

  @override
  State<EdgeFadeScroll> createState() => _EdgeFadeScrollState();
}

class _EdgeFadeScrollState extends State<EdgeFadeScroll> {
  final _controller = ScrollController();
  bool _moreBefore = false;
  bool _moreAfter = false;

  @override
  void initState() {
    super.initState();
    _controller.addListener(_update);
    WidgetsBinding.instance.addPostFrameCallback((_) => _update());
  }

  @override
  void dispose() {
    _controller.dispose();
    super.dispose();
  }

  void _update() {
    if (!mounted || !_controller.hasClients) return;
    final pos = _controller.position;
    if (!pos.hasContentDimensions) return;
    final before = pos.extentBefore > 1, after = pos.extentAfter > 1;
    if (before != _moreBefore || after != _moreAfter) {
      setState(() {
        _moreBefore = before;
        _moreAfter = after;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return NotificationListener<ScrollMetricsNotification>(
      onNotification: (_) {
        _update();
        return false;
      },
      child: LayoutBuilder(builder: (context, box) {
        final w = box.maxWidth.isFinite && box.maxWidth > 0 ? box.maxWidth : 1.0;
        final f = (widget.fade / w).clamp(0.0, 0.5);
        return ShaderMask(
          blendMode: BlendMode.dstIn,
          shaderCallback: (rect) => LinearGradient(
            colors: [
              _moreBefore ? Colors.transparent : Colors.black,
              Colors.black,
              Colors.black,
              _moreAfter ? Colors.transparent : Colors.black,
            ],
            stops: [0, f, 1 - f, 1],
          ).createShader(rect),
          child: SingleChildScrollView(
            controller: _controller,
            scrollDirection: Axis.horizontal,
            child: widget.child,
          ),
        );
      }),
    );
  }
}
