'use client';

// Shows the version of a legal document published from the admin panel
// (Help centre & legal), in the same frame as the built-in pages. Until a
// version is published, or if the server can't be reached, the built-in
// copy passed as children is shown instead.

import { BRAND_NAME } from '@spotto/shared/brand';
import { fetchPublishedLegal, formatLocalDate, renderMarkdown } from '@spotto/shared';
import type { LegalDocType } from '@spotto/shared';
import { useQuery } from '@tanstack/react-query';
import Link from 'next/link';

import { api } from '../lib/api';
import { SpottoMark } from './shell';

export default function PublishedLegal({ type, children }: { type: LegalDocType; children: React.ReactNode }) {
  const { data, isLoading } = useQuery({
    queryKey: ['published-legal', type],
    queryFn: () => fetchPublishedLegal(api, type),
    staleTime: 5 * 60_000,
    retry: 1,
  });
  if (isLoading) return <div className="min-h-screen bg-sand" />;
  if (!data) return <>{children}</>;
  return (
    <div className="min-h-screen bg-sand">
      <header className="border-b border-line bg-white">
        <div className="max-w-[760px] mx-auto px-4 sm:px-6 h-16 flex items-center justify-between gap-3">
          <Link href="/login" className="flex items-center gap-2.5">
            <SpottoMark size={26} />
            <span className="leading-none">
              <span className="block font-display font-extrabold text-[17px] tracking-tight text-ink">{BRAND_NAME}</span>
              <span className="block text-[9.5px] font-extrabold uppercase tracking-[0.2em] mt-0.5 text-muted">Vendor Portal</span>
            </span>
          </Link>
          <Link href="/login" className="text-[13.5px] font-extrabold text-accent whitespace-nowrap">Back to sign in</Link>
        </div>
      </header>
      <main className="max-w-[760px] mx-auto px-4 sm:px-6 py-10">
        <h1 className="font-display font-extrabold leading-tight text-[30px] text-ink">{data.title}</h1>
        <p className="text-[13px] font-bold text-muted mt-1.5">
          Version {data.version}{data.publishedAt && <>, last updated {formatLocalDate(data.publishedAt)}</>}
        </p>
        <div className="legal-md text-[14.5px] font-semibold leading-relaxed text-ink-soft mt-6 space-y-3 [&_h1]:font-display [&_h1]:font-extrabold [&_h1]:text-[22px] [&_h1]:text-ink [&_h2]:font-display [&_h2]:font-extrabold [&_h2]:text-[19px] [&_h2]:text-ink [&_h2]:mt-6 [&_h3]:font-extrabold [&_h3]:text-ink [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:pl-5 [&_a]:text-accent [&_a]:underline"
          dangerouslySetInnerHTML={{ __html: renderMarkdown(data.body) }} />
      </main>
    </div>
  );
}
