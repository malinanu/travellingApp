// Consumer auth — login / register against the Spotto API.
// Demo account: lena@spotto.dev / spotto123 (created by the server seed).

import 'package:flutter/foundation.dart' show defaultTargetPlatform, TargetPlatform;
import 'package:flutter/gestures.dart' show TapGestureRecognizer;
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:google_sign_in/google_sign_in.dart';
import 'package:sign_in_with_apple/sign_in_with_apple.dart';

import '../../../core/api/api_error.dart';
import '../../../core/l10n/l10n_provider.dart';
import '../../../core/l10n/language_selector_sheet.dart';
import '../../../core/theme/palette.dart';
import '../../../core/utils/required_fields.dart';
import '../../../core/widgets/field_glow.dart';
import '../../../core/widgets/illustration.dart';
import '../../../data/repositories/match_profile_repository.dart';
import '../../../data/repositories/repositories.dart';
import '../profile/legal_pages.dart';
import 'package:spotto/core/brand.g.dart';

enum _Mode { login, register, forgot, twoFactor }

class AuthScreen extends ConsumerStatefulWidget {
  const AuthScreen({super.key});

  @override
  ConsumerState<AuthScreen> createState() => _AuthScreenState();
}

class _AuthScreenState extends ConsumerState<AuthScreen> with RequiredFields {
  _Mode mode = _Mode.login;
  final _name = TextEditingController();
  final _email = TextEditingController();
  final _password = TextEditingController();
  final _totpCode = TextEditingController();
  bool _agreeTos = false;

  /// The Terms and Privacy Policy versions read to the end on this screen
  /// (0: the app's own copy, nothing published). The agree box unlocks
  /// once both are read.
  int? _readTerms;
  int? _readPrivacy;
  bool _openingLegal = false;
  late final _termsTap = TapGestureRecognizer()..onTap = () => _readLegal('terms');
  late final _privacyTap = TapGestureRecognizer()..onTap = () => _readLegal('privacy');
  bool _busy = false;
  bool _forgotSent = false;
  String? _error;
  final _nameFocus = FocusNode();
  final _emailFocus = FocusNode();
  final _passwordFocus = FocusNode();
  final _codeFocus = FocusNode();

  @override
  void initState() {
    super.initState();
    registerFieldFocus('name', _nameFocus);
    registerFieldFocus('email', _emailFocus);
    registerFieldFocus('password', _passwordFocus);
    registerFieldFocus('code', _codeFocus);
  }

  /// What each visible field needs before anything is sent. Login only
  /// needs a password typed (the server judges it); a new account needs
  /// the server's 10-character minimum.
  String? _rule(String field) {
    switch (field) {
      case 'name':
        return Rules.required(_name.text, 'Enter your name');
      case 'email':
        return Rules.email(_email.text);
      case 'password':
        return mode == _Mode.register
            ? Rules.password(_password.text)
            : Rules.required(_password.text, 'Enter your password');
      case 'tos':
        if (!_legalRead) {
          return 'Open the Terms of Use and Privacy Policy and scroll to the end';
        }
        return Rules.when(!_agreeTos, 'Tick to agree to the Terms to continue');
      case 'code':
        return Rules.code6(_totpCode.text.replaceAll('-', ''));
    }
    return null;
  }

  List<String> get _requiredFields => switch (mode) {
        _Mode.login => ['email', 'password'],
        _Mode.register => ['name', 'email', 'password', 'tos'],
        _Mode.forgot => ['email'],
        _Mode.twoFactor => ['code'],
      };

  bool get _legalRead => _readTerms != null && _readPrivacy != null;

  TextStyle _linkStyle(bool read) => TextStyle(
        color: SpottoColors.accent,
        fontWeight: read ? FontWeight.normal : FontWeight.bold,
        decoration: TextDecoration.underline,
      );

  /// Opens [type] in the reader; reaching the end counts it as read. With
  /// both read the box unlocks. The tick stays the user's to give.
  Future<void> _readLegal(String type) async {
    if (_openingLegal) return;
    _openingLegal = true;
    final int? version;
    try {
      version = await readLegalDocToEnd(context, ref, type);
    } finally {
      _openingLegal = false;
    }
    if (!mounted || version == null) return;
    setState(() {
      if (type == 'terms') {
        _readTerms = version;
      } else {
        _readPrivacy = version;
      }
    });
    recheckField('tos', _rule('tos'));
  }

