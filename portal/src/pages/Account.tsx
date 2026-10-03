import { Portal } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import { count, dayFull, rate as fmtRate } from '../lib/format';
import { PageHeader } from '../components/Shell';
import { Card, Chip, Failed, Field, Loading, Table, Td, Th } from '../components/ui';

export function Account() {
  const { t, locale } = useI18n();
  const { status, data, error, reload } = useData((signal) => Portal.account(signal), []);

  if (status === 'loading') return <Loading />;
  if (status === 'failed') return <Failed error={error} onRetry={reload} />;

  return (
    <>
      <PageHeader title={t('account.title')} />

      <div className="grid gap-4 lg:grid-cols-2">
        <Card title={t('account.network')}>
          <dl className="px-5 pb-4">
            <Field label={t('account.legalName')}>{data.legalName}</Field>
            <Field label={t('account.since')}>
              {dayFull((data.onboardedAt ?? data.createdAt).slice(0, 10), locale)}
            </Field>
            <Field label={t('account.contact')}>
              <div>{data.contactName}</div>
              <div className="tnum mt-0.5 text-xs text-ink-muted" dir="ltr">
                {data.contactPhone}
              </div>
            </Field>
          </dl>
        </Card>

        {/* The whole rate history, not just today's.
            An operator checking an old statement needs the rate that applied
            then — showing only the current one makes a correctly priced old
            month look wrong, which is a dispute nobody needed to have. */}
        <Card title={t('account.rates')} note={t('account.ratesNote')}>
          {data.rates.length === 0 ? (
            <p className="px-5 pb-5 text-sm text-ink-muted">{t('account.noRates')}</p>
          ) : (
            <Table>
              <thead>
                <tr>
                  <Th>{t('account.from')}</Th>
                  <Th align="end">{t('account.price')}</Th>
                  <Th />
                </tr>
              </thead>
              <tbody>
                {data.rates.map((r, i) => (
                  <tr key={r.effectiveFrom}>
                    <Td numeric>{dayFull(r.effectiveFrom, locale)}</Td>
                    <Td align="end" numeric>{fmtRate(r.minorPerGb, locale, r.currency)}</Td>
                    <Td align="end">
                      {i === 0 && <Chip tone="brand">{t('account.current')}</Chip>}
                    </Td>
                  </tr>
                ))}
              </tbody>
            </Table>
          )}
        </Card>
      </div>

      <Card className="mt-4" title={t('account.shops')}>
        <Table>
          <thead>
            <tr>
              <Th>{t('account.shopName')}</Th>
              <Th>{t('account.city')}</Th>
              <Th align="end">{t('account.routerCount')}</Th>
            </tr>
          </thead>
          <tbody>
            {data.sites.map((s) => (
              <tr key={s.id}>
                <Td>{s.name}</Td>
                <Td>{s.city}</Td>
                <Td align="end" numeric>{count(s.routers, locale)}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>

      {/* Nothing on this page is editable. An operator changing the name on
          their own invoices, or their own sign-in number, is a change with no
          second pair of eyes on it — so it goes through us and is recorded. */}
      <p className="mt-4 text-center text-xs text-ink-faint">{t('account.changeHelp')}</p>
    </>
  );
}
