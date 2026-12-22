import { useEffect, useState } from 'react';
import { Link, useLocation } from 'react-router-dom';
import { Menu, X, Languages } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';

/**
 * The header.
 *
 * Transparent over the hero and solid once you have scrolled past it, because a
 * solid bar sitting on the hero artwork cuts the glow in half. The threshold is
 * 24px rather than 0 so a one-pixel touch scroll does not flicker it.
 */
export function Nav() {
  const { t, toggle, lang } = useI18n();
  const [solid, setSolid] = useState(false);
  const [open, setOpen] = useState(false);
  const { pathname } = useLocation();

  // A menu left open across a route change is a menu covering the page you
  // just navigated to.
  useEffect(() => setOpen(false), [pathname]);

  useEffect(() => {
    const onScroll = () => setSolid(window.scrollY > 24);
    onScroll();
    window.addEventListener('scroll', onScroll, { passive: true });
    return () => window.removeEventListener('scroll', onScroll);
  }, []);

  // A menu that stays open behind you when you navigate is a menu covering the
  // thing you navigated to.
  useEffect(() => {
    document.body.style.overflow = open ? 'hidden' : '';
    return () => {
      document.body.style.overflow = '';
    };
  }, [open]);

  // Two kinds of destination, and they cannot be written the same way.
  //
  // A section is an anchor on the home page, so from /operators it has to be
  // "/#how" and not "#how" — the second looks for a section on the page you are
  // already standing on and silently does nothing.
  //
  // A page is a route, and uses <Link> so the whole site does not reload.
  const links: { to: string; label: string; page?: boolean }[] = [
    { to: '/#how', label: t('nav.how') },
    { to: '/operators', label: t('nav.operators'), page: true },
    { to: '/distributors', label: lang === 'ar' ? 'للموزّعين' : 'Distributors', page: true },
    { to: '/coverage', label: t('nav.coverage'), page: true },
    { to: '/help', label: lang === 'ar' ? 'المساعدة' : 'Help', page: true },

    // Deliberately NOT `page: true`.
    //
    // /docs is not a route in this app. It is a separate static site — the
    // Fumadocs build — dropped under the same web root, exactly as the
    // operator portal is at /operator. A <Link> would hand the path to React
    // Router, which has no such route and would render the 404 page without
    // ever asking the server for it.
    //
    // The trailing slash matters for the same reason it does in nginx: the
    // export writes a directory per page, so /docs/ resolves to its
    // index.html and /docs would need a redirect first.
    { to: '/docs/', label: lang === 'ar' ? 'التوثيق' : 'Docs' },
  ];

  return (
    <>
      <header
        className={cn(
          'fixed inset-x-0 top-0 z-50 transition-all duration-300',
          solid ? 'border-b border-line bg-base/80 backdrop-blur-xl' : 'border-b border-transparent',
        )}
      >
        <nav className="mx-auto flex h-16 w-full max-w-6xl items-center justify-between px-5 sm:px-8">
          {/* The mark from web/public/brand — the same file the dashboard
              serves, so the two never drift. The wordmark stays as text rather
              than using full.png: that image bakes in the tagline and a lot of
              padding, which is right for a footer and wrong for a 64px bar. */}
          <a href="#top" className="flex items-center gap-2.5" aria-label="NetLink">
            <img src="/brand/mark.png" alt="" className="size-9" />
            <span className="text-lg font-bold tracking-tight">NetLink</span>
          </a>

          <div className="hidden items-center gap-7 lg:flex">
            {links.map((l) =>
              l.page ? (
                <Link
                  key={l.to}
                  to={l.to}
                  className="text-sm text-ink-muted transition-colors hover:text-ink"
                >
                  {l.label}
                </Link>
              ) : (
                <a
                  key={l.to}
                  href={l.to}
                  className="text-sm text-ink-muted transition-colors hover:text-ink"
                >
                  {l.label}
                </a>
              ),
            )}
          </div>

          <div className="flex items-center gap-2">
            <button
              onClick={toggle}
              className="flex h-9 items-center gap-1.5 rounded-full border border-line px-3 text-xs font-medium text-ink-muted transition-colors hover:border-flame/40 hover:text-ink"
              aria-label={lang === 'ar' ? 'Switch to English' : 'التبديل إلى العربية'}
            >
              <Languages className="size-3.5" />
              {t('nav.lang')}
            </button>

            <a
              href="/operator/login"
              className="hidden h-9 items-center rounded-full px-3 text-xs font-medium text-ink-muted transition-colors hover:text-ink md:inline-flex"
            >
              {t('nav.login')}
            </a>

            <Button asChild variant="brand" size="sm" className="hidden sm:inline-flex">
              <Link to="/join">{t('nav.cta')}</Link>
            </Button>

            <button
              onClick={() => setOpen((v) => !v)}
              className="flex size-9 items-center justify-center rounded-full border border-line text-ink lg:hidden"
              aria-label="Menu"
              aria-expanded={open}
            >
              {open ? <X className="size-4" /> : <Menu className="size-4" />}
            </button>
          </div>
        </nav>
      </header>

      {open && (
        <div className="fixed inset-0 z-40 bg-base/95 pt-16 backdrop-blur-xl lg:hidden">
          <div className="flex flex-col gap-1 px-5 py-6">
            {links.map((l) =>
              l.page ? (
                <Link
                  key={l.to}
                  to={l.to}
                  onClick={() => setOpen(false)}
                  className="rounded-xl px-4 py-3.5 text-lg font-medium text-ink-muted hover:bg-raised hover:text-ink"
                >
                  {l.label}
                </Link>
              ) : (
                <a
                  key={l.to}
                  href={l.to}
                  onClick={() => setOpen(false)}
                  className="rounded-xl px-4 py-3.5 text-lg font-medium text-ink-muted hover:bg-raised hover:text-ink"
                >
                  {l.label}
                </a>
              ),
            )}
            <Button asChild variant="brand" className="mt-4">
              <Link to="/join" onClick={() => setOpen(false)}>
                {t('nav.cta')}
              </Link>
            </Button>

            <a
              href="/operator/login"
              className="mt-2 rounded-xl px-4 py-3.5 text-center text-base font-medium text-ink-muted hover:text-ink"
            >
              {t('nav.login')}
            </a>
          </div>
        </div>
      )}
    </>
  );
}

export default Nav;
