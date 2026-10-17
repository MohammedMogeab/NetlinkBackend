import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Plus } from 'lucide-react';

import { api, type Enrolment } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import {
  Button,
  Cell,
  Empty,
  ErrorNote,
  Field,
  Input,
  Loading,
  PageHeader,
  Pill,
  Row,
  Select,
  ShortId,
  statusTone,
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';
import { RouterScript } from '../components/RouterScript';

export function Routers() {
  const { t } = useI18n();
  const { can } = useAuth();
  const navigate = useNavigate();
  const queries = useQueryClient();

  const [status, setStatus] = useState('');
  const [enrolling, setEnrolling] = useState(false);

  // Held after the dialog closes, because this is the only time the script
  // exists. It is generated once, never stored, and cannot be asked for again —
  // losing it means enrolling the router a second time.
  const [issued, setIssued] = useState<Enrolment | null>(null);

  const routers = useQuery({
    queryKey: ['routers', status],
    queryFn: () => api.routers.list(status ? { status } : {}),
  });

  const sites = useQuery({ queryKey: ['sites'], queryFn: () => api.sites.list() });

  const enrol = useMutation({
    mutationFn: ({ input, reason }: { input: Parameters<typeof api.routers.enrol>[0]; reason: string }) =>
      api.routers.enrol(input, reason),
    onSuccess: (result) => {
      setIssued(result);
      void queries.invalidateQueries({ queryKey: ['routers'] });
    },
  });

  const [form, setForm] = useState({
    siteId: '',
    name: '',
    nasIdentifier: '',
    routerosVersion: '',
    boardModel: '',
    hotspotProfile: '',
    listenPort: '',
  });

  return (
    <>
      <PageHeader
        title={t('routers.title')}
        subtitle={t('routers.subtitle')}
        action={
          can('routers.write') && (
            <Button variant="primary" compact onClick={() => setEnrolling(true)}>
              <Plus className="size-4" />
              {t('routers.new')}
            </Button>
          )
        }
      />

      <div className="mb-5 flex gap-3">
        <Select
          className="h-11 w-48 text-caption"
          value={status}
          onChange={(e) => setStatus(e.target.value)}
        >
          <option value="">{t('common.all')}</option>
          <option value="enrolling">{t('status.enrolling')}</option>
          <option value="live">{t('status.live')}</option>
          <option value="suspended">{t('status.suspended')}</option>
          <option value="offline">{t('status.offline')}</option>
        </Select>
      </div>

      {routers.isLoading && <Loading />}
      {routers.error && <ErrorNote error={routers.error} onRetry={() => void routers.refetch()} />}

      {routers.data &&
        (routers.data.routers.length === 0 ? (
          <Empty />
        ) : (
          <Table
            head={[
              t('routers.name'),
              t('sites.operator'),
              t('routers.nas'),
              t('routers.address'),
              t('operators.status'),
              t('routers.key'),
              '',
            ]}
          >
            {routers.data.routers.map((r) => (
              <Row key={r.id} onClick={() => navigate(`/routers/${r.id}`)}>
                <Cell>
                  <div className="font-medium">{r.name}</div>
                  <div className="text-micro text-ink-faint">{r.siteName}</div>
                </Cell>
                <Cell className="text-ink-muted">{r.operatorName}</Cell>
                <Cell>
                  <code className="text-micro">{r.nasIdentifier}</code>
                </Cell>
                <Cell>
                  <code className="text-micro" dir="ltr">
                    {r.tunnelIp ?? '—'}
                  </code>
                </Cell>
                <Cell>
                  <Pill tone={statusTone(r.status)}>{t(`status.${r.status}` as never)}</Pill>
                </Cell>
                <Cell>
                  {/* The usual reason a new shop is not live: the operator has
                      not run the script yet. Worth its own column. */}
                  <Pill tone={r.hasPublicKey ? 'success' : 'warning'}>
                    {r.hasPublicKey ? t('routers.keyRecorded') : t('routers.keyWaiting')}
                  </Pill>
                </Cell>
                <Cell>
                  <ShortId id={r.id} />
                </Cell>
              </Row>
            ))}
          </Table>
        ))}

      <FormDialog
        open={enrolling}
        onOpenChange={setEnrolling}
        title={t('routers.new')}
        submitLabel={t('routers.new')}
        onSubmit={async (reason) => {
          await enrol.mutateAsync({
            input: {
              siteId: form.siteId,
              name: form.name,
              nasIdentifier: form.nasIdentifier,
              routerosVersion: form.routerosVersion,
              boardModel: form.boardModel || undefined,
              hotspotProfile: form.hotspotProfile || undefined,
              listenPort: form.listenPort ? Number(form.listenPort) : undefined,
            },
            reason,
          });
        }}
      >
        <Field label={t('sites.title')} required>
          <Select
            value={form.siteId}
            onChange={(e) => setForm({ ...form, siteId: e.target.value })}
            required
          >
            <option value="">—</option>
            {sites.data?.sites.map((s) => (
              <option key={s.id} value={s.id}>
                {s.operatorName} — {s.name} ({s.city})
              </option>
            ))}
          </Select>
        </Field>

        <Field label={t('routers.name')} required>
          <Input
            value={form.name}
            onChange={(e) => setForm({ ...form, name: e.target.value })}
            required
          />
        </Field>

        <Field label={t('routers.nas')} required warning={t('routers.nasWarning')}>
          <Input
            dir="ltr"
            placeholder="nl-sanaa-01"
            value={form.nasIdentifier}
            onChange={(e) => setForm({ ...form, nasIdentifier: e.target.value })}
            required
          />
        </Field>

        <Field label={t('routers.version')} required>
          <Input
            dir="ltr"
            placeholder="7.14.2"
            value={form.routerosVersion}
            onChange={(e) => setForm({ ...form, routerosVersion: e.target.value })}
            required
          />
        </Field>

        <Field label={t('routers.board')}>
          <Input
            dir="ltr"
            placeholder="hAP ac2"
            value={form.boardModel}
            onChange={(e) => setForm({ ...form, boardModel: e.target.value })}
          />
        </Field>

        <Field label={t('routers.hotspotProfile')} hint={t('routers.hotspotHint')}>
          <Input
            dir="ltr"
            placeholder="hsprof1"
            value={form.hotspotProfile}
            onChange={(e) => setForm({ ...form, hotspotProfile: e.target.value })}
          />
        </Field>

        <Field label={t('routers.listenPort')}>
          <Input
            dir="ltr"
            inputMode="numeric"
            value={form.listenPort}
            onChange={(e) => setForm({ ...form, listenPort: e.target.value })}
          />
        </Field>
      </FormDialog>

      {issued && <RouterScript enrolment={issued} onClose={() => setIssued(null)} />}
    </>
  );
}
