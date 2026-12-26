export * from './types';
export * from './billing';
export * from './api';
export * from './upload';
export * from './use-auto-save';
export * from './required-fields';
export * from './vendor-categories';
export * from './category-taxonomy';
export * from './supported-icons';
export * from './markdown';
export * from './ui';
export * from './ads-ui';
export * from './taxonomy';
export * from './vendor-modes';

export function formatCurrency(amount: number, currency = 'LKR'): string {
  if (currency === 'LKR' || currency === 'Rs' || currency === 'Rs.') {
    return `Rs. ${amount.toLocaleString('en-LK')}`;
  }
  return new Intl.NumberFormat('en-US', { style: 'currency', currency }).format(amount);
}

export * from './brand';
export * from './help-legal';
