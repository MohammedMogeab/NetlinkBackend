import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import {
  Button,
  Cell,
  Empty,
  ErrorNote,
  Field,
  Input,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  ShortId,
  statusTone,
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

export function Sites() {
  const { t, num } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const [operatorId, setOperatorId] = useState('');
  const [creating, setCreating] = useState(false);
  const [form, setForm] = useState({ operatorId: '', name: '', city: '', district: '' });

  const sites = useQuery({
    queryKey: ['sites', operatorId],
    queryFn: () => api.sites.list(operatorId || undefined),
  });

  const operators = useQuery({ queryKey: ['operators'], queryFn: () => api.operators.list() });

  const add = useMutation({
    mutationFn: ({ input, reason }: { input: Parameters<typeof api.sites.create>[0]; reason: string }) =>
      api.sites.create(input, reason),
    onSuccess: () => {
      void queries.invalidateQueries({ queryKey: ['sites'] });
      void queries.invalidateQueries({ queryKey: ['operators'] });
    },
  });

  return (
    <>
      <PageHeader
        title={t('sites.title')}
        subtitle={t('sites.subtitle')}
        action={
          can('sites.write') && (
            <Button variant="primary" compact onClick={() => setCreating(true)}>
              <Plus className="size-4" />
              {t('sites.new')}
            </Button>
          )
        }
      />

      <div className="mb-5">
        <Select
          className="h-11 w-72 text-caption"
          value={operatorId}
          onChange={(e) => setOperatorId(e.target.value)}
        >
          <option value="">{t('common.all')}</option>
          {operators.data?.operators.map((o) => (
            <option key={o.id} value={o.id}>
              {o.legalName}
            </option>
          ))}
        </Select>
      </div>

      {sites.isLoading && <Loading />}
      {sites.error && <ErrorNote error={sites.error} onRetry={() => void sites.refetch()} />}

      {sites.data &&
        (sites.data.sites.length === 0 ? (
          <Empty />
        ) : (
          <Table
            head={[
              t('sites.name'),
              t('sites.operator'),
              t('sites.city'),
              t('operators.status'),
              t('operators.routers'),
              '',
            ]}
          >
            {sites.data.sites.map((s) => (
              <Row key={s.id}>
                <Cell className="font-medium">{s.name}</Cell>
                <Cell className="text-ink-muted">{s.operatorName}</Cell>
                <Cell>
                  {s.city}
                  {s.district && <span className="text-ink-faint"> — {s.district}</span>}
                </Cell>
                <Cell>
                  <Pill tone={statusTone(s.status)}>{t(`status.${s.status}` as never)}</Pill>
                </Cell>
                <Cell className="tabular">{num(s.routers)}</Cell>
                <Cell>
                  <ShortId id={s.id} />
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('sites.new')}
        onSubmit={async (reason) => {
          await add.mutateAsync({
            input: {
              operatorId: form.operatorId,
              name: form.name,
              city: form.city,
              district: form.district || undefined,
            },
            reason,
          });
          setForm({ operatorId: '', name: '', city: '', district: '' });
        }}
      >
        <Field label={t('sites.operator')} required>
          <Select
            value={form.operatorId}
            onChange={(e) => setForm({ ...form, operatorId: e.target.value })}
            required
          >
            <option value="">—</option>
            {operators.data?.operators.map((o) => (
              <option key={o.id} value={o.id}>
                {o.legalName}
              </option>
            ))}
          </Select>
        </Field>

        <Field label={t('sites.name')} required>
          <Input
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
            required
          />
        </Field>

        <Field label={t('sites.city')} required>
          <Input
            value={form.city}
            onChange={(e) => setForm({ ...form, city: e.target.value })}
            required
          />
        </Field>

        <Field label={t('sites.district')}>
          <Input
            value={form.district}
            onChange={(e) => setForm({ ...form, district: e.target.value })}
          />
        </Field>
      </FormDialog>
    </>
  );
}
