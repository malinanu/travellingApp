'use client';

// The vendor FAQ, edited in the admin panel (Help centre & legal). Hidden
// until there is at least one live question.

import { renderMarkdown } from '@spotto/shared';
import type { PublicHelpArticle } from '@spotto/shared';
import { useQuery } from '@tanstack/react-query';

import { api } from '../lib/api';

export default function VendorFaq() {
  const { data } = useQuery({
    queryKey: ['vendor-faq'],
    queryFn: () => api.get<{ articles: PublicHelpArticle[] }>('/help?audience=vendor'),
    staleTime: 5 * 60_000,
  });
  const articles = data?.articles ?? [];
  if (articles.length === 0) return null;
  return (
    <div className="card p-6 space-y-1">
      <h2 className="font-extrabold text-[16px] mb-2">Common questions</h2>
      {articles.map((a) => (
        <details key={a.id} className="border-t border-line py-2.5 group">
          <summary className="font-bold text-[14px] cursor-pointer list-none flex items-center justify-between gap-2">
            {a.question}
            <span className="text-muted text-[18px] leading-none group-open:rotate-45 transition-transform">+</span>
          </summary>
          <div className="text-[13.5px] font-semibold text-ink-soft mt-2 space-y-2 [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:pl-5 [&_a]:text-accent [&_a]:underline"
            dangerouslySetInnerHTML={{ __html: renderMarkdown(a.answer) }} />
        </details>
      ))}
    </div>
  );
}
