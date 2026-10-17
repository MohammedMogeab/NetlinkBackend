import { useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, PhoneCall, Store, UserPlus, XCircle } from 'lucide-react';

import { api, type Application } from '../lib/api';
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
  Table,
} from '../components/ui';
import { FormDialog } from '../components/FormDialog';

// The queue of people asking to join.
//
// ─── Why this page exists at all ─────────────────────────────────────────
//
// The public form on netlinks.dev writes a row and nothing else. Without a
// screen that row is invisible, and somebody who filled in the form waits for a
// call nobody knows to make — which is worse than having no form.
//
// ─── Oldest first ────────────────────────────────────────────────────────
//
// The API returns open applications oldest first, and "waiting" is the column
// that matters. A queue sorted newest-first quietly starves the person who
// applied three weeks ago, and they are the one most likely to ring and ask.
//
// ─── Approving is one transaction and three real records ─────────────────
//
// An operator, an agreed price, and a login. The dialog lists them before the
// button is pressed, because "approve" sounds like a status change and is not.

type Filter = 'open' | Application['status'];

export function Applications() {
  const { t } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const [filter, setFilter] = useState<Filter>('open');
  const [approving, setApproving] = useState<Application | null>(null);
  const [rejecting, setRejecting] = useState<Application | null>(null);

  const applications = useQuery({
    queryKey: ['applications', filter],
    queryFn: () => api.applications.list(filter === 'open' ? undefined : filter),
  });

  const done = () => void queries.invalidateQueries({ queryKey: ['applications'] });

  // Marking somebody as called is a one-click write with no dialog, so it needs
  // its own mutation rather than FormDialog's.
  const called = useMutation({
    mutationFn: (id: string) => api.applications.contacted(id, '', 'rang the applicant'),
    onSuccess: done,
  });

  const tabs: { key: Filter; label: string }[] = [
    { key: 'open', label: t('app.filterOpen') },
    { key: 'approved', label: t('app.filterApproved') },
    { key: 'rejected', label: t('app.filterRejected') },
  ];

  const rows = applications.data?.applications ?? [];

  return (
    <>
      <PageHeader title={t('nav.applications')} subtitle={t('app.subtitle')} />

      <div className="mb-4 flex gap-1">
        {tabs.map((tab) => (
          <Button
            key={tab.key}
            compact
            variant={filter === tab.key ? 'secondary' : 'ghost'}
            onClick={() => setFilter(tab.key)}
          >
            {tab.label}
          </Button>
        ))}
      </div>

      {applications.isPending && <Loading />}
      {applications.error && (
        <ErrorNote error={applications.error} onRetry={() => applications.refetch()} />
      )}

      {applications.data && rows.length === 0 && (
        <Empty>{filter === 'open' ? t('app.emptyOpen') : t('app.emptyOther')}</Empty>
      )}

      {rows.length > 0 && (
        <Table
          head={[
            t('app.who'),
            t('app.where'),
            t('app.size'),
            t('app.waiting'),
            t('app.state'),
            '',
          ]}
        >
          {rows.map((a) => (
            <Row key={a.id}>
              <Cell>
                <div className="font-medium text-ink">{a.legalName}</div>
                <div className="mt-0.5 text-micro text-ink-muted">{a.contactName}</div>
                {/* dir=ltr so "+967…" keeps its plus on the left in Arabic. */}
                <div dir="ltr" className="mt-0.5 text-start text-micro tabular-nums text-ink-faint">
                  {a.phone}
                  {a.email ? ` · ${a.email}` : ''}
                </div>
              </Cell>

              <Cell>
                <div>{a.city}</div>
                {a.district && <div className="mt-0.5 text-micro text-ink-faint">{a.district}</div>}
              </Cell>

              <Cell>
                <div className="text-micro text-ink-muted">
                  {t('app.shopsN').replace('{n}', String(a.shops))} ·{' '}
                  {t('app.routersN').replace('{n}', String(a.routers))}
                </div>
                {a.upstream && <div className="mt-0.5 text-micro text-ink-faint">{a.upstream}</div>}
                {a.note && (
                  <div className="mt-1 max-w-xs text-micro leading-relaxed text-ink-muted">
                    {a.note}
                  </div>
                )}
              </Cell>

              <Cell>
                {/* Amber past a week. Not a threshold with meaning behind it —
                    it is a prompt, and the number beside it is the fact. */}
                <span
                  className={
                    isOpen(a) && a.waitingDays >= 7
                      ? 'tabular-nums text-warning'
                      : 'tabular-nums text-ink-muted'
                  }
                >
                  {t('app.daysN').replace('{n}', String(a.waitingDays))}
                </span>
              </Cell>

              <Cell>
                <Pill tone={toneOf(a.status)}>{statusLabel(a.status, t)}</Pill>
                {a.locale === 'en' && (
                  <div className="mt-1 text-micro text-ink-faint">{t('app.inEnglish')}</div>
                )}
                {a.reviewNote && (
                  <div className="mt-1 max-w-xs text-micro text-ink-faint">{a.reviewNote}</div>
                )}
              </Cell>

              <Cell>
                {isOpen(a) && (
                  <div className="flex flex-nowrap items-center justify-end gap-1.5">
                    {a.status === 'new' && can('applications.write') && (
                      <Button
                        compact
                        variant="ghost"
                        loading={called.isPending && called.variables === a.id}
                        onClick={() => called.mutate(a.id)}
                      >
                        <PhoneCall className="size-3.5" />
                        {t('app.markCalled')}
                      </Button>
                    )}
                    {can('applications.decide') && (
                      <>
                        <Button compact variant="primary" data-action="approve" onClick={() => setApproving(a)}>
                          <CheckCircle2 className="size-3.5" />
                          {t('app.approve')}
                        </Button>
                        <Button compact variant="ghost" data-action="reject" onClick={() => setRejecting(a)}>
                          <XCircle className="size-3.5" />
                          {t('app.reject')}
                        </Button>
                      </>
                    )}
                  </div>
                )}
              </Cell>
            </Row>
          ))}
        </Table>
      )}

      {approving && (
        <ApproveDialog
          application={approving}
          onClose={() => setApproving(null)}
          onDone={() => {
            setApproving(null);
            done();
          }}
        />
      )}

      {rejecting && (
        <RejectDialog
          application={rejecting}
          onClose={() => setRejecting(null)}
          onDone={() => {
            setRejecting(null);
            done();
          }}
        />
      )}

      <p className="mt-6 text-micro leading-relaxed text-ink-faint">{t('app.footnote')}</p>
    </>
  );
}

