import { Link } from 'react-router-dom';
import { Portal } from '../lib/api';
import type { Statement } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import {
  bytes as fmtBytes,
  count,
  dayFull,
  gb,
  money,
  moneyShort,
  monthName,
  rate as fmtRate,
} from '../lib/format';
import { PageHeader } from '../components/Shell';
import { Card, Chip, Empty, Failed, Loading, Stat, Table, Td, Th } from '../components/ui';
import { AreaChart, HourChart, MonthBars, RankedBars } from '../components/charts';

export function statusTone(s: Statement['status']) {
  return s === 'paid' ? 'good' : s === 'disputed' ? 'warn' : 'brand';
}

export function Overview() {
  const { t, locale } = useI18n();
  const { status, data, error, reload } = useData((signal) => Portal.overview(signal), []);

  if (status === 'loading') return <Loading />;
  if (status === 'failed') return <Failed error={error} onRetry={reload} />;

  const { summary: s, days, routers, hours, statements } = data;

  // Issued statements, oldest first, so the bar chart reads left to right in
  // time. The API sends newest first because that is what a list wants.
  const earnings = [...statements].reverse();

  return (
    <>
      <PageHeader title={s.operatorName} subtitle={t('overview.greeting')} />

      {/* The headline is four numbers, not a chart. The operator opened this to
          find out what they are owed; a graph makes that a reading exercise. */}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <Stat
          label={t('stat.unpaid')}
          value={moneyShort(s.unpaid.minor, locale, s.unpaid.currency)}
          tone="money"
          note={
            s.unpaidStatements === 0
              ? t('stat.unpaidNone')
              : s.unpaidStatements === 1
                ? t('stat.unpaidNote', { n: 1 })
                : t('stat.unpaidNotePlural', { n: count(s.unpaidStatements, locale) })
          }
        />

        <Stat
          label={t('stat.month')}
          value={`${gb(s.monthBytes, locale)} ${t('common.gb')}`}
          note={
            s.monthEstimate
              ? t('stat.estimate', {
                  amount: moneyShort(s.monthEstimate.minor, locale, s.monthEstimate.currency),
                })
              : t('stat.noRate')
          }
        />

        <Stat
          label={t('stat.online')}
          value={count(s.sessionsLive, locale)}
          note={t('stat.onlinePeople')}
        />

        <Stat
          label={t('stat.routers')}
          value={t('stat.routersOf', {
            live: count(s.routersLive, locale),
            total: count(s.routersTotal, locale),
          })}
          tone={s.routersTotal > 0 && s.routersLive < s.routersTotal ? 'warn' : 'default'}
          note={t('stat.sites', { n: count(s.sites, locale) })}
        />
      </div>

      {/* No rate is a real state and a different sentence from "you earned
          nothing". It gets a line of its own rather than a silent zero. */}
      {!s.monthEstimate && (
        <p className="mt-3 rounded-2xl border border-warning/30 bg-warning/5 px-5 py-3 text-sm text-ink">
          {t('stat.noRateHelp')}
        </p>
      )}

      <div className="mt-4 grid gap-4 lg:grid-cols-3">
        <Card
          className="lg:col-span-2"
          title={t('card.daily')}
          note={t('card.dailyNote')}
          action={
            <span className="tnum text-xs text-ink-faint">
              {t('card.yesterday')} · {fmtBytes(s.yesterdayBytes, locale)}
            </span>
          }
        >
          <AreaChart
            points={days.map((d) => ({
              day: d.day,
              bytes: d.inBytes + d.outBytes,
              cards: d.cards,
            }))}
          />
        </Card>

        <Card title={t('card.shops')} note={t('card.shopsNote')}>
          <RankedBars
            emptyLabel={t('usage.noData')}
            rows={routers.map((r) => ({
              id: r.routerId,
              label: r.site,
              sub: r.name,
              value: r.inBytes + r.outBytes,
            }))}
          />
        </Card>
      </div>

      <div className="mt-4 grid gap-4 lg:grid-cols-2">
        <Card title={t('card.hours')} note={t('card.hoursNote')}>
          <HourChart hours={hours} />
          <p className="px-5 pb-4 text-xs leading-relaxed text-ink-faint">{t('card.hoursHelp')}</p>
        </Card>

        <Card title={t('card.earnings')} note={t('card.earningsNote')}>
          {earnings.length === 0 ? (
            <p className="px-5 py-10 text-center text-sm text-ink-muted">
              {t('statements.empty')}
            </p>
          ) : (
            <MonthBars
              months={earnings.map((st) => ({
                label: monthName(st.period.start, locale).split(' ')[0] ?? '',
                value: st.amount.minor,
                // An unpaid month is outlined rather than filled. Same colour,
                // same scale — the fill carries "settled", which is the one
                // distinction worth making on this chart.
                muted: st.status !== 'paid',
              }))}
              format={(v) => moneyShort(v, locale)}
            />
          )}
        </Card>
      </div>

      <Card className="mt-4" title={t('card.recent')}>
        {statements.length === 0 ? (
          <Empty title={t('statements.empty')} body={t('statements.emptyBody')} />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('statements.month')}</Th>
                <Th align="end">{t('statements.data')}</Th>
                <Th align="end">{t('statements.amount')}</Th>
                <Th>{t('statements.status')}</Th>
                <Th />
              </tr>
            </thead>
            <tbody>
              {statements.map((st) => (
                <tr key={st.id} className="hover:bg-elevated/40">
                  <Td>{monthName(st.period.start, locale)}</Td>
                  <Td align="end" numeric>
                    {gb(st.totalBytes, locale)} {t('common.gb')}
                  </Td>
                  <Td align="end" numeric>
                    {money(st.amount.minor, locale, st.amount.currency)}
                  </Td>
                  <Td>
                    <Chip tone={statusTone(st.status)}>{t(`status.${st.status}`)}</Chip>
                  </Td>
                  <Td align="end">
                    <Link
                      to={`/statements/${st.id}`}
                      className="text-sm font-semibold text-flame hover:text-gold"
                    >
                      {t('statements.open')}
                    </Link>
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        )}
      </Card>

      {/* The rate, written once at the bottom rather than beside every figure.
          It is the number the whole page is derived from. */}
      {s.monthMinorPerGb !== null && (
        <p className="mt-4 text-center text-xs text-ink-faint">
          {fmtRate(s.monthMinorPerGb, locale)} · {t('stat.monthSince', {
            date: dayFull(s.monthStart, locale),
          })}
        </p>
      )}
    </>
  );
}
