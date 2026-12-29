'use client';

// Validate — real device-camera QR scanning (see components/qr-scanner.tsx)
// plus manual SPOTTO-code entry, with the QRValidator.jsx result states:
// valid / already redeemed / wrong vendor / unknown. Port of the Validate
// mockup.
//
// Deal coupons: the traveller's coupon QR carries a long DEAL- token, and
// its short SPOTTO- code is the typed fallback. Staff put the discount on
// the bill by hand, so a refused coupon only means the visit isn't
// counted; nothing here tells staff to refuse the discount.
//
// Loyalty cards: a guest's personal LOYAL- QR (it changes every couple of
// minutes) adds a stamp, or gives the reward once the card is full; the
// server tells the two apart from coupons by the prefix.

import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  CheckCircle2, CircleSlash, RotateCcw, ShieldCheck, XCircle,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import { timeAgo, type ValidateResponse, BRAND_NAME, errorMessage } from '@spotto/shared';
import Shell from '../../components/shell';
import QrScanner from '../../components/qr-scanner';
import { api } from '../../lib/api';

export default function ValidatePage() {
  const qc = useQueryClient();
  // Accepts offer (SPOTTO-), booking (BOOK-) and quest (QUEST-) codes,
  // and scanned loyalty card QRs (LOYAL-);
  // the Bookings page links here with ?code= to check a guest in.
  const [code, setCode] = useState('');
  useEffect(() => {
    const fromLink = new URLSearchParams(window.location.search).get('code');
    if (fromLink) setCode(fromLink.toUpperCase());
  }, []);
  const [result, setResult] = useState<ValidateResponse | null>(null);
  // Guards the scanner's onDecode against re-firing on every animation
  // frame while the same code is still in view — resets whenever the
  // vendor moves on to validate another code.
  const lastDecodedRef = useRef<string | null>(null);

  const validate = useMutation({
    mutationFn: (c: string) => api.post<ValidateResponse>('/vendor/validate', { code: c }),
    onSuccess: (r) => {
      setResult(r);
      if (r.result === 'valid') qc.invalidateQueries({ queryKey: ['redemptions'] });
      if (r.result === 'loyalty') qc.invalidateQueries({ queryKey: ['vendor-loyalty'] });
    },
  });

  const reset = () => {
    setResult(null);
    setCode('');
    lastDecodedRef.current = null;
  };

  const submitCode = (c: string) => {
    if (c.trim().length > 7) validate.mutate(c.trim());
  };

  const handleDecode = (text: string) => {
    if (result || validate.isPending || lastDecodedRef.current === text) return;
    lastDecodedRef.current = text;
    submitCode(text);
  };

  return (
    <Shell>
      <div className="mb-5">
        <h1 className="text-2xl font-extrabold font-display">Validate a redemption</h1>
        <p className="text-muted font-semibold mt-0.5">
          Scan the traveler&rsquo;s {BRAND_NAME} coupon or loyalty card, or type a code in. Confirm in one tap.
        </p>
      </div>

      <div className="grid lg:grid-cols-[1fr_340px] gap-5 items-start">
        <div>
          <div className="rounded-2xl overflow-hidden aspect-[4/3] relative"
            style={{ background: 'linear-gradient(160deg, #0b1f22 0%, #0e2b2e 100%)' }}>
            <QrScanner onDecode={handleDecode} />
          </div>
          <p className="text-[12.5px] text-muted font-semibold text-center mt-3">
            Point the camera at the traveler&rsquo;s code — it validates automatically.
          </p>
        </div>

        <div className="space-y-4">
          {!result ? (
            <>
              <div className="card p-5">
                <h3 className="font-extrabold text-[15px] mb-1">Enter code manually</h3>
                <p className="text-[13px] text-muted font-semibold mb-3">
                  If the camera won&rsquo;t focus. Works for offer codes (SPOTTO-XXXX), booking check-ins (BOOK-XXXX) and quest rewards (QUEST-XXXX). Loyalty cards are scan only.
                </p>
                <form
                  className="flex gap-2"
                  onSubmit={(e) => {
                    e.preventDefault();
                    submitCode(code);
                  }}
                >
                  <input
                    className="input flex-1 uppercase tracking-wide font-extrabold"
                    placeholder="SPOTTO-, BOOK- or QUEST- code"
                    value={code}
                    onChange={(e) => setCode(e.target.value.toUpperCase())}
                    spellCheck={false}
                  />
                  <button className="btn-accent px-5" disabled={validate.isPending}>
                    {validate.isPending ? '…' : 'Check'}
                  </button>
                </form>
                {validate.isError && (
                  <p className="text-coral font-bold text-[13px] mt-3">
                    {errorMessage(validate.error, 'Couldn’t check that code. Please try again.')}
                  </p>
                )}
              </div>

              <div className="rounded-2xl bg-accent-tint p-4 flex gap-3">
                <ShieldCheck size={18} className="text-accent shrink-0 mt-0.5" />
                <div>
                  <p className="font-extrabold text-[13.5px] text-accent">Fraud-safe</p>
                  <p className="text-[12.5px] font-semibold text-ink/80 mt-0.5">
                    Each code can only be redeemed once. {BRAND_NAME} auto-expires it the moment you confirm, and the traveler sees it confirmed.
                  </p>
                </div>
              </div>
            </>
          ) : (
            <ResultCard r={result} code={validate.variables ?? code} onReset={reset} />
          )}
        </div>
      </div>
    </Shell>
  );
}

