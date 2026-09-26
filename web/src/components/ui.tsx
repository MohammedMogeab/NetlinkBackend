import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';
import { Loader2, AlertTriangle, Check, Copy } from 'lucide-react';
import {
  forwardRef,
  useState,
  type ButtonHTMLAttributes,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
} from 'react';

import { ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

/* ─── Button ──────────────────────────────────────────────────────────────
 *
 * Two rules from the app's theme carried over:
 *
 *   - 56px (h-14) for a primary control. That is the accessibility minimum
 *     target, not a style choice, so it is not shrunk to fit a layout.
 *   - the brand gradient is the primary action, and there is only ever one
 *     primary action visible at a time.
 */

type Variant = 'primary' | 'secondary' | 'ghost' | 'danger';

interface ButtonProps extends ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: Variant;
  loading?: boolean;
  compact?: boolean;
}

const variants: Record<Variant, string> = {
  primary: 'bg-brand-gradient text-white font-semibold hover:brightness-110 glow-brand',
  secondary:
    'bg-elevated text-ink border border-[var(--border-medium)] hover:bg-raised font-medium',
  ghost: 'text-ink-muted hover:text-ink hover:bg-elevated font-medium',
  danger: 'bg-[var(--tint-danger)] text-danger border border-danger/30 hover:bg-danger/25',
};

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  { className, variant = 'secondary', loading, compact, disabled, children, ...rest },
  ref,
) {
  return (
    <button
      ref={ref}
      disabled={disabled || loading}
      className={cn(
        'inline-flex items-center justify-center gap-2 rounded-md px-5',
        'transition-all duration-[var(--duration-micro)] ease-[var(--ease-brand)]',
        'disabled:cursor-not-allowed disabled:opacity-50 disabled:shadow-none',
        compact ? 'h-11 text-caption' : 'h-14 text-body',
        variants[variant],
        className,
      )}
      {...rest}
    >
      {loading && <Loader2 className="size-4 animate-spin" aria-hidden />}
      {children}
    </button>
  );
});

/* ─── Field ───────────────────────────────────────────────────────────────
 *
 * Label, input, hint and error in one place, because a hint that lives beside
 * the input in one form and under it in another is how a dashboard stops
 * feeling like one product.
 *
 * The hint is where a warning belongs — "1500 is 15%", "this decides who gets
 * paid". Those are the sentences that stop mistakes, and they have to be next
 * to the box, not in a document nobody opens.
 */

interface FieldProps {
  label: string;
  hint?: string;
  error?: string;
  required?: boolean;
  children: ReactNode;
  /** Stronger than a hint: a consequence that is hard to undo. */
  warning?: string;
}

export function Field({ label, hint, error, required, warning, children }: FieldProps) {
  return (
    <label className="flex flex-col gap-2">
      <span className="text-caption font-medium text-ink">
        {label}
        {required && <span className="text-flame ms-1">*</span>}
      </span>

      {children}

      {warning && (
        <span className="flex items-start gap-2 rounded-sm bg-[var(--tint-warning)] p-3 text-micro text-warning">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
          {warning}
        </span>
      )}
      {hint && !error && <span className="text-micro text-ink-faint">{hint}</span>}
      {error && <span className="text-micro text-danger">{error}</span>}
    </label>
  );
}

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement>>(
  function Input({ className, ...rest }, ref) {
    return (
      <input
        ref={ref}
        className={cn(
          'h-14 w-full rounded-md bg-elevated px-4 text-body text-ink',
          'border border-[var(--border-subtle)] placeholder:text-ink-faint',
          'transition-colors duration-[var(--duration-micro)]',
          'focus:border-flame focus:outline-none',
          'disabled:opacity-50',
          className,
        )}
        {...rest}
      />
    );
  },
);

export const Select = forwardRef<HTMLSelectElement, SelectHTMLAttributes<HTMLSelectElement>>(
  function Select({ className, children, ...rest }, ref) {
    return (
      <select
        ref={ref}
        className={cn(
          'h-14 w-full rounded-md bg-elevated px-4 text-body text-ink',
          'border border-[var(--border-subtle)]',
          'focus:border-flame focus:outline-none',
          className,
        )}
        {...rest}
      >
        {children}
      </select>
    );
  },
);

/* ─── Surfaces ────────────────────────────────────────────────────────── */

export function Card({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <div
      className={cn(
        'rounded-lg border border-[var(--border-subtle)] bg-surface p-6',
        className,
      )}
    >
      {children}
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
    <header className="mb-8 flex flex-wrap items-start justify-between gap-4">
      <div>
        <h1 className="text-h1 font-bold text-ink">{title}</h1>
        {subtitle && <p className="mt-1 text-caption text-ink-muted">{subtitle}</p>}
      </div>
      {action}
    </header>
  );
}

/* ─── Status ──────────────────────────────────────────────────────────────
 *
 * One pill for every status in the system, so "live" looks the same on the
 * router list as on the router page. The tints are the app's, at 15%.
 */

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral' | 'brand';

const tones: Record<Tone, string> = {
  success: 'bg-[var(--tint-success)] text-success',
  warning: 'bg-[var(--tint-warning)] text-warning',
  danger: 'bg-[var(--tint-danger)] text-danger',
  info: 'bg-[var(--tint-info)] text-info',
  brand: 'bg-[var(--tint-brand)] text-flame',
  neutral: 'bg-elevated text-ink-muted',
};

