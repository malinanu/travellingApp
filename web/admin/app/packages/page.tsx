'use client';

// Packages & Pricing Management — Spotto Command Center
// Interactive Kanban / Drag-and-Drop builder to configure vendor subscription
// packages (LKR prices are set here) and master feature allocations, and the
// free period for deals that comes before a vendor needs its tier's plan.

import Shell from '../../components/shell';
import PackageBuilder from '../../components/package-builder';
import DealsSettingsForm from '../../components/deals-settings-form';

export default function PackagesPage() {
  return (
    <Shell>
      <PackageBuilder />
      <DealsSettingsForm />
    </Shell>
  );
}
