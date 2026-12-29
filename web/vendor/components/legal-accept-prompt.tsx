'use client';

// "We've updated our Vendor terms": asks a signed-in vendor account to
// accept a version published from the admin panel, once per version. The
// portal stays usable behind it only after they accept.

import type { MyLegalStatus } from '@spotto/shared';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { api } from '../lib/api';
import { errorMessage } from '@spotto/shared';

export default function LegalAcceptPrompt() {
  const qc = useQueryClient();
  const [error, setError] = useState<string | null>(null);
  const { data } = useQuery<MyLegalStatus>({
    queryKey: ['me-legal'],
    queryFn: () => api.get<MyLegalStatus>('/me/legal'),
    staleTime: 10 * 60_000,
    retry: false,
  });
  const accept = useMutation({
    mutationFn: () => api.post<MyLegalStatus>('/me/legal/accept', { type: data!.type, version: data!.currentVersion }),
    onSuccess: (st) => { setError(null); qc.setQueryData(['me-legal'], st); },
    onError: (e) => {
      setError(errorMessage(e, 'Something went wrong. Try again.'));
      qc.invalidateQueries({ queryKey: ['me-legal'] });
    },
  });
  if (!data?.required) return null;
  return (
    <div className="fixed inset-0 z-[90] flex items-center justify-center p-4 bg-[rgba(16,61,58,0.45)]" role="dialog" aria-modal="true" aria-labelledby="legal-prompt-title">
      <div className="w-full max-w-md max-h-[90vh] overflow-y-auto rounded-2xl bg-white border border-line p-6 shadow-xl">
        <h2 id="legal-prompt-title" className="font-display font-extrabold text-[19px]">We&rsquo;ve updated our {data.title || 'Vendor terms'}</h2>
        {data.changeNote && <p className="text-[13.5px] font-semibold text-ink-soft mt-2">{data.changeNote}</p>}
        <p className="text-[13.5px] font-semibold text-muted mt-2">
          Please read version {data.currentVersion} and accept it to keep using the portal.
        </p>
        {error && <p className="text-[13px] font-bold text-[#e11d48] mt-3">{error}</p>}
        <div className="mt-5 flex items-center justify-end gap-3">
          <a href="/terms" target="_blank" rel="noopener noreferrer" className="text-[13.5px] font-extrabold text-accent underline">Read the terms</a>
          <button type="button" disabled={accept.isPending} onClick={() => accept.mutate()}
            className="btn-accent px-5 py-2.5 rounded-xl font-extrabold text-[14px] disabled:opacity-50">
            {accept.isPending ? 'Saving…' : 'I accept'}
          </button>
        </div>
      </div>
    </div>
  );
}
