'use client';

// Admin profile — identity, change password, real 2FA setup/disable, sign
// out. Port of AdminProfile.jsx.

import { useMutation, useQueryClient } from '@tanstack/react-query';
import { KeyRound, LogOut, Mail, Shield, ShieldCheck, User as UserIcon } from 'lucide-react';
import { useRouter } from 'next/navigation';
import { QRCodeSVG } from 'qrcode.react';
import { useState } from 'react';

import type { TwoFactorSetupResponse } from '@spotto/shared';
import Shell, { useMe, type AdminTwoFactorState } from '../../components/shell';
import { api } from '../../lib/api';
import { FieldError, codeRule, fieldErrorId, minLengthRule, requiredRule, useRequiredFields, errorMessage } from '@spotto/shared';

export default function AdminProfilePage() {
  const router = useRouter();
  const { data: me } = useMe();

  return (
    <Shell>
      <div className="max-w-xl space-y-4">
        <div className="panel p-6 flex items-center gap-4">
          <span className="w-14 h-14 rounded-full bg-accent text-white flex items-center justify-center text-xl font-bold">
            {(me?.name ?? 'A').slice(0, 1)}
          </span>
          <div>
            <h2 className="font-bold text-lg">{me?.name ?? 'Admin'}</h2>
            <p className="text-muted font-semibold text-[13px] flex items-center gap-1.5">
              <Mail size={13} /> {me?.email}
            </p>
          </div>
        </div>

        <TwoFactorSection
          enabled={me?.totpEnabled ?? false}
          enforced={!!(me as AdminTwoFactorState | undefined)?.adminTwoFactorEnforced}
        />

        <div className="panel p-6">
          <h3 className="font-bold text-[15px] mb-3 flex items-center gap-2"><Shield size={16} /> Security</h3>
          <ChangePasswordSection />
        </div>

        <div className="panel p-6">
          <h3 className="font-bold text-[15px] mb-3 flex items-center gap-2"><UserIcon size={16} /> Role</h3>
          <p className="text-[13.5px] text-muted font-medium">
            {me?.isSuperAdmin ? 'Super-admin — full platform access, including the cross-admin audit log.' : 'Admin — approval, moderation, and platform-management access.'}
          </p>
        </div>

        <button
          className="btn btn-danger px-5 py-2.5 flex items-center gap-2"
          onClick={() => {
            api.logout();
            router.replace('/login');
          }}
        >
          <LogOut size={16} /> Sign out
        </button>
      </div>
    </Shell>
  );
}

function ChangePasswordSection() {
  const [open, setOpen] = useState(false);
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState(false);
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const change = useMutation({
    mutationFn: () => api.put<{ token: string }>('/auth/password', { currentPassword: current, newPassword: next }),
    onSuccess: (res) => {
      api.setToken(res.token);
      setCurrent('');
      setNext('');
      setOpen(false);
      setSuccess(true);
      setTimeout(() => setSuccess(false), 2500);
    },
    onError: (e) => setError(errorMessage(e, 'Could not change your password. Please try again.')),
  });

  if (!open) {
    return (
      <div className="flex items-center justify-between">
        <p className="text-[13.5px] text-muted font-medium">{success ? 'Password changed just now.' : 'Keep this up to date.'}</p>
        <button className="btn" onClick={() => setOpen(true)}>Change password</button>
      </div>
    );
  }

  return (
    <div>
      <input className="input" type="password" placeholder="Current password" value={current} {...fieldProps('currentPw')}
        onChange={(e) => { setCurrent(e.target.value); setError(null); if (e.target.value) clear('currentPw'); }} />
      <FieldError id={fieldErrorId('currentPw')} message={errors.currentPw} />
      <input className="input mt-2.5" type="password" placeholder="New password (min 10 characters)" value={next} {...fieldProps('newPw')}
        onChange={(e) => { setNext(e.target.value); setError(null); if (e.target.value.length >= 10) clear('newPw'); }} />
      <FieldError id={fieldErrorId('newPw')} message={errors.newPw} />
      <div className="mb-2.5" />
      {error && <p className="text-[13px] font-bold mb-2.5" style={{ color: 'var(--danger)' }}>{error}</p>}
      <div className="flex gap-2">
        <button className="btn btn-primary" disabled={change.isPending}
          onClick={() => {
            if (check({ currentPw: requiredRule(current, 'Enter your current password'), newPw: minLengthRule(next, 10, 'New password') })) change.mutate();
          }}>
          {change.isPending ? 'Updating…' : 'Update password'}
        </button>
        <button className="btn" onClick={() => { setOpen(false); setError(null); }}>Cancel</button>
      </div>
    </div>
  );
}

