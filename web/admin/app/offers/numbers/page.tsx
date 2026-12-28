'use client';

// Deals 5/8 — deal numbers for every vendor in one month: coupons claimed,
// visits customers confirmed and visits staff scanned, shown apart and
// never added together, with the scan rate (scanned / claimed). Vendors
// with at least `minClaims` claims and a scan rate under the threshold are
// flagged: many claims with few scans. Defaults come from the server
// (DEAL_SCAN_RATE_ALERT_PERCENT, DEAL_SCAN_ALERT_MIN_CLAIMS).

import { useQuery } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, ArrowLeft } from 'lucide-react';
import Link from 'next/link';
import { useState } from 'react';

import type { AdminDealNumbers } from '@spotto/shared';
import Shell from '../../../components/shell';
import { InlineErrorBanner } from '../../../components/route-status';
import { api } from '../../../lib/api';
import { StackTable } from '@spotto/shared';

type Row = AdminDealNumbers['vendors'][number];
type SortKey = 'vendorName' | 'claimed' | 'customerConfirmed' | 'staffScanned' | 'scanRate';

function thisMonth() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
}

export default function DealNumbersPage() {
  return (
    <Shell>
      <DealNumbers />
    </Shell>
  );
}

function DealNumbers() {
  const [month, setMonth] = useState(thisMonth());
  const [threshold, setThreshold] = useState('');
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: 'claimed', desc: true });

  const params = new URLSearchParams({ month });
  const t = Number(threshold);
  if (threshold !== '' && Number.isInteger(t) && t >= 0 && t <= 100) params.set('threshold', String(t));
  const { data, isLoading, isError } = useQuery<AdminDealNumbers>({
    queryKey: ['admin-deal-numbers', params.toString()],
    queryFn: () => api.get<AdminDealNumbers>(`/admin/deal-numbers?${params}`),
  });

  const rows = [...(data?.vendors ?? [])].sort((a: Row, b: Row) => {
    const k = sort.key;
    const c = k === 'vendorName'
      ? a.vendorName.localeCompare(b.vendorName)
      : (a[k] ?? -1) - (b[k] ?? -1);
    return sort.desc ? -c : c;
  });
  const head = (key: SortKey, label: string, right = true) => (
    <th className={`px-4 py-3 ${right ? 'text-right' : ''}`}>
      <button type="button" className="inline-flex items-center gap-1 uppercase font-extrabold"
        onClick={() => setSort((s) => ({ key, desc: s.key === key ? !s.desc : key !== 'vendorName' }))}>
        {label}
        {sort.key === key && (sort.desc ? <ArrowDown size={11} /> : <ArrowUp size={11} />)}
      </button>
    </th>
  );

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-4">
        <div>
          <Link href="/offers" className="text-[12px] font-bold text-muted hover:text-ink inline-flex items-center gap-1">
            <ArrowLeft size={12} /> Live offers
          </Link>
          <h1 className="text-[22px] font-extrabold tracking-tight">Deal numbers by vendor</h1>
          <p className="text-[13px] text-muted mt-0.5 max-w-2xl">
            Kept apart: a claim isn&rsquo;t a visit, and only staff scans count as visits.
            {data && ` Flagged: at least ${data.minClaims} claims and under ${data.threshold}% scanned.`}
          </p>
        </div>
        <div className="flex items-end gap-3">
          <label className="text-[11.5px] font-bold text-muted">
            Month
            <input type="month" className="input mt-1 block" value={month} max={thisMonth()}
              onChange={(e) => e.target.value && setMonth(e.target.value)} />
          </label>
          <label className="text-[11.5px] font-bold text-muted">
            Flag under (%)
            <input type="number" min={0} max={100} className="input mt-1 block w-24" placeholder={data ? String(data.threshold) : ''}
              value={threshold} onChange={(e) => setThreshold(e.target.value)} />
          </label>
        </div>
      </div>

      {isError && <InlineErrorBanner message="Could not load deal numbers." />}

      {isLoading ? (
        <div className="panel p-8 text-center text-[13px] text-muted font-semibold">Loading…</div>
      ) : rows.length === 0 ? (
        <div className="panel p-8 text-center text-[13px] text-muted font-semibold">No coupons claimed this month.</div>
      ) : (
        <div className="panel overflow-hidden">
          <StackTable className="overflow-x-auto">
            <table className="w-full text-left text-[12.5px]">
              <thead className="border-b border-line bg-surface-2 text-[11px] font-extrabold uppercase tracking-wider text-muted">
                <tr>
                  {head('vendorName', 'Vendor', false)}
                  {head('claimed', 'Claimed')}
                  {head('customerConfirmed', 'Customer says used')}
                  {head('staffScanned', 'Scanned by staff')}
                  {head('scanRate', 'Scan rate')}
                </tr>
              </thead>
              <tbody className="divide-y divide-line">
                {rows.map((v) => (
                  <tr key={v.vendorId} className={v.lowScanRate ? 'bg-[#e11d480d]' : 'hover:bg-surface-2/60'}>
                    <td className="px-4 py-3">
                      <Link href={`/vendors?id=${v.vendorId}`} className="font-bold text-accent hover:underline">
                        {v.vendorName || v.vendorId}
                      </Link>
                      <div className="text-[11.5px] text-muted">{v.deals} {v.deals === 1 ? 'deal' : 'deals'}</div>
                    </td>
                    <td className="px-4 py-3 text-right font-semibold tabular-nums">{v.claimed.toLocaleString()}</td>
                    <td className="px-4 py-3 text-right font-semibold tabular-nums">{v.customerConfirmed.toLocaleString()}</td>
                    <td className="px-4 py-3 text-right font-semibold tabular-nums">{v.staffScanned.toLocaleString()}</td>
                    <td className="px-4 py-3 text-right font-extrabold tabular-nums" style={v.lowScanRate ? { color: '#e11d48' } : undefined}>
                      {v.scanRate == null ? '—' : `${v.scanRate}%`}{v.lowScanRate && ' · low'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </StackTable>
        </div>
      )}
    </div>
  );
}
