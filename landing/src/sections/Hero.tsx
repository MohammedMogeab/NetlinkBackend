import { motion, useReducedMotion } from 'motion/react';
import { ArrowLeft, ArrowRight, Store } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { PhoneMockup } from '@/components/PhoneMockup';
import { useI18n } from '@/lib/i18n';

export function Hero() {
  const { t, lang } = useI18n();
  const reduce = useReducedMotion();
  // The arrow follows the reading direction. In Arabic "forward" is left, and
  // an arrow pointing the wrong way is the detail that tells a reader the page
  // was translated rather than written for them.
  const Forward = lang === 'ar' ? ArrowLeft : ArrowRight;

  const rise = (delay: number) => ({
    initial: reduce ? false : { opacity: 0, y: 26 },
    animate: { opacity: 1, y: 0 },
    transition: { duration: 0.7, delay, ease: [0.22, 1, 0.36, 1] as const },
  });

  return (
    <section id="top" className="relative overflow-hidden px-5 pb-20 pt-32 sm:px-8 md:pb-28 md:pt-40">
      <div className="dot-grid pointer-events-none absolute inset-0 -z-20" aria-hidden />
      <div
        aria-hidden
        className="pointer-events-none absolute left-1/2 top-[-14rem] -z-10 h-[34rem] w-[64rem] -translate-x-1/2 opacity-40"
        style={{
          background:
            'radial-gradient(50% 50% at 50% 50%, var(--color-ember) 0%, transparent 72%)',
          filter: 'blur(90px)',
        }}
      />

      <div className="mx-auto grid w-full max-w-6xl items-center gap-16 lg:grid-cols-[1.05fr_0.95fr]">
        <div className="text-center lg:text-start">
          <motion.div {...rise(0)}>
            <span className="inline-flex items-center gap-2 rounded-full border border-line bg-raised/70 px-4 py-1.5 text-xs text-ink-muted backdrop-blur">
              <span className="relative flex size-2">
                <span className="absolute inline-flex size-full animate-ping-slow rounded-full bg-success" />
                <span className="relative inline-flex size-2 rounded-full bg-success" />
              </span>
              {t('hero.badge')}
            </span>
          </motion.div>

          <motion.h1
            {...rise(0.08)}
            className="mt-7 text-balance text-4xl font-extrabold leading-[1.08] tracking-tight sm:text-5xl md:text-6xl"
          >
            {t('hero.title1')}
            <br />
            <span className="brand-text">{t('hero.title2')}</span>
          </motion.h1>

          <motion.p
            {...rise(0.16)}
            className="mx-auto mt-6 max-w-xl text-pretty text-base leading-relaxed text-ink-muted sm:text-lg lg:mx-0"
          >
            {t('hero.body')}
          </motion.p>

          {/* The app is not published. Rather than link to a store page that does
              not exist, the badges are visibly inert and labelled. A dead link
              on the primary action costs more trust than an honest "soon". */}
          <motion.div {...rise(0.24)} className="mt-9">
            <p className="mb-3 text-xs font-medium uppercase tracking-widest text-ink-faint">
              {t('hero.store')}
            </p>
            <div className="flex flex-wrap items-center justify-center gap-3 lg:justify-start">
              <StoreBadge store="apple" label={t('hero.appstore')} />
              <StoreBadge store="google" label={t('hero.googleplay')} />
            </div>
          </motion.div>

          <motion.div {...rise(0.32)} className="mt-8 flex justify-center lg:justify-start">
            <Button asChild variant="glass" size="lg">
              <a href="#join">
                <Store className="size-4" />
                {t('hero.secondary')}
                <Forward className="size-4" />
              </a>
            </Button>
          </motion.div>

          <motion.p {...rise(0.4)} className="mt-6 text-sm text-ink-faint">
            {t('hero.note')}
          </motion.p>
        </div>

        <motion.div
          initial={reduce ? false : { opacity: 0, y: 40, rotate: -2 }}
          animate={{ opacity: 1, y: 0, rotate: 0 }}
          transition={{ duration: 1, delay: 0.15, ease: [0.22, 1, 0.36, 1] }}
        >
          <PhoneMockup />
        </motion.div>
      </div>
    </section>
  );
}

/**
 * A store badge that is deliberately not a link.
 *
 * `aria-disabled` and no href, so a screen reader announces it as unavailable
 * rather than reading out a button that does nothing. When the app ships this
 * becomes an <a> and the wrapper div goes away.
 */
function StoreBadge({ store, label }: { store: 'apple' | 'google'; label: string }) {
  const { lang } = useI18n();
  return (
    <div
      aria-disabled="true"
      title={lang === 'ar' ? 'قريبًا' : 'Coming soon'}
      className="flex h-[52px] cursor-not-allowed items-center gap-3 rounded-xl border border-line bg-elevated/50 px-4 opacity-55 grayscale"
    >
      {store === 'apple' ? (
        <svg viewBox="0 0 384 512" className="size-6 fill-ink" aria-hidden>
          <path d="M318.7 268.7c-.2-36.7 16.4-64.4 50-84.8-18.8-26.9-47.2-41.7-84.7-44.6-35.5-2.8-74.3 20.7-88.5 20.7-15 0-49.4-19.7-76.4-19.7C63.3 141.2 4 184.8 4 273.5q0 39.3 14.4 81.2c12.8 36.7 59 126.7 107.2 125.2 25.2-.6 43-17.9 75.8-17.9 31.8 0 48.3 17.9 76.4 17.9 48.6-.7 90.4-82.5 102.6-119.3-65.2-30.7-61.7-90-61.7-91.9zm-56.6-164.2c27.3-32.4 24.8-61.9 24-72.5-24.1 1.4-52 16.4-67.9 34.9-17.5 19.8-27.8 44.3-25.6 71.9 26.1 2 49.9-11.4 69.5-34.3z" />
        </svg>
      ) : (
        <svg viewBox="0 0 512 512" className="size-6 fill-ink" aria-hidden>
          <path d="M325.3 234.3 104.6 13l280.8 161.2-60.1 60.1zM47 0C34 6.8 25.3 19.2 25.3 35.3v441.3c0 16.1 8.7 28.5 21.7 35.3l256.6-256L47 0zm425.2 225.6-58.9-34.1-65.7 64.5 65.7 64.5 60.1-34.1c18-14.3 18-46.5-1.2-60.8zM104.6 499l280.8-161.2-60.1-60.1L104.6 499z" />
        </svg>
      )}
      <span className="text-start leading-tight">
        <span className="block text-[9px] uppercase tracking-wider text-ink-faint">
          {lang === 'ar' ? 'قريبًا على' : 'Soon on'}
        </span>
        <span className="block text-sm font-semibold">{label}</span>
      </span>
    </div>
  );
}

export default Hero;
