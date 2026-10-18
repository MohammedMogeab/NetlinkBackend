import { useQuery } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';
import { Info } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import {
  Cell,
  Empty,
  ErrorNote,
  Loading,
  PageHeader,
  Pill,
  Row,
  ShortId,
  statusTone,
  Table,
} from '../components/ui';
import { formatBytes } from './Customers';
import { PermissionsGrid } from '../components/PermissionsGrid';

/**
 * One customer: what they hold, what they spent, and — if they are staff —
 * what they are allowed to do.
 *
 * ─── Why the permissions editor lives here ───────────────────────────────
 *
 * Because permissions are granted to a person, and this is the page about a
 * person. A separate Permissions screen would need its own list of staff,
 * its own search, and would be the second place to look somebody up.
 */
export function CustomerDetail() {
  const { t, num, money } = useI18n();
  const { id = '' } = useParams();

  const customer = useQuery({
    queryKey: ['customer', id],
    queryFn: () => api.customers.get(id),
    enabled: Boolean(id),
  });

  if (customer.isPending) return <Loading />;
  if (customer.error) {
    return <ErrorNote error={customer.error} onRetry={() => void customer.refetch()} />;
  }

  const c = customer.data;

  return (
    <>
      <PageHeader title={c.fullName} subtitle={c.phone} />

      <div className="mb-6 grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label={t('customers.codes')} value={num(c.liveCards)} />
        <Stat
          label={t('customers.dataLeft')}
          value={formatBytes(c.dataRemainingBytes, t('customers.unlimited'))}
        />
        <Stat label={t('customers.spent')} value={money(c.spent.amount, c.spent.currency)} />
        <Stat label={t('customer.orders')} value={num(c.ordersFulfilled)} />
        <Stat label={t('customer.pending')} value={num(c.ordersPending)} />
        <Stat label={t('customer.devices')} value={num(c.devices)} />
        <Stat label={t('customer.tickets')} value={num(c.openTickets)} />
        <Stat label={t('customers.joined')} value={new Date(c.createdAt).toLocaleDateString()} />
      </div>

      <h2 className="mb-2 text-caption font-semibold">{t('customer.cards')}</h2>

      {/*
        Said on the page, not only in a code comment.

        Somebody will open this screen looking for a customer's code, and the
        honest answer is that it is deliberately absent — along with what to
        do instead. A screen that simply does not show it invites a ticket
        asking us to add it.
      */}
      <p className="mb-3 flex gap-2 rounded-lg bg-surface p-3 text-micro text-ink-muted">
        <Info className="mt-px size-4 shrink-0" />
        {t('customer.noCode')}
      </p>

      {c.cards.length === 0 ? (
        <Empty>{t('customer.noCards')}</Empty>
      ) : (
        <Table
          head={['', t('customers.codes'), t('customers.dataLeft'), t('customer.expires'), '']}
        >
          {c.cards.map((card) => (
            <Row key={card.id}>
              <Cell>
                <ShortId id={card.id} />
              </Cell>
              <Cell>
                <div>{card.packageName}</div>
                <Pill tone={statusTone(card.status)}>{card.status}</Pill>
              </Cell>
              <Cell>
                {formatBytes(card.dataRemainingBytes, t('customers.unlimited'))}
                <div className="text-micro text-ink-muted">
                  {formatBytes(card.dataUsedBytes, '')} {t('customer.used')}
                </div>
              </Cell>
              {/* Null while unused: validity starts at the first login, not at
                  purchase, so a card in a drawer genuinely has no expiry and
                  inventing one would be a lie about the customer's balance. */}
              <Cell>
                {card.expiresAt
                  ? new Date(card.expiresAt).toLocaleDateString()
                  : t('customer.notStarted')}
              </Cell>
              <Cell>
                {card.forSomeoneElse ? (
                  <Pill tone="info">{t('customer.gift')}</Pill>
                ) : (
                  <Pill tone="neutral">{t('customer.own')}</Pill>
                )}
              </Cell>
            </Row>
          ))}
        </Table>
      )}

      <WhereTheDataWent userId={id} />

      <PermissionsGrid userId={id} role={c.role} />
    </>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg bg-surface p-3">
      <div className="text-micro text-ink-muted">{label}</div>
      <div className="mt-1 text-h3 font-semibold">{value}</div>
    </div>
  );
}

/**
 * Which operator served this customer, and what each charged us.
 *
 * ─── Why this is the most useful block on the page ───────────────────────
 *
 * Because it is the only place a single customer's margin is visible. One
 * code works everywhere, so the same person can be served by operators whose
 * prices differ by more than double in the same month — and a customer who
 * paid 200 YER can cost 340 without anything anywhere saying so.
 *
 * finance.read, not users.read: this is the margin on a person, which is a
 * narrower thing than their name and their cards.
 */
function WhereTheDataWent({ userId }: { userId: string }) {
  const { t, money } = useI18n();
  const { can } = useAuth();

  const month = thisMonth();

  const usage = useQuery({
    queryKey: ['customer-usage', userId, month],
    queryFn: () => api.customers.usage(userId, month),
    enabled: can('finance.read'),
  });

  if (!can('finance.read')) return null;
  if (usage.isPending) return <Loading />;
  if (usage.error) return <ErrorNote error={usage.error} />;

  const data = usage.data;
  const losing = data.margin.amount < 0;

  return (
    <>
      <h2 className="mt-8 mb-1 text-h3 font-semibold">{t('cususage.title')}</h2>
      <p className="mb-3 text-micro text-ink-muted">{t('cususage.note')}</p>

      {data.operators.length === 0 ? (
        <Empty>{t('cususage.none')}</Empty>
      ) : (
        <>
          <Table head={[t('finance.operator'), t('finance.data'), t('finance.cost')]}>
            {data.operators.map((o) => (
              <Row key={o.id}>
                <Cell>
                  <div className="font-medium">{o.name}</div>
                  {o.rateless && <Pill tone="warning">{t('finance.noRate')}</Pill>}
                </Cell>
                <Cell>{formatBytes(o.bytes, '')}</Cell>
                <Cell>{money(o.cost.amount, o.cost.currency)}</Cell>
              </Row>
            ))}
          </Table>

          <div className="mt-3 rounded-lg bg-surface p-3 text-caption">
            <div className="flex justify-between">
              <span className="text-ink-muted">{t('cususage.paid')}</span>
              <span>{money(data.paid.amount, data.paid.currency)}</span>
            </div>
            <div className="mt-1 flex justify-between">
              <span className="text-ink-muted">{t('cususage.cost')}</span>
              <span>{money(data.cost.amount, data.cost.currency)}</span>
            </div>
            <div className="mt-2 flex justify-between border-t border-[var(--border-subtle)] pt-2 font-medium">
              <span>{t('cususage.result')}</span>
              <span className={losing ? 'text-danger' : 'text-success'}>
                {money(data.margin.amount, data.margin.currency)}
              </span>
            </div>
            {losing && (
              <p className="mt-2 text-micro text-ink-muted">{t('cususage.loss')}</p>
            )}
          </div>
        </>
      )}
    </>
  );
}

/** The current billing month in Asia/Aden, like every date in this system. */
function thisMonth(): string {
  const now = new Date(new Date().toLocaleString('en-US', { timeZone: 'Asia/Aden' }));
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
}
