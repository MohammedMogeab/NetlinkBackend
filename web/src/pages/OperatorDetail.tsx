import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';

import { api, type Money } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import {
  Card,
  Cell,
  Empty,
  ErrorNote,
  Loading,
  PageHeader,
  Row,
  Select,
  Table,
} from '../components/ui';
import { Meter } from '../components/Chart';

/**
 * One operator: what they served, when, from which router, and to whom.
 *
 * ─── Why this is not the operator's own portal screen ────────────────────
 *
 * It reads the same four queries — the admin route builds a Scope by operator
 * id where the portal builds one from whoever is signed in — but it answers a
 * different question. The operator's screen asks "what am I owed". This one
 * asks "what is this costing us, and who is driving it", which is why it has
 * a customers table the portal will never have.
 */
export function OperatorDetail() {
  const { t, num, money } = useI18n();
  const { can } = useAuth();
  const { id = '' } = useParams();
  const [month, setMonth] = useState(thisMonth());

  const operator = useQuery({
    queryKey: ['operator', id],
    queryFn: () => api.operators.get(id),
    enabled: Boolean(id),
  });

  const usage = useQuery({
    queryKey: ['operator-usage', id, month],
    queryFn: () => api.operators.usage(id, month),
    enabled: Boolean(id),
  });

  // Only for somebody allowed to see what customers cost. The rest of the
  // page is operators.read; this table is the one that names people.
  const customers = useQuery({
    queryKey: ['operator-customers', id, month],
    queryFn: () => api.operators.customers(id, month),
    enabled: Boolean(id) && can('users.read'),
  });

  if (operator.isPending) return <Loading />;
  if (operator.error) {
    return <ErrorNote error={operator.error} onRetry={() => void operator.refetch()} />;
  }

  const op = operator.data;

  return (
    <>
      <PageHeader
        title={op.legalName}
        subtitle={t('opdetail.subtitle')}
        action={
          <Select value={month} onChange={(e) => setMonth(e.target.value)}>
            {recentMonths().map((m) => (
              <option key={m} value={m}>
                {m}
              </option>
            ))}
          </Select>
        }
      />

      <div className="mb-6 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Figure label={t('finance.data')} value={gb(usage.data?.bytes ?? 0)} />
        <Figure
          label={t('finance.cost')}
          value={show(money, usage.data?.cost)}
        />
        {/*
          "per GB", not finance.perGb — which reads "across every operator"
          and belongs to the BLENDED cost on the finance screen. Under one
          operator's own price that sentence is simply false: 20,000 is what
          الشائف charges, not an average of anything.
        */}
        <Figure
          label={t('finance.rate')}
          value={
            op.rateMinorPerGb === undefined || op.rateMinorPerGb === null
              ? t('operators.rateNone')
              : money(op.rateMinorPerGb)
          }
          note={t('opdetail.perGb')}
        />
        <Figure label={t('opdetail.routers')} value={num(op.routers)} />
      </div>

      {usage.error && <ErrorNote error={usage.error} onRetry={() => void usage.refetch()} />}
      {usage.isPending && <Loading />}

      {usage.data && (
        <>
          {/* ─── When the shop is busy ─────────────────────────────── */}
          <Card className="mb-6">
            <h2 className="mb-1 text-h3 font-semibold">{t('opdetail.byHour')}</h2>
            <p className="mb-4 text-micro text-ink-muted">{t('opdetail.byHourNote')}</p>
            <HourProfile hours={usage.data.hours} />
          </Card>

          {/* ─── Day by day ────────────────────────────────────────── */}
          <Card className="mb-6">
            <h2 className="mb-4 text-h3 font-semibold">{t('finance.byDay')}</h2>
            {usage.data.days.length === 0 ? (
              <Empty>{t('finance.nothing')}</Empty>
            ) : (
              <DayList days={usage.data.days} />
            )}
          </Card>

          {/* ─── Which routers ─────────────────────────────────────── */}
          <h2 className="mb-3 text-h3 font-semibold">{t('opdetail.byRouter')}</h2>
          {usage.data.routers.length === 0 ? (
            <div className="mb-6">
              <Empty>{t('finance.nothing')}</Empty>
            </div>
          ) : (
            <div className="mb-6">
              <Table
                head={[
                  t('opdetail.router'),
                  t('opdetail.site'),
                  t('finance.data'),
                  t('finance.customers'),
                ]}
              >
                {usage.data.routers.map((r) => (
                  <Row key={r.id}>
                    <Cell>
                      <div className="font-medium">{r.name}</div>
                    </Cell>
                    <Cell>
                      <div>{r.site}</div>
                      <div className="text-micro text-ink-muted">{r.city}</div>
                    </Cell>
                    <Cell>{gb(r.bytes)}</Cell>
                    <Cell>{num(r.cards)}</Cell>
                  </Row>
                ))}
              </Table>
            </div>
          )}
        </>
      )}

      {/* ─── Who drove the bill ──────────────────────────────────────── */}
      {can('users.read') && (
        <>
          <h2 className="mb-1 text-h3 font-semibold">{t('opdetail.whoUsed')}</h2>
          <p className="mb-3 text-micro text-ink-muted">{t('opdetail.whoUsedNote')}</p>

          {customers.isPending ? (
            <Loading />
          ) : customers.error ? (
            <ErrorNote error={customers.error} />
          ) : customers.data.length === 0 ? (
            <Empty>{t('finance.nothing')}</Empty>
          ) : (
            <Table
              head={[
                t('customers.name'),
                t('customers.codes'),
                t('finance.data'),
                t('finance.cost'),
              ]}
            >
              {customers.data.map((c) => (
                <Row key={c.userId}>
                  <Cell>
                    <div className="font-medium">{c.fullName}</div>
                    {/* dir=ltr: a phone number is an identifier, and Arabic
                        would show a different string from the one it was
                        typed as. */}
                    <div dir="ltr" className="text-micro text-ink-muted">
                      {c.phone}
                    </div>
                  </Cell>
                  <Cell>{num(c.cards)}</Cell>
                  <Cell>{gb(c.bytes)}</Cell>
                  <Cell>{show(money, c.cost)}</Cell>
                </Row>
              ))}
            </Table>
          )}
        </>
      )}
    </>
  );
}

