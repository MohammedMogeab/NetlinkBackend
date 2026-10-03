import { useState } from 'react';
import { motion } from 'motion/react';
import {
  BadgeCheck,
  CalendarClock,
  CreditCard,
  Gauge,
  KeyRound,
  MapPin,
  Router,
  ScrollText,
  Smartphone,
  Store,
  Wallet,
  Wifi,
} from 'lucide-react';

import { Card, Eyebrow, Heading, IconTile, Reveal, Section } from '@/components/common';
import { RoamingDemo } from '@/components/RoamingDemo';
import { cn } from '@/lib/utils';
import { useI18n, type TKey } from '@/lib/i18n';

/** The strip of claims under the hero. Marquee on small screens so four long
 *  Arabic phrases do not stack into a wall; a plain row once there is space. */
export function Strip() {
  const { t } = useI18n();
  const items: TKey[] = ['strip.one', 'strip.two', 'strip.three', 'strip.four'];

  return (
    <div className="relative border-y border-line bg-surface/60 py-5">
      <div className="hidden flex-wrap items-center justify-center gap-x-10 gap-y-3 px-6 text-sm text-ink-muted md:flex">
        {items.map((k) => (
          <span key={k} className="flex items-center gap-2">
            <BadgeCheck className="size-4 text-flame" />
            {t(k)}
          </span>
        ))}
      </div>

      <div className="flex overflow-hidden md:hidden [mask-image:linear-gradient(to_right,transparent,#000_12%,#000_88%,transparent)]">
        <div className="flex shrink-0 animate-marquee gap-8 pe-8">
          {[...items, ...items].map((k, n) => (
            <span key={`${k}-${n}`} className="flex shrink-0 items-center gap-2 text-sm text-ink-muted">
              <BadgeCheck className="size-4 text-flame" />
              {t(k)}
            </span>
          ))}
        </div>
      </div>
    </div>
  );
}

export function HowItWorks() {
  const { t } = useI18n();
  const steps = [
    { icon: <CreditCard className="size-5" />, k: 1 },
    { icon: <KeyRound className="size-5" />, k: 2 },
    { icon: <Wallet className="size-5" />, k: 3 },
  ] as const;

  return (
    <Section id="how">
      <Reveal>
        <Eyebrow>{t('how.eyebrow')}</Eyebrow>
        <Heading>{t('how.title')}</Heading>
      </Reveal>

      <div className="mt-14 grid gap-5 md:grid-cols-3">
        {steps.map((s, n) => (
          <Reveal key={s.k} delay={n * 0.1}>
            <Card className="relative h-full">
              {/* The step number as a watermark rather than a badge: it orders
                  the cards without competing with the title for attention. */}
              <span
                className="pointer-events-none absolute end-5 top-3 text-6xl font-extrabold text-ink/[0.045]"
                aria-hidden
              >
                {s.k}
              </span>
              <IconTile>{s.icon}</IconTile>
              <h3 className="text-lg font-semibold">{t(`how.${s.k}.title` as TKey)}</h3>
              <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">
                {t(`how.${s.k}.body` as TKey)}
              </p>
            </Card>
          </Reveal>
        ))}
      </div>
    </Section>
  );
}

/** The two audiences, as tabs. One page, two readers, and nobody has to scroll
 *  past the half that is not about them. */
/**
 * The product, as something you do.
 *
 * Placed immediately after the three steps, because that is the moment the
 * reader has just been told the balance follows them and has not yet decided
 * whether to believe it.
 */
export function TryIt() {
  const { t } = useI18n();
  void t;
  return (
    <Section className="border-t border-line">
      <Reveal className="mx-auto max-w-2xl text-center">
        <RoamingHeading />
      </Reveal>
      <Reveal delay={0.12} className="mx-auto mt-10 max-w-4xl">
        <RoamingDemo />
      </Reveal>
    </Section>
  );
}

function RoamingHeading() {
  const { lang } = useI18n();
  const ar = lang === 'ar';
  return (
    <>
      <Eyebrow>{ar ? 'جرّبها' : 'Try it'}</Eyebrow>
      <Heading>
        {ar ? 'رصيد واحد. انتقل بين الشبكات وشاهد.' : 'One balance. Move between networks and watch.'}
      </Heading>
      <p className="mt-5 text-pretty leading-relaxed text-ink-muted">
        {ar
          ? 'اضغط على أي شبكة لتنتقل إليها. لاحظ أن الرصيد لا يبدأ من جديد — يكمل من حيث توقف، وكل شبكة تسجّل ما مرّ عبرها هي فقط.'
          : 'Tap any network to move to it. The balance does not restart — it carries on, and each network records only what crossed it.'}
      </p>
    </>
  );
}

export function Audiences() {
  const { t } = useI18n();
  const [tab, setTab] = useState<'customer' | 'operator'>('customer');

  const customer = [
    { icon: <Wifi className="size-5" />, k: 'aud.c.1' },
    { icon: <Gauge className="size-5" />, k: 'aud.c.2' },
    { icon: <CalendarClock className="size-5" />, k: 'aud.c.3' },
    { icon: <Smartphone className="size-5" />, k: 'aud.c.4' },
  ];
  const operator = [
    { icon: <Router className="size-5" />, k: 'aud.o.1' },
    { icon: <MapPin className="size-5" />, k: 'aud.o.2' },
    { icon: <ScrollText className="size-5" />, k: 'aud.o.3' },
    { icon: <Store className="size-5" />, k: 'aud.o.4' },
  ];
  const items = tab === 'customer' ? customer : operator;

  return (
    <Section id="customers" className="border-t border-line">
      <Reveal>
        <Eyebrow>{t('aud.eyebrow')}</Eyebrow>
        <Heading>{t('aud.title')}</Heading>
      </Reveal>

      <Reveal delay={0.1}>
        <div
          role="tablist"
          className="mt-10 inline-flex rounded-full border border-line bg-raised/70 p-1"
        >
          {(['customer', 'operator'] as const).map((v) => (
            <button
              key={v}
              role="tab"
              aria-selected={tab === v}
              onClick={() => setTab(v)}
              className={cn(
                'relative rounded-full px-5 py-2 text-sm font-medium transition-colors',
                tab === v ? 'text-black' : 'text-ink-muted hover:text-ink',
              )}
            >
              {tab === v && (
                <motion.span
                  layoutId="aud-tab"
                  className="absolute inset-0 rounded-full bg-[linear-gradient(100deg,var(--color-gold),var(--color-ember))]"
                  transition={{ type: 'spring', stiffness: 380, damping: 32 }}
                />
              )}
              <span className="relative">{t(`aud.tab.${v}` as TKey)}</span>
            </button>
          ))}
        </div>
      </Reveal>

      <div className="mt-10 grid gap-5 sm:grid-cols-2">
        {items.map((it, n) => (
          <motion.div
            key={it.k}
            initial={{ opacity: 0, y: 14 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ duration: 0.4, delay: n * 0.06 }}
          >
            <Card className="h-full">
              <IconTile>{it.icon}</IconTile>
              <h3 className="text-lg font-semibold">{t(`${it.k}.title` as TKey)}</h3>
              <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">
                {t(`${it.k}.body` as TKey)}
              </p>
            </Card>
          </motion.div>
        ))}
      </div>
    </Section>
  );
}
