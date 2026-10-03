import { Navigate, Route, Routes } from 'react-router-dom';
import { useAuth } from './lib/auth';
import { useI18n } from './lib/i18n';
import { Shell } from './components/Shell';
import { Empty } from './components/ui';
import { Login } from './pages/Login';
import { Overview } from './pages/Overview';
import { Statements } from './pages/Statements';
import { Statement } from './pages/Statement';
import { Usage } from './pages/Usage';
import { Routers } from './pages/Routers';
import { Account } from './pages/Account';

// The router.
//
// basename is set in main.tsx, not here, and it must match vite.config.ts's
// `base` and the nginx location in nginx-site.conf.j2 — three files, one value
// of /operator. Any two agreeing and the third not gives a page that loads and
// then cannot route, with nothing in the console that says why.

function Protected({ children }: { children: React.ReactNode }) {
  const { signedIn } = useAuth();
  // replace, so the back button after signing out does not land on a screen
  // that immediately bounces again.
  if (!signedIn) return <Navigate to="/login" replace />;
  return <Shell>{children}</Shell>;
}

function NotFound() {
  const { t } = useI18n();
  return (
    <Empty
      title={t('common.notFound')}
      action={
        <a href="/operator/" className="text-sm font-semibold text-flame hover:text-gold">
          {t('common.goHome')}
        </a>
      }
    />
  );
}

export default function App() {
  const { signedIn } = useAuth();

  return (
    <Routes>
      <Route path="/login" element={signedIn ? <Navigate to="/" replace /> : <Login />} />

      <Route path="/" element={<Protected><Overview /></Protected>} />
      <Route path="/statements" element={<Protected><Statements /></Protected>} />
      <Route path="/statements/:id" element={<Protected><Statement /></Protected>} />
      <Route path="/usage" element={<Protected><Usage /></Protected>} />
      <Route path="/routers" element={<Protected><Routers /></Protected>} />
      <Route path="/account" element={<Protected><Account /></Protected>} />

      <Route path="*" element={<Protected><NotFound /></Protected>} />
    </Routes>
  );
}
