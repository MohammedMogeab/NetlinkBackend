import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus, Pencil } from 'lucide-react';

import { api, type Operator } from '../lib/api';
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

/** Basis points shown as a percentage, because 1500 means nothing to read. */
function share(bps: number): string {
  return `${(bps / 100).toFixed(bps % 100 === 0 ? 0 : 2)}%`;
}

export function Operators() {
  const { t, num } = useI18n();
  const { isAdmin } = useAuth();
  const queries = useQueryClient();

  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Operator | null>(null);

  const [create, setCreate] = useState({ legalName: '', revenueShareBps: '0' });
  const [patch, setPatch] = useState({ legalName: '', revenueShareBps: '', status: '' });

  const operators = useQuery({ queryKey: ['operators'], queryFn: () => api.operators.list() });
  const done = () => void queries.invalidateQueries({ queryKey: ['operators'] });

  const add = useMutation({
    mutationFn: ({ input, reason }: { input: { legalName: string; revenueShareBps: number }; reason: string }) =>
      api.operators.create(input, reason),
    onSuccess: done,
  });

  const update = useMutation({
    mutationFn: ({ id, body, reason }: { id: string; body: Record<string, unknown>; reason: string }) =>
      api.operators.update(id, body, reason),
    onSuccess: done,
  });

  return (
    <>
      <PageHeader
        title={t('operators.title')}
        subtitle={t('operators.subtitle')}
        action={
          isAdmin && (
            <Button variant="primary" compact onClick={() => setCreating(true)}>
              <Plus className="size-4" />
              {t('operators.new')}
            </Button>
          )
        }
      />

      {operators.isLoading && <Loading />}
      {operators.error && (
        <ErrorNote error={operators.error} onRetry={() => void operators.refetch()} />
      )}

      {operators.data &&
        (operators.data.operators.length === 0 ? (
          <Empty />
        ) : (
          <Table
            head={[
              t('operators.legalName'),
              t('operators.share'),
              t('operators.status'),
              t('operators.sites'),
              t('operators.routers'),
              '',
            ]}
          >
            {operators.data.operators.map((o) => (
              <Row key={o.id}>
                <Cell>
                  <div className="font-medium">{o.legalName}</div>
                  <ShortId id={o.id} />
                </Cell>
                <Cell>
                  <span className="tabular">{share(o.revenueShareBps)}</span>
                  <span className="ms-2 text-micro text-ink-faint">
                    {num(o.revenueShareBps)} bps
                  </span>
                </Cell>
                <Cell>
                  <Pill tone={statusTone(o.status)}>{t(`status.${o.status}` as never)}</Pill>
                </Cell>
                <Cell className="tabular">{num(o.sites)}</Cell>
                <Cell className="tabular">{num(o.routers)}</Cell>
                <Cell>
                  {isAdmin && (
                    <Button
                      variant="ghost"
                      compact
                      onClick={() => {
                        setEditing(o);
                        setPatch({ legalName: '', revenueShareBps: '', status: '' });
                      }}
                    >
                      <Pencil className="size-3.5" />
                      {t('operators.edit')}
                    </Button>
                  )}
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('operators.new')}
        onSubmit={async (reason) => {
          await add.mutateAsync({
            input: {
              legalName: create.legalName,
              revenueShareBps: Number(create.revenueShareBps || 0),
            },
            reason,
          });
          setCreate({ legalName: '', revenueShareBps: '0' });
        }}
      >
        <Field label={t('operators.legalName')} required>
          <Input
            value={create.legalName}
            onChange={(e) => setCreate({ ...create, legalName: e.target.value })}
            required
          />
        </Field>

        <Field label={t('operators.share')} hint={t('operators.shareHint')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={create.revenueShareBps}
            onChange={(e) => setCreate({ ...create, revenueShareBps: e.target.value })}
          />
        </Field>
      </FormDialog>

      <FormDialog
        open={editing !== null}
        onOpenChange={(open) => !open && setEditing(null)}
        title={editing?.legalName ?? ''}
        submitLabel={t('common.save')}
        onSubmit={async (reason) => {
          if (!editing) return;

          // Only what was actually changed. Sending every field would overwrite
          // the two the person did not mean to touch — and one of them decides
          // a payout.
          const body: Record<string, unknown> = {};
          if (patch.legalName) body.legalName = patch.legalName;
          if (patch.status) body.status = patch.status;
          if (patch.revenueShareBps !== '') body.revenueShareBps = Number(patch.revenueShareBps);

          if (Object.keys(body).length === 0) {
            throw new Error(t('common.none'));
          }
          await update.mutateAsync({ id: editing.id, body, reason });
          setEditing(null);
        }}
      >
        <Field label={t('operators.legalName')} hint={editing?.legalName}>
          <Input
            value={patch.legalName}
            onChange={(e) => setPatch({ ...patch, legalName: e.target.value })}
          />
        </Field>

        <Field
          label={t('operators.share')}
          hint={editing ? `${t('operators.shareHint')} — ${share(editing.revenueShareBps)}` : ''}
        >
          <Input
            dir="ltr"
            inputMode="numeric"
            value={patch.revenueShareBps}
            onChange={(e) => setPatch({ ...patch, revenueShareBps: e.target.value })}
          />
        </Field>

        <Field label={t('operators.status')} warning={t('operators.suspendNote')}>
          <Select value={patch.status} onChange={(e) => setPatch({ ...patch, status: e.target.value })}>
            <option value="">—</option>
            <option value="pending">{t('status.pending')}</option>
            <option value="active">{t('status.active')}</option>
            <option value="suspended">{t('status.suspended')}</option>
            <option value="ended">{t('status.ended')}</option>
          </Select>
        </Field>
      </FormDialog>
    </>
  );
}