  @override
  void dispose() {
    _termsTap.dispose();
    _privacyTap.dispose();
    _nameFocus.dispose();
    _emailFocus.dispose();
    _passwordFocus.dispose();
    _codeFocus.dispose();
    _name.dispose();
    _email.dispose();
    _password.dispose();
    _totpCode.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    if (_busy) return;
    if (!checkRequired({for (final f in _requiredFields) f: _rule(f)})) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    final auth = ref.read(authProvider.notifier);
    if (mode == _Mode.twoFactor) {
      final code = _totpCode.text.replaceAll(RegExp(r'\s+|-'), '');
      final err = await auth.verifyTwoFactorLogin(code);
      if (!mounted) return;
      if (err != null) {
        setState(() {
          _busy = false;
          _error = err;
        });
        return;
      }
      final hasPrefs = ref.read(onboardingDoneProvider);
      context.go(hasPrefs ? '/t' : '/t/onboarding');
      return;
    }

    if (mode == _Mode.forgot) {
      final err = await auth.forgotPassword(_email.text.trim());
      if (!mounted) return;
      if (err != null) {
        setState(() {
          _busy = false;
          _error = err;
        });
        return;
      }
      setState(() {
        _busy = false;
        _forgotSent = true;
      });
      return;
    }

    // The published versions read to the end before ticking, so the new
    // account isn't asked to accept the Terms again and the Privacy Policy
    // it saw is on record (null: the app's own copy, nothing published).
    int? published(int? v) => v != null && v > 0 ? v : null;
    final err = mode == _Mode.login
        ? await auth.login(_email.text.trim(), _password.text)
        : await auth.register(_name.text.trim(), _email.text.trim(), _password.text,
            acceptedTermsVersion: published(_readTerms), seenPrivacyVersion: published(_readPrivacy));
    if (!mounted) return;
    if (err != null) {
      setState(() {
        _busy = false;
        _error = err;
      });
      return;
    }
    if (mode == _Mode.login && auth.pendingTwoFactorToken != null) {
      setState(() {
        _busy = false;
        mode = _Mode.twoFactor;
        _error = null;
        _totpCode.clear();
      });
      return;
    }
    final hasPrefs = ref.read(onboardingDoneProvider);
    context.go(hasPrefs ? '/t' : '/t/onboarding');
  }

  /// The Web OAuth client id Google ID tokens are issued for (passed as
  /// `serverClientId`; the server verifies the token's audience against it).
  /// Supplied per build with `--dart-define=GOOGLE_SERVER_CLIENT_ID=...`; the
  /// button stays hidden without it because Google sign-in can't work then.
  static const _googleServerClientId = String.fromEnvironment('GOOGLE_SERVER_CLIENT_ID');

  /// Google sign-in is offered on Android only (Apple's rules require Sign in
  /// with Apple to be offered alongside Google on iOS).
  bool get _googleSignInAvailable =>
      _googleServerClientId.isNotEmpty &&
      defaultTargetPlatform == TargetPlatform.android;

