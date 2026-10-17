import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus, Pencil, Coins, UserCog } from 'lucide-react';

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
import { OperatorLogin } from '../components/OperatorLogin';

export function Operators() {
  const { t, num, money } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<Operator | null>(null);
  const [pricing, setPricing] = useState<Operator | null>(null);
  const [login, setLogin] = useState<Operator | null>(null);

  const [create, setCreate] = useState({ legalName: '', rateMinorPerGb: '', rateFrom: '' });
  const [patch, setPatch] = useState({ legalName: '', status: '' });
  const [rate, setRate] = useState({ minorPerGb: '', effectiveFrom: '', note: '' });

  const operators = useQuery({ queryKey: ['operators'], queryFn: () => api.operators.list() });
  const done = () => void queries.invalidateQueries({ queryKey: ['operators'] });

  // Only fetched while the pricing dialog is open. The history is the answer to
  // a dispute, and nobody needs it on the list screen.
  const history = useQuery({
    queryKey: ['operator-rates', pricing?.id],
    queryFn: () => api.operators.rates(pricing!.id),
    enabled: pricing !== null,
  });

  const add = useMutation({
    mutationFn: ({
      input,
      reason,
    }: {
      input: { legalName: string; rateMinorPerGb?: number; rateFrom?: string };
      reason: string;
    }) => api.operators.create(input, reason),
    onSuccess: done,
  });

  const update = useMutation({
    mutationFn: ({ id, body, reason }: { id: string; body: Record<string, unknown>; reason: string }) =>
      api.operators.update(id, body, reason),
    onSuccess: done,
  });

  const setCost = useMutation({
    mutationFn: ({
      id,
      input,
      reason,
    }: {
      id: string;
      input: { minorPerGb: number; effectiveFrom?: string; note?: string };
      reason: string;
    }) => api.operators.setRate(id, input, reason),
    onSuccess: () => {
      done();
      void queries.invalidateQueries({ queryKey: ['operator-rates'] });
    },
  });

  return (
    <>
      <PageHeader
        title={t('operators.title')}
        subtitle={t('operators.subtitle')}
        action={
          can('operators.write') && (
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
              t('operators.rate'),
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
                  {/*
                    undefined is not zero. An operator with no agreed rate cannot
                    be invoiced at all, so it is said in words rather than shown
                    as a price of nothing.
                  */}
                  {o.rateMinorPerGb === undefined ? (
                    <span className="text-micro text-warning">{t('operators.rateNone')}</span>
                  ) : (
                    <span className="tabular">{money(o.rateMinorPerGb)} / GB</span>
                  )}
                </Cell>
                <Cell>
                  <Pill tone={statusTone(o.status)}>{t(`status.${o.status}` as never)}</Pill>
                </Cell>
                <Cell className="tabular">{num(o.sites)}</Cell>
                <Cell className="tabular">{num(o.routers)}</Cell>
                <Cell>
                  {can('operators.write') && (
                    <div className="flex gap-1">
                      <Button
                        variant="ghost"
                        compact
                        onClick={() => {
                          setPricing(o);
                          setRate({ minorPerGb: '', effectiveFrom: '', note: '' });
                        }}
                      >
                        <Coins className="size-3.5" />
                        {t('operators.rate')}
                      </Button>
                      <Button
                        variant="ghost"
                        compact
                        onClick={() => {
                          setEditing(o);
                          setPatch({ legalName: '', status: '' });
                        }}
                      >
                        <Pencil className="size-3.5" />
                        {t('operators.edit')}
                      </Button>
                      {/* The only way to grant the operator role, and the only
                          way back in for somebody who forgot their password
                          while there is no SMS provider. */}
                      <Button variant="ghost" compact onClick={() => setLogin(o)}>
                        <UserCog className="size-3.5" />
                        {t('contact.manage')}
                      </Button>
                    </div>
                  )}
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      {login && <OperatorLogin operator={login} onClose={() => setLogin(null)} />}

      <FormDialog
        open={creating}
        onOpenChange={setCreating}
        title={t('operators.new')}
        onSubmit={async (reason) => {
          const input: { legalName: string; rateMinorPerGb?: number; rateFrom?: string } = {
            legalName: create.legalName,
          };
          // Left out entirely when empty, rather than sent as 0. Zero is refused
          // by the server precisely because it is not a price, and an operator
          // created without one is a normal thing — the price is often agreed
          // after the paperwork.
          if (create.rateMinorPerGb !== '') {
            input.rateMinorPerGb = Number(create.rateMinorPerGb);
          }
          if (create.rateFrom !== '') {
            input.rateFrom = create.rateFrom;
          }

          await add.mutateAsync({ input, reason });
          setCreate({ legalName: '', rateMinorPerGb: '', rateFrom: '' });
        }}
      >
        <Field label={t('operators.legalName')} required>
          <Input
            value={create.legalName}
            onChange={(e) => setCreate({ ...create, legalName: e.target.value })}
            required
          />
        </Field>

        <Field label={t('operators.rate')} hint={t('operators.rateHint')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={create.rateMinorPerGb}
            onChange={(e) => setCreate({ ...create, rateMinorPerGb: e.target.value })}
          />
        </Field>

        <Field label={t('operators.rateFrom')} hint={t('operators.rateFromHint')}>
          <Input
            type="date"
            dir="ltr"
            value={create.rateFrom}
            onChange={(e) => setCreate({ ...create, rateFrom: e.target.value })}
          />
        </Field>
      </FormDialog>

      {/*
        The cost per GB has its own dialog, not a field on the edit form. It
        applies from a date and older ones are kept, so changing it is a new
        record rather than an edit — and mixing it into a form that also renames
        the operator invites changing a price by accident.
      */}
      <FormDialog
        open={pricing !== null}
        onOpenChange={(open) => !open && setPricing(null)}
        title={`${t('operators.setRate')} — ${pricing?.legalName ?? ''}`}
        submitLabel={t('common.save')}
        onSubmit={async (reason) => {
          if (!pricing) return;

          const minorPerGb = Number(rate.minorPerGb);
          if (!minorPerGb || minorPerGb <= 0) {
            throw new Error(t('operators.rateHint'));
          }

          await setCost.mutateAsync({
            id: pricing.id,
            input: {
              minorPerGb,
              effectiveFrom: rate.effectiveFrom || undefined,
              note: rate.note || undefined,
            },
            reason,
          });
          setPricing(null);
        }}
      >
        <Field
          label={t('operators.rate')}
          hint={
            pricing?.rateMinorPerGb === undefined
              ? t('operators.rateHint')
              : `${t('operators.rateHint')} — ${money(pricing.rateMinorPerGb)} / GB`
          }
          required
        >
          <Input
            dir="ltr"
            inputMode="numeric"
            value={rate.minorPerGb}
            onChange={(e) => setRate({ ...rate, minorPerGb: e.target.value })}
            required
          />
        </Field>

        <Field
          label={t('operators.rateFrom')}
          hint={t('operators.rateFromHint')}
          warning={t('operators.rateChangeNote')}
        >
          <Input
            type="date"
            dir="ltr"
            value={rate.effectiveFrom}
            onChange={(e) => setRate({ ...rate, effectiveFrom: e.target.value })}
          />
        </Field>

        <Field label={t('operators.rateNote')}>
          <Input value={rate.note} onChange={(e) => setRate({ ...rate, note: e.target.value })} />
        </Field>

        {history.data && history.data.rates.length > 0 && (
          <div className="mt-2">
            <div className="mb-1 text-micro text-ink-faint">{t('operators.rateHistory')}</div>
            <ul className="space-y-0.5">
              {history.data.rates.map((r) => (
                <li key={r.id} className="flex justify-between text-micro">
                  <span dir="ltr" className="tabular">
                    {r.effectiveFrom}
                  </span>
                  <span className="tabular">
                    {money(r.minorPerGb, r.currency)} / GB
                  </span>
                </li>
              ))}
            </ul>
          </div>
        )}
      </FormDialog>

      <FormDialog
        open={editing !== null}
        onOpenChange={(open) => !open && setEditing(null)}
        title={editing?.legalName ?? ''}
        submitLabel={t('common.save')}
        onSubmit={async (reason) => {
          if (!editing) return;

          // Only what was actually changed. Sending every field would overwrite
          // the one the person did not mean to touch.
          const body: Record<string, unknown> = {};
          if (patch.legalName) body.legalName = patch.legalName;
          if (patch.status) body.status = patch.status;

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
