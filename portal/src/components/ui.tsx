import type { ReactNode } from 'react';
import { clsx } from 'clsx';
import { twMerge } from 'tailwind-merge';
import { useI18n } from '../lib/i18n';
import { ApiError } from '../lib/api';

export function cn(...parts: (string | false | null | undefined)[]) {
  return twMerge(clsx(parts));
}

// ─── Num ─────────────────────────────────────────────────────────────────

/** Num isolates a formatted number from the surrounding text direction.
 *
 * Without this, "106,929.24 YER" inside an Arabic page renders as
 * "YER 106,929.24" and "0 B" renders as "B 0". The digits are bidi-neutral and
 * the Latin unit is strong LTR, so the whole run gets reordered by the
 * algorithm — correctly, by the standard, and wrongly for a reader comparing it
 * with an invoice.
 *
 * dir="ltr" on an inline-block isolates the run without changing what `end`
 * means on the cell around it, so right-alignment in Arabic still works.
 * Caught by looking at a screenshot; nothing in the type system or the tests
 * can see it. */
export function Num({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <span dir="ltr" className={cn('tnum inline-block', className)}>
      {children}
    </span>
  );
}

// ─── Card ────────────────────────────────────────────────────────────────

export function Card({
  children,
  className,
  title,
  note,
  action,
}: {
  children: ReactNode;
  className?: string;
  title?: ReactNode;
  note?: ReactNode;
  action?: ReactNode;
}) {
  return (
    <section
      className={cn(
        'print-plain rounded-2xl border border-line bg-raised',
        className,
      )}
    >
      {(title || action) && (
        <header className="flex items-start justify-between gap-4 px-5 pt-4 pb-3">
          <div className="min-w-0">
            {title && <h2 className="text-[15px] font-semibold text-ink">{title}</h2>}
            {note && <p className="mt-0.5 text-xs text-ink-muted">{note}</p>}
          </div>
          {action && <div className="no-print shrink-0">{action}</div>}
        </header>
      )}
      {children}
    </section>
  );
}

// ─── Stat tile ───────────────────────────────────────────────────────────
//
// A number is a stat tile, not a one-bar chart. These four are the headline of
// the overview and the reason it does not open with a graph: the operator wants
// "what am I owed" first, and a chart makes that a reading exercise.

export function Stat({
  label,
  value,
  note,
  tone = 'default',
  icon,
}: {
  label: string;
  value: ReactNode;
  note?: ReactNode;
  tone?: 'default' | 'money' | 'warn';
  icon?: ReactNode;
}) {
  return (
    <div className="print-plain rounded-2xl border border-line bg-raised px-5 py-4">
      <div className="flex items-center gap-2 text-xs font-medium text-ink-muted">
        {icon}
        <span>{label}</span>
      </div>
      <div
        className={cn(
          'mt-2 text-2xl font-semibold tracking-tight',
          tone === 'money' && 'text-flame',
          tone === 'warn' && 'text-warning',
          tone === 'default' && 'text-ink',
        )}
      >
        <Num>{value}</Num>
      </div>
      {note && <div className="mt-1 text-xs text-ink-faint">{note}</div>}
    </div>
  );
}

// ─── Status chip ─────────────────────────────────────────────────────────
//
// Status colours are reserved. They never stand in for a series colour, and
// they always ship with a word — never the dot alone, which to a reader who
// cannot separate red from green says nothing at all.

const tones = {
  neutral: 'border-line bg-elevated text-ink-muted',
  good: 'border-success/30 bg-success/10 text-success',
  warn: 'border-warning/30 bg-warning/10 text-warning',
  bad: 'border-danger/30 bg-danger/10 text-danger',
  brand: 'border-flame/30 bg-flame/10 text-flame',
} as const;

export function Chip({
  tone = 'neutral',
  children,
}: {
  tone?: keyof typeof tones;
  children: ReactNode;
}) {
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs font-medium whitespace-nowrap',
        tones[tone],
      )}
    >
      <span className="size-1.5 rounded-full bg-current" aria-hidden />
      {children}
    </span>
  );
}

