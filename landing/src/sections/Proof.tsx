import { useState } from 'react';
import { AnimatePresence, motion } from 'motion/react';
import { AlertTriangle, ChevronDown, Quote } from 'lucide-react';

import { Avatar, AvatarFallback } from '@/components/ui/avatar';
import { Card, Eyebrow, Heading, Reveal, Section } from '@/components/common';
import { cn } from '@/lib/utils';
import { useI18n, type TKey } from '@/lib/i18n';

/**
 * Testimonials — NOT REAL.
 *
 * You asked for the section built with placeholders you fill in, so that is
 * what this is, and it is built to be impossible to ship by accident:
 *
 *   - a warning banner sits above it, in both languages
 *   - every quote is literally the word PLACEHOLDER, not plausible prose
 *   - the names are "Shop owner 1", not invented people
 *   - the whole block is dimmed and dashed, so it reads as unfinished at a
 *     glance from across a room
 *
 * The temptation is to write three convincing quotes "as examples". Convincing
 * examples are how fake testimonials reach production: somebody sees polished
 * copy, assumes it was approved, and ships it. Real quotes from real operators,
 * with their permission, or delete the section.
 */
export function Testimonials() {
  const { t, lang } = useI18n();
  const slots = [1, 2, 3];

  return (
    <Section className="border-t border-line">
      <Reveal className="text-center">
        <Eyebrow>{t('proof.eyebrow')}</Eyebrow>
        <Heading>{t('proof.title')}</Heading>
      </Reveal>

      <Reveal delay={0.08}>
        <div className="mx-auto mt-8 flex max-w-2xl items-start gap-3 rounded-xl border border-warning/40 bg-warning/10 p-4 text-start">
          <AlertTriangle className="mt-0.5 size-5 shrink-0 text-warning" />
          <p className="text-sm text-warning">{t('proof.note')}</p>
        </div>
      </Reveal>

      <div className="mt-10 grid gap-5 md:grid-cols-3">
        {slots.map((n, i) => (
          <Reveal key={n} delay={i * 0.08}>
            <Card className="h-full border-dashed opacity-60">
              <Quote className="mb-4 size-7 text-ink-faint" />
              <p className="text-sm font-semibold uppercase tracking-widest text-ink-faint">
                {t('proof.placeholder')}
              </p>
              <p className="mt-3 text-sm leading-relaxed text-ink-faint">
                {lang === 'ar'
                  ? 'ضع هنا اقتباسًا حقيقيًا من صاحب محل، بإذنه.'
                  : 'Put a real quote from a shop owner here, with their permission.'}
              </p>
              <div className="mt-6 flex items-center gap-3">
                <Avatar className="size-9 border border-dashed border-line">
                  <AvatarFallback className="bg-elevated text-ink-faint">?</AvatarFallback>
                </Avatar>
                <div className="text-xs text-ink-faint">
                  <p>{lang === 'ar' ? `صاحب محل ${n}` : `Shop owner ${n}`}</p>
                  <p>{lang === 'ar' ? 'المدينة' : 'City'}</p>
                </div>
              </div>
            </Card>
          </Reveal>
        ))}
      </div>
    </Section>
  );
}

export function FAQ() {
  const { t } = useI18n();
  const [open, setOpen] = useState<number | null>(0);
  const items = [1, 2, 3, 4, 5, 6];

  return (
    <Section id="faq" className="border-t border-line">
      <Reveal className="text-center">
        <Eyebrow>{t('faq.eyebrow')}</Eyebrow>
        <Heading>{t('faq.title')}</Heading>
      </Reveal>

      <div className="mx-auto mt-12 max-w-3xl divide-y divide-line border-y border-line">
        {items.map((n, i) => {
          const isOpen = open === i;
          return (
            <Reveal key={n} delay={i * 0.04}>
              <div>
                <button
                  onClick={() => setOpen(isOpen ? null : i)}
                  aria-expanded={isOpen}
                  className="flex w-full items-center justify-between gap-6 py-5 text-start"
                >
                  <span className="text-base font-medium sm:text-lg">
                    {t(`faq.${n}.q` as TKey)}
                  </span>
                  <ChevronDown
                    className={cn(
                      'size-5 shrink-0 text-ink-muted transition-transform duration-300',
                      isOpen && 'rotate-180 text-flame',
                    )}
                  />
                </button>

                <AnimatePresence initial={false}>
                  {isOpen && (
                    <motion.div
                      initial={{ height: 0, opacity: 0 }}
                      animate={{ height: 'auto', opacity: 1 }}
                      exit={{ height: 0, opacity: 0 }}
                      transition={{ duration: 0.28, ease: [0.22, 1, 0.36, 1] }}
                      className="overflow-hidden"
                    >
                      <p className="pb-6 pe-10 text-sm leading-relaxed text-ink-muted">
                        {t(`faq.${n}.a` as TKey)}
                      </p>
                    </motion.div>
                  )}
                </AnimatePresence>
              </div>
            </Reveal>
          );
        })}
      </div>
    </Section>
  );
}
