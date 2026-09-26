import { Navigate, Route, Routes } from 'react-router-dom';

import { useAuth } from './lib/auth';
import { Login } from './pages/Login';
import { Shell } from './components/Shell';
import { Overview } from './pages/Overview';
import { Operators } from './pages/Operators';
import { Sites } from './pages/Sites';
import { Routers } from './pages/Routers';
import { RouterDetail } from './pages/RouterDetail';
import { Packages } from './pages/Packages';
import { Staff } from './pages/Staff';
import { Audit } from './pages/Audit';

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
  const { signedIn } = useAuth();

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
        <Route path="/sites" element={<Sites />} />
        <Route path="/routers" element={<Routers />} />
        <Route path="/routers/:id" element={<RouterDetail />} />
        <Route path="/packages" element={<Packages />} />
        <Route path="/staff" element={<Staff />} />
        <Route path="/audit" element={<Audit />} />
        <Route path="/login" element={<Navigate to="/" replace />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </Shell>
  );
}
