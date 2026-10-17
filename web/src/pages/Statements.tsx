import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Calculator, Check, FileWarning } from 'lucide-react';

import { api, type Operator, type Statement } from '../lib/api';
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
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

/** GB of 10^9 bytes, which is the unit we bill in. Never 2^30. */
function gb(bytes: number): string {
  return (bytes / 1e9).toFixed(3);
}

/** The month just finished, as YYYY-MM. The one worth a statement. */
function lastMonth(): string {
  const now = new Date();
  const d = new Date(now.getFullYear(), now.getMonth() - 1, 1);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`;
}

// Deliberately not the shared statusTone: 'issued' means "we owe this and have
// not paid it", which is a warning here and would fall through to neutral there.
function paymentTone(status?: string): 'success' | 'warning' | 'danger' | 'neutral' {
  if (status === 'paid') return 'success';
  if (status === 'disputed') return 'danger';
  if (status === 'issued') return 'warning';
  return 'neutral';
}

export function Statements() {
  const { t, money } = useI18n();
  const { can } = useAuth();

  // statements.write, not the admin role. Issuing a statement moved off
  // admin in this change, so gating the button on isAdmin would hide it
  // from exactly the person an admin granted the key to.
  const mayWrite = can('statements.write');
  const queries = useQueryClient();

  const [checking, setChecking] = useState(false);
  const [check, setCheck] = useState({ operatorId: '', period: lastMonth() });
  const [preview, setPreview] = useState<Statement | null>(null);
  const [opening, setOpening] = useState<string | null>(null);

  const statements = useQuery({
    queryKey: ['statements'],
    queryFn: () => api.statements.list(),
  });

  const operators = useQuery({
    queryKey: ['operators'],
    queryFn: () => api.operators.list(),
  });

  // Only while a statement is open. The breakdown is hundreds of rows and the
  // list does not carry it.
  const full = useQuery({
    queryKey: ['statement', opening],
    queryFn: () => api.statements.get(opening!),
    enabled: opening !== null,
  });

  const done = () => {
    void queries.invalidateQueries({ queryKey: ['statements'] });
    void queries.invalidateQueries({ queryKey: ['statement'] });
  };

  const issue = useMutation({
    mutationFn: ({ operatorId, period, reason }: { operatorId: string; period: string; reason: string }) =>
      api.statements.issue(operatorId, { period }, reason),
    onSuccess: done,
  });

  const setStatus = useMutation({
    mutationFn: ({
      id,
      status,
      reason,
    }: {
      id: string;
      status: 'issued' | 'disputed' | 'paid';
      reason: string;
    }) => api.statements.setStatus(id, status, reason),
    onSuccess: done,
  });

  const open = full.data ?? null;

  return (
    <>
      <PageHeader
        title={t('statements.title')}
        subtitle={t('statements.subtitle')}
        action={
          <Button
            variant="primary"
            compact
            onClick={() => {
              setPreview(null);
              setCheck({ operatorId: '', period: lastMonth() });
              setChecking(true);
            }}
          >
            <Calculator className="size-4" />
            {t('statements.preview')}
          </Button>
        }
      />

      <p className="mb-4 text-micro text-ink-faint">{t('statements.whenToRun')}</p>

      {statements.isLoading && <Loading />}
      {statements.error && (
        <ErrorNote error={statements.error} onRetry={() => void statements.refetch()} />
      )}

      {statements.data &&
        (statements.data.statements.length === 0 ? (
          <Empty />
        ) : (
          <Table
            head={[
              t('statements.period'),
              t('statements.operator'),
              t('statements.billed'),
              t('statements.amount'),
              t('statements.status'),
              '',
            ]}
          >
            {statements.data.statements.map((s) => (
              <Row key={s.id}>
                <Cell className="tabular">
                  <span dir="ltr">{s.period}</span>
                </Cell>
                <Cell className="font-medium">{s.operatorName}</Cell>
                <Cell className="tabular">{gb(s.totalBytes)} GB</Cell>
                <Cell className="tabular">
                  {money(s.amountMinor, s.currency)}
                  {s.unattributedBytes > 0 && (
                    <FileWarning
                      className="ms-1 inline size-3.5 text-warning"
                      aria-label={t('statements.unattributed')}
                    />
                  )}
                </Cell>
                <Cell>
                  <Pill tone={paymentTone(s.status)}>{s.status}</Pill>
                </Cell>
                <Cell>
                  <Button variant="ghost" compact onClick={() => setOpening(s.id ?? null)}>
                    {t('common.view')}
                  </Button>
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      {/* ─── Check a month, then issue it ───────────────────────────────── */}
      <FormDialog
        open={checking}
        onOpenChange={(o) => {
          setChecking(o);
          if (!o) setPreview(null);
        }}
        title={t('statements.preview')}
        submitLabel={preview && mayWrite ? t('statements.issue') : t('common.view')}
        onSubmit={async (reason) => {
          if (!check.operatorId) throw new Error(t('statements.operator'));

          // Two steps on purpose. The first press works the number out and
          // shows it; only the second freezes it. Issuing straight from a form
          // nobody has read is how a wrong month gets paid.
          if (!preview) {
            const got = await api.statements.preview(check.operatorId, check.period);
            setPreview(got);
            throw new Error(t('statements.previewNote'));
          }

          await issue.mutateAsync({
            operatorId: check.operatorId,
            period: check.period,
            reason,
          });
          setChecking(false);
          setPreview(null);
        }}
      >
        <Field label={t('statements.operator')} required>
          <Select
            value={check.operatorId}
            onChange={(e) => {
              setPreview(null);
              setCheck({ ...check, operatorId: e.target.value });
            }}
            required
          >
            <option value="">—</option>
            {operators.data?.operators.map((o: Operator) => (
              <option key={o.id} value={o.id}>
                {o.legalName}
                {o.rateMinorPerGb === undefined ? ` — ${t('operators.rateNone')}` : ''}
              </option>
            ))}
          </Select>
        </Field>

        <Field label={t('statements.period')} hint={t('statements.previewNote')}>
          <Input
            dir="ltr"
            placeholder="2026-09"
            value={check.period}
            onChange={(e) => {
              setPreview(null);
              setCheck({ ...check, period: e.target.value });
            }}
          />
        </Field>

        {preview && (
          <div className="mt-2 space-y-1 rounded-sm bg-elevated p-3 text-micro">
            <div className="flex justify-between">
              <span>{t('statements.billed')}</span>
              <span className="tabular">{gb(preview.totalBytes)} GB</span>
            </div>
            <div className="flex justify-between font-medium">
              <span>{t('statements.amount')}</span>
              <span className="tabular">
                {money(preview.amountMinor, preview.currency)}
              </span>
            </div>
            <div className="flex justify-between text-ink-faint">
              <span>{t('statements.covers')}</span>
              <span className="tabular" dir="ltr">
                {preview.periodStart} → {preview.periodEnd}
              </span>
            </div>
            {preview.unattributedBytes > 0 && (
              <div className="mt-2 text-warning">
                {t('statements.unattributed')}: {gb(preview.unattributedBytes)} GB
                <div className="mt-1 text-ink-faint">{t('statements.unattributedNote')}</div>
              </div>
            )}
            {mayWrite && (
              <div className="mt-2 text-warning">{t('statements.issueWarning')}</div>
            )}
          </div>
        )}
      </FormDialog>

      {/* ─── One statement, with its breakdown ──────────────────────────── */}
      <FormDialog
        open={opening !== null}
        onOpenChange={(o) => !o && setOpening(null)}
        title={open ? `${open.operatorName} — ${open.period}` : ''}
        submitLabel={t('common.close')}
        onSubmit={async () => setOpening(null)}
      >
        {full.isLoading && <Loading />}
        {open && (
          <div className="space-y-3">
            <div className="space-y-1 text-micro">
              <div className="flex justify-between">
                <span>{t('statements.billed')}</span>
                <span className="tabular">{gb(open.totalBytes)} GB</span>
              </div>
              <div className="flex justify-between font-medium">
                <span>{t('statements.amount')}</span>
                <span className="tabular">{money(open.amountMinor, open.currency)}</span>
              </div>
              <div className="flex justify-between text-ink-faint">
                <span>{t('statements.covers')}</span>
                <span className="tabular" dir="ltr">
                  {open.periodStart} → {open.periodEnd}
                </span>
              </div>
              <div className="text-ink-faint">{t('statements.coversHint')}</div>
              {open.note && (
                <div className="flex justify-between">
                  <span>{t('statements.note')}</span>
                  <span>{open.note}</span>
                </div>
              )}
            </div>

            {open.unattributedBytes > 0 && (
              <div className="rounded-sm bg-[var(--tint-warning)] p-3 text-micro text-warning">
                {t('statements.unattributed')}: {gb(open.unattributedBytes)} GB
                <div className="mt-1">{t('statements.unattributedNote')}</div>
              </div>
            )}

            {mayWrite && open.id && open.status !== 'paid' && (
              <div className="flex gap-2">
                <Button
                  variant="primary"
                  compact
                  onClick={() =>
                    void setStatus.mutateAsync({
                      id: open.id!,
                      status: 'paid',
                      reason: 'marked paid from the dashboard',
                    })
                  }
                >
                  <Check className="size-3.5" />
                  {t('statements.markPaid')}
                </Button>
                {open.status !== 'disputed' && (
                  <Button
                    variant="ghost"
                    compact
                    onClick={() =>
                      void setStatus.mutateAsync({
                        id: open.id!,
                        status: 'disputed',
                        reason: 'the operator disagrees',
                      })
                    }
                  >
                    {t('statements.markDisputed')}
                  </Button>
                )}
              </div>
            )}
            {mayWrite && <p className="text-micro text-ink-faint">{t('statements.disputeNote')}</p>}

            {open.lines && open.lines.length > 0 && (
              <div>
                <div className="mb-1 text-micro text-ink-faint">
                  {t('statements.breakdown')}
                </div>
                <Table
                  head={[
                    t('statements.day'),
                    t('statements.router'),
                    'GB',
                    t('statements.perGb'),
                    t('statements.amount'),
                  ]}
                >
                  {open.lines.map((l, i) => (
                    <Row key={`${l.day}-${l.routerId}-${i}`}>
                      <Cell className="tabular">
                        <span dir="ltr">{l.day}</span>
                      </Cell>
                      <Cell>{l.routerName}</Cell>
                      <Cell className="tabular">{gb(l.inBytes + l.outBytes)}</Cell>
                      <Cell className="tabular">{money(l.minorPerGb)}</Cell>
                      <Cell className="tabular">{money(l.amountMinor)}</Cell>
                    </Row>
                  ))}
                </Table>
              </div>
            )}
          </div>
        )}
      </FormDialog>
    </>
  );
}
