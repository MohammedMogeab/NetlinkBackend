import { Suspense, lazy, useEffect } from 'react';
import { Route, Routes, useLocation } from 'react-router-dom';

import { I18nProvider } from '@/lib/i18n';
import { Nav } from '@/sections/Nav';
import { Footer } from '@/sections/Footer';
import { NotFound } from '@/components/ui/not-found-2';
import Home from '@/pages/Home';

/**
 * The site.
 *
 * ─── Why only Home is imported eagerly ───────────────────────────────────
 *
 * Almost everyone arrives at "/". Before this split, that visitor downloaded
 * the operators page, three legal documents and every icon they use, before
 * seeing the first screen — on Yemeni mobile data, which is who this is for.
 *
 * So Home is in the main bundle because it is needed immediately, and every
 * other route is fetched only if somebody goes there. The cost is a brief
 * fallback on navigation, which is why the fallback below is a plain dark
 * panel rather than a spinner: on a fast connection a spinner appears and
 * disappears so quickly it reads as a flicker.
 *
 * This matters more with every page added. The map in PLAN.md has fourteen.
 */
const OperatorsPage = lazy(() => import('@/pages/OperatorsPage'));
const JoinPage = lazy(() => import('@/pages/JoinPage'));
const DistributorsPage = lazy(() => import('@/pages/DistributorsPage'));
const CoveragePage = lazy(() => import('@/pages/CoveragePage'));
const HelpPage = lazy(() => import('@/pages/HelpPage'));
const Privacy = lazy(() => import('@/pages/Legal').then((m) => ({ default: m.Privacy })));
const Terms = lazy(() => import('@/pages/Legal').then((m) => ({ default: m.Terms })));
const Refunds = lazy(() => import('@/pages/Legal').then((m) => ({ default: m.Refunds })));
const DeleteAccount = lazy(() =>
  import('@/pages/Legal').then((m) => ({ default: m.DeleteAccount })),
);

export default function App() {
  return (
    <I18nProvider>
      <ScrollToTop />
      <Nav />
      <main>
        <Suspense fallback={<RouteFallback />}>
          <Routes>
            <Route path="/" element={<Home />} />
            <Route path="/operators" element={<OperatorsPage />} />
            <Route path="/join" element={<JoinPage />} />
            <Route path="/distributors" element={<DistributorsPage />} />
            <Route path="/coverage" element={<CoveragePage />} />
            <Route path="/help" element={<HelpPage />} />
            <Route path="/privacy" element={<Privacy />} />
            <Route path="/terms" element={<Terms />} />
            <Route path="/refunds" element={<Refunds />} />
            {/* Named in the Play Console data safety declaration. A 404 here
                blocks the release. */}
            <Route path="/delete-account" element={<DeleteAccount />} />
            <Route path="*" element={<NotFound />} />
          </Routes>
        </Suspense>
      </main>
      <Footer />
    </I18nProvider>
  );
}

/** Holds the page height while a route loads, so the footer does not jump up
 *  to meet the header and then back down. */
function RouteFallback() {
  return <div className="min-h-[70vh]" aria-busy="true" />;
}

/**
 * A new page starts at the top.
 *
 * Without this the browser keeps the old scroll position across a route change,
 * so clicking "for network owners" from halfway down the home page drops you
 * into the middle of the new one. The hash is left alone deliberately — an
 * anchor link like /#how has to be allowed to scroll.
 */
function ScrollToTop() {
  const { pathname, hash } = useLocation();
  useEffect(() => {
    if (hash) return;
    window.scrollTo({ top: 0, behavior: 'instant' as ScrollBehavior });
  }, [pathname, hash]);
  return null;
}