function ResultCard({ r, code: typed, onReset }: { r: ValidateResponse; code: string; onReset: () => void }) {
  const base = 'rounded-2xl p-6 text-left card';
  // A scanned coupon QR is a long token: show its short code instead.
  const code = r.claim?.code || (typed.startsWith('DEAL-') ? 'This coupon' : typed.startsWith('LOYAL-') ? 'This loyalty card' : typed);
  // Deal coupons that aren't counted: the discount is still staff's call.
  const notCounted = (
    <p className="mt-2 text-[12.5px] font-semibold text-muted">
      This visit isn&rsquo;t counted. You can still give the discount as usual.
    </p>
  );
  return (
    <div>
      {r.result === 'loyalty' && r.loyalty && <LoyaltyResult r={r} />}
      {r.result === 'valid' && r.claim && (
        <div className={`${base} bg-accent-tint border border-accent/30`}>
          <p className="flex items-center gap-2 text-accent font-extrabold text-lg">
            <CheckCircle2 size={22} /> Valid — {code.startsWith('QUEST-') ? 'Quest reward claimed' : 'redeemed just now'}
          </p>
          <p className="mt-3 font-extrabold text-[15px]">
            {r.claim.travellerName || 'Traveller'}
            {r.claim.travellerCountry ? ` · ${r.claim.travellerCountry}` : ''}
          </p>
          {r.claim.travellerStyle && (
            <p className="text-[13px] text-muted font-bold capitalize">{r.claim.travellerStyle}</p>
          )}
          <p className="mt-2 text-[14px] font-semibold">{r.claim.offerLabel}</p>
          <p className="text-[12.5px] text-muted font-bold">{r.claim.code || code}</p>
          {!code.startsWith('QUEST-') && (
            <p className="mt-3 text-[13px] font-semibold text-ink/80">
              Visit counted. Take the discount off the bill as usual.
            </p>
          )}
        </div>
      )}
      {r.result === 'valid' && r.booking && (
        <div className={`${base} bg-accent-tint border border-accent/30`}>
          <p className="flex items-center gap-2 text-accent font-extrabold text-lg">
            <CheckCircle2 size={22} /> Checked in
          </p>
          <p className="mt-3 font-extrabold text-[15px]">
            {r.booking.travellerName || 'Traveller'}
            {r.booking.travellerCountry ? ` · ${r.booking.travellerCountry}` : ''}
          </p>
          <p className="mt-2 text-[14px] font-semibold">{r.booking.serviceName} · party of {r.booking.partySize}</p>
          <p className="text-[12.5px] text-muted font-bold">{r.booking.code}</p>
        </div>
      )}
      {r.result === 'already_redeemed' && (
        <div className={`${base} bg-[#fdf0cd] border border-sun/50`}>
          <p className="flex items-center gap-2 text-[#a97b00] font-extrabold text-lg">
            <CircleSlash size={22} /> {r.booking ? 'Already checked in' : code.startsWith('QUEST-') ? 'Already claimed today' : 'Already used'}
          </p>
          <p className="mt-2 text-[14px] font-semibold">
            {code} was used {r.redeemedAt || r.claim?.redeemedAt || r.booking?.checkedInAt ? timeAgo(r.redeemedAt ?? r.claim?.redeemedAt ?? r.booking?.checkedInAt) : 'recently'}
            {r.claim?.redeemedByName ? ` (scanned by ${r.claim.redeemedByName})` : ''}. Each code works once.
          </p>
          {!r.booking && !code.startsWith('QUEST-') && notCounted}
        </div>
      )}
      {r.result === 'not_paid' && r.booking && (
        <div className={`${base} bg-[#fdf0cd] border border-sun/50`}>
          <p className="flex items-center gap-2 text-[#a97b00] font-extrabold text-lg">
            <CircleSlash size={22} /> Not paid yet
          </p>
          <p className="mt-2 text-[14px] font-semibold">
            {r.booking.travellerName || 'This guest'} hasn&rsquo;t finished paying for {r.booking.serviceName}, so the booking isn&rsquo;t confirmed. Ask them to complete payment in the {BRAND_NAME} app.
          </p>
        </div>
      )}
      {r.result === 'cancelled' && r.booking && (
        <div className={`${base} bg-sand border border-line`}>
          <p className="flex items-center gap-2 font-extrabold text-lg">
            <XCircle size={22} /> Booking cancelled
          </p>
          <p className="mt-2 text-[14px] font-semibold text-muted">
            {code} was cancelled or its payment time ran out, so it can&rsquo;t be used.
          </p>
        </div>
      )}
      {r.result === 'booking_cancelled' && (
        <div className={`${base} bg-sand border border-line`}>
          <p className="flex items-center gap-2 font-extrabold text-lg">
            <XCircle size={22} /> Booking cancelled
          </p>
          <p className="mt-2 text-[14px] font-semibold text-muted">
            {code} came with a reservation that was cancelled or missed.
          </p>
          {notCounted}
        </div>
      )}
      {r.result === 'expired' && (
        <div className={`${base} bg-sand border border-line`}>
          <p className="flex items-center gap-2 font-extrabold text-lg">
            <XCircle size={22} /> Coupon expired
          </p>
          <p className="mt-2 text-[14px] font-semibold text-muted">
            {code} wasn&rsquo;t used before its deal&rsquo;s time window ended{r.expiresAt ? ` (${timeAgo(r.expiresAt)})` : ''}.
          </p>
          {notCounted}
        </div>
      )}
      {r.result === 'outside_window' && (
        <div className={`${base} bg-[#fdf0cd] border border-sun/50`}>
          <p className="flex items-center gap-2 text-[#a97b00] font-extrabold text-lg">
            <CircleSlash size={22} /> Outside the time window
          </p>
          <p className="mt-2 text-[14px] font-semibold">
            This deal runs {r.hours ? `${r.hours} each day` : 'at set times'}. The coupon still works inside those hours.
          </p>
          {notCounted}
        </div>
      )}
      {r.result === 'wrong_vendor' && (
        <div className={`${base} bg-[#fde4d8] border border-coral/40`}>
          <p className="flex items-center gap-2 text-coral font-extrabold text-lg">
            <XCircle size={22} /> For another venue
          </p>
          <p className="mt-2 text-[14px] font-semibold">
            {r.reason || 'This code belongs to another business.'}
          </p>
          {!typed.startsWith('LOYAL-') && notCounted}
        </div>
      )}
      {r.result === 'unknown' && (
        <div className={`${base} bg-sand border border-line`}>
          <p className="flex items-center gap-2 font-extrabold text-lg">
            <XCircle size={22} /> Invalid code
          </p>
          <p className="mt-2 text-[14px] font-semibold text-muted">
            {code} doesn&rsquo;t match any deal, booking or quest. Check for typos.
          </p>
        </div>
      )}
      <button onClick={onReset} className="btn-accent w-full py-3 mt-4 flex items-center justify-center gap-2">
        <RotateCcw size={16} /> Validate another
      </button>
    </div>
  );
}

