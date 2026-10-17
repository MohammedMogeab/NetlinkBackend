import { useQuery } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';
import { Info } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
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
import { formatBytes, formatMoney } from './Customers';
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
  const { t, num } = useI18n();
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
        <Stat label={t('customers.spent')} value={formatMoney(c.spent)} />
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
