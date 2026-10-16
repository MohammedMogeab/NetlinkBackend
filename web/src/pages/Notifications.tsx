import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { AlertTriangle, Send } from 'lucide-react';

import { api, type BroadcastInput } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Button,
  ErrorNote,
  Field,
  Input,
  PageHeader,
  Select,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

const EMPTY: BroadcastInput = {
  type: 'system',
  audience: 'all',
  titleAr: '',
  titleEn: '',
  bodyAr: '',
  bodyEn: '',
  deepLink: '',
};

/**
 * Sending a message to customers.
 *
 * ─── Why the preview is a separate step and not a live count ─────────────
 *
 * Because the number is what somebody approves, and an approval has to be of
 * a specific thing. A count that updated as you typed would be a number
 * nobody read; a count you deliberately asked for, followed by a dialog that
 * repeats it, is a decision.
 *
 * This is the only screen in the dashboard whose action cannot be undone.
 * Everything else — a retired package, a rejected application, a changed
 * rate — can be put back. Once ten thousand phones have buzzed the only
 * remedy is a second message apologising for the first.
 */
export function Notifications() {
  const { t, num } = useI18n();

  const [form, setForm] = useState<BroadcastInput>(EMPTY);
  const [confirming, setConfirming] = useState(false);
  const [sentTo, setSentTo] = useState<number | null>(null);

  const set = <K extends keyof BroadcastInput>(key: K, value: BroadcastInput[K]) => {
    setForm((f) => ({ ...f, [key]: value }));
    // Any edit invalidates the count: approving "8,000 customers" and then
    // changing the audience must not leave the old number on screen.
    preview.reset();
    setSentTo(null);
  };

  const preview = useMutation({
    mutationFn: () => api.notifications.preview(form),
  });

  // Not a useMutation: FormDialog owns the busy state and the error, and
  // wants a promise that throws to keep itself open. The reason it collects
  // is recorded in audit_log beside the broadcast.
  const send = async (reason: string) => {
    const res = await api.notifications.send(form, reason);
    setSentTo(res.recipients);
    setConfirming(false);
    setForm(EMPTY);
    preview.reset();
  };

  const recipients = preview.data?.recipients ?? null;
  const ready =
    form.titleAr.trim() && form.titleEn.trim() && form.bodyAr.trim() && form.bodyEn.trim();

  return (
    <>
      <PageHeader title={t('notify.title')} subtitle={t('notify.subtitle')} />

      <div className="max-w-2xl space-y-4">
        <Field label={t('notify.type')} hint={hintFor(form.type, t)}>
          <Select
            value={form.type}
            onChange={(e) => set('type', e.target.value as BroadcastInput['type'])}
          >
            <option value="system">{t('notify.typeSystem')}</option>
            <option value="promo">{t('notify.typePromo')}</option>
          </Select>
        </Field>

        <Field label={t('notify.audience')}>
          <Select
            value={form.audience}
            onChange={(e) => set('audience', e.target.value as BroadcastInput['audience'])}
          >
            <option value="all">{t('notify.audienceAll')}</option>
            <option value="active">{t('notify.audienceActive')}</option>
            <option value="inactive">{t('notify.audienceInactive')}</option>
          </Select>
        </Field>

        {/* Both languages, and the hint says why. A notification row carries
            title_ar and title_en and the app picks by the phone's locale, so
            a missing one renders as an empty line with nothing logged. */}
        <Field label={t('notify.titleAr')} hint={t('notify.bothLanguages')} required>
          <Input dir="rtl" value={form.titleAr} onChange={(e) => set('titleAr', e.target.value)} />
        </Field>
        <Field label={t('notify.bodyAr')} required>
          <Input dir="rtl" value={form.bodyAr} onChange={(e) => set('bodyAr', e.target.value)} />
        </Field>

        <Field label={t('notify.titleEn')} required>
          <Input dir="ltr" value={form.titleEn} onChange={(e) => set('titleEn', e.target.value)} />
        </Field>
        <Field label={t('notify.bodyEn')} required>
          <Input dir="ltr" value={form.bodyEn} onChange={(e) => set('bodyEn', e.target.value)} />
        </Field>

        <Field label={t('notify.deepLink')}>
          <Input
            dir="ltr"
            placeholder="netlink://packages"
            value={form.deepLink ?? ''}
            onChange={(e) => set('deepLink', e.target.value)}
          />
        </Field>

        {preview.error ? <ErrorNote error={preview.error} /> : null}

        <div className="flex flex-wrap items-center gap-3">
          <Button compact disabled={!ready || preview.isPending} onClick={() => preview.mutate()}>
            {t('notify.check')}
          </Button>

          {recipients !== null ? (
            <Button
              variant="primary"
              compact
              disabled={recipients === 0}
              onClick={() => setConfirming(true)}
            >
              <Send className="size-4" />
              {t('notify.send').replace('{n}', num(recipients))}
            </Button>
          ) : null}
        </div>

        {recipients !== null ? (
          <div className="rounded-lg bg-[var(--surface)] p-3 text-sm">
            {recipients === 0 ? (
              <>
                <div className="font-medium">{t('notify.nobody')}</div>
                {/* The specific reason, because "0" on its own reads as a
                    bug. alert_promotions defaults to false, so an offer
                    genuinely reaches nobody until customers opt in. */}
                {form.type === 'promo' ? (
                  <p className="mt-1 text-xs text-[var(--muted)]">{t('notify.nobodyPromo')}</p>
                ) : null}
              </>
            ) : (
              t('notify.recipients').replace('{n}', num(recipients))
            )}
          </div>
        ) : null}

        {sentTo !== null ? (
          <div className="rounded-lg bg-[var(--surface)] p-3 text-sm">
            <div className="font-medium text-[var(--ok)]">
              {t('notify.sent').replace('{n}', num(sentTo))}
            </div>
            {/* Said every time. "Recipients" is how many will see it in the
                bell, not how many phones buzz — conflating the two is the
                mistake this codebase has made three times. */}
            <p className="mt-1 text-xs text-[var(--muted)]">{t('notify.sentNote')}</p>
          </div>
        ) : null}
      </div>

      <FormDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('notify.confirm').replace('{n}', num(recipients ?? 0))}
        submitLabel={t('notify.send').replace('{n}', num(recipients ?? 0))}
        onSubmit={send}
      >
        <p className="flex gap-2 text-sm">
          <AlertTriangle className="mt-px size-4 shrink-0 text-[var(--warn)]" />
          {t('notify.confirmBody')}
        </p>
        <div className="mt-3 rounded-lg bg-[var(--surface)] p-3 text-sm">
          <div dir="rtl" className="font-medium">
            {form.titleAr}
          </div>
          <div dir="rtl" className="text-xs text-[var(--muted)]">
            {form.bodyAr}
          </div>
          <div dir="ltr" className="mt-2 font-medium">
            {form.titleEn}
          </div>
          <div dir="ltr" className="text-xs text-[var(--muted)]">
            {form.bodyEn}
          </div>
        </div>
      </FormDialog>
    </>
  );
}

function hintFor(type: BroadcastInput['type'], t: (k: string) => string): string {
  return type === 'promo' ? t('notify.typePromoHint') : t('notify.typeSystemHint');
}
