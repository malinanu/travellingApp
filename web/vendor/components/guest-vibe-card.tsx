'use client';

// Guest-reported vibe: what guests answered on the post-visit card ("The
// vibe was quieter / as expected / livelier than expected") after a deal
// redeem or a reservation here. Counts only, never who answered. From 10
// answers the shift is shown, as a prompt to update the description if
// it's off.

import { useQuery } from '@tanstack/react-query';
import { MessageCircleHeart } from 'lucide-react';

import type { VibeFeedbackResponse } from '@spotto/shared';
import { api } from '../lib/api';

function shiftWords(shift: number): string {
  if (shift >= 0.25) return 'livelier than your description';
  if (shift <= -0.25) return 'quieter than your description';
  return 'about as lively as your description';
}

export default function GuestVibeCard() {
  const { data, isError, isLoading } = useQuery<VibeFeedbackResponse>({
    queryKey: ['vendor-vibe-feedback'],
    queryFn: () => api.get<VibeFeedbackResponse>('/vendor/vibe-feedback'),
  });

  const rows = data
    ? [
        { label: 'Quieter than expected', n: data.quieter },
        { label: 'As expected', n: data.asExpected },
        { label: 'Livelier than expected', n: data.livelier },
      ]
    : [];
  const max = Math.max(1, ...rows.map((r) => r.n));
  const min = data?.minAnswers ?? 10;

  return (
    <div className="card p-6">
      <div className="flex items-center gap-2.5 mb-4">
        <span className="w-9 h-9 rounded-xl bg-accent-tint text-accent flex items-center justify-center shrink-0">
          <MessageCircleHeart size={18} />
        </span>
        <div>
          <h2 className="font-extrabold text-[15.5px]">Guest-reported vibe</h2>
          <p className="text-[12.5px] text-muted font-semibold">What guests said after a visit — read-only</p>
        </div>
      </div>

      {isLoading && <p className="text-[12.5px] text-muted font-semibold">Loading…</p>}
      {isError && <p className="text-[12.5px] text-coral font-semibold">Couldn&apos;t load guest feedback. Try again later.</p>}

      {data && data.answers === 0 && (
        <p className="text-[12.5px] text-muted font-semibold">
          No answers yet. Guests are asked an hour after a deal is redeemed or a reservation starts.
        </p>
      )}

      {data && data.answers > 0 && (
        <>
          <div className="space-y-1.5">
            {rows.map((r) => (
              <div key={r.label} className="flex items-center gap-2">
                <span className="text-[12px] font-bold text-ink w-44 shrink-0">{r.label}</span>
                <div className="flex-1 h-2 rounded-full bg-line">
                  <div className="h-2 rounded-full bg-accent" style={{ width: `${(r.n / max) * 100}%` }} />
                </div>
                <span className="text-[12px] font-semibold text-muted w-8 text-right">{r.n}</span>
              </div>
            ))}
          </div>
          {data.guestEnergyReady ? (
            <p className="text-[13px] font-bold text-ink mt-3">
              Guests find it {shiftWords(data.energyShift)}
              {' '}({data.energyShift > 0 ? '+' : ''}{data.energyShift.toFixed(2)} on a 1–5 liveliness scale).
              {Math.abs(data.energyShift) >= 0.25 && ' If your place has changed, update its description.'}
            </p>
          ) : (
            <p className="text-[12.5px] text-muted font-semibold mt-3">
              {data.answers} of {min} answers so far. The guest-reported vibe shows from {min} answers.
            </p>
          )}
          <p className="text-[11.5px] text-muted font-semibold mt-2">
            {data.wouldReturnYes} of {data.wouldReturnYes + data.wouldReturnNo} would go back
            {data.ratings > 0 && ` · ${data.avgRating.toFixed(1)}★ from ${data.ratings} rating${data.ratings === 1 ? '' : 's'}`}
          </p>
          {data.modes.length > 1 && (
            <p className="text-[11.5px] text-muted font-semibold mt-1">
              By mode: {data.modes.map((m) => `${m.modeId} ${m.energyShift > 0 ? '+' : ''}${m.energyShift.toFixed(2)} (${m.answers})`).join(' · ')}
            </p>
          )}
        </>
      )}
    </div>
  );
}
