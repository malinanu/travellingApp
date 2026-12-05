import path from 'path';
import { fileURLToPath } from 'url';
import { buildConfig } from 'payload';
import { postgresAdapter } from '@payloadcms/db-postgres';

const filename = fileURLToPath(import.meta.url);
const dirname = path.dirname(filename);
import { Users } from './collections/Users';
import { Pages } from './collections/Pages';
import { PricingPlans } from './collections/PricingPlans';
import { Features } from './collections/Features';
import { FAQs } from './collections/FAQs';
import { Testimonials } from './collections/Testimonials';
import { Stories } from './collections/Stories';

// PAYLOAD_SECRET signs CMS logins. A public fallback would let anyone forge
// an admin session, so it is only allowed while `next build` runs (the
// Dockerfile's builder stage) and in local development.
const buildPhase = process.env.NEXT_PHASE === 'phase-production-build';
const payloadSecret = process.env.PAYLOAD_SECRET;
if (!payloadSecret && process.env.NODE_ENV === 'production' && !buildPhase) {
  throw new Error('PAYLOAD_SECRET must be set in production');
}

export default buildConfig({
  secret: payloadSecret || 'spotto-payload-build-secret-dummy-32-chars-min',
  admin: {
    user: 'users',
    meta: {
      titleSuffix: '— Spotto CMS',
      icons: [
        {
          rel: 'icon',
          url: '/assets/icon.svg',
        },
      ],
    },
  },
  cors: [
    'http://localhost:3000',
    'http://127.0.0.1:3000',
    'http://localhost:5500',
    'http://127.0.0.1:5500',
    'http://localhost:8080',
    'http://127.0.0.1:8080',
    'https://spotto.dev',
    // Kept as before: the public website reads published content
    // cross-origin. Writes are protected by the csrf list and access rules.
    '*',
  ],
  csrf: [
    'http://localhost:3000',
    'http://127.0.0.1:3000',
    'http://localhost:5500',
    'http://127.0.0.1:5500',
    'http://localhost:8080',
    // Origins allowed to make cookie-authenticated writes (comma-separated),
    // e.g. the deployed CMS admin URL.
    ...(process.env.CMS_ALLOWED_ORIGINS || '').split(',').map((o) => o.trim()).filter(Boolean),
  ],
  collections: [
    Users,
    Pages,
    PricingPlans,
    Features,
    FAQs,
    Testimonials,
    Stories,
  ],
  db: postgresAdapter({
    pool: {
      connectionString: process.env.DATABASE_URL || 'postgres://postgres:admin123@localhost:5432/spotto?sslmode=disable',
    },
  }),
  typescript: {
    outputFile: path.resolve(dirname, 'payload-types.ts'),
  },
});
