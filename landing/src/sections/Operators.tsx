import { Coins, FileCheck2, Layers, Lock, Repeat, Scale, ShieldCheck } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Card, Eyebrow, Heading, IconTile, Lede, Reveal, Section } from '@/components/common';
import { NetworkDiagram } from '@/components/NetworkDiagram';
import { YemenMap } from '@/components/YemenMap';
import { useI18n, type TKey } from '@/lib/i18n';

export function Coverage() {
  const { t } = useI18n();
  return (
    <Section id="coverage" className="border-t border-line">
      <div className="dot-grid pointer-events-none absolute inset-0 -z-10 opacity-60" aria-hidden />
      <Reveal className="text-center">
        <Eyebrow>{t('map.eyebrow')}</Eyebrow>
        <Heading>{t('map.title')}</Heading>
        <Lede className="mx-auto text-center">{t('map.body')}</Lede>
      </Reveal>

      <Reveal delay={0.15} className="mt-14">
        <YemenMap />
      </Reveal>
    </Section>
  );
}

export function Money() {
  const { t } = useI18n();
  const points = [
    { icon: <Coins className="size-5" />, k: 'money.1' },
    { icon: <FileCheck2 className="size-5" />, k: 'money.2' },
    { icon: <Scale className="size-5" />, k: 'money.3' },
  ];

  return (
    <Section id="operators" className="border-t border-line">
      <div className="grid gap-14 lg:grid-cols-[0.9fr_1.1fr] lg:items-start">
        <Reveal>
          <Eyebrow>{t('money.eyebrow')}</Eyebrow>
          <Heading>{t('money.title')}</Heading>
          <Lede>{t('money.body')}</Lede>
          <Button asChild variant="brand" size="lg" className="mt-8">
            <a href="#join">{t('money.cta')}</a>
          </Button>
        </Reveal>

        <div className="space-y-4">
          {points.map((p, n) => (
            <Reveal key={p.k} delay={n * 0.08}>
              <Card className="flex gap-5">
                <div className="shrink-0">
                  <IconTile>{p.icon}</IconTile>
                </div>
                <div>
                  <h3 className="text-lg font-semibold">{t(`${p.k}.title` as TKey)}</h3>
                  <p className="mt-2 text-sm leading-relaxed text-ink-muted">
                    {t(`${p.k}.body` as TKey)}
                  </p>
                </div>
              </Card>
            </Reveal>
          ))}
        </div>
      </div>
    </Section>
  );
}

/**
 * How it is held together, without naming a single component.
 *
 * Deliberate. Naming the tunnel software and the authentication server tells
 * anyone who wants to get into a shop exactly what to go and read the
 * advisories for, and it invites the reader to decide the product is a thin
 * wrapper around things they could download. So this section says what the
 * system guarantees, under NetLink's own names. The real names live in the
 * repository, where they are useful and not public.
 */
export function Layers_() {
  const { t } = useI18n();
  const layers = [
    { icon: <Lock className="size-5" />, k: 'layer.1' },
    { icon: <ShieldCheck className="size-5" />, k: 'layer.2' },
    { icon: <FileCheck2 className="size-5" />, k: 'layer.3' },
    { icon: <Repeat className="size-5" />, k: 'layer.4' },
  ];

  return (
    <Section className="border-t border-line">
      <Reveal className="text-center">
        <Eyebrow>{t('layer.eyebrow')}</Eyebrow>
        <Heading className="flex items-center justify-center gap-3">
          <Layers className="size-8 text-flame" />
          <span className="brand-text">{t('layer.title')}</span>
        </Heading>
        <Lede className="mx-auto text-center">{t('layer.body')}</Lede>
      </Reveal>

      {/* The picture before the words. Somebody who reads nothing else should
          still leave knowing the shape: independent networks around the edge,
          one balance in the middle. */}
      <Reveal delay={0.15} className="mt-14">
        <NetworkDiagram />
      </Reveal>

      <div className="mt-16 grid gap-5 sm:grid-cols-2">
        {layers.map((l, n) => (
          <Reveal key={l.k} delay={n * 0.08}>
            <Card className="gradient-ring h-full border-transparent bg-raised">
              <IconTile>{l.icon}</IconTile>
              <h3 className="text-lg font-semibold">{t(`${l.k}.title` as TKey)}</h3>
              <p className="mt-2.5 text-sm leading-relaxed text-ink-muted">
                {t(`${l.k}.body` as TKey)}
              </p>
            </Card>
          </Reveal>
        ))}
      </div>
    </Section>
  );
}
