import { Link } from 'react-router-dom';
import { Portal } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import { gb, money, monthName } from '../lib/format';
import { PageHeader } from '../components/Shell';
import { Card, Chip, Empty, Failed, Loading, Table, Td, Th } from '../components/ui';
import { statusTone } from './Overview';

export function Statements() {
  const { t, locale } = useI18n();
  const { status, data, error, reload } = useData((signal) => Portal.statements(signal), []);

  if (status === 'loading') return <Loading />;
  if (status === 'failed') return <Failed error={error} onRetry={reload} />;

  const list = data.statements;

  return (
    <>
      <PageHeader title={t('statements.title')} subtitle={t('statements.subtitle')} />

      {list.length === 0 ? (
        // The empty state says why, because there is no jobs worker: a
        // statement exists only once somebody on the team issues it. Without
        // this sentence an operator in their first month sees a blank page and
        // concludes the dashboard is broken.
        <Empty title={t('statements.empty')} body={t('statements.emptyBody')} />
      ) : (
        <Card>
          <Table>
            <thead>
              <tr>
                <Th>{t('statements.month')}</Th>
                <Th align="end">{t('statements.data')}</Th>
                <Th align="end">{t('statements.amount')}</Th>
                <Th>{t('statements.status')}</Th>
                <Th>{t('statements.yours')}</Th>
                <Th />
              </tr>
            </thead>
            <tbody>
              {list.map((st) => (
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
                  <Td>
                    {/* null is not zero. "Not sent yet" and "they claim 0 GB"
                        are different facts, and the API keeps them apart. */}
                    {st.claim ? (
                      <span className="tnum text-sm text-ink-muted">
                        {gb(st.claim.bytes, locale)} {t('common.gb')}
                      </span>
                    ) : st.status === 'paid' ? (
                      <span className="text-sm text-ink-faint">{t('common.none')}</span>
                    ) : (
                      <Chip tone="neutral">{t('status.awaiting')}</Chip>
                    )}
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
        </Card>
      )}
    </>
  );
}
