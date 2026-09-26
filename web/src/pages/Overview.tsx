import { Link } from 'react-router-dom';
import { useQuery } from '@tanstack/react-query';
import { AlertTriangle } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { Card, Empty, ErrorNote, Loading, PageHeader, Pill } from '../components/ui';

function Stat({ label, value, tone }: { label: string; value: string; tone?: 'brand' | 'warning' }) {
  return (
    <Card>
      <div className="text-micro tracking-wide text-ink-faint uppercase">{label}</div>
      <div
        className={
          tone === 'brand'
            ? 'text-brand-gradient mt-2 text-display leading-none font-bold tabular'
            : tone === 'warning'
              ? 'mt-2 text-display leading-none font-bold text-warning tabular'
              : 'mt-2 text-display leading-none font-bold text-ink tabular'
        }
      >
        {value}
      </div>
    </Card>
  );
}

export function Overview() {
  const { t, num, date } = useI18n();
  const { isAdmin } = useAuth();

  const routers = useQuery({ queryKey: ['routers', ''], queryFn: () => api.routers.list() });
  const operators = useQuery({ queryKey: ['operators'], queryFn: () => api.operators.list() });
  const packages = useQuery({ queryKey: ['packages', false], queryFn: () => api.packages.list() });

  // Only for admins. Staff get a 403 on the audit route, and firing a request
  // that is known to be refused just fills the server log with noise.
  const recent = useQuery({
    queryKey: ['audit', '', '', undefined],
    queryFn: () => api.audit.list({ limit: 8 }),
    enabled: isAdmin,
  });

  const all = routers.data?.routers ?? [];
  const live = all.filter((r) => r.status === 'live');
  const enrolling = all.filter((r) => r.status === 'enrolling');

  // The usual reason a new shop is not live: the operator has not pasted the
  // script yet, so no key has come back. Worth its own panel — it is the one
  // list somebody should act on each morning.
  const waiting = all.filter((r) => !r.hasPublicKey && r.status !== 'live');

  return (
    <>
      <PageHeader title={t('overview.title')} />

      {routers.error && <ErrorNote error={routers.error} onRetry={() => void routers.refetch()} />}
      {routers.isLoading && <Loading />}

      {routers.data && (
        <>
          <div className="mb-8 grid gap-5 sm:grid-cols-2 lg:grid-cols-4">
            <Stat label={t('overview.liveRouters')} value={num(live.length)} tone="brand" />
            <Stat
              label={t('overview.enrolling')}
              value={num(enrolling.length)}
              {...(enrolling.length > 0 ? { tone: 'warning' as const } : {})}
            />
            <Stat label={t('overview.operators')} value={num(operators.data?.operators.length ?? 0)} />
            <Stat label={t('overview.packages')} value={num(packages.data?.packages.length ?? 0)} />
          </div>

          {waiting.length > 0 && (
            <Card className="mb-8 border-warning/30">
              <div className="mb-4 flex items-center gap-2">
                <AlertTriangle className="size-4 text-warning" />
                <h2 className="text-h3 font-semibold">{t('overview.stuck')}</h2>
              </div>
              <ul className="space-y-2">
                {waiting.map((r) => (
                  <li key={r.id}>
                    <Link
                      to={`/routers/${r.id}`}
                      className="flex items-center justify-between gap-4 rounded-sm px-3 py-2 text-caption transition-colors hover:bg-elevated"
                    >
                      <span>
                        <span className="font-medium text-ink">{r.name}</span>
                        <span className="text-ink-faint"> — {r.operatorName}</span>
                      </span>
                      <code className="text-micro text-ink-faint">{r.nasIdentifier}</code>
                    </Link>
                  </li>
                ))}
              </ul>
            </Card>
          )}
        </>
      )}

      {isAdmin && (
        <Card>
          <h2 className="mb-4 text-h3 font-semibold">{t('overview.recent')}</h2>
          {recent.isLoading && <Loading />}
          {recent.data &&
            (recent.data.entries.length === 0 ? (
              <Empty />
            ) : (
              <ul className="space-y-3">
                {recent.data.entries.map((e) => (
                  <li key={e.id} className="flex items-baseline justify-between gap-4 text-caption">
                    <span className="min-w-0">
                      <Pill tone="info">{e.action}</Pill>
                      <span className="ms-2 text-ink-muted">
                        {e.actorName ?? e.actorType}
                      </span>
                      {e.reason && (
                        <span className="ms-2 truncate text-micro text-ink-faint">{e.reason}</span>
                      )}
                    </span>
                    <span className="shrink-0 text-micro whitespace-nowrap text-ink-faint">
                      {date(e.at)}
                    </span>
                  </li>
                ))}
              </ul>
            ))}
        </Card>
      )}

      {routers.data && all.length === 0 && (
        <Card>
          <p className="text-caption text-ink-muted">
            {t('common.none')} —{' '}
            <Link to="/routers" className="text-flame hover:underline">
              {t('routers.new')}
            </Link>
          </p>
        </Card>
      )}

      {/* Said on the page somebody looks at every morning, not buried in a
          document. "Live" here means a key was recorded — nothing has checked
          the tunnel, RADIUS or the walled garden. */}
      <p className="mt-8 text-center text-micro text-ink-faint">
        {t('routers.goLiveWarning')}
      </p>
    </>
  );
}
