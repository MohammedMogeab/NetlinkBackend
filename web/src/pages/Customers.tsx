import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { useNavigate } from 'react-router-dom';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Cell,
  Empty,
  ErrorNote,
  Input,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  Table,
} from '../components/ui';

/**
 * Everybody who pays us.
 *
 * ─── Why this screen did not exist ───────────────────────────────────────
 *
 * The dashboard had nine pages and all of them were about our side of the
 * business — operators, routers, sites, packages, staff, statements, support,
 * applications, audit. Nothing listed the customers.
 *
 * The sharpest symptom was a pair of routes: POST /v1/admin/users/{id}/role
 * existed and GET /v1/admin/users did not, so a role could only be changed by
 * somebody who already knew a UUID and there was no way to find one.
 *
 * It also hid a real problem for months. One customer holds eleven cards with
 * eleven gigabytes spread across them, unreachable because the app shows one
 * card at a time. The "Codes" column below would have made that obvious on any
 * Tuesday.
 */
export function Customers() {
  const { t, num, money } = useI18n();
  const navigate = useNavigate();

  const [search, setSearch] = useState('');
  const [role, setRole] = useState('');

  const customers = useQuery({
    queryKey: ['customers', search, role],
    queryFn: () => api.customers.list({ q: search || undefined, role: role || undefined }),
  });

  return (
    <>
      <PageHeader title={t('customers.title')} subtitle={t('customers.subtitle')} />

      <div className="mb-4 flex flex-wrap gap-3">
        <div className="min-w-64 flex-1">
          <Input
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t('customers.search')}
          />
        </div>
        <Select value={role} onChange={(e) => setRole(e.target.value)}>
          <option value="">{t('customers.allRoles')}</option>
          <option value="customer">customer</option>
          <option value="supplier">supplier</option>
          <option value="staff">staff</option>
          <option value="admin">admin</option>
        </Select>
      </div>

      {customers.isPending ? (
        <Loading />
      ) : customers.error ? (
        <ErrorNote error={customers.error} onRetry={() => void customers.refetch()} />
      ) : customers.data.items.length === 0 ? (
        <Empty>{t('customers.none')}</Empty>
      ) : (
        <>
          <Table
            head={[
              t('customers.name'),
              t('customers.phone'),
              t('customers.codes'),
              t('customers.dataLeft'),
              t('customers.spent'),
              t('customers.joined'),
            ]}
          >
            {customers.data.items.map((c) => (
              <Row key={c.id} onClick={() => navigate(`/customers/${c.id}`)}>
                <Cell>
                  <div className="font-medium">{c.fullName}</div>
                  {c.role !== 'customer' ? (
                    <Pill tone="info">{c.role}</Pill>
                  ) : null}
                </Cell>
                {/* dir=ltr: a phone number is an identifier, and mirroring it
                    in Arabic shows a different string from the one support
                    reads back to the customer. */}
                <Cell>
                  <span dir="ltr">{c.phone}</span>
                </Cell>
                <Cell>{num(c.liveCards)}</Cell>
                <Cell>{formatBytes(c.dataRemainingBytes, t('customers.unlimited'))}</Cell>
                <Cell>{money(c.spent.amount, c.spent.currency)}</Cell>
                <Cell>{new Date(c.createdAt).toLocaleDateString()}</Cell>
              </Row>
            ))}
          </Table>

          <p className="mt-3 text-micro text-ink-muted">
            {t('customers.showing')
              .replace('{shown}', num(customers.data.items.length))
              .replace('{total}', num(customers.data.total))}
          </p>
        </>
      )}
    </>
  );
}

/**
 * null is UNLIMITED, not zero.
 *
 * The server sends null when any of the customer's cards has no data limit,
 * because summing a limit with "no limit" produces a number smaller than the
 * truth. Rendering that as "0 B" would tell a support agent the customer has
 * nothing left, which is the opposite of what it means.
 */
export function formatBytes(bytes: number | null, unlimited: string): string {
  if (bytes === null) return unlimited;
  if (bytes <= 0) return '0 MB';

  const gb = bytes / 1024 ** 3;
  if (gb >= 1) return `${gb.toFixed(gb >= 10 ? 0 : 1)} GB`;
  return `${Math.round(bytes / 1024 ** 2)} MB`;
}

/**
 * Deliberately NOT a money formatter.
 *
 * It was one, and it printed minor units as if they were rials — so a
 * customer who had spent 200 YER was shown as having spent 20,000. The
 * dashboard already has the right formatter: `money` from useI18n, which
 * divides by 100 and formats for the current locale.
 *
 * A second implementation of "how to render money" is how the Finance screen
 * ended up disagreeing with the Operators screen about the same rate. There
 * is one, it lives in i18n, and every caller reaches it through the hook.
 */