/**
 * Twenty-four bars, one per hour, in Asia/Aden.
 *
 * The shape of a day tells you more about a shop than any total: a café peaks
 * at lunch, a residential site peaks at nine in the evening, and a site that
 * is flat all night is usually one router serving somebody's home.
 */
function HourProfile({ hours }: { hours: { hour: number; bytes: number }[] }) {
  const max = Math.max(1, ...hours.map((h) => h.bytes));

  /*
    The bars and the labels are SEPARATE rows, and that is the whole trick.

    The first version nested each bar inside a flex column that also held its
    label. A percentage height needs a parent with a DEFINITE height to
    resolve against, and that column's height was auto — so every bar computed
    to nothing and the chart rendered completely empty, with only the hour
    numbers underneath. It looked exactly like an operator with no traffic.

    Here the bar is a direct child of a row with a fixed height, so the
    percentage has something real to be a percentage of.
  */
  return (
    // dir=ltr: hours run 0→23 like a number line, and Arabic does not mirror
    // numbers. The same reasoning as the date axis in Chart.tsx.
    <div dir="ltr">
      <div className="flex h-24 items-end gap-0.5">
        {hours.map((h) => (
          <div
            key={h.hour}
            className="flex-1 rounded-t-xs bg-flame"
            // A floor of 2%, so an hour with a little traffic is visibly
            // different from an hour with none at all.
            style={{ height: h.bytes > 0 ? `${Math.max(2, (h.bytes / max) * 100)}%` : '1px' }}
            title={`${String(h.hour).padStart(2, '0')}:00 — ${gb(h.bytes)}`}
          />
        ))}
      </div>

      <div className="mt-1 flex gap-0.5">
        {hours.map((h) => (
          <div key={h.hour} className="flex-1 text-center text-micro text-ink-faint">
            {h.hour % 6 === 0 ? h.hour : ''}
          </div>
        ))}
      </div>
    </div>
  );
}

/** Days as rows with a proportion bar, rather than another chart. */
function DayList({ days }: { days: { day: string; bytes: number; cards: number }[] }) {
  const { num } = useI18n();
  const max = Math.max(1, ...days.map((d) => d.bytes));

  return (
    <div className="space-y-2">
      {days.map((d) => (
        <div key={d.day} className="flex items-center gap-3 text-caption">
          <span dir="ltr" className="w-24 shrink-0 text-micro text-ink-muted">
            {d.day}
          </span>
          <div className="flex-1">
            <Meter bps={(d.bytes / max) * 10000} />
          </div>
          <span className="w-20 shrink-0 text-end">{gb(d.bytes)}</span>
          <span className="w-16 shrink-0 text-end text-micro text-ink-muted">
            {num(d.cards)}
          </span>
        </div>
      ))}
    </div>
  );
}

function Figure({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <Card>
      <div className="text-micro text-ink-muted">{label}</div>
      <div className="mt-1 text-h3 font-bold text-ink">{value}</div>
      {note && <div className="mt-1 text-micro text-ink-muted">{note}</div>}
    </Card>
  );
}

/** See Finance.tsx: there is one money formatter and it lives in useI18n. */
function show(
  fmt: (minor: number, currency?: string) => string,
  m: Money | null | undefined,
): string {
  if (!m) return '—';
  return fmt(m.amount, m.currency);
}

/** 10^9, matching what every amount here is priced against. */
function gb(bytes: number): string {
  if (bytes <= 0) return '0 GB';
  const v = bytes / 1_000_000_000;
  return `${v.toFixed(v >= 10 ? 0 : 2)} GB`;
}

function thisMonth(): string {
  const now = new Date(new Date().toLocaleString('en-US', { timeZone: 'Asia/Aden' }));
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
}

function recentMonths(): string[] {
  const out: string[] = [];
  const now = new Date(new Date().toLocaleString('en-US', { timeZone: 'Asia/Aden' }));
  for (let i = 0; i < 12; i++) {
    const d = new Date(now.getFullYear(), now.getMonth() - i, 1);
    out.push(`${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`);
  }
  return out;
}