function LoyaltyResult({ r }: { r: ValidateResponse }) {
  const l = r.loyalty!;
  const base = 'rounded-2xl p-6 text-left card';
  const who = l.travellerName || 'Guest';
  const dots = l.stampsNeeded > 0 && l.stampsNeeded <= 30 && (
    <div className="flex flex-wrap gap-1.5 mt-3" aria-label={`${l.stamps} of ${l.stampsNeeded} stamps`}>
      {Array.from({ length: l.stampsNeeded }, (_, i) => (
        <span key={i} className={`w-5 h-5 rounded-full border-2 ${i < l.stamps ? 'bg-accent border-accent' : 'border-line bg-white'}`} />
      ))}
    </div>
  );
  if (l.step === 'stamped' || l.step === 'reward_earned' || l.step === 'reward_given') {
    const title = l.step === 'stamped' ? `Stamp added · ${l.stamps} of ${l.stampsNeeded}`
      : l.step === 'reward_earned' ? 'Card full · reward earned' : 'Reward given';
    return (
      <div className={`${base} bg-accent-tint border border-accent/30`}>
        <p className="flex items-center gap-2 text-accent font-extrabold text-lg">
          <CheckCircle2 size={22} /> {title}
        </p>
        <p className="mt-3 font-extrabold text-[15px]">{who}</p>
        {l.step !== 'reward_given' && dots}
        <p className="mt-3 text-[13.5px] font-semibold text-ink/80">{r.reason}</p>
      </div>
    );
  }
  return (
    <div className={`${base} bg-[#fdf0cd] border border-sun/50`}>
      <p className="flex items-center gap-2 text-[#a97b00] font-extrabold text-lg">
        <CircleSlash size={22} /> {l.step === 'too_soon' ? 'Already stamped' : l.step === 'paused' ? 'Loyalty card is off' : 'Show the card again'}
      </p>
      <p className="mt-2 text-[14px] font-semibold">{r.reason}</p>
    </div>
  );
}
