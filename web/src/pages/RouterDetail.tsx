import { useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, ArrowRight, KeyRound, Zap } from 'lucide-react';

import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import {
  Button,
  Card,
  CopyButton,
  ErrorNote,
  Field,
  Input,
  Loading,
  PageHeader,
  Pill,
  statusTone,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

export function RouterDetail() {
  const { id = '' } = useParams();
  const { t, date, dir } = useI18n();
  const { can } = useAuth();
  const navigate = useNavigate();
  const queries = useQueryClient();

  const [confirming, setConfirming] = useState(false);
  const [goingLive, setGoingLive] = useState(false);
  const [publicKey, setPublicKey] = useState('');

  const router = useQuery({ queryKey: ['router', id], queryFn: () => api.routers.get(id) });

  const refresh = () => {
    void queries.invalidateQueries({ queryKey: ['router', id] });
    void queries.invalidateQueries({ queryKey: ['routers'] });
  };

  const confirm = useMutation({
    mutationFn: ({ key, reason }: { key: string; reason: string }) =>
      api.routers.confirm(id, key, reason),
    onSuccess: refresh,
  });

  const goLive = useMutation({
    mutationFn: (reason: string) => api.routers.goLive(id, reason),
    onSuccess: refresh,
  });

  if (router.isLoading) return <Loading />;
  if (router.error) return <ErrorNote error={router.error} onRetry={() => void router.refetch()} />;
  if (!router.data) return null;

  const r = router.data;
  const Back = dir === 'rtl' ? ArrowRight : ArrowLeft;

  const facts: Array<[string, React.ReactNode]> = [
    [t('sites.operator'), r.operatorName],
    [t('sites.title'), r.siteName],
    [
      t('routers.nas'),
      <code key="nas" className="text-caption">
        {r.nasIdentifier}
      </code>,
    ],
    [
      t('routers.address'),
      r.tunnelIp ? (
        <span key="ip" className="inline-flex items-center gap-1">
          <code dir="ltr" className="text-caption">
            {r.tunnelIp}
          </code>
          <CopyButton value={r.tunnelIp} label="" />
        </span>
      ) : (
        '—'
      ),
    ],
    [
      t('routers.key'),
      <Pill key="key" tone={r.hasPublicKey ? 'success' : 'warning'}>
        {r.hasPublicKey ? t('routers.keyRecorded') : t('routers.keyWaiting')}
      </Pill>,
    ],
    [t('routers.version'), r.routerosVersion ?? t('common.unknown')],
    [t('routers.board'), r.boardModel ?? t('common.unknown')],
    [t('routers.revision'), String(r.revision)],
    [t('routers.lastSeen'), date(r.lastSeenAt)],
  ];

  return (
    <>
      <button
        type="button"
        onClick={() => navigate('/routers')}
        className="mb-6 inline-flex items-center gap-2 text-caption text-ink-muted transition-colors hover:text-flame"
      >
        <Back className="size-4" />
        {t('routers.title')}
      </button>

      <PageHeader
        title={r.name}
        subtitle={r.siteName}
        action={<Pill tone={statusTone(r.status)}>{t(`status.${r.status}` as never)}</Pill>}
      />

      <div className="grid gap-6 md:grid-cols-[2fr_1fr]">
        <Card>
          <dl className="space-y-4">
            {facts.map(([label, value]) => (
              <div key={label} className="flex items-baseline justify-between gap-4">
                <dt className="text-caption text-ink-faint">{label}</dt>
                <dd className="text-caption text-ink">{value}</dd>
              </div>
            ))}
          </dl>
        </Card>

        <div className="space-y-4">
          {/* The two steps, in order, and only the one that is next.
              Showing "take it live" beside "confirm the key" invites doing them
              in the wrong order — which the server refuses, but only after
              somebody has tried and been confused by it. */}
          {!r.hasPublicKey && can('routers.write') && (
            <Card>
              <h2 className="mb-2 text-h3 font-semibold">{t('routers.confirm')}</h2>
              <p className="mb-4 text-caption text-ink-muted">{t('routers.scriptNext')}</p>
              <Button variant="primary" compact className="w-full" onClick={() => setConfirming(true)}>
                <KeyRound className="size-4" />
                {t('routers.confirm')}
              </Button>
            </Card>
          )}

          {r.hasPublicKey && r.status !== 'live' && can('routers.write') && (
            <Card>
              <h2 className="mb-2 text-h3 font-semibold">{t('routers.goLive')}</h2>
              <p className="mb-3 text-caption text-ink-muted">{t('routers.waitMinute')}</p>
              <div className="mb-4 rounded-sm bg-[var(--tint-warning)] p-3 text-micro text-warning">
                {t('routers.goLiveWarning')}
              </div>
              <Button variant="primary" compact className="w-full" onClick={() => setGoingLive(true)}>
                <Zap className="size-4" />
                {t('routers.goLive')}
              </Button>
            </Card>
          )}

          <Card>
            <div className="text-micro text-ink-faint">ID</div>
            <div className="mt-1 flex items-center gap-2">
              <code className="text-micro break-all">{r.id}</code>
              <CopyButton value={r.id} label="" />
            </div>
          </Card>
        </div>
      </div>

      <FormDialog
        open={confirming}
        onOpenChange={setConfirming}
        title={t('routers.confirm')}
        submitLabel={t('routers.confirm')}
        onSubmit={async (reason) => {
          await confirm.mutateAsync({ key: publicKey.trim(), reason });
          setPublicKey('');
        }}
      >
        <Field label={t('routers.publicKey')} hint={t('routers.publicKeyHint')} required>
          <Input
            dir="ltr"
            className="font-mono text-caption"
            value={publicKey}
            onChange={(e) => setPublicKey(e.target.value)}
            required
          />
        </Field>
      </FormDialog>

      <FormDialog
        open={goingLive}
        onOpenChange={setGoingLive}
        title={t('routers.goLive')}
        description={t('routers.goLiveWarning')}
        submitLabel={t('routers.goLive')}
        onSubmit={async (reason) => {
          await goLive.mutateAsync(reason);
        }}
      >
        <p className="text-caption text-ink-muted">{r.name}</p>
      </FormDialog>
    </>
  );
}
