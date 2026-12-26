'use client';

// Packages & Pricing Management — Spotto Command Center
// Interactive Kanban / Drag-and-Drop builder to configure vendor subscription
// packages (LKR prices are set here) and master feature allocations.

import Shell from '../../components/shell';
import PackageBuilder from '../../components/package-builder';

export default function PackagesPage() {
  return (
    <Shell>
      <PackageBuilder />
    </Shell>
  );
}
