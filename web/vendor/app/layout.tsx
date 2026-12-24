import { BRAND_NAME } from '@spotto/shared/brand';
import { ErrorTracking } from '@spotto/shared/error-tracking';
import type { Metadata } from 'next';
import { Fredoka, Nunito } from 'next/font/google';
import 'leaflet/dist/leaflet.css';
import './globals.css';
import Providers from '../components/providers';

const nunito = Nunito({ subsets: ['latin'], variable: '--font-nunito' });
const fredoka = Fredoka({ subsets: ['latin'], variable: '--font-fredoka' });

export const metadata: Metadata = {
  title: `${BRAND_NAME} Vendor Portal`,
  description: `Manage your ${BRAND_NAME} business — offers, validation, growth.`,
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en">
      <body className={`${nunito.variable} ${fredoka.variable} font-sans antialiased`} suppressHydrationWarning>
        <ErrorTracking app="vendor" />
        <Providers>{children}</Providers>
      </body>
    </html>
  );
}
