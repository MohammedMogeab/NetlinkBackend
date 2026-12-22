import type { Metadata } from 'next';
import { RootProvider } from 'fumadocs-ui/provider/next';
import './global.css';
import { Inter, IBM_Plex_Sans_Arabic } from 'next/font/google';
import { appName } from '@/lib/shared';
import StaticSearchDialog from '@/components/search-static';

// The same two faces the phone app loads, so a mixed Arabic/Latin string
// renders in one type family rather than two.
const inter = Inter({
  subsets: ['latin'],
  variable: '--font-inter',
});

const arabic = IBM_Plex_Sans_Arabic({
  subsets: ['arabic', 'latin'],
  weight: ['400', '500', '600', '700'],
  variable: '--font-ibm-plex-arabic',
});

// metadataBase has to be absolute for Open Graph and Twitter cards to resolve;
// without it Next falls back to http://localhost:3000 and every shared link
// previews a broken image. Set NEXT_PUBLIC_DOCS_URL at build time on whatever
// host serves these docs.
export const metadata: Metadata = {
  metadataBase: new URL(
    process.env.NEXT_PUBLIC_DOCS_URL ?? 'http://localhost:3000',
  ),
  title: {
    default: `${appName} — documentation`,
    template: `%s · ${appName}`,
  },
  description:
    'One prepaid code that works at every hotspot in the network, on one ' +
    'shared balance — and the billing system that makes that possible when ' +
    'every hotspot costs a different amount to serve.',
};

export default function Layout({ children }: LayoutProps<'/'>) {
  return (
    <html
      lang="en"
      // The product is dark-first and has no light mode. The docs open dark
      // for the same reason, and the toggle still works.
      className={`${inter.variable} ${arabic.variable} dark`}
      suppressHydrationWarning
    >
      <body className="flex flex-col min-h-screen font-sans">
        <RootProvider
          theme={{ defaultTheme: 'dark' }}
          // The static index is a file built at compile time, not a route
          // handler, so the default dialog (which queries an endpoint per
          // keystroke) is replaced. See src/components/search-static.tsx.
          search={{ SearchDialog: StaticSearchDialog }}
        >
          {children}
        </RootProvider>
      </body>
    </html>
  );
}
