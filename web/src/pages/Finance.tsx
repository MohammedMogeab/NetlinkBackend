import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle, TrendingDown, TrendingUp } from 'lucide-react';

import { api, type Money } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Card,
  Cell,
  Empty,
  ErrorNote,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  Table,
} from '../components/ui';
import { DayBars, Meter } from '../components/Chart';

/**
 * What the company earned, what it paid, and the difference.
 *
 * ─── Why this screen exists ──────────────────────────────────────────────
 *
 * Because both halves were recorded correctly and had never been subtracted
 * from one another. Revenue lived on orders, cost lived on usage priced
 * through operator rates, and nothing anywhere put them side by side.
 *
 * In October a package was found on sale at 200 YER per GB while the operator
 * serving it was being paid 340 — a 140 YER loss on every gigabyte, running
 * for weeks. It was found by adding it up by hand in a terminal. The whole
 * point of this page is that nobody should ever have to do that again.
 *
 * ─── Why a month and not a date range ────────────────────────────────────
 *
 * Every number it sits beside is monthly: statements are issued per civil
 * month, rates change on day boundaries, and the question people actually ask
 * is "did we make money in October". A free range would produce figures that
 * look comparable to an invoice and are not.
 */
export function Finance() {
  const { t, num, money } = useI18n();
  const [month, setMonth] = useState(currentMonth());

  const finance = useQuery({
    queryKey: ['finance', month],
    queryFn: () => api.finance(month),
  });

  if (finance.isPending) return <Loading />;
  if (finance.error) {
    return <ErrorNote error={finance.error} onRetry={() => void finance.refetch()} />;
  }

  const { summary, days, operators, packages } = finance.data;
  const losing = summary.margin.amount < 0;

  return (
    <>
      <PageHeader
        title={t('finance.title')}
        subtitle={t('finance.subtitle')}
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

      {/* ─── The four numbers ─────────────────────────────────────────── */}
      <div className="mb-6 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Figure label={t('finance.revenue')} value={show(money, summary.revenue)} />
        <Figure label={t('finance.cost')} value={show(money, summary.cost)} />
        <Figure
          label={t('finance.margin')}
          value={show(money, summary.margin)}
          tone={losing ? 'danger' : 'ok'}
          note={
            summary.marginBps === null
              ? t('finance.noSales')
              : `${(summary.marginBps / 100).toFixed(1)}%`
          }
          icon={losing ? TrendingDown : TrendingUp}
        />
        {/*
          The one number no individual operator rate tells you, and the one a
          package price has to beat. It is the whole screen in a single figure.
        */}
        <Figure
          label={t('finance.blended')}
          value={show(money, summary.blendedCostPerGb)}
          note={t('finance.perGb')}
        />
      </div>

      {/* ─── Things that need attention ──────────────────────────────── */}
      <Attention summary={summary} packages={packages} />

      {/* ─── Revenue against cost, by day ────────────────────────────── */}
      <Card className="mb-6">
        <h2 className="mb-4 text-h3 font-semibold">{t('finance.byDay')}</h2>
        <DayBars
          data={days.map((d) => ({
            day: d.day,
            revenue: d.revenue.amount,
            cost: d.cost.amount,
          }))}
          labels={{ revenue: t('finance.revenue'), cost: t('finance.cost') }}
          format={(v) => money(v, summary.revenue.currency)}
        />
      </Card>

      {/* ─── Margin by package ───────────────────────────────────────── */}
      <h2 className="mb-1 text-h3 font-semibold">{t('finance.byPackage')}</h2>
      <p className="mb-3 text-micro text-ink-muted">{t('finance.byPackageNote')}</p>

      {packages.length === 0 ? (
        <Empty>{t('finance.nothing')}</Empty>
      ) : (
        <div className="mb-6">
          <Table
            head={[
              t('finance.package'),
              t('finance.sold'),
              t('finance.revenue'),
              t('finance.cost'),
              t('finance.margin'),
              t('finance.costPerGb'),
            ]}
          >
            {packages.map((p) => {
              const loss = p.margin.amount < 0;
              return (
                <Row key={p.id}>
                  <Cell>
                    <div className="font-medium">{p.name}</div>
                    <div className="text-micro text-ink-muted">{show(money, p.price)}</div>
                  </Cell>
                  <Cell>{num(p.sold)}</Cell>
                  <Cell>{show(money, p.revenue)}</Cell>
                  <Cell>{show(money, p.cost)}</Cell>
                  <Cell>
                    <span className={loss ? 'font-medium text-danger' : undefined}>
                      {show(money, p.margin)}
                    </span>
                    {p.marginBps !== null && (
                      <div className="text-micro text-ink-muted">
                        {(p.marginBps / 100).toFixed(1)}%
                      </div>
                    )}
                  </Cell>
                  {/*
                    The comparison that matters, on one row: what a gigabyte of
                    this package cost against what the package sells for. When
                    the left number is bigger, that package loses money every
                    time it is used.
                  */}
                  <Cell>
                    <span className={p.belowCost ? 'font-medium text-danger' : undefined}>
                      {show(money, p.costPerGb)}
                    </span>
                    {amountOf(p.pricePerGb) > 0 && (
                      <div className="text-micro text-ink-muted">
                        {t('finance.sellsFor').replace(
                          '{price}',
                          money(amountOf(p.pricePerGb), p.pricePerGb?.currency),
                        )}
                      </div>
                    )}
                  </Cell>
                </Row>
              );
            })}
          </Table>
        </div>
      )}

      {/* ─── Cost by operator ────────────────────────────────────────── */}
      <h2 className="mb-1 text-h3 font-semibold">{t('finance.byOperator')}</h2>
      <p className="mb-3 text-micro text-ink-muted">{t('finance.byOperatorNote')}</p>

      {operators.length === 0 ? (
        <Empty>{t('finance.nothing')}</Empty>
      ) : (
        <Table
          head={[
            t('finance.operator'),
            t('finance.customers'),
            t('finance.data'),
            t('finance.rate'),
            t('finance.cost'),
            t('finance.share'),
          ]}
        >
          {operators.map((o) => (
            <Row key={o.id}>
              <Cell>
                <div className="font-medium">{o.name}</div>
                {o.rateless && (
                  <Pill tone="warning">{t('finance.noRate')}</Pill>
                )}
              </Cell>
              <Cell>{num(o.customers)}</Cell>
              <Cell>{gb(o.bytes)}</Cell>
              <Cell>{show(money, o.ratePerGb)}</Cell>
              <Cell>{show(money, o.cost)}</Cell>
              <Cell>
                <div className="flex items-center gap-2">
                  <Meter bps={o.shareBps} />
                  <span className="w-10 shrink-0 text-micro text-ink-muted">
                    {(o.shareBps / 100).toFixed(0)}%
                  </span>
                </div>
              </Cell>
            </Row>
          ))}
        </Table>
      )}

      <p className="mt-6 text-micro text-ink-faint">
        {t('finance.footnote')
          .replace('{gb}', gb(summary.bytes))
          .replace('{cards}', num(summary.activeCards))
          .replace('{buyers}', num(summary.buyers))}
      </p>
    </>
  );
}

