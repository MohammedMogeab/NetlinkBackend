import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { KeyRound, UserPlus } from 'lucide-react';

import { api, type Operator } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Button, Field, Input, Loading, Pill } from '../components/ui';
import { FormDialog } from '../components/FormDialog';

// The one login that may read an operator's statements.
//
// ─── Why this screen has to exist ────────────────────────────────────────
//
// The API for it shipped before any UI did, which meant two things the runbook
// told the team to do were impossible:
//
//   * create a login for an operator added directly, rather than through the
//     public form — so an operator you already knew could never sign in
//   * reset a forgotten password, which is the ONLY way back in while there
//     is no SMS provider
//
// Approving a web application created a login as a side effect, so the gap was
// invisible as long as every operator arrived through the form.
//
// ─── What pressing these buttons actually does ───────────────────────────
//
// This is the only path to the 'operator' role. Registration hard-codes
// 'customer' and SetUserRole cannot reach it, so what is granted here is the
// whole of an operator's access to what we owe them. Admin only, and every
// press is in the audit log.

export function OperatorLogin({
  operator,
  onClose,
}: {
  operator: Operator;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const queries = useQueryClient();

  const contact = useQuery({
    queryKey: ['operator-contact', operator.id],
    queryFn: () => api.operatorContacts.get(operator.id),
  });

  // Which form is open. Null means we are showing who the contact is.
  const [mode, setMode] = useState<'create' | 'replace' | 'password' | null>(null);
  const [form, setForm] = useState({ fullName: '', phone: '+967', password: '' });

  const existing = contact.data?.contact ?? null;
  const done = () => {
    void queries.invalidateQueries({ queryKey: ['operator-contact', operator.id] });
    setForm({ fullName: '', phone: '+967', password: '' });
    setMode(null);
  };

  if (mode === null) {
    return (
      <FormDialog
        open
        onOpenChange={(v) => !v && onClose()}
        title={t('contact.title')}
        description={operator.legalName}
        submitLabel={t('common.close')}
        askReason={false}
        onSubmit={async () => onClose()}
      >
        {contact.isPending && <Loading />}

        {!contact.isPending && existing === null && (
          <>
            {/* Not an error. Most operators have no login until somebody
                decides they should, and the screen says which state it is in
                rather than showing an empty row. */}
            <p className="text-caption leading-relaxed text-ink-muted">
              {t('contact.none')}
            </p>
            <Button variant="primary" compact onClick={() => setMode('create')}>
              <UserPlus className="size-3.5" />
              {t('contact.create')}
            </Button>
          </>
        )}

        {existing && (
          <>
            <div className="rounded-sm border border-[var(--border-medium)] bg-raised p-4">
              <div className="font-medium text-ink">{existing.fullName}</div>
              {/* dir=ltr so "+967…" keeps its plus on the left in Arabic. */}
              <div dir="ltr" className="mt-1 text-start text-micro tabular text-ink-muted">
                {existing.phone}
              </div>
              <div className="mt-2 flex items-center gap-2">
                <Pill tone={existing.status === 'active' ? 'success' : 'warning'}>
                  {existing.status}
                </Pill>
                <span className="text-micro text-ink-faint">{t('contact.isUsername')}</span>
              </div>
            </div>

            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" compact onClick={() => setMode('password')}>
                <KeyRound className="size-3.5" />
                {t('contact.reset')}
              </Button>
              <Button variant="ghost" compact onClick={() => setMode('replace')}>
                <UserPlus className="size-3.5" />
                {t('contact.replace')}
              </Button>
            </div>

            <p className="text-micro leading-relaxed text-ink-faint">{t('contact.replaceHelp')}</p>
          </>
        )}
      </FormDialog>
    );
  }

  if (mode === 'password') {
    return (
      <FormDialog
        open
        onOpenChange={(v) => !v && setMode(null)}
        title={t('contact.reset')}
        description={t('contact.resetBody')}
        submitLabel={t('contact.reset')}
        onSubmit={async (reason) => {
          await api.operatorContacts.resetPassword(operator.id, form.password, reason);
          done();
        }}
      >
        <Field label={t('contact.newPassword')} hint={t('contact.passwordHint')} required>
          <Input
            dir="ltr"
            minLength={8}
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
            required
          />
        </Field>
      </FormDialog>
    );
  }

  const replacing = mode === 'replace';

  return (
    <FormDialog
      open
      onOpenChange={(v) => !v && setMode(null)}
      title={replacing ? t('contact.replace') : t('contact.create')}
      description={replacing ? t('contact.replaceBody') : t('contact.createBody')}
      submitLabel={replacing ? t('contact.replace') : t('contact.create')}
      onSubmit={async (reason) => {
        const body = {
          fullName: form.fullName.trim(),
          phone: form.phone.trim(),
          password: form.password,
        };
        if (replacing) await api.operatorContacts.replace(operator.id, body, reason);
        else await api.operatorContacts.create(operator.id, body, reason);
        done();
      }}
    >
      <Field label={t('contact.name')} required>
        <Input
          value={form.fullName}
          onChange={(e) => setForm({ ...form, fullName: e.target.value })}
          required
        />
      </Field>

      <Field label={t('contact.phone')} hint={t('contact.phoneHint')} required>
        <Input
          dir="ltr"
          value={form.phone}
          onChange={(e) => setForm({ ...form, phone: e.target.value })}
          required
        />
      </Field>

      <Field label={t('contact.password')} hint={t('contact.passwordHint')} required>
        <Input
          dir="ltr"
          minLength={8}
          value={form.password}
          onChange={(e) => setForm({ ...form, password: e.target.value })}
          required
        />
      </Field>

      {replacing && (
        <p className="rounded-sm bg-[var(--tint-warning)] p-3 text-micro leading-relaxed text-warning">
          {t('contact.replaceWarning')}
        </p>
      )}
    </FormDialog>
  );
}