  Future<void> _signInWithGoogle() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    String? err;
    var cancelled = false;
    try {
      await GoogleSignIn.instance.initialize(serverClientId: _googleServerClientId);
      final account = await GoogleSignIn.instance.authenticate();
      final idToken = account.authentication.idToken;
      if (idToken == null) {
        err = 'Google did not return a sign-in token. Please try again.';
      } else {
        err = await ref.read(authProvider.notifier).googleAuth(idToken);
      }
    } on GoogleSignInException catch (e) {
      // The code and Google's own description are for developers only.
      debugPrint('auth: Google sign-in failed: code=${e.code.name} description=${e.description ?? '-'}');
      final detail = e.description?.trim() ?? '';
      if (e.code == GoogleSignInExceptionCode.canceled && detail.isEmpty) {
        cancelled = true;
      } else {
        err = "Google sign-in didn't work. Please try again, or sign in with your email.";
      }
    } catch (e, st) {
      logFailure('auth: Google sign-in', e, stack: st);
      err = 'Google sign-in is not available right now.';
    }
    if (!mounted) return;
    if (err != null) {
      setState(() {
        _busy = false;
        _error = err;
      });
      return;
    }
    if (cancelled) {
      setState(() => _busy = false);
      return;
    }
    final hasPrefs = ref.read(onboardingDoneProvider);
    context.go(hasPrefs ? '/t' : '/t/onboarding');
  }

  /// Sign in with Apple needs the capability that only a paid Apple Developer
  /// signing provides, so it's off unless the build opts in with
  /// `--dart-define=ENABLE_APPLE_SIGN_IN=true` (sideloaded free-account builds
  /// can't use it and would just show an error).
  static const _appleSignInEnabled = bool.fromEnvironment('ENABLE_APPLE_SIGN_IN');

  bool get _appleSignInAvailable =>
      _appleSignInEnabled && defaultTargetPlatform == TargetPlatform.iOS;

  Future<void> _signInWithApple() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    String? err;
    var cancelled = false;
    try {
      final credential = await SignInWithApple.getAppleIDCredential(
        scopes: [
          AppleIDAuthorizationScopes.email,
          AppleIDAuthorizationScopes.fullName,
        ],
      );
      final token = credential.identityToken;
      if (token == null) {
        err = 'Apple did not return a sign-in token. Please try again.';
      } else {
        final fullName = [credential.givenName, credential.familyName]
            .whereType<String>()
            .where((p) => p.isNotEmpty)
            .join(' ');
        err = await ref.read(authProvider.notifier).appleAuth(
              token,
              name: fullName.isNotEmpty ? fullName : null,
            );
      }
    } on SignInWithAppleAuthorizationException catch (e) {
      if (e.code == AuthorizationErrorCode.canceled) {
        cancelled = true;
      } else {
        debugPrint('auth: Sign in with Apple failed: code=${e.code.name}');
        err = "Sign in with Apple didn't work. Please try again, or sign in with your email.";
      }
    } catch (e, st) {
      logFailure('auth: Sign in with Apple', e, stack: st);
      err = 'Sign in with Apple is not available right now.';
    }
    if (!mounted) return;
    if (err != null) {
      setState(() {
        _busy = false;
        _error = err;
      });
      return;
    }
    if (cancelled) {
      setState(() => _busy = false);
      return;
    }
    final hasPrefs = ref.read(onboardingDoneProvider);
    context.go(hasPrefs ? '/t' : '/t/onboarding');
  }

  Widget _glow(String field, Widget child) => FieldGlow(
        key: fieldKey(field),
        error: hasFieldError(field),
        message: fieldError(field),
        child: child,
      );

  @override
  Widget build(BuildContext context) {
    final text = Theme.of(context).textTheme;
    final l10n = ref.watch(l10nProvider);
    final currentLang = ref.watch(appLanguageProvider);
    final isLogin = mode == _Mode.login;
    final isForgot = mode == _Mode.forgot;
    final isTwoFactor = mode == _Mode.twoFactor;

    return Scaffold(
      body: Column(
        children: [
          SizedBox(
            height: 240,
            width: double.infinity,
            child: Stack(
              fit: StackFit.expand,
              children: [
                const Illustration(kind: 'sunset'),
                Positioned(
                  top: MediaQuery.of(context).padding.top + 8,
                  right: 16,
                  child: InkWell(
                    onTap: () => showLanguageSelector(context, ref),
                    borderRadius: BorderRadius.circular(20),
                    child: Container(
                      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
                      decoration: BoxDecoration(
                        color: Colors.black.withValues(alpha: 0.35),
                        borderRadius: BorderRadius.circular(20),
                        border: Border.all(color: Colors.white24),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(currentLang.flag, style: const TextStyle(fontSize: 16)),
                          const SizedBox(width: 6),
                          Text(
                            currentLang.nativeName,
                            style: const TextStyle(color: Colors.white, fontSize: 13, fontWeight: FontWeight.w600),
                          ),
                          const Icon(Icons.arrow_drop_down, color: Colors.white, size: 18),
                        ],
                      ),
                    ),
                  ),
                ),
                Positioned(
                  left: 24,
                  bottom: 20,
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(kBrandName,
                          style: text.displaySmall?.copyWith(color: Colors.white)),
                      Text(l10n.welcomeSubtitle,
                          style: text.bodyLarge
                              ?.copyWith(color: Colors.white.withValues(alpha: 0.9))),
                    ],
                  ),
                ),
              ],
            ),
          ),
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.all(24),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    isForgot
                        ? 'Reset password'
                        : isTwoFactor
                            ? 'Two-factor authentication'
                            : isLogin
                                ? l10n.signIn
                                : l10n.createAccount,
                    style: text.headlineSmall,
                  ),
                  const SizedBox(height: 8),
                  if (isForgot)
                    Text(
                      'We will email you instructions to reset your password.',
                      style: text.bodyMedium?.copyWith(color: SpottoColors.muted),
                    )
                  else if (isTwoFactor)
                    Text(
                      'Enter the 6-digit code from your authenticator app to complete sign-in.',
                      style: text.bodyMedium?.copyWith(color: SpottoColors.muted),
                    ),
                  const SizedBox(height: 16),

                  if (isTwoFactor) ...[
                    _glow(
                      'code',
                      TextField(
                        controller: _totpCode,
                        focusNode: _codeFocus,
                        keyboardType: TextInputType.number,
                        autocorrect: false,
                        maxLength: 6,
                        onChanged: (_) => recheckField('code', _rule('code')),
                        onSubmitted: (_) => _submit(),
                        decoration: InputDecoration(
                          hintText: '6-digit code',
                          prefixIcon: const Icon(Icons.pin_outlined),
                          counterText: '',
                          error: inputError(hasFieldError('code')),
                        ),
                      ),
                    ),
                  ] else if (_forgotSent && isForgot) ...[
                    Container(
                      padding: const EdgeInsets.all(16),
                      decoration: BoxDecoration(
                        color: SpottoColors.accentTint,
                        borderRadius: BorderRadius.circular(16),
                      ),
                      child: Text(
                        'Check your inbox — password reset link sent!',
                        style: text.bodyMedium?.copyWith(
                            color: SpottoColors.ink, fontWeight: FontWeight.bold),
                      ),
                    ),
                    const SizedBox(height: 20),
                  ] else ...[
                    if (!isLogin && !isForgot) ...[
                      _glow(
                        'name',
                        TextField(
                            controller: _name,
                            focusNode: _nameFocus,
                            textCapitalization: TextCapitalization.words,
                            onChanged: (_) => recheckField('name', _rule('name')),
                            decoration: InputDecoration(
                                hintText: l10n.fullName, error: inputError(hasFieldError('name')))),
                      ),
                      const SizedBox(height: 12),
                    ],
                    _glow(
                      'email',
                      TextField(
                          controller: _email,
                          focusNode: _emailFocus,
                          keyboardType: TextInputType.emailAddress,
                          autocorrect: false,
                          onChanged: (_) => recheckField('email', _rule('email')),
                          decoration: InputDecoration(
                              hintText: l10n.emailAddress, error: inputError(hasFieldError('email')))),
                    ),
                    if (!isForgot) ...[
                      const SizedBox(height: 12),
                      _glow(
                        'password',
                        TextField(
                            controller: _password,
                            focusNode: _passwordFocus,
                            obscureText: true,
                            onChanged: (_) => recheckField('password', _rule('password')),
                            onSubmitted: (_) => _submit(),
                            decoration: InputDecoration(
                                hintText: l10n.password, error: inputError(hasFieldError('password')))),
                      ),
                    ],
                    if (isLogin) ...[
                      Align(
                        alignment: Alignment.centerRight,
                        child: TextButton(
                          onPressed: () => setState(() {
                            clearFieldErrors();
                            mode = _Mode.forgot;
                            _error = null;
                            _forgotSent = false;
                          }),
                          child: Text('Forgot password?',
                              style: text.bodySmall?.copyWith(
                                color: SpottoColors.accent,
                                fontWeight: FontWeight.bold,
                              )),
                        ),
                      ),
                    ],
                    if (!isLogin && !isForgot) ...[
                      const SizedBox(height: 12),
                      FieldGlow(
                        key: fieldKey('tos'),
                        error: hasFieldError('tos'),
                        message: fieldError('tos'),
                        radius: 10,
                        outline: true,
                        child: Padding(
                        padding: const EdgeInsets.all(6),
                        child: Row(
                        children: [
                          SizedBox(
                            width: 24,
                            height: 24,
                            // Locked until both documents are read to the end;
                            // a tap on the locked box opens the next one to read.
                            child: GestureDetector(
                              behavior: HitTestBehavior.opaque,
                              onTap: _legalRead ? null : () => _readLegal(_readTerms == null ? 'terms' : 'privacy'),
                              child: Checkbox(
                                value: _agreeTos,
                                onChanged: _legalRead
                                    ? (v) {
                                        setState(() => _agreeTos = v ?? false);
                                        recheckField('tos', _rule('tos'));
                                      }
                                    : null,
                                activeColor: SpottoColors.accent,
                              ),
                            ),
                          ),
                          const SizedBox(width: 8),
                          Expanded(
                            child: Text.rich(
                              TextSpan(
                                style: text.bodySmall?.copyWith(color: SpottoColors.inkSoft),
                                children: [
                                  const TextSpan(text: 'I agree to the '),
                                  TextSpan(text: 'Terms of Use', style: _linkStyle(_readTerms != null), recognizer: _termsTap),
                                  const TextSpan(text: ', have read the '),
                                  TextSpan(text: 'Privacy Policy', style: _linkStyle(_readPrivacy != null), recognizer: _privacyTap),
                                  const TextSpan(text: ' and am 16 or older'),
                                ],
                              ),
                            ),
                          ),
                        ],
                      ),
                        ),
                      ),
                    ],
                  ],

                  if (_error != null) ...[
                    const SizedBox(height: 12),
                    Text(_error!,
                        style: text.bodyMedium
                            ?.copyWith(color: SpottoColors.coral, fontWeight: FontWeight.w600)),
                  ],
                  const SizedBox(height: 20),
                  if (!_forgotSent || !isForgot) ...[
                    FilledButton(
                      onPressed: _busy ? null : _submit,
                      child: _busy
                          ? const SizedBox(
                              width: 18,
                              height: 18,
                              child: CircularProgressIndicator(strokeWidth: 2))
                          : Text(isForgot
                              ? 'Send reset link'
                              : isTwoFactor
                                  ? 'Verify and sign in'
                                  : isLogin
                                      ? l10n.signIn
                                      : l10n.createAccount),
                    ),
                    if (!isForgot && !isTwoFactor && _googleSignInAvailable) ...[
                      const SizedBox(height: 12),
                      OutlinedButton.icon(
                        onPressed: _busy ? null : _signInWithGoogle,
                        icon: const Icon(Icons.g_mobiledata, size: 28, color: Colors.black),
                        label: const Text('Continue with Google',
                            style: TextStyle(color: Colors.black, fontWeight: FontWeight.bold)),
                        style: OutlinedButton.styleFrom(
                          padding: const EdgeInsets.symmetric(vertical: 12),
                          side: const BorderSide(color: Colors.black26),
                        ),
                      ),
                    ],
                    if (!isForgot && !isTwoFactor && _appleSignInAvailable) ...[
                      const SizedBox(height: 12),
                      OutlinedButton.icon(
                        onPressed: _busy ? null : _signInWithApple,
                        icon: const Icon(Icons.apple, size: 20, color: Colors.black),
                        label: const Text('Sign in with Apple',
                            style: TextStyle(color: Colors.black, fontWeight: FontWeight.bold)),
                        style: OutlinedButton.styleFrom(
                          padding: const EdgeInsets.symmetric(vertical: 12),
                          side: const BorderSide(color: Colors.black26),
                        ),
                      ),
                    ],
                  ],
                  const SizedBox(height: 20),
                  Center(
                    child: TextButton(
                      onPressed: _busy
                          ? null
                          : () => setState(() {
                                if (isTwoFactor) {
                                  ref.read(authProvider.notifier).clearTwoFactor();
                                }
                                clearFieldErrors();
                                mode = (isForgot || isTwoFactor)
                                    ? _Mode.login
                                    : isLogin
                                        ? _Mode.register
                                        : _Mode.login;
                                _error = null;
                                _forgotSent = false;
                                _totpCode.clear();
                              }),
                      child: Text(
                          isForgot || isTwoFactor
                              ? '← Back to sign in'
                              : isLogin
                                  ? 'New here? Create an account'
                                  : 'Have an account? Sign in',
                          style: text.labelLarge
                              ?.copyWith(color: SpottoColors.accent)),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ],
      ),
    );
  }
}
