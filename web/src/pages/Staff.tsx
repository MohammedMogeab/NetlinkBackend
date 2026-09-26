import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { Plus, Check } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  ShortId,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

/**
 * Creating logins.
 *
 * There is no list here, and that is not an oversight: the API has no endpoint
 * that returns team members. GET /v1/admin/staff does not exist — only POST. So
 * this page can create an account and cannot show you the ones that exist.
 *
 * Said plainly on the page rather than left as a confusing blank, because "where
 * is the list" is the first thing anybody will ask.
 */
export function Staff() {
  const { t } = useI18n();

  const [creating, setCreating] = useState(false);
  const [made, setMade] = useState<{ id: string; role: string; name: string } | null>(null);
  const [form, setForm] = useState({
    fullName: '',
    phone: '',
    password: '',
    role: 'staff' as 'staff' | 'admin',
  });

  const add = useMutation({
    mutationFn: ({ input, reason }: { input: Parameters<typeof api.staff.create>[0]; reason: string }) =>
      api.staff.create(input, reason),
    onSuccess: (result, vars) => {
      setMade({ id: result.id, role: result.role, name: vars.input.fullName });
    },
  });

  return (
    <>
      <PageHeader
        title={t('staff.title')}
        subtitle={t('staff.subtitle')}
        action={
          <Button variant="primary" compact onClick={() => setCreating(true)}>
            <Plus className="size-4" />
            {t('staff.new')}
          </Button>
        }
      />

      <Card className="mb-6">
        <h2 className="mb-3 text-h3 font-semibold">{t('staff.roleNote')}</h2>
        <dl className="space-y-3 text-caption">
          <div className="flex gap-4">
            <dt className="w-20 shrink-0 font-medium text-flame">{t('role.staff')}</dt>
            <dd className="text-ink-muted">
              {t('nav.sites')} · {t('nav.routers')} · {t('nav.operators')} ({t('common.search')})
            </dd>
          </div>
          <div className="flex gap-4">
            <dt className="w-20 shrink-0 font-medium text-flame">{t('role.admin')}</dt>
            <dd className="text-ink-muted">
              {t('nav.operators')} · {t('nav.packages')} · {t('nav.staff')} · {t('nav.audit')}
            </dd>
          </div>
        </dl>
      </Card>

      {made && (
        <Card className="mb-6 border-success/30 bg-[var(--tint-success)]">
          <div className="flex items-start gap-3">
            <Check className="mt-0.5 size-5 shrink-0 text-success" />
            <div>
              <p className="text-caption font-medium text-ink">
                {made.name} — {made.role === 'admin' ? t('role.admin') : t('role.staff')}
              </p>
              <p className="mt-1 text-micro text-ink-muted">{t('staff.passwordNote')}</p>
              <div className="mt-2">
                <ShortId id={made.id} />
              </div>
            </div>
          </div>
        </Card>
      )}

      {/* Why there is no table below. */}
      <Card>
        <p className="text-caption text-ink-muted">
          {t('common.none')} — the API has no endpoint that lists team accounts, only one that
          creates them. Until it does, the audit log is where to see who was given access:{' '}
          <code className="text-micro text-flame">staff.created</code>.
        </p>
      </Card>

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('staff.new')}
        description={t('staff.passwordNote')}
        onSubmit={async (reason) => {
          await add.mutateAsync({ input: form, reason });
          setForm({ fullName: '', phone: '', password: '', role: 'staff' });
        }}
      >
        <Field label={t('staff.fullName')} required>
          <Input
            value={form.fullName}
            onChange={(e) => setForm({ ...form, fullName: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.phone')} required>
          <Input
            dir="ltr"
            type="tel"
            placeholder="+967771234567"
            value={form.phone}
            onChange={(e) => setForm({ ...form, phone: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.password')} required>
          <Input
            dir="ltr"
            type="password"
            autoComplete="new-password"
            value={form.password}
            onChange={(e) => setForm({ ...form, password: e.target.value })}
            required
          />
        </Field>

        <Field label={t('staff.role')} hint={t('staff.roleNote')} required>
          <Select
            value={form.role}
            onChange={(e) => setForm({ ...form, role: e.target.value as 'staff' | 'admin' })}
          >
            <option value="staff">{t('role.staff')}</option>
            <option value="admin">{t('role.admin')}</option>
          </Select>
        </Field>
      </FormDialog>
    </>
  );
}