// ─── Button ──────────────────────────────────────────────────────────────

const buttons = {
  primary:
    'bg-flame text-black hover:bg-gold disabled:bg-flame/40 disabled:text-black/50',
  ghost: 'border border-line bg-elevated text-ink hover:border-ink-faint disabled:opacity-50',
  quiet: 'text-ink-muted hover:text-ink',
} as const;

export function Button({
  variant = 'ghost',
  className,
  ...props
}: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: keyof typeof buttons }) {
  return (
    <button
      {...props}
      className={cn(
        'no-print inline-flex items-center justify-center gap-2 rounded-xl px-4 py-2 text-sm font-semibold transition-colors disabled:cursor-not-allowed',
        buttons[variant],
        className,
      )}
    />
  );
}

// ─── The three states every screen has ───────────────────────────────────

export function Loading() {
  const { t } = useI18n();
  return (
    <div className="flex items-center justify-center gap-3 py-16 text-sm text-ink-muted">
      <span className="size-4 animate-spin rounded-full border-2 border-line border-t-flame" />
      {t('common.loading')}
    </div>
  );
}

export function Failed({ error, onRetry }: { error: Error; onRetry?: () => void }) {
  const { t } = useI18n();

  // The server's own sentence, not a generic one. internal/api writes these for
  // people — "Please choose a shorter period, at most 92 days" tells the
  // operator what to do; "Something went wrong" sends them to the phone.
  const message = error instanceof ApiError ? error.message : t('common.error');
  const requestId = error instanceof ApiError ? error.requestId : undefined;

  return (
    <div className="rounded-2xl border border-danger/30 bg-danger/5 px-5 py-8 text-center">
      <p className="text-sm text-ink">{message}</p>
      {requestId && (
        <p className="tnum mt-2 text-xs text-ink-faint">
          {requestId}
        </p>
      )}
      {onRetry && (
        <Button className="mt-4" onClick={onRetry}>
          {t('common.retry')}
        </Button>
      )}
    </div>
  );
}

export function Empty({
  title,
  body,
  action,
}: {
  title: string;
  body?: string;
  action?: ReactNode;
}) {
  return (
    <div className="rounded-2xl border border-dashed border-line px-6 py-14 text-center">
      <h3 className="text-base font-semibold text-ink">{title}</h3>
      {body && <p className="mx-auto mt-2 max-w-md text-sm leading-relaxed text-ink-muted">{body}</p>}
      {action && <div className="mt-5">{action}</div>}
    </div>
  );
}

// ─── Table shell ─────────────────────────────────────────────────────────
//
// A real <table>. Not divs with grid: this is tabular data that somebody will
// print, select and paste into a spreadsheet, and a grid of divs pastes as one
// long line.

export function Table({ children, className }: { children: ReactNode; className?: string }) {
  return (
    <div className={cn('overflow-x-auto', className)}>
      <table className="w-full border-collapse text-sm">{children}</table>
    </div>
  );
}

export function Th({
  children,
  align = 'start',
  className,
}: {
  children?: ReactNode;
  align?: 'start' | 'end';
  className?: string;
}) {
  return (
    <th
      scope="col"
      className={cn(
        'border-b border-line px-4 py-2.5 text-xs font-medium whitespace-nowrap text-ink-muted',
        align === 'end' ? 'text-end' : 'text-start',
        className,
      )}
    >
      {children}
    </th>
  );
}

export function Td({
  children,
  align = 'start',
  numeric,
  className,
}: {
  children?: ReactNode;
  align?: 'start' | 'end';
  numeric?: boolean;
  className?: string;
}) {
  return (
    <td
      className={cn(
        'border-b border-line/60 px-4 py-2.5',
        align === 'end' ? 'text-end' : 'text-start',
        className,
      )}
    >
      {numeric ? <Num>{children}</Num> : children}
    </td>
  );
}

// ─── A labelled value, for the account page ──────────────────────────────

export function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="border-b border-line/60 py-3 last:border-0">
      <dt className="text-xs text-ink-muted">{label}</dt>
      <dd className="mt-1 text-sm text-ink">{children}</dd>
    </div>
  );
}
