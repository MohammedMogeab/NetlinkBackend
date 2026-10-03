import * as Dialog from '@radix-ui/react-dialog';
import { X } from 'lucide-react';
import { useState, type FormEvent, type ReactNode } from 'react';

import { useI18n } from '../lib/i18n';
import { Button, Field, Input, ErrorNote } from './ui';

/**
 * Every write in this dashboard goes through one of these.
 *
 * ─── Why the reason field is here and not optional per-form ──────────────
 *
 * `X-Reason` is recorded in audit_log beside the action. Asking for it in one
 * shared place means no form can quietly forget it, and it appears in the same
 * position every time — which is what makes people actually fill it in rather
 * than tab past it.
 *
 * It stays optional, because a required field that people do not mean gets
 * "asdf" typed into it, and "asdf" in the audit log is worse than blank: it
 * looks like a reason.
 */

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description?: string;
  /** Called with the reason. Throw to show an error and keep the dialog open. */
  onSubmit: (reason: string) => Promise<void>;
  submitLabel?: string;
  children: ReactNode;
  /** Hidden for forms that are not writes, like a confirmation. */
  askReason?: boolean;
}

export function FormDialog({
  open,
  onOpenChange,
  title,
  description,
  onSubmit,
  submitLabel,
  children,
  askReason = true,
}: Props) {
  const { t } = useI18n();
  const [reason, setReason] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await onSubmit(reason.trim());
      setReason('');
      onOpenChange(false);
    } catch (err) {
      // Kept open deliberately. Closing on failure throws away everything the
      // person typed, and they have to type it again to find out whether the
      // second attempt fails the same way.
      setError(err);
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog.Root
      open={open}
      onOpenChange={(next) => {
        if (!busy) {
          if (!next) setError(null);
          onOpenChange(next);
        }
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-black/70 backdrop-blur-sm" />

        {/* The portal renders outside the app tree, so it inherits dir from
            <html> — which is why i18n sets it there and not on a wrapper. */}
          {/* Centred with LEFT and a physical transform, deliberately.
              It used to be `start-1/2 translate-x-1/2 rtl:-translate-x-1/2`,
              which put the dialog at x=-48 on a 1440px viewport in Arabic —
              clipped off the edge, in the dashboard's DEFAULT language. Every
              dialog was affected: creating an operator, enrolling a router,
              issuing a statement.
              Logical properties are right for padding, margins and borders.
              The centre of the viewport is not a logical position — it is the
              same pixel in both directions — so mixing `start-*` with a
              physical `translate-x` gives two different answers and only one
              of them is ever correct. */}
        <Dialog.Content
          className="fixed left-1/2 top-1/2 z-50 max-h-[90vh] w-[min(32rem,calc(100vw-2rem))] -translate-x-1/2 -translate-y-1/2 overflow-y-auto rounded-lg border border-[var(--border-medium)] bg-surface p-6 shadow-2xl"
        >
          <div className="mb-5 flex items-start justify-between gap-4">
            <div>
              <Dialog.Title className="text-h2 font-semibold text-ink">{title}</Dialog.Title>
              {description && (
                <Dialog.Description className="mt-1 text-caption text-ink-muted">
                  {description}
                </Dialog.Description>
              )}
            </div>
            <Dialog.Close
              className="rounded-sm p-1 text-ink-faint transition-colors hover:text-ink"
              aria-label={t('common.close')}
            >
              <X className="size-5" />
            </Dialog.Close>
          </div>

          <form onSubmit={submit} className="space-y-5">
            {children}

            {askReason && (
              <Field label={t('common.reason')} hint={t('common.reasonHint')}>
                <Input value={reason} onChange={(e) => setReason(e.target.value)} />
              </Field>
            )}

            {error != null && <ErrorNote error={error} />}

            <div className="flex justify-end gap-3 pt-2">
              <Dialog.Close asChild>
                <Button type="button" variant="ghost" compact disabled={busy}>
                  {t('common.cancel')}
                </Button>
              </Dialog.Close>
              <Button type="submit" variant="primary" compact loading={busy}>
                {submitLabel ?? t('common.create')}
              </Button>
            </div>
          </form>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
