import { Portal } from '../lib/api';
import type { PortalRouter } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import { ago, bytes as fmtBytes, count } from '../lib/format';
import { PageHeader } from '../components/Shell';
import { Card, Chip, Empty, Failed, Loading, Table, Td, Th } from '../components/ui';

// The operator's equipment, as they may see it.
//
// Deliberately NOT the admin's view. No nas_identifier, no tunnel address, no
// config revision — an operator needs to know whether their box is working, not
// how it authenticates. nas_identifier in particular is the string that decides
// whose money a session becomes.

const tone: Record<PortalRouter['status'], 'good' | 'warn' | 'bad' | 'neutral'> = {
  live: 'good',
  enrolling: 'neutral',
  suspended: 'warn',
  offline: 'bad',
  removed: 'neutral',
};

export function Routers() {
  const { t, locale } = useI18n();
  const { status, data, error, reload } = useData((signal) => Portal.routers(signal), []);

  if (status === 'loading') return <Loading />;
  if (status === 'failed') return <Failed error={error} onRetry={reload} />;

  const list = data.routers;

  return (
    <>
      <PageHeader title={t('routers.title')} subtitle={t('routers.subtitle')} />

      {list.length === 0 ? (
        <Empty title={t('routers.empty')} body={t('routers.emptyBody')} />
      ) : (
        <Card>
          <Table>
            <thead>
              <tr>
                <Th>{t('routers.name')}</Th>
                <Th>{t('routers.shop')}</Th>
                <Th>{t('routers.state')}</Th>
                <Th>{t('routers.lastSeen')}</Th>
                <Th align="end">{t('routers.today')}</Th>
                <Th align="end">{t('routers.now')}</Th>
              </tr>
            </thead>
            <tbody>
              {list.map((r) => {
                // "Connected" and "working" are different questions. A router
                // can be live and have served nothing since yesterday — which
                // is the failure an operator actually wants to catch, and the
                // one a green dot would hide.
                const quiet = r.status === 'live' && r.last24Bytes === 0;
                return (
                  <tr key={r.id} className="align-top hover:bg-elevated/40">
                    <Td>
                      <div className="font-medium text-ink">{r.name}</div>
                      {(r.model || r.version) && (
                        <div className="tnum mt-0.5 text-xs text-ink-faint">
                          {[r.model, r.version].filter(Boolean).join(' · ')}
                        </div>
                      )}
                    </Td>
                    <Td>
                      <div className="text-ink">{r.site}</div>
                      <div className="mt-0.5 text-xs text-ink-faint">{r.city}</div>
                    </Td>
                    <Td>
                      <Chip tone={quiet ? 'warn' : tone[r.status]}>
                        {t(`rstatus.${r.status}`)}
                      </Chip>
                      {quiet && (
                        <div className="mt-1 text-[11px] text-warning">
                          {t('routers.quietWarning')}
                        </div>
                      )}
                    </Td>
                    <Td numeric>{ago(r.lastSeenAt, locale)}</Td>
                    <Td align="end" numeric>{fmtBytes(r.last24Bytes, locale)}</Td>
                    <Td align="end" numeric>{count(r.sessionsNow, locale)}</Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        </Card>
      )}
    </>
  );
}
