import { Link } from 'react-router-dom';
import { ArrowLeft, ArrowRight, Mail } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Reveal } from '@/components/common';
import { useI18n } from '@/lib/i18n';

export function CallToAction() {
  const { t, lang } = useI18n();
  const Forward = lang === 'ar' ? ArrowLeft : ArrowRight;

  return (
    <section id="join" className="relative overflow-hidden border-t border-line px-5 py-28 sm:px-8">
      <div
        aria-hidden
        className="pointer-events-none absolute left-1/2 top-1/2 -z-10 h-[26rem] w-[52rem] -translate-x-1/2 -translate-y-1/2 opacity-30"
        style={{
          background: 'radial-gradient(50% 50% at 50% 50%, var(--color-flame) 0%, transparent 70%)',
          filter: 'blur(80px)',
        }}
      />

      <Reveal className="mx-auto max-w-2xl text-center">
        <h2 className="text-balance text-3xl font-bold leading-tight tracking-tight sm:text-4xl md:text-5xl">
          <span className="brand-text">{t('cta.title')}</span>
        </h2>
        <p className="mx-auto mt-5 text-pretty text-base leading-relaxed text-ink-muted sm:text-lg">
          {t('cta.body')}
        </p>

        <div className="mt-9 flex flex-wrap items-center justify-center gap-3">
          {/* mailto, not a form. A contact form needs an endpoint, an inbox and
              somebody watching it; a form that posts into nothing is worse than
              an address. Swap this for a real endpoint when there is one. */}
          <Button asChild variant="brand" size="lg">
            <a href="mailto:hello@netlinks.dev?subject=NetLink%20-%20my%20shop">
              <Mail className="size-4" />
              {t('cta.button')}
              <Forward className="size-4" />
            </a>
          </Button>
          <Button asChild variant="glass" size="lg">
            <a href="#how">{t('cta.secondary')}</a>
          </Button>
        </div>
      </Reveal>
    </section>
  );
}

export function Footer() {
  const { t, lang } = useI18n();
  const year = new Date().getFullYear();

  const ar = lang === 'ar';

  const columns: { title: string; links: { label: string; to: string; page?: boolean }[] }[] = [
    {
      title: t('foot.product'),
      links: [
        { label: t('nav.how'), to: '/#how' },
        { label: t('nav.coverage'), to: '/coverage', page: true },
        { label: ar ? 'المساعدة' : 'Help', to: '/help', page: true },
        { label: t('nav.faq'), to: '/#faq' },
      ],
    },
    {
      title: ar ? 'الشركاء' : 'Partners',
      links: [
        { label: t('nav.operators'), to: '/operators', page: true },
        { label: ar ? 'للموزّعين' : 'For distributors', to: '/distributors', page: true },
        // The form, not the section that describes it. /operators#apply
        // explained the offer and then asked for an email to a mailbox that
        // does not exist.
        { label: t('nav.cta'), to: '/join', page: true },
        // Not a route on this site: /operator/ is a separate bundle served by
        // nginx under the same name, so it has to be a plain anchor. A <Link>
        // would hand the path to this app's router, which has no such route,
        // and the operator would get the 404 page.
        { label: t('nav.login'), to: '/operator/login' },
      ],
    },
    {
      // Legal is a footer column on every site for a reason: it is where people
      // look for it, and the app stores check that the privacy link resolves.
      title: ar ? 'قانوني' : 'Legal',
      links: [
        { label: ar ? 'سياسة الخصوصية' : 'Privacy', to: '/privacy', page: true },
        { label: ar ? 'شروط الاستخدام' : 'Terms', to: '/terms', page: true },
        { label: ar ? 'الاسترجاع' : 'Refunds', to: '/refunds', page: true },
      ],
    },
  ];

  return (
    <footer className="border-t border-line bg-surface/50 px-5 py-14 sm:px-8">
      <div className="mx-auto w-full max-w-6xl">
        <div className="grid gap-10 md:grid-cols-[1.4fr_repeat(3,1fr)]">
          <div>
            {/* The full lockup here, where there is room for it — mark,
                wordmark and the brand line "CONNECT PEOPLE. EMPOWER
                COMMUNITIES." that is part of the artwork. */}
            <img src="/brand/full.png" alt="NetLink" className="h-24 w-auto -ms-3" />
            <p className="mt-2 max-w-xs text-sm leading-relaxed text-ink-muted">
              {t('foot.tagline')}
            </p>
            <a
              href="mailto:hello@netlinks.dev"
              className="mt-5 inline-flex items-center gap-2 text-sm text-ink-muted transition-colors hover:text-flame"
            >
              <Mail className="size-4" />
              hello@netlinks.dev
            </a>
          </div>

          {columns.map((c) => (
            <div key={c.title}>
              <h3 className="text-sm font-semibold">{c.title}</h3>
              <ul className="mt-4 space-y-2.5">
                {c.links.map((l) => (
                  <li key={l.label}>
                    {l.page ? (
                      <Link
                        to={l.to}
                        className="text-sm text-ink-muted transition-colors hover:text-ink"
                      >
                        {l.label}
                      </Link>
                    ) : (
                      <a
                        href={l.to}
                        className="text-sm text-ink-muted transition-colors hover:text-ink"
                      >
                        {l.label}
                      </a>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </div>

        <div className="rule-fade my-10" />

        <div className="flex flex-col items-center justify-between gap-3 text-xs text-ink-faint sm:flex-row">
          <p>
            © {year} NetLink. {t('foot.rights')}
          </p>
          <p>{t('foot.built')}</p>
        </div>
      </div>
    </footer>
  );
}
