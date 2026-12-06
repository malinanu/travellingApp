'use client';

// Admin auth — split layout, login then a real TOTP verification step
// (only shown when the account actually has 2FA enabled), plus a
// forgot/reset-password flow (same global /auth/forgot-password and
// /auth/reset-password routes the vendor portal's login page uses — see
// web/vendor/app/login/page.tsx for the reference implementation). Port of
// AdminAuth.jsx, now backed by /auth/2fa/login-verify instead of accepting
// any 6 digits.

import { useRouter, useSearchParams } from 'next/navigation';
import { Suspense, useEffect, useRef, useState } from 'react';

import {
  FieldError,
  codeRule,
  emailRule,
  fieldErrorId,
  isTwoFactorRequired,
  minLengthRule,
  requiredRule,
  useRequiredFields,
  type AuthResponse,
  type TwoFactorRequiredResponse, BRAND_NAME } from '@spotto/shared';
import { SpottoMark } from '../../components/shell';
import { api } from '../../lib/api';

export default function AdminLoginPage() {
  return (
    <Suspense fallback={null}>
      <AdminLoginPageInner />
    </Suspense>
  );
}

function AdminLoginPageInner() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const [mode, setMode] = useState<'creds' | 'otp' | 'forgot'>('creds');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [otp, setOtp] = useState(['', '', '', '', '', '']);
  const [twoFactorToken, setTwoFactorToken] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  // Validate before submit: missing/invalid fields glow red (globals.css).
  const { errors, check, clear, fieldProps } = useRequiredFields();
  const [busy, setBusy] = useState(false);
  const otpRefs = useRef<(HTMLInputElement | null)[]>([]);

  const [forgotEmail, setForgotEmail] = useState('');
  const [forgotSent, setForgotSent] = useState(false);
  const [resetToken, setResetToken] = useState<string | null>(null);
  const [newPassword, setNewPassword] = useState('');
  const [resetDone, setResetDone] = useState(false);
  const [resetTokenState, setResetTokenState] = useState<'idle' | 'verifying' | 'valid' | 'invalid'>('idle');
  const [resetTokenError, setResetTokenError] = useState<string | null>(null);

  // A password-reset email always links back here with ?resetToken=... —
  // jump straight into the "set a new password" view.
  useEffect(() => {
    const rToken = searchParams.get('resetToken');
    if (rToken) {
      setResetToken(rToken);
      setMode('forgot');
      setResetTokenState('verifying');
      setResetTokenError(null);
      router.replace('/login');
      api.get<{ valid: boolean }>(`/auth/verify-reset-token?token=${encodeURIComponent(rToken)}`)
        .then(() => {
          setResetTokenState('valid');
        })
        .catch((err) => {
          setResetTokenState('invalid');
          setResetTokenError(err instanceof Error ? err.message : 'This reset link is invalid or has expired.');
        });
      return;
    }
    if (false) {}
    if (rToken) {
      setResetToken(rToken);
      setMode('forgot');
      router.replace('/login');
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Admins, and publishers (any account an admin lets write travel
  // content, who only get the Content section).
  const finishSession = (res: AuthResponse) => {
    const isAdmin = res.user.role === 'admin';
    if (!isAdmin && !res.user.publisher) {
      api.setToken(null);
      api.logout(res.refreshToken);
      setError("This account doesn't have access to the Command Center.");
      return;
    }
    api.setToken(res.token, true, res.refreshToken);
    router.replace(isAdmin ? '/queue' : '/content');
  };

  const submitCreds = async (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    // Sign-in only needs a password typed (existing accounts may predate
    // the 10-character rule); the server judges it.
    if (!check({ email: emailRule(email), password: requiredRule(password, 'Enter your password') })) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.post<AuthResponse | TwoFactorRequiredResponse>('/auth/login', { email, password });
      if (isTwoFactorRequired(res)) {
        setTwoFactorToken(res.twoFactorToken);
        setMode('otp');
        setTimeout(() => otpRefs.current[0]?.focus(), 50);
        return;
      }
      finishSession(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Sign-in failed');
    } finally {
      setBusy(false);
    }
  };

  const onOtpChange = (i: number, v: string) => {
    const digit = v.replace(/\D/g, '').slice(-1);
    const next = [...otp];
    next[i] = digit;
    setOtp(next);
    if (codeRule(next.join('')) === null) clear('otp');
    if (digit && i < 5) otpRefs.current[i + 1]?.focus();
  };

  const submitOtp = async () => {
    if (busy || !twoFactorToken) return;
    if (!check({ otp: codeRule(otp.join('')) })) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.post<AuthResponse>('/auth/2fa/login-verify', {
        twoFactorToken,
        code: otp.join(''),
      });
      finishSession(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Invalid code');
      setOtp(['', '', '', '', '', '']);
      otpRefs.current[0]?.focus();
    } finally {
      setBusy(false);
    }
  };

  const submitForgot = async () => {
    if (busy) return;
    if (!check({ forgotEmail: emailRule(forgotEmail) })) return;
    setBusy(true);
    setError(null);
    try {
      await api.post('/auth/forgot-password', { email: forgotEmail });
      setForgotSent(true);
    } catch (err) {
      // handleForgotPassword always 200s — this only fails on network error.
      setError(err instanceof Error ? err.message : 'Something went wrong — try again in a moment.');
    } finally {
      setBusy(false);
    }
  };

  const submitReset = async () => {
    if (busy) return;
    if (!check({ newPassword: minLengthRule(newPassword, 10) })) return;
    setBusy(true);
    setError(null);
    try {
      await api.post('/auth/reset-password', { token: resetToken, newPassword });
      setResetDone(true);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Could not reset password');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-screen grid lg:grid-cols-2" style={{ background: 'var(--bg)' }}>
      <div className="hidden lg:flex flex-col justify-between p-12 text-white" style={{ background: '#103d3a' }}>
        <div className="flex items-center gap-3">
          <SpottoMark size={30} />
          <span className="font-bold text-lg">{BRAND_NAME} Command Center</span>
        </div>
        <div>
          <h1 className="text-4xl font-bold leading-tight max-w-md">
            Run the whole platform from one sunny cockpit.
          </h1>
          <p className="mt-4 text-white/70 font-medium max-w-md">
            Approve vendors, moderate content, watch geo-demand, manage subscriptions.
          </p>
        </div>
        {process.env.NODE_ENV === 'development' && (
          <p className="text-white/50 text-sm font-medium">Demo login: admin@spotto.dev · spotto123</p>
        )}
      </div>

      <div className="flex items-center justify-center p-8">
        {mode === 'creds' && (
          <form onSubmit={submitCreds} noValidate className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Admin sign in</h2>
            <p className="text-muted font-medium mt-1 mb-6">Restricted to {BRAND_NAME} staff accounts.</p>
            <label className="block text-[13px] font-bold mb-1.5">Email</label>
            <input className="input" type="email" value={email} {...fieldProps('email')}
              onChange={(e) => { setEmail(e.target.value); if (emailRule(e.target.value) === null) clear('email'); }} suppressHydrationWarning />
            <FieldError id={fieldErrorId('email')} message={errors.email} />
            <label className="block text-[13px] font-bold mb-1.5 mt-4">Password</label>
            <input className="input" type="password" value={password} {...fieldProps('password')}
              onChange={(e) => { setPassword(e.target.value); if (e.target.value) clear('password'); }} suppressHydrationWarning />
            <FieldError id={fieldErrorId('password')} message={errors.password} />
            <div className="mb-2" />
            <button type="button" onClick={() => { setError(null); setForgotSent(false); setMode('forgot'); }}
              className="block text-[12.5px] font-bold mb-4" style={{ color: 'var(--accent)' }}>
              Forgot password?
            </button>
            {error && <p className="text-[13.5px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
            <button className="btn btn-primary w-full py-3" disabled={busy}>{busy ? 'Please wait…' : 'Continue'}</button>
          </form>
        )}

        {mode === 'otp' && (
          <div className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Two-factor verification</h2>
            <p className="text-muted font-medium mt-1 mb-6">Enter the 6-digit code from your authenticator app.</p>
            <div data-field="otp" className={`flex gap-2 mb-4 rounded-xl ${errors.otp ? 'is-invalid' : ''}`}
              aria-describedby={errors.otp ? fieldErrorId('otp') : undefined}>
              {otp.map((d, i) => (
                <input
                  key={i}
                  ref={(el) => { otpRefs.current[i] = el; }}
                  value={d}
                  onChange={(e) => onOtpChange(i, e.target.value)}
                  inputMode="numeric"
                  maxLength={1}
                  className="input text-center text-xl font-bold w-12 h-14"
                />
              ))}
            </div>
            <FieldError id={fieldErrorId('otp')} message={errors.otp} className="-mt-2 mb-3" />
            {error && <p className="text-[13.5px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
            <button className="btn btn-primary w-full py-3" disabled={busy} onClick={submitOtp}>
              {busy ? 'Verifying…' : 'Verify & continue'}
            </button>
          </div>
        )}

        {mode === 'forgot' && !resetToken && (
          <div className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Reset password</h2>
            <p className="text-muted font-medium mt-1 mb-6">We&rsquo;ll email you a secure reset link.</p>
            {forgotSent ? (
              <p className="text-[13.5px] font-bold mb-5" style={{ color: 'var(--accent)' }}>
                Check your inbox — the reset link is on its way.
              </p>
            ) : (
              <>
                <label className="block text-[13px] font-bold mb-1.5">Email</label>
                <input className="input" type="email" value={forgotEmail} {...fieldProps('forgotEmail')} autoFocus
                  onChange={(e) => { setForgotEmail(e.target.value); if (emailRule(e.target.value) === null) clear('forgotEmail'); }} />
                <FieldError id={fieldErrorId('forgotEmail')} message={errors.forgotEmail} />
                <div className="mb-4" />
              </>
            )}
            {error && <p className="text-[13.5px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
            {!forgotSent && (
              <button className="btn btn-primary w-full py-3 mb-3" disabled={busy} onClick={submitForgot}>
                {busy ? 'Sending…' : 'Send reset link'}
              </button>
            )}
            <button type="button" onClick={() => { setForgotSent(false); setMode('creds'); }} className="w-full text-center text-[13px] font-bold text-muted">
              ← Back to sign in
            </button>
          </div>
        )}

        {mode === 'forgot' && resetToken && resetTokenState === 'verifying' && (
          <div className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Verifying reset link</h2>
            <p className="text-muted font-medium mt-1 mb-6">Checking the validity of your password reset link…</p>
            <div className="flex items-center justify-center py-10">
              <span className="w-8 h-8 rounded-full border-2 border-[#103d3a] border-t-transparent animate-spin" />
            </div>
          </div>
        )}

        {mode === 'forgot' && resetToken && resetTokenState === 'invalid' && (
          <div className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Invalid or expired link</h2>
            <p className="text-muted font-medium mt-1 mb-6">
              {resetTokenError || 'This reset link is invalid, already used, or expired. If you requested a newer link, please check your latest email.'}
            </p>
            <button className="btn btn-primary w-full py-3 mb-3" onClick={() => { setResetToken(null); setResetTokenState('idle'); setForgotSent(false); setError(null); }}>
              Request a new reset link
            </button>
            <button type="button" onClick={() => { setResetToken(null); setResetTokenState('idle'); setMode('creds'); setError(null); }} className="w-full text-center text-[13px] font-bold text-muted">
              ← Back to sign in
            </button>
          </div>
        )}

        {mode === 'forgot' && resetToken && resetTokenState !== 'verifying' && resetTokenState !== 'invalid' && (
          <div className="w-full max-w-md">
            <h2 className="text-2xl font-bold" style={{ color: 'var(--ink)' }}>Set a new password</h2>
            <p className="text-muted font-medium mt-1 mb-6">Choose a new password for your account.</p>
            {resetDone ? (
              <p className="text-[13.5px] font-bold mb-5" style={{ color: 'var(--accent)' }}>
                Password updated — sign in with your new password.
              </p>
            ) : (
              <>
                <label className="block text-[13px] font-bold mb-1.5">New password</label>
                <input className="input" type="password" value={newPassword} {...fieldProps('newPassword')}
                  onChange={(e) => { setNewPassword(e.target.value); if (minLengthRule(e.target.value, 10) === null) clear('newPassword'); }}
                  placeholder="Min 10 characters" autoFocus />
                <FieldError id={fieldErrorId('newPassword')} message={errors.newPassword} />
                <div className="mb-4" />
              </>
            )}
            {error && <p className="text-[13.5px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
            {resetDone ? (
              <button className="btn btn-primary w-full py-3" onClick={() => { setMode('creds'); setResetToken(null); setResetDone(false); }}>
                Back to sign in
              </button>
            ) : (
              <button className="btn btn-primary w-full py-3" disabled={busy} onClick={submitReset}>
                {busy ? 'Saving…' : 'Save new password'}
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
