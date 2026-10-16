import { NavLink, useNavigate } from 'react-router-dom';
import {
  Inbox,
  LifeBuoy,
  Megaphone,
  LayoutDashboard,
  ReceiptText,
  Building2,
  Store,
  Router as RouterIcon,
  Package as PackageIcon,
  UserRound,
  Users,
  ScrollText,
  LogOut,
  Languages,
  BookOpen,
} from 'lucide-react';
import type { ComponentType, ReactNode } from 'react';

import { useAuth } from '../lib/auth';
import { useI18n, type TKey } from '../lib/i18n';
import { cn, Pill } from './ui';

/**
 * The frame every page sits in.
 *
 * ─── Why the sidebar uses logical properties ─────────────────────────────
 *
 * `border-e`, `ps-`, `pe-` — never `border-r` or `pl-`. In Arabic the document
 * is RTL and the sidebar is on the right; written with left/right it would stay
 * on the left with its border on the wrong edge, which is the single most
 * obvious sign of a UI that was translated instead of built for both.
 */

interface Item {
  to: string;
  label: TKey;
  icon: ComponentType<{ className?: string }>;
  adminOnly?: boolean;
}

const items: Item[] = [
  { to: '/', label: 'nav.overview', icon: LayoutDashboard },
  { to: '/routers', label: 'nav.routers', icon: RouterIcon },
  { to: '/sites', label: 'nav.sites', icon: Store },
  { to: '/operators', label: 'nav.operators', icon: Building2 },
  { to: '/applications', label: 'nav.applications', icon: Inbox },
  { to: '/customers', label: 'nav.customers', icon: UserRound },
  { to: '/support', label: 'nav.support', icon: LifeBuoy },
  { to: '/notifications', label: 'nav.notifications', icon: Megaphone },
  { to: '/statements', label: 'nav.statements', icon: ReceiptText },
  { to: '/packages', label: 'nav.packages', icon: PackageIcon, adminOnly: true },
  { to: '/staff', label: 'nav.staff', icon: Users, adminOnly: true },
  { to: '/audit', label: 'nav.audit', icon: ScrollText, adminOnly: true },
];

export function Shell({ children }: { children: ReactNode }) {
  const { t, lang, setLang } = useI18n();
  const { account, isAdmin, signOut } = useAuth();
  const navigate = useNavigate();

  return (
    <div className="flex min-h-screen bg-base">
      <aside className="flex w-64 shrink-0 flex-col border-e border-[var(--border-subtle)] bg-surface">
        <div className="flex items-center gap-3 px-6 py-6">
          <img src="/brand/mark.png" alt="" className="size-9 rounded-sm" />
          <div className="min-w-0">
            <div className="text-h3 leading-tight font-bold">
              <span className="text-ink">Net</span>
              <span className="text-flame">Link</span>
            </div>
            <div className="truncate text-micro text-ink-faint">{t('app.tagline')}</div>
          </div>
        </div>

        <nav className="flex-1 space-y-1 px-3">
          {items.map((item) => {
            // Hidden, not disabled. A greyed-out link that a person cannot use
            // and cannot find out why is worse than one that is simply not
            // there — and the server refuses it regardless.
            if (item.adminOnly && !isAdmin) return null;

            const Icon = item.icon;
            return (
              <NavLink
                key={item.to}
                to={item.to}
                end={item.to === '/'}
                className={({ isActive }) =>
                  cn(
                    'flex items-center gap-3 rounded-md px-3 py-3 text-caption',
                    'transition-colors duration-[var(--duration-micro)]',
                    isActive
                      ? 'bg-[var(--tint-brand)] font-medium text-flame'
                      : 'text-ink-muted hover:bg-elevated hover:text-ink',
                  )
                }
              >
                <Icon className="size-4 shrink-0" />
                {t(item.label)}
              </NavLink>
            );
          })}
        </nav>

        <div className="space-y-3 border-t border-[var(--border-subtle)] p-4">
          <div className="flex items-center justify-between gap-2">
            <Pill tone={isAdmin ? 'brand' : 'neutral'}>
              {isAdmin ? t('role.admin') : t('role.staff')}
            </Pill>

            <button
              type="button"
              onClick={() => setLang(lang === 'ar' ? 'en' : 'ar')}
              className="inline-flex items-center gap-1.5 rounded-sm px-2 py-1 text-micro text-ink-muted transition-colors hover:text-flame"
              // The label is in the language being switched TO, so somebody who
              // cannot read the current one can still find their way out.
              aria-label={lang === 'ar' ? 'English' : 'العربية'}
            >
              <Languages className="size-3.5" />
              {lang === 'ar' ? 'English' : 'العربية'}
            </button>
          </div>

          {account && (
            <div className="truncate font-mono text-micro text-ink-faint">
              {account.userId.slice(0, 8)}
            </div>
          )}

          <button
            type="button"
            onClick={() => {
              signOut();
              navigate('/login', { replace: true });
            }}
            className="flex w-full items-center gap-2 rounded-md px-3 py-2 text-caption text-ink-muted transition-colors hover:bg-elevated hover:text-danger"
          >
            <LogOut className="size-4" />
            {t('nav.signOut')}
          </button>

          {/* The guide.
             *
             * Below sign-out, where it was asked for. Not in the nav above,
             * because that list is the work itself and this is help with it.
             *
             * Deliberately NOT admin-only: staff need the guide more than
             * admins do. */}
          <NavLink
            to="/docs"
            className={({ isActive }) =>
              cn(
                'flex w-full items-center gap-2 rounded-md px-3 py-2 text-caption transition-colors',
                isActive
                  ? 'bg-elevated text-flame'
                  : 'text-ink-muted hover:bg-elevated hover:text-flame',
              )
            }
          >
            <BookOpen className="size-4" />
            {t('nav.docs')}
          </NavLink>
        </div>
      </aside>

      <main className="min-w-0 flex-1 overflow-x-hidden">
        <div className="mx-auto max-w-6xl px-8 py-8">{children}</div>
      </main>
    </div>
  );
}
