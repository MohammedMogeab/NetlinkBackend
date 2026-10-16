import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useParams } from 'react-router-dom';
import { Info } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Button,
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

      <h2 className="mb-2 text-sm font-semibold">{t('customer.cards')}</h2>

      {/*
        Said on the page, not only in a code comment.

        Somebody will open this screen looking for a customer's code, and the
        honest answer is that it is deliberately absent — along with what to
        do instead. A screen that simply does not show it invites a ticket
        asking us to add it.
      */}
      <p className="mb-3 flex gap-2 rounded-lg bg-[var(--surface)] p-3 text-xs text-[var(--muted)]">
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
                <div className="text-xs text-[var(--muted)]">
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

      <PermissionsEditor userId={id} role={c.role} />
    </>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg bg-[var(--surface)] p-3">
      <div className="text-xs text-[var(--muted)]">{label}</div>
      <div className="mt-1 text-lg font-semibold">{value}</div>
    </div>
  );
}

/**
 * What one staff member may see and do.
 *
 * ─── Why the description is shown and not hidden behind a tooltip ────────
 *
 * Ticking `routers.write` hands somebody the RADIUS shared secret for every
 * site they enrol, because POST /v1/admin/routers returns it in the clear. A
 * checkbox labelled only "routers.write" does not say that, and the person
 * doing the granting is the one who needs to know.
 */
function PermissionsEditor({ userId, role }: { userId: string; role: string }) {
  const { t } = useI18n();
  const queries = useQueryClient();

  const [chosen, setChosen] = useState<Set<string> | null>(null);
  const [saved, setSaved] = useState(false);

  const catalogue = useQuery({
    queryKey: ['permissions', 'catalogue'],
    queryFn: () => api.permissions.catalogue(),
    enabled: role === 'staff',
  });

  const current = useQuery({
    queryKey: ['permissions', userId],
    queryFn: () => api.customers.permissions(userId),
    enabled: role === 'staff',
  });

  // Seeded from the server once, then owned by the component — otherwise
  // every refetch would throw away boxes the admin had just ticked.
  useEffect(() => {
    if (current.data && chosen === null) setChosen(new Set(current.data.permissions));
  }, [current.data, chosen]);

  const save = useMutation({
    mutationFn: (permissions: string[]) =>
      api.customers.setPermissions(userId, permissions, 'changed from the customer page'),
    onSuccess: (res) => {
      setChosen(new Set(res.permissions));
      setSaved(true);
      void queries.invalidateQueries({ queryKey: ['permissions', userId] });
    },
  });

  if (role !== 'staff') {
    return (
      <>
        <h2 className="mb-2 mt-8 text-sm font-semibold">{t('customer.permissions')}</h2>
        <Empty>{t('customer.staffOnly')}</Empty>
      </>
    );
  }

  if (catalogue.isPending || current.isPending || chosen === null) {
    return <Loading />;
  }
  if (catalogue.error) return <ErrorNote error={catalogue.error} />;
  if (current.error) return <ErrorNote error={current.error} />;

  const groups = new Map<string, typeof catalogue.data>();
  for (const p of catalogue.data) {
    groups.set(p.group, [...(groups.get(p.group) ?? []), p]);
  }

  const toggle = (key: string) => {
    setSaved(false);
    setChosen((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  return (
    <>
      <h2 className="mb-1 mt-8 text-sm font-semibold">{t('customer.permissions')}</h2>
      <p className="mb-3 text-xs text-[var(--muted)]">{t('customer.permissionsSubtitle')}</p>

      <div className="space-y-4">
        {[...groups].map(([group, perms]) => (
          <div key={group} className="rounded-lg bg-[var(--surface)] p-3">
            <div className="mb-2 text-xs font-semibold uppercase tracking-wide text-[var(--muted)]">
              {group}
            </div>
            <div className="space-y-2">
              {perms.map((p) => (
                <label key={p.key} className="flex gap-2 text-sm">
                  <input
                    type="checkbox"
                    className="mt-1 size-4 shrink-0"
                    checked={chosen.has(p.key)}
                    onChange={() => toggle(p.key)}
                  />
                  <span>
                    <span className="font-mono text-xs">{p.key}</span>
                    <span className="block text-xs text-[var(--muted)]">{p.description}</span>
                  </span>
                </label>
              ))}
            </div>
          </div>
        ))}
      </div>

      {save.error ? <ErrorNote error={save.error} /> : null}

      <div className="mt-3 flex items-center gap-3">
        <Button
          variant="primary"
          compact
          disabled={save.isPending}
          onClick={() => save.mutate([...chosen])}
        >
          {t('customer.savePermissions')}
        </Button>
        {saved ? (
          <span className="text-xs text-[var(--ok)]">{t('customer.permissionsSaved')}</span>
        ) : null}
      </div>
    </>
  );
}
