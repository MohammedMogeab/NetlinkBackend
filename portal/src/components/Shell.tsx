import { useState } from 'react';
import type { ReactNode } from 'react';
import { NavLink, useNavigate } from 'react-router-dom';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { cn } from './ui';

// The frame: a sidebar, a top bar, and the page.
//
// ─── RTL is a direction, not a stylesheet ────────────────────────────────
//
// Every edge here is logical — ms/me, start/end, border-s — so Arabic puts the
// sidebar on the right and English on the left with no second set of rules.
// The one place that is deliberately NOT mirrored is the inside of a chart;
// see the note in charts.tsx.

function Icon({ path }: { path: string }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
      className="size-[18px] shrink-0"
      aria-hidden
    >
      <path d={path} />
    </svg>
  );
}

const icons = {
  overview: 'M3 12h4l3 8 4-16 3 8h4',
  statements: 'M7 3h7l5 5v13H7zM14 3v5h5M10 13h6M10 17h6',
  usage: 'M4 20V10M10 20V4M16 20v-7M22 20H2',
  routers: 'M4 14h16v5H4zM7 17h.01M11 17h.01M12 4v6M8.5 7a5 5 0 0 1 7 0',
  account: 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8ZM4 21a8 8 0 0 1 16 0',
};

type Item = { to: string; label: string; icon: keyof typeof icons; end?: boolean };

export function Shell({ children }: { children: ReactNode }) {
  const { t, toggle, dir } = useI18n();
  const { signOut } = useAuth();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);

  const money: Item[] = [
    { to: '/', label: t('nav.overview'), icon: 'overview', end: true },
    { to: '/statements', label: t('nav.statements'), icon: 'statements' },
  ];
  const network: Item[] = [
    { to: '/usage', label: t('nav.usage'), icon: 'usage' },
    { to: '/routers', label: t('nav.routers'), icon: 'routers' },
    { to: '/account', label: t('nav.account'), icon: 'account' },
  ];

  const link = ({ isActive }: { isActive: boolean }) =>
    cn(
      'flex items-center gap-3 rounded-xl px-3 py-2 text-sm transition-colors',
      isActive
        ? 'bg-elevated font-semibold text-ink'
        : 'text-ink-muted hover:bg-elevated/60 hover:text-ink',
    );

  const nav = (
    <nav className="space-y-6">
      {[
        { title: t('nav.section.money'), items: money },
        { title: t('nav.section.network'), items: network },
      ].map((group) => (
        <div key={group.title}>
          <p className="px-3 pb-2 text-[11px] font-medium tracking-wide text-ink-faint uppercase">
            {group.title}
          </p>
          <ul className="space-y-1">
            {group.items.map((item) => (
              <li key={item.to}>
                <NavLink
                  to={item.to}
                  end={item.end}
                  className={link}
                  onClick={() => setOpen(false)}
                >
                  <Icon path={icons[item.icon]} />
                  {item.label}
                </NavLink>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </nav>
  );

  return (
    <div className="min-h-screen bg-base" dir={dir}>
      {/* ─── Sidebar, from md up ───────────────────────────────────────── */}
      <aside className="no-print fixed inset-y-0 start-0 z-30 hidden w-60 flex-col border-e border-line bg-surface px-3 py-5 md:flex">
        {/* BASE_URL, not a root-absolute path. This app is served from
            /operator/, so "/brand/mark.png" asks the marketing site for it —
            which happens to work in production and 404s in dev, the worst of
            both: a broken image nobody sees until somebody runs it locally. */}
        <NavLink to="/" className="mb-7 flex items-center gap-2.5 px-3">
          <img src={`${import.meta.env.BASE_URL}brand/mark.png`} alt="" className="size-7" />
          <span className="text-[15px] font-semibold text-ink">NetLink</span>
        </NavLink>

        {nav}

        <div className="mt-auto space-y-1 pt-6">
          <button
            onClick={toggle}
            className="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-sm text-ink-muted transition-colors hover:bg-elevated/60 hover:text-ink"
          >
            <Icon path="M5 8h14M5 8a7 7 0 0 0 7 7M5 8a7 7 0 0 1 7-7M12 15v6M19 8a7 7 0 0 1-7 7" />
            {t('nav.lang')}
          </button>
          <button
            onClick={() => {
              signOut();
              navigate('/login');
            }}
            className="flex w-full items-center gap-3 rounded-xl px-3 py-2 text-sm text-ink-muted transition-colors hover:bg-elevated/60 hover:text-ink"
          >
            <Icon path="M15 17l5-5-5-5M20 12H9M12 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h6" />
            {t('nav.signOut')}
          </button>
        </div>
      </aside>

      {/* ─── Top bar, below md ─────────────────────────────────────────── */}
      <header className="no-print sticky top-0 z-30 flex items-center justify-between border-b border-line bg-surface/95 px-4 py-3 backdrop-blur md:hidden">
        <button
          onClick={() => setOpen((v) => !v)}
          aria-label="Menu"
          className="rounded-lg p-2 text-ink-muted hover:text-ink"
        >
          <Icon path={open ? 'M6 6l12 12M18 6L6 18' : 'M4 7h16M4 12h16M4 17h16'} />
        </button>
        <span className="flex items-center gap-2">
          <img src={`${import.meta.env.BASE_URL}brand/mark.png`} alt="" className="size-6" />
          <span className="text-sm font-semibold">NetLink</span>
        </span>
        <button onClick={toggle} className="rounded-lg px-2 py-1 text-xs text-ink-muted">
          {t('nav.lang')}
        </button>
      </header>

      {open && (
        <div className="no-print border-b border-line bg-surface px-3 py-4 md:hidden">
          {nav}
          <button
            onClick={() => {
              signOut();
              navigate('/login');
            }}
            className="mt-4 flex w-full items-center gap-3 rounded-xl px-3 py-2 text-sm text-ink-muted"
          >
            <Icon path="M15 17l5-5-5-5M20 12H9M12 3H6a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h6" />
            {t('nav.signOut')}
          </button>
        </div>
      )}

      <main className="px-4 py-6 md:ms-60 md:px-8 md:py-8">
        <div className="mx-auto max-w-6xl">{children}</div>
      </main>
    </div>
  );
}

export function PageHeader({
  title,
  subtitle,
  action,
}: {
  title: string;
  subtitle?: string;
  action?: ReactNode;
}) {
  return (
    <header className="mb-6 flex flex-wrap items-end justify-between gap-4">
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-ink">{title}</h1>
        {subtitle && <p className="mt-1 text-sm text-ink-muted">{subtitle}</p>}
      </div>
      {action}
    </header>
  );
}