/**
 * The warnings, above the tables.
 *
 * Each one is a thing that silently costs money, and each is phrased as what
 * to do rather than what happened. "There is unbilled traffic" is a fact
 * nobody acts on; naming the number and the cause is.
 */
function Attention({
  summary,
  packages,
}: {
  summary: import('../lib/api').FinanceSummary;
  packages: import('../lib/api').FinancePackage[];
}) {
  const { t, num, money } = useI18n();

  const losers = packages.filter((p) => p.margin.amount < 0 && p.sold > 0);

  /*
    Separate from the losers above, and the more important of the two.

    A negative margin is a month that already went wrong. belowCost is a month
    that has not gone wrong YET: cards are sold, the money is in, and the data
    on them costs more to serve than it was sold for. By the time it shows up
    as a negative margin the gigabytes are gone and the bill is due.
  */
  const structural = packages.filter((p) => p.belowCost);

  const notes: string[] = [];

  if (losers.length > 0) {
    notes.push(
      t('finance.alertLosing')
        .replace('{n}', num(losers.length))
        .replace('{names}', losers.map((p) => p.name).join('، ')),
    );
  }
  if (structural.length > 0) {
    notes.push(
      t('finance.alertBelowCost').replace(
        '{names}',
        structural
          .map(
            (p) =>
              `${p.name} (${money(amountOf(p.costPerGb))} > ${money(amountOf(p.pricePerGb))})`,
          )
          .join('، '),
      ),
    );
  }
  if (summary.ratelessOperators > 0) {
    // Said loudly, because it means the total above is SHORT — not that the
    // traffic was free.
    notes.push(
      t('finance.alertNoRate').replace('{n}', num(summary.ratelessOperators)),
    );
  }
  if (summary.unbilledBytes > 0) {
    notes.push(t('finance.alertUnbilled').replace('{gb}', gb(summary.unbilledBytes)));
  }

  if (notes.length === 0) return null;

  return (
    <Card className="mb-6 border-warning/30 bg-[var(--tint-warning)]">
      <div className="flex items-start gap-3">
        <AlertTriangle className="mt-0.5 size-5 shrink-0 text-warning" />
        <ul className="space-y-1.5 text-caption text-ink">
          {notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      </div>
    </Card>
  );
}

function Figure({
  label,
  value,
  note,
  tone,
  icon: Icon,
}: {
  label: string;
  value: string;
  note?: string;
  tone?: 'ok' | 'danger';
  icon?: React.ComponentType<{ className?: string }>;
}) {
  const colour =
    tone === 'danger' ? 'text-danger' : tone === 'ok' ? 'text-success' : 'text-ink';

  return (
    <Card>
      <div className="text-micro text-ink-muted">{label}</div>
      <div className={`mt-1 flex items-center gap-2 text-h2 font-bold ${colour}`}>
        {Icon && <Icon className="size-5 shrink-0" />}
        {value}
      </div>
      {note && <div className="mt-1 text-micro text-ink-muted">{note}</div>}
    </Card>
  );
}

/**
 * An amount, through the dashboard's one money formatter.
 *
 * ─── Why this is a wrapper and not a formatter ───────────────────────────
 *
 * Because there is already a formatter, in useI18n, and it divides by 100.
 * This screen shipped with its own that did not — so a rate the Operators
 * page printed as "340.00 YER / GB" appeared here as "34,000 YER", a hundred
 * times the truth, on the screen whose entire job is to be believed about
 * money. Every figure on the page was wrong by the same factor, which is the
 * worst kind of wrong: internally consistent.
 *
 * ─── Why it tolerates nothing arriving ───────────────────────────────────
 *
 * This dashboard is deployed independently of the API — static files copied
 * from a laptop against a container image built by CI, with nothing checking
 * they agree and an Ansible tag that exists so the UI can ship alone. A
 * dashboard newer than the API is a Tuesday, not an edge case: this screen
 * read pricePerGb.amount against an API without the field, threw on
 * undefined, and React unmounted the whole tree.
 *
 * One dash is the correct rendering of "the server did not say". A black
 * page is not.
 */
function show(
  fmt: (minor: number, currency?: string) => string,
  m: Money | null | undefined,
): string {
  if (!m) return '—';
  return fmt(m.amount, m.currency);
}

/** An amount's number, or zero when the server did not send the field. */
function amountOf(m: Money | null | undefined): number {
  return m ? m.amount : 0;
}

/**
 * Bytes as gigabytes, at 10^9.
 *
 * Decimal, not 2^30, because that is what every amount on this page is priced
 * against — billing.BytesPerGB, agreed with the operators in writing. Showing
 * 2^30 here would mean the data column and the cost column disagreed by 7.4%.
 */
function gb(bytes: number): string {
  if (bytes <= 0) return '0 GB';
  const value = bytes / 1_000_000_000;
  return `${value.toFixed(value >= 10 ? 0 : 2)} GB`;
}

function currentMonth(): string {
  // Asia/Aden, like everything else about billing here. The browser's own
  // month is wrong for three hours of every day in Yemen.
  const now = new Date(
    new Date().toLocaleString('en-US', { timeZone: 'Asia/Aden' }),
  );
  return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}`;
}

/** This month and the eleven before it. */
function recentMonths(): string[] {
  const out: string[] = [];
  const now = new Date(
    new Date().toLocaleString('en-US', { timeZone: 'Asia/Aden' }),
  );
  for (let i = 0; i < 12; i++) {
    const d = new Date(now.getFullYear(), now.getMonth() - i, 1);
    out.push(`${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`);
  }
  return out;
}
