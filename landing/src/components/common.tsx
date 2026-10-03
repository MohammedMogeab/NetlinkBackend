import { motion, useReducedMotion } from 'motion/react';
import type { ReactNode } from 'react';

import { cn } from '@/lib/utils';

/**
 * The pieces every section is made of.
 *
 * Here rather than repeated per section, because the thing that makes a long
 * page feel designed rather than assembled is that the rhythm never changes:
 * same eyebrow, same heading size, same gap, same reveal. Any section that
 * wants to be different has to say so explicitly.
 */

/** Fade and rise as it comes into view. Once — a section that re-animates every
 *  time you scroll past is a section nobody can read on the way back up. */
export function Reveal({
  children,
  delay = 0,
  className,
}: {
  children: ReactNode;
  delay?: number;
  className?: string;
}) {
  const reduce = useReducedMotion();
  return (
    <motion.div
      className={className}
      initial={reduce ? false : { opacity: 0, y: 22 }}
      whileInView={{ opacity: 1, y: 0 }}
      viewport={{ once: true, margin: '-60px' }}
      transition={{ duration: 0.55, delay, ease: [0.22, 1, 0.36, 1] }}
    >
      {children}
    </motion.div>
  );
}

export function Section({
  id,
  className,
  children,
}: {
  id?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <section id={id} className={cn('relative px-5 py-24 sm:px-8 md:py-32', className)}>
      <div className="mx-auto w-full max-w-6xl">{children}</div>
    </section>
  );
}

export function Eyebrow({ children }: { children: ReactNode }) {
  return (
    <p className="mb-4 text-xs font-semibold uppercase tracking-[0.22em] text-flame">{children}</p>
  );
}

export function Heading({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <h2
      className={cn(
        'text-balance text-3xl font-bold leading-tight tracking-tight sm:text-4xl md:text-[2.75rem]',
        className,
      )}
    >
      {children}
    </h2>
  );
}

export function Lede({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <p className={cn('mt-5 max-w-2xl text-pretty text-base leading-relaxed text-ink-muted sm:text-lg', className)}>
      {children}
    </p>
  );
}

/** A bordered card on the raised surface. The one card shape this site has. */
export function Card({
  className,
  children,
}: {
  className?: string;
  children: ReactNode;
}) {
  return (
    <div
      className={cn(
        'rounded-2xl border border-line bg-raised/60 p-6 transition-colors hover:border-flame/35',
        className,
      )}
    >
      {children}
    </div>
  );
}

/** The small square icon tile that sits above a card's title. */
export function IconTile({ children }: { children: ReactNode }) {
  return (
    <span className="mb-4 inline-flex size-11 items-center justify-center rounded-xl border border-line bg-elevated text-flame">
      {children}
    </span>
  );
}
