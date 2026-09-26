import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { ShieldCheck, ShieldAlert, Search } from 'lucide-react';

import { api, type AuditEntry } from '../lib/api';
import { useI18n } from '../lib/i18n';
import {
  Button,
  Card,
  Cell,
  Empty,
  ErrorNote,
  Input,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  ShortId,
  Table,
} from '../components/ui';

/** Every action the system actually records. Anything not here is not logged. */
const ACTIONS = [
  'operator.created',
  'operator.updated',
  'site.created',
  'router.enrolled',
  'router.confirmed',
  'router.went_live',
  'package.created',
  'package.retired',
  'staff.created',
  'order.settled',
  'config.synced',
] as const;

function actionTone(action: string) {
  if (action.startsWith('order.')) return 'brand' as const;
  if (action.includes('retired') || action.includes('removed')) return 'danger' as const;
  if (action.includes('went_live') || action.includes('created')) return 'success' as const;
  return 'info' as const;
}

export function Audit() {
  const { t, date } = useI18n();

  const [action, setAction] = useState('');
  const [targetId, setTargetId] = useState('');
  const [pages, setPages] = useState<AuditEntry[][]>([]);
  const [before, setBefore] = useState<string | undefined>();

  const log = useQuery({
    queryKey: ['audit', action, targetId, before],
    queryFn: () =>
      api.audit.list({
        action: action || undefined,
        targetId: targetId || undefined,
        before,
        limit: 50,
      }),
  });

  const check = useMutation({ mutationFn: () => api.audit.verify() });

  // Pages are kept rather than replaced, so "load older" appends. The cursor is
  // keyset, not an offset — see the API client for why the server does it that
  // way.
  const entries = [...pages.flat(), ...(log.data?.entries ?? [])];

  return (
    <>
      <PageHeader
        title={t('audit.title')}
        subtitle={t('audit.subtitle')}
        action={
          <Button
            variant="secondary"
            compact
            loading={check.isPending}
            onClick={() => check.mutate()}
          >
            <ShieldCheck className="size-4" />
            {check.isPending ? t('audit.verifying') : t('audit.verify')}
          </Button>
        }
      />

      {check.data && (
        <Card
          className={
            check.data.intact
              ? 'mb-6 border-success/30 bg-[var(--tint-success)]'
              : 'mb-6 border-danger/40 bg-[var(--tint-danger)]'
          }
        >
          <div className="flex items-start gap-3">
            {check.data.intact ? (
              <ShieldCheck className="mt-0.5 size-5 shrink-0 text-success" />
            ) : (
              <ShieldAlert className="mt-0.5 size-5 shrink-0 text-danger" />
            )}
            <div>
              <p className="font-medium text-ink">
                {check.data.intact ? t('audit.intact') : t('audit.broken')}
              </p>
              {!check.data.intact && (
                <>
                  <p className="mt-1 text-caption text-ink-muted">{t('audit.brokenHelp')}</p>
                  <p className="mt-2 font-mono text-micro text-ink-faint">
                    {check.data.id} · {check.data.action} · #{check.data.position}
                  </p>
                  {check.data.reason && (
                    <p className="mt-1 text-micro text-danger">{check.data.reason}</p>
                  )}
                </>
              )}
              {check.data.intact && (
                <p className="mt-1 text-micro text-ink-muted">{t('audit.noSchedule')}</p>
              )}
            </div>
          </div>
        </Card>
      )}

      {check.error && <ErrorNote error={check.error} />}

      <div className="mb-5 flex flex-wrap gap-3">
        <Select
          className="h-11 w-56 text-caption"
          value={action}
          onChange={(e) => {
            setAction(e.target.value);
            setPages([]);
            setBefore(undefined);
          }}
        >
          <option value="">{t('common.all')}</option>
          {ACTIONS.map((a) => (
            <option key={a} value={a}>
              {a}
            </option>
          ))}
        </Select>

        <div className="relative">
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-ink-faint" />
          <Input
            dir="ltr"
            className="h-11 w-80 ps-9 text-caption"
            placeholder={t('audit.filterTarget')}
            value={targetId}
            onChange={(e) => {
              setTargetId(e.target.value);
              setPages([]);
              setBefore(undefined);
            }}
          />
        </div>
      </div>

      {log.isLoading && entries.length === 0 && <Loading />}
      {log.error && <ErrorNote error={log.error} onRetry={() => void log.refetch()} />}

      {entries.length === 0 && !log.isLoading && !log.error && <Empty />}

      {entries.length > 0 && (
        <>
          <Table
            head={[t('audit.when'), t('audit.who'), t('audit.action'), t('audit.target'), t('audit.why')]}
          >
            {entries.map((e) => (
              <Row key={e.id}>
                <Cell className="whitespace-nowrap text-ink-muted">{date(e.at)}</Cell>
                <Cell>
                  {/* A system actor has no name, and saying "system" is more
                      useful than a blank cell: it means a timer or a
                      command-line tool did it, not a person. */}
                  {e.actorName ?? <span className="text-ink-faint">{e.actorType}</span>}
                </Cell>
                <Cell>
                  <Pill tone={actionTone(e.action)}>{e.action}</Pill>
                </Cell>
                <Cell>
                  {e.targetId ? (
                    <span className="inline-flex items-center gap-2">
                      <span className="text-micro text-ink-faint">{e.targetType}</span>
                      <ShortId id={e.targetId} />
                    </span>
                  ) : (
                    '—'
                  )}
                </Cell>
                <Cell className="max-w-xs truncate text-ink-muted">{e.reason ?? '—'}</Cell>
              </Row>
            ))}
          </Table>

          {log.data?.nextBefore && (
            <div className="mt-5 flex justify-center">
              <Button
                variant="secondary"
                compact
                loading={log.isFetching}
                onClick={() => {
                  if (log.data) {
                    setPages((p) => [...p, log.data.entries]);
                    setBefore(log.data.nextBefore);
                  }
                }}
              >
                {t('audit.more')}
              </Button>
            </div>
          )}
        </>
      )}
    </>
  );
}
