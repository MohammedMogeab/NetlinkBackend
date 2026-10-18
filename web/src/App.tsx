import { Suspense, lazy } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';

import { useAuth } from './lib/auth';
import { Login } from './pages/Login';
import { Shell } from './components/Shell';
import { Require } from './components/Require';
import { Boundary } from './components/Boundary';
import { SCREENS } from './lib/access';
import { Overview } from './pages/Overview';
import { Operators } from './pages/Operators';
import { OperatorDetail } from './pages/OperatorDetail';
import { Applications } from './pages/Applications';
import { Statements } from './pages/Statements';
import { Finance } from './pages/Finance';
import { Sites } from './pages/Sites';
import { Routers } from './pages/Routers';
import { RouterDetail } from './pages/RouterDetail';
import { Packages } from './pages/Packages';
import { Staff } from './pages/Staff';
import { Support } from './pages/Support';
import { Customers } from './pages/Customers';
import { CustomerDetail } from './pages/CustomerDetail';
import { Notifications } from './pages/Notifications';
import { Audit } from './pages/Audit';

// Lazy, so the guide and the markdown renderer land in a chunk nobody
// downloads until they open it. The dashboard's own bundle is unchanged.
const DocsIndex = lazy(() =>
  import('./pages/Docs').then((m) => ({ default: m.DocsIndex })),
);
const DocsPage = lazy(() =>
  import('./pages/Docs').then((m) => ({ default: m.DocsPage })),
);

/**
 * Routes.
 *
 * ─── Every screen declares what it needs ─────────────────────────────────
 *
 * This file used to say that a staff member who typed /audit "gets the page
 * and a clear 403 from the API, which is the honest outcome". It was honest
 * and it was horrible: the page mounted, fired its queries, and painted a
 * screen of red error panels that read as a broken dashboard rather than as a
 * screen belonging to somebody else.
 *
 * So each route is wrapped in Require, which says which permission opens it
 * and otherwise shows one sentence naming the key to ask for. The permission
 * on each route below is the same one Shell hides the sidebar entry by — both
 * read it from NAV so the two can never disagree.
 *
 * The server still decides. Require refuses politely; RequirePermission on the
 * route refuses for real, and is the only one of the two that matters.
 */
export function App() {
  const { signedIn, restoring } = useAuth();

  // Nothing at all while the stored session is being checked.
  //
  // Not a spinner: this resolves in well under a second on a working
  // connection, and a spinner that flashes is worse than a blank moment. What
  // matters is that the login screen is NOT rendered here — a person who is
  // still signed in must never be shown a password box.
  if (restoring) return null;

  if (!signedIn) {
    return (
      <Routes>
        <Route path="/login" element={<Login />} />
        <Route path="*" element={<Navigate to="/login" replace />} />
      </Routes>
    );
  }

  return (
    <Shell>
      {/*
        Inside Shell, not around it. A crash in one screen must leave the
        sidebar, the language switch and sign-out working — the whole point is
        that the person can go somewhere else instead of staring at black.
      */}
      <Boundary>
      <Routes>
        <Route path="/" element={<Overview />} />
        <Route
          path="/operators"
          element={
            <Require permission={SCREENS['/operators']}>
              <Operators />
            </Require>
          }
        />
        <Route
          path="/operators/:id"
          element={
            <Require permission={SCREENS['/operators/:id']}>
              <OperatorDetail />
            </Require>
          }
        />
        <Route
          path="/applications"
          element={
            <Require permission={SCREENS['/applications']}>
              <Applications />
            </Require>
          }
        />
        <Route
          path="/finance"
          element={
            <Require permission={SCREENS['/finance']}>
              <Finance />
            </Require>
          }
        />
        <Route
          path="/statements"
          element={
            <Require permission={SCREENS['/statements']}>
              <Statements />
            </Require>
          }
        />
        <Route
          path="/support"
          element={
            <Require permission={SCREENS['/support']}>
              <Support />
            </Require>
          }
        />
        <Route
          path="/customers"
          element={
            <Require permission={SCREENS['/customers']}>
              <Customers />
            </Require>
          }
        />
        <Route
          path="/customers/:id"
          element={
            <Require permission={SCREENS['/customers/:id']}>
              <CustomerDetail />
            </Require>
          }
        />
        <Route
          path="/notifications"
          element={
            <Require permission={SCREENS['/notifications']}>
              <Notifications />
            </Require>
          }
        />
        <Route
          path="/sites"
          element={
            <Require permission={SCREENS['/sites']}>
              <Sites />
            </Require>
          }
        />
        <Route
          path="/routers"
          element={
            <Require permission={SCREENS['/routers']}>
              <Routers />
            </Require>
          }
        />
        <Route
          path="/routers/:id"
          element={
            <Require permission={SCREENS['/routers/:id']}>
              <RouterDetail />
            </Require>
          }
        />
        <Route
          path="/packages"
          element={
            <Require permission={SCREENS['/packages']}>
              <Packages />
            </Require>
          }
        />
        <Route
          path="/staff"
          element={
            <Require adminOnly>
              <Staff />
            </Require>
          }
        />
        <Route
          path="/audit"
          element={
            <Require adminOnly>
              <Audit />
            </Require>
          }
        />

        {/* Signed in only, like everything else. Staff and admin both: staff
            need the guide more than admins do, so it is not role-gated. */}
        <Route
          path="/docs"
          element={
            <Suspense fallback={null}>
              <DocsIndex />
            </Suspense>
          }
        />
        <Route
          path="/docs/:slug"
          element={
            <Suspense fallback={null}>
              <DocsPage />
            </Suspense>
          }
        />
        <Route path="/login" element={<Navigate to="/" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      </Boundary>
    </Shell>
  );
}
