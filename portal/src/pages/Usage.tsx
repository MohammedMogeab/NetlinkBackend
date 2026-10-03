import { useState } from 'react';
import { Portal } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import { bytes as fmtBytes, count, dayFull, daysAgo, gb, today } from '../lib/format';
import { PageHeader } from '../components/Shell';
import { Card, Button, Failed, Loading, Stat, Table, Td, Th, cn } from '../components/ui';
import { AreaChart, HourChart, RankedBars } from '../components/charts';

export function Usage() {
  const { t, locale } = useI18n();

  const [from, setFrom] = useState(() => daysAgo(30));
  const [to, setTo] = useState(() => today());
  // Applied separately from the inputs, so typing a date does not fire a
  // request on every keystroke — and a half-typed year is not a 92-day error.
  const [range, setRange] = useState({ from, to });

  const { status, data, error, reload } = useData(
    (signal) => Portal.usage(range.from, range.to, signal),
    [range.from, range.to],
  );

  function preset(days: number) {
    const f = daysAgo(days);
    const t2 = today();
    setFrom(f);
    setTo(t2);
    setRange({ from: f, to: t2 });
  }

  const field =
    'rounded-xl border border-line bg-raised px-3 py-2 text-sm text-ink outline-none focus:border-flame';

  const presets: [number, string][] = [
    [7, t('usage.preset7')],
    [30, t('usage.preset30')],
    [90, t('usage.preset90')],
  ];

  return (
    <>
      <PageHeader title={t('usage.title')} subtitle={t('usage.subtitle')} />

      {/* Filters in one row above the charts, not scattered beside each. */}
      <div className="mb-4 flex flex-wrap items-end gap-3">
        <div className="flex gap-1">
          {presets.map(([days, label]) => (
            <button
              key={days}
              onClick={() => preset(days)}
              className={cn(
                'rounded-lg px-3 py-2 text-xs font-medium transition-colors',
                range.from === daysAgo(days)
                  ? 'bg-elevated text-ink'
                  : 'text-ink-muted hover:text-ink',
              )}
            >
              {label}
            </button>
          ))}
        </div>

        <label className="flex items-center gap-2 text-xs text-ink-muted">
          {t('usage.from')}
          <input type="date" value={from} max={to} onChange={(e) => setFrom(e.target.value)} className={`${field} tnum`} />
        </label>
        <label className="flex items-center gap-2 text-xs text-ink-muted">
          {t('usage.to')}
          <input type="date" value={to} min={from} max={today()} onChange={(e) => setTo(e.target.value)} className={`${field} tnum`} />
        </label>

        <Button onClick={() => setRange({ from, to })}>{t('usage.apply')}</Button>
      </div>

      {status === 'loading' && <Loading />}
      {status === 'failed' && <Failed error={error} onRetry={reload} />}

      {status === 'ready' && (
        <>
          {(() => {
            const total = data.days.reduce((n, d) => n + d.inBytes + d.outBytes, 0);
            const cards = data.days.reduce((n, d) => n + d.cards, 0);
            const busiest = data.days.reduce(
              (best, d) => (d.inBytes + d.outBytes > best.inBytes + best.outBytes ? d : best),
              data.days[0] ?? { day: '', inBytes: 0, outBytes: 0, seconds: 0, cards: 0 },
            );

            return (
              <div className="grid gap-3 sm:grid-cols-3">
                <Stat label={t('usage.total')} value={`${gb(total, locale)} ${t('common.gb')}`} />
                <Stat label={t('usage.customers')} value={count(cards, locale)} />
                <Stat
                  label={t('usage.busiest')}
                  value={busiest.day ? dayFull(busiest.day, locale) : t('common.none')}
                  note={
                    busiest.day
                      ? fmtBytes(busiest.inBytes + busiest.outBytes, locale)
                      : undefined
                  }
                />
              </div>
            );
          })()}

          <Card className="mt-4" title={t('card.daily')} note={t('card.dailyNote')}>
            <AreaChart
              points={data.days.map((d) => ({
                day: d.day,
                bytes: d.inBytes + d.outBytes,
                cards: d.cards,
              }))}
            />
          </Card>

          <div className="mt-4 grid gap-4 lg:grid-cols-2">
            <Card title={t('card.hours')} note={t('card.hoursNote')}>
              <HourChart hours={data.hours} />
            </Card>
            <Card title={t('card.shops')} note={t('card.shopsNote')}>
              <RankedBars
                emptyLabel={t('usage.noData')}
                rows={data.routers.map((r) => ({
                  id: r.routerId,
                  label: r.site,
                  sub: r.name,
                  value: r.inBytes + r.outBytes,
                }))}
              />
            </Card>
          </div>

          {/* The table view. Not a box-tick: the operator is reconciling an
              invoice, and "roughly this tall" is not a figure for a ledger. */}
          <Card className="mt-4" title={t('usage.table')}>
            <Table>
              <thead>
                <tr>
                  <Th>{t('lines.day')}</Th>
                  <Th align="end">{t('lines.down')}</Th>
                  <Th align="end">{t('lines.up')}</Th>
                  <Th align="end">{t('lines.total')}</Th>
                  <Th align="end">{t('usage.customers')}</Th>
                </tr>
              </thead>
              <tbody>
                {data.days
                  .filter((d) => d.inBytes + d.outBytes > 0)
                  .reverse()
                  .map((d) => (
                    <tr key={d.day}>
                      <Td numeric>{dayFull(d.day, locale)}</Td>
                      <Td align="end" numeric>{fmtBytes(d.outBytes, locale)}</Td>
                      <Td align="end" numeric>{fmtBytes(d.inBytes, locale)}</Td>
                      <Td align="end" numeric>{fmtBytes(d.inBytes + d.outBytes, locale)}</Td>
                      <Td align="end" numeric>{count(d.cards, locale)}</Td>
                    </tr>
                  ))}
              </tbody>
            </Table>
            {data.days.every((d) => d.inBytes + d.outBytes === 0) && (
              <p className="px-5 py-8 text-center text-sm text-ink-muted">{t('usage.noData')}</p>
            )}
          </Card>
        </>
      )}
    </>
  );
}
