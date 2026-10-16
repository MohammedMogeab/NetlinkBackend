import { Suspense, lazy } from 'react';
import { Navigate, Route, Routes } from 'react-router-dom';

import { useAuth } from './lib/auth';
import { Login } from './pages/Login';
import { Shell } from './components/Shell';
import { Overview } from './pages/Overview';
import { Operators } from './pages/Operators';
import { Applications } from './pages/Applications';
import { Statements } from './pages/Statements';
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
 * The admin-only ones are not listed separately here. The server decides that —
 * RequireAnyRole on every route — and this only hides links that would be
 * refused. A person who types /audit as staff gets the page and a clear 403 from
 * the API, which is the honest outcome: the dashboard did not decide, the server
 * did.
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
      <Routes>
        <Route path="/" element={<Overview />} />
        <Route path="/operators" element={<Operators />} />
        <Route path="/applications" element={<Applications />} />
        <Route path="/statements" element={<Statements />} />
        <Route path="/support" element={<Support />} />
        <Route path="/customers" element={<Customers />} />
        <Route path="/customers/:id" element={<CustomerDetail />} />
        <Route path="/notifications" element={<Notifications />} />
        <Route path="/sites" element={<Sites />} />
        <Route path="/routers" element={<Routers />} />
        <Route path="/routers/:id" element={<RouterDetail />} />
        <Route path="/packages" element={<Packages />} />
        <Route path="/staff" element={<Staff />} />
        <Route path="/audit" element={<Audit />} />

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
    </Shell>
  );
}