export function Pill({ tone = 'neutral', children }: { tone?: Tone; children: ReactNode }) {
  return (
    <span
      className={cn(
        'inline-flex items-center rounded-[var(--radius-sm)] px-2.5 py-1',
        'text-micro font-medium whitespace-nowrap',
        tones[tone],
      )}
    >
      {children}
    </span>
  );
}

/** The tone each status gets. Live is green; anything unfinished is amber. */
export function statusTone(status: string): Tone {
  switch (status) {
    case 'live':
    case 'active':
      return 'success';
    case 'enrolling':
    case 'pending':
      return 'warning';
    case 'suspended':
    case 'offline':
      return 'danger';
    case 'ended':
    case 'closed':
      return 'neutral';
    default:
      return 'neutral';
  }
}

/* ─── States ──────────────────────────────────────────────────────────── */

export function Loading({ label }: { label?: string }) {
  const { t } = useI18n();
  return (
    <div className="flex items-center justify-center gap-3 p-12 text-ink-muted">
      <Loader2 className="size-5 animate-spin" aria-hidden />
      <span className="text-caption">{label ?? t('common.loading')}</span>
    </div>
  );
}

export function Empty({ children }: { children?: ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="p-12 text-center text-caption text-ink-faint">
      {children ?? t('common.none')}
    </div>
  );
}

/**
 * ErrorNote shows what the server actually said.
 *
 * Including the request id, always. It is the only thing that lets somebody
 * with server access find the exact request among a day of them, and it is
 * useless if the UI swallows it — which is what a generic "Something went
 * wrong" does.
 */
export function ErrorNote({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const { t } = useI18n();

  const api = error instanceof ApiError ? error : null;
  const message = api?.message ?? (error instanceof Error ? error.message : String(error));

  return (
    <div className="rounded-md border border-danger/30 bg-[var(--tint-danger)] p-4">
      <div className="flex items-start gap-3">
        <AlertTriangle className="mt-0.5 size-5 shrink-0 text-danger" aria-hidden />
        <div className="min-w-0 flex-1">
          <p className="text-caption text-ink">{message}</p>

          {api && Object.keys(api.details).length > 0 && (
            <ul className="mt-2 space-y-1">
              {Object.entries(api.details).map(([field, why]) => (
                <li key={field} className="text-micro text-ink-muted">
                  <span className="text-ink-faint">{field}:</span> {why}
                </li>
              ))}
            </ul>
          )}

          {api?.requestId && (
            <p className="mt-2 font-mono text-micro text-ink-faint">
              {t('common.requestId')} {api.requestId}
            </p>
          )}
        </div>

        {onRetry && (
          <Button variant="ghost" compact onClick={onRetry}>
            {t('common.retry')}
          </Button>
        )}
      </div>
    </div>
  );
}

/* ─── Copy ────────────────────────────────────────────────────────────────
 *
 * Used for ids, tunnel addresses and public keys — all things that are retyped
 * by hand otherwise, and all things where one wrong character produces a
 * failure somewhere far away from the typo.
 */
export function CopyButton({ value, label }: { value: string; label?: string }) {
  const { t } = useI18n();
  const [done, setDone] = useState(false);

  return (
    <button
      type="button"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value);
          setDone(true);
          setTimeout(() => setDone(false), 1500);
        } catch {
          /* clipboard blocked; the value is on screen to select by hand */
        }
      }}
      className={cn(
        'inline-flex items-center gap-1.5 rounded-sm px-2 py-1',
        'text-micro text-ink-faint transition-colors hover:text-flame',
      )}
      aria-label={label ?? t('common.copy')}
    >
      {done ? <Check className="size-3.5 text-success" /> : <Copy className="size-3.5" />}
      {done ? t('common.copied') : (label ?? t('common.copy'))}
    </button>
  );
}

/** A shortened id with a copy button — the form used in every table. */
export function ShortId({ id }: { id: string }) {
  return (
    <span className="inline-flex items-center gap-1">
      <code className="text-micro text-ink-faint">{id.slice(0, 8)}</code>
      <CopyButton value={id} label="" />
    </span>
  );
}

/* ─── Table ───────────────────────────────────────────────────────────────
 *
 * text-start, never text-left. In Arabic the document is RTL and a table
 * hard-coded to the left is the single most obvious sign that a UI was
 * translated rather than built for both.
 */

export function Table({ head, children }: { head: ReactNode[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto rounded-lg border border-[var(--border-subtle)]">
      <table className="w-full border-collapse text-caption">
        <thead>
          <tr className="border-b border-[var(--border-subtle)] bg-surface">
            {head.map((h, i) => (
              <th
                key={i}
                className="px-4 py-3 text-start text-micro font-medium tracking-wide text-ink-faint uppercase"
              >
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

export function Row({ children, onClick }: { children: ReactNode; onClick?: () => void }) {
  return (
    <tr
      onClick={onClick}
      className={cn(
        'border-b border-[var(--border-subtle)] last:border-0',
        onClick && 'cursor-pointer transition-colors hover:bg-elevated',
      )}
    >
      {children}
    </tr>
  );
}

export function Cell({ children, className }: { children?: ReactNode; className?: string }) {
  return <td className={cn('px-4 py-3 text-ink', className)}>{children}</td>;
}
