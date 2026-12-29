'use client';

// Accept a team invite — the counterpart to Account → Plan & team → Invite
// a team member. There's no email system in this app, so an invite is a
// copy-link code (this route's [code] segment), not a sent email. Joining
// creates a new staff login on the inviting vendor's account (see
// POST /auth/register's inviteCode handling).

import { useParams, useRouter } from 'next/navigation';
import { useState } from 'react';

import {
  FieldError, emailRule, fieldErrorId, minLengthRule, requiredRule, useRequiredFields, type AuthResponse, BRAND_NAME, errorMessage,
} from '@spotto/shared';
import { api } from '../../../lib/api';

const nameRule = (v: string) => requiredRule(v, 'Enter your name');
const passwordRule = (v: string) => minLengthRule(v, 10);

export default function JoinPage() {
  const router = useRouter();
  const params = useParams<{ code: string }>();
  const [name, setName] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const { errors, check, clear, fieldProps } = useRequiredFields();

  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!check({ name: nameRule(name), email: emailRule(email), password: passwordRule(password) })) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api.post<AuthResponse>('/auth/register', {
        email, password, name, role: 'vendor', inviteCode: params.code,
      });
      api.setToken(res.token, true, res.refreshToken);
      router.replace('/dashboard');
    } catch (err) {
      setError(errorMessage(err, 'Something went wrong. Please try again.'));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="min-h-screen flex items-center justify-center p-8">
      <form onSubmit={submit} noValidate className="w-full max-w-md">
        <h2 className="text-2xl font-extrabold">Join your team on {BRAND_NAME}</h2>
        <p className="text-muted font-semibold mt-1 mb-6">
          Create your staff login to start scanning codes and managing offers.
        </p>

        <div className="mb-4">
          <label htmlFor="join-name" className="block text-[13px] font-extrabold mb-1.5">Your name</label>
          <input id="join-name" className="input" value={name} autoComplete="name" {...fieldProps('name')}
            onChange={(e) => { setName(e.target.value); if (!nameRule(e.target.value)) clear('name'); }} />
          <FieldError id={fieldErrorId('name')} message={errors.name} />
        </div>
        <div className="mb-4">
          <label htmlFor="join-email" className="block text-[13px] font-extrabold mb-1.5">Email</label>
          <input id="join-email" className="input" type="email" value={email} autoComplete="email" {...fieldProps('email')}
            onChange={(e) => { setEmail(e.target.value); if (!emailRule(e.target.value)) clear('email'); }} />
          <FieldError id={fieldErrorId('email')} message={errors.email} />
        </div>
        <div className="mb-4">
          <label htmlFor="join-password" className="block text-[13px] font-extrabold mb-1.5">Password</label>
          <input id="join-password" className="input" type="password" value={password} autoComplete="new-password"
            placeholder="At least 10 characters" {...fieldProps('password')}
            onChange={(e) => { setPassword(e.target.value); if (!passwordRule(e.target.value)) clear('password'); }} />
          <FieldError id={fieldErrorId('password')} message={errors.password} />
        </div>

        {error && <p className="text-[13.5px] font-bold text-coral mb-3">{error}</p>}

        <button className="btn-accent w-full py-3" disabled={busy}>
          {busy ? 'Please wait…' : 'Join team'}
        </button>
      </form>
    </div>
  );
}
