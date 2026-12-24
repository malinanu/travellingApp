import type { BillingInterval, VendorPackage } from './types';

/** What one charge covers, for "Rs. 15,000 / 6 months". */
export const INTERVAL_NOUN: Record<BillingInterval, string> = {
  monthly: 'month',
  six_month: '6 months',
  yearly: 'year',
};

/** The package's price for one interval, in whole rupees; 0 = not offered. */
export function packagePrice(pkg: VendorPackage, interval: BillingInterval): number {
  if (interval === 'yearly') return pkg.yearlyPrice;
  if (interval === 'six_month') return pkg.sixMonthPrice ?? 0;
  return pkg.monthlyPrice;
}

/**
 * The six-month seasonal price next to monthly: the per-month equivalent
 * (rounded to the rupee) and what six months cost less than paying monthly.
 * Null when the package isn't offered on six-month billing.
 */
export function sixMonthDeal(pkg: Pick<VendorPackage, 'monthlyPrice' | 'sixMonthPrice'>) {
  const price = pkg.sixMonthPrice ?? 0;
  if (price <= 0) return null;
  const perMonth = Math.round(price / 6);
  const saving = Math.max(0, pkg.monthlyPrice * 6 - price);
  const savingPct = pkg.monthlyPrice > 0 ? Math.round((saving / (pkg.monthlyPrice * 6)) * 100) : 0;
  return { price, perMonth, saving, savingPct };
}