function isOpen(a: Application) {
  return a.status === 'new' || a.status === 'contacted';
}

function toneOf(status: Application['status']) {
  return status === 'approved'
    ? 'success'
    : status === 'rejected'
      ? 'danger'
      : status === 'contacted'
        ? 'info'
        : 'warning';
}

// A map rather than a computed t() key, so every label is a literal the
// translation checker can see.
function statusLabel(status: Application['status'], t: (k: never) => string) {
  const key = {
    new: 'app.statusNew',
    contacted: 'app.statusContacted',
    approved: 'app.statusApproved',
    rejected: 'app.statusRejected',
  }[status];
  return t(key as never);
}

// ─── Approve ─────────────────────────────────────────────────────────────

function ApproveDialog({
  application,
  onClose,
  onDone,
}: {
  application: Application;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();

  // Pre-filled from the form and editable. The applicant's spelling is a claim;
  // what is typed here goes on every invoice we ever pay them, so it is read
  // once on purpose rather than copied silently.
  const [legalName, setLegalName] = useState(application.legalName);
  const [contactName, setContactName] = useState(application.contactName);
  const [phone, setPhone] = useState(application.phone);
  const [rate, setRate] = useState('');
  const [password, setPassword] = useState('');

  const rateMinor = useMemo(() => {
    const n = Number(rate);
    return Number.isFinite(n) && n > 0 ? Math.round(n * 100) : 0;
  }, [rate]);

  return (
    <FormDialog
      open
      onOpenChange={(v) => !v && onClose()}
      title={t('app.approveTitle')}
      description={t('app.approveBody')}
      submitLabel={t('app.approve')}
      onSubmit={async (reason) => {
        await api.applications.approve(
          application.id,
          {
            legalName: legalName.trim(),
            rateMinorPerGb: rateMinor,
            contactName: contactName.trim(),
            phone: phone.trim(),
            password,
            note: '',
          },
          reason,
        );
        onDone();
      }}
    >
      <Field label={t('app.legalName')} hint={t('app.legalNameHint')} required>
        <Input value={legalName} onChange={(e) => setLegalName(e.target.value)} required />
      </Field>

      <Field
        label={t('app.rate')}
        hint={t('app.rateHint')}
        warning={rateMinor === 0 ? t('app.rateEmptyWarning') : undefined}
      >
        <Input
          type="number"
          min="0"
          step="0.01"
          dir="ltr"
          placeholder="150.00"
          value={rate}
          onChange={(e) => setRate(e.target.value)}
        />
      </Field>

      <div className="rounded-sm border border-[var(--border-medium)] bg-raised p-4">
        <p className="flex items-center gap-2 text-caption font-medium text-ink">
          <UserPlus className="size-4 text-flame" />
          {t('app.loginTitle')}
        </p>
        <p className="mt-1 text-micro leading-relaxed text-ink-muted">{t('app.loginBody')}</p>

        <div className="mt-4 flex flex-col gap-4">
          <Field label={t('app.contactName')} required>
            <Input value={contactName} onChange={(e) => setContactName(e.target.value)} required />
          </Field>

          <Field label={t('app.phone')} hint={t('app.phoneHint')} required>
            <Input dir="ltr" value={phone} onChange={(e) => setPhone(e.target.value)} required />
          </Field>

          <Field label={t('app.password')} hint={t('app.passwordHint')} required>
            <Input
              dir="ltr"
              minLength={8}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              required
            />
          </Field>
        </div>
      </div>

      {/* Said before the button, not after. "Approve" sounds like a status
          change; it is three records and a password somebody has to deliver. */}
      <ul className="flex flex-col gap-1.5 text-micro text-ink-muted">
        <li className="flex items-start gap-2">
          <Store className="mt-px size-3.5 shrink-0 text-ink-faint" />
          {t('app.willCreate1')}
        </li>
        <li className="flex items-start gap-2">
          <UserPlus className="mt-px size-3.5 shrink-0 text-ink-faint" />
          {t('app.willCreate2')}
        </li>
      </ul>
    </FormDialog>
  );
}

// ─── Reject ──────────────────────────────────────────────────────────────

function RejectDialog({
  application,
  onClose,
  onDone,
}: {
  application: Application;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const [why, setWhy] = useState('');

  return (
    <FormDialog
      open
      onOpenChange={(v) => !v && onClose()}
      title={t('app.rejectTitle')}
      description={t('app.rejectBody').replace('{name}', application.legalName)}
      submitLabel={t('app.reject')}
      onSubmit={async (reason) => {
        await api.applications.reject(application.id, why.trim(), reason);
        onDone();
      }}
    >
      {/* Required by the server too, not only here: a rejected row with no
          reason cannot answer the phone call it causes. */}
      <Field label={t('app.rejectWhy')} hint={t('app.rejectWhyHint')} required>
        <Input value={why} onChange={(e) => setWhy(e.target.value)} required />
      </Field>
    </FormDialog>
  );
}

export default Applications;