function TwoFactorSection({ enabled, enforced }: { enabled: boolean; enforced: boolean }) {
  const qc = useQueryClient();
  const [setup, setSetup] = useState<TwoFactorSetupResponse | null>(null);
  const [code, setCode] = useState('');
  const [disableCode, setDisableCode] = useState('');
  const [error, setError] = useState<string | null>(null);
  const codes = useRequiredFields();

  const startSetup = useMutation({
    mutationFn: () => api.post<TwoFactorSetupResponse>('/auth/2fa/setup'),
    onSuccess: setSetup,
  });
  const confirmEnable = useMutation({
    mutationFn: () => api.post('/auth/2fa/enable', { code }),
    onSuccess: () => {
      setSetup(null);
      setCode('');
      qc.invalidateQueries({ queryKey: ['admin-me'] });
    },
    onError: (e) => setError(errorMessage(e, 'That code is wrong or has expired.')),
  });
  const disable = useMutation({
    mutationFn: () => api.post('/auth/2fa/disable', { code: disableCode }),
    onSuccess: () => {
      setDisableCode('');
      qc.invalidateQueries({ queryKey: ['admin-me'] });
    },
    onError: (e) => setError(errorMessage(e, 'That code is wrong or has expired.')),
  });

  return (
    <div className="panel p-6">
      <h3 className="font-bold text-[15px] mb-1 flex items-center gap-2">
        <ShieldCheck size={16} className={enabled ? 'text-accent' : 'text-muted'} />
        Two-factor authentication
      </h3>
      <p className="text-[13.5px] text-muted font-medium mb-4">
        {enabled
          ? 'Enabled — a code from your authenticator app is required at every sign-in.'
          : 'Add an authenticator app (Google Authenticator, Authy, 1Password) for a second sign-in step.'}
      </p>

      {enabled && enforced ? (
        <p className="text-[13px] text-muted font-medium">
          Two-step sign-in is required for admin accounts, so it can&apos;t be turned off here. If you lose your phone, ask a super-admin to reset it from Access control.
        </p>
      ) : enabled ? (
        <>
          <input className="input" placeholder="Current 6-digit code to disable" value={disableCode} {...codes.fieldProps('disableCode')}
            onChange={(e) => { setDisableCode(e.target.value); setError(null); if (codeRule(e.target.value) === null) codes.clear('disableCode'); }}
            maxLength={6} inputMode="numeric" />
          <FieldError id={fieldErrorId('disableCode')} message={codes.errors.disableCode} />
          <div className="mb-3" />
          {error && <p className="text-[13px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
          <button className="btn btn-danger" disabled={disable.isPending}
            onClick={() => { if (codes.check({ disableCode: codeRule(disableCode) })) disable.mutate(); }}>
            {disable.isPending ? 'Disabling…' : 'Disable 2FA'}
          </button>
        </>
      ) : setup ? (
        <div>
          <div className="flex items-start gap-4 mb-4">
            <div className="bg-white p-2 rounded-lg border" style={{ borderColor: 'var(--line)' }}>
              <QRCodeSVG value={setup.otpauthUrl} size={120} />
            </div>
            <div className="text-[12.5px] text-muted font-medium">
              <p className="mb-2">Scan with your authenticator app, or enter this key manually:</p>
              <code className="block rounded-lg px-2 py-1.5 font-mono text-[11.5px] break-all" style={{ background: 'var(--bg)' }}>
                {setup.secret}
              </code>
            </div>
          </div>
          <input className="input" placeholder="6-digit code from the app" value={code} {...codes.fieldProps('enableCode')}
            onChange={(e) => { setCode(e.target.value); setError(null); if (codeRule(e.target.value) === null) codes.clear('enableCode'); }}
            maxLength={6} inputMode="numeric" />
          <FieldError id={fieldErrorId('enableCode')} message={codes.errors.enableCode} />
          <div className="mb-3" />
          {error && <p className="text-[13px] font-bold mb-3" style={{ color: 'var(--danger)' }}>{error}</p>}
          <div className="flex gap-2">
            <button className="btn btn-primary flex items-center gap-2" disabled={confirmEnable.isPending}
              onClick={() => { if (codes.check({ enableCode: codeRule(code) })) confirmEnable.mutate(); }}>
              <KeyRound size={15} /> {confirmEnable.isPending ? 'Verifying…' : 'Confirm & enable'}
            </button>
            <button className="btn" onClick={() => setSetup(null)}>Cancel</button>
          </div>
        </div>
      ) : (
        <button className="btn flex items-center gap-2" disabled={startSetup.isPending} onClick={() => startSetup.mutate()}>
          <ShieldCheck size={16} /> {startSetup.isPending ? 'Generating…' : 'Set up 2FA'}
        </button>
      )}
    </div>
  );
}
