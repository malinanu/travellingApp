import { BRAND_NAME } from '@spotto/shared/brand';
import { ErrorTracking } from '@spotto/shared/error-tracking';
import type { Metadata } from 'next';
import { IBM_Plex_Sans } from 'next/font/google';
import 'leaflet/dist/leaflet.css';
import './globals.css';
import Providers from '../components/providers';

const plex = IBM_Plex_Sans({
  subsets: ['latin'],
  weight: ['400', '500', '600', '700'],
  variable: '--font-plex',
});

export const metadata: Metadata = {
  title: `${BRAND_NAME} Command Center`,
  description: `${BRAND_NAME} platform administration.`,
};

const themeInit = `try{document.documentElement.dataset.theme=localStorage.getItem('spotto_admin_theme')||'light'}catch(e){}`;

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    <html lang="en" data-theme="light" suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: themeInit }} />
      </head>
      <body className={`${plex.variable} font-sans antialiased`}>
        <ErrorTracking app="admin" />
        <Providers>{children}</Providers>
      </body>
    </html>
  );
}
