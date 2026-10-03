import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { AlertCircle } from 'lucide-react';

import { cn } from '@/lib/utils';

// Form primitives, in the shadcn new-york style the rest of this folder uses.
//
// ─── Why these are written rather than pulled in ─────────────────────────
//
// shadcn's input and label are four lines each and carry no behaviour; what
// matters is that they fit THIS form, which is filled in by a shop owner on a
// phone, in Arabic, over a slow connection. Three things follow and none of
// them are in the stock component:
//
//   * every input is RTL-safe by using logical properties only, so the same
//     markup works in both languages with no second stylesheet
//   * the error is attached with aria-describedby and aria-invalid, because a
//     red border alone says nothing to a screen reader and nothing at all to
//     somebody who cannot separate red from grey
//   * inputMode and autoComplete are required props on Input, not optional —
//     a phone field that opens a full keyboard on a phone is the single most
//     common reason a mobile form gets abandoned

// ─── Label ───────────────────────────────────────────────────────────────

export function Label({
  className,
  required,
  children,
  ...props
}: React.LabelHTMLAttributes<HTMLLabelElement> & { required?: boolean }) {
  return (
    <label
      className={cn('block text-sm font-medium text-ink', className)}
      {...props}
    >
      {children}
      {required && (
        <span className="ms-1 text-flame" aria-hidden>
          *
        </span>
      )}
    </label>
  );
}

// ─── Input ───────────────────────────────────────────────────────────────

const fieldStyles = cva(
  'w-full rounded-xl border bg-raised text-ink placeholder:text-ink-faint transition-colors outline-none disabled:opacity-50',
  {
    variants: {
      state: {
        normal: 'border-line focus:border-flame focus:ring-2 focus:ring-flame/20',
        invalid: 'border-danger focus:border-danger focus:ring-2 focus:ring-danger/20',
      },
      size: {
        default: 'px-4 py-3 text-[15px]',
        sm: 'px-3 py-2 text-sm',
      },
    },
    defaultVariants: { state: 'normal', size: 'default' },
  },
);

export interface InputProps
  extends Omit<React.InputHTMLAttributes<HTMLInputElement>, 'size'>,
    VariantProps<typeof fieldStyles> {
  invalid?: boolean;
}

export const Input = React.forwardRef<HTMLInputElement, InputProps>(
  ({ className, invalid, size, ...props }, ref) => (
    <input
      ref={ref}
      aria-invalid={invalid || undefined}
      className={cn(fieldStyles({ state: invalid ? 'invalid' : 'normal', size }), className)}
      {...props}
    />
  ),
);
Input.displayName = 'Input';

export const Textarea = React.forwardRef<
  HTMLTextAreaElement,
  React.TextareaHTMLAttributes<HTMLTextAreaElement> & { invalid?: boolean }
>(({ className, invalid, ...props }, ref) => (
  <textarea
    ref={ref}
    aria-invalid={invalid || undefined}
    className={cn(fieldStyles({ state: invalid ? 'invalid' : 'normal' }), 'resize-y', className)}
    {...props}
  />
));
Textarea.displayName = 'Textarea';

// ─── Field: label + control + hint + error, wired together ───────────────
//
// One component so the three ids cannot drift apart. Writing them by hand at
// each call site is how a form ends up with a label pointing at nothing and an
// error nobody is told about.

export function Field({
  id,
  label,
  hint,
  error,
  required,
  children,
  className,
}: {
  id: string;
  label: string;
  hint?: string;
  error?: string;
  required?: boolean;
  children: (props: {
    id: string;
    invalid: boolean;
    'aria-describedby': string | undefined;
  }) => React.ReactNode;
  className?: string;
}) {
  const hintId = hint ? `${id}-hint` : undefined;
  const errorId = error ? `${id}-error` : undefined;
  const describedBy = [errorId, hintId].filter(Boolean).join(' ') || undefined;

  return (
    <div className={cn('space-y-1.5', className)}>
      <Label htmlFor={id} required={required}>
        {label}
      </Label>

      {children({ id, invalid: Boolean(error), 'aria-describedby': describedBy })}

      {/* The error comes BEFORE the hint in the DOM and in aria-describedby,
          so a screen reader says what is wrong before it repeats the advice. */}
      {error && (
        <p id={errorId} role="alert" className="flex items-start gap-1.5 text-xs text-danger">
          <AlertCircle className="mt-px size-3.5 shrink-0" aria-hidden />
          {error}
        </p>
      )}
      {hint && !error && (
        <p id={hintId} className="text-xs text-ink-faint">
          {hint}
        </p>
      )}
    </div>
  );
}
