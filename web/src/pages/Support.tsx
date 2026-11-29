import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { RotateCcw, Search } from 'lucide-react';

import { api, type Ticket, type TicketDetail } from '../lib/api';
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

// The support queue.
//
// ─── Why this page exists ────────────────────────────────────────────────
//
// The app's help button has written tickets since migration 0023 and nothing
// could read them. A complaint landed with a reference the customer could
// quote down the phone and disappeared, which is worse than having no help
// button — the customer believes somebody is reading.
//
// ─── Oldest first, like Applications and unlike everything else ──────────
//
// Every other list in this dashboard is newest-first, because it is somebody's
// history. A queue is not a history. Newest-first puts the oldest complaint on
// the last page where nobody looks, and the customer who has waited longest
// waits longest.
//
// ─── The number that matters is the wait, not the count ──────────────────
//
// A queue of five can sit at five for a month with the same five tickets in it
// and look perfectly healthy. So the header leads with how long the oldest open
// ticket has been waiting.

type Filter = Ticket['status'] | 'all';

export function Support() {
  const { t } = useI18n();
  const { can } = useAuth();
  const queries = useQueryClient();

  const [filter, setFilter] = useState<Filter>('open');
  const [search, setSearch] = useState('');
  const [typed, setTyped] = useState('');
  const [open, setOpen] = useState<Ticket | null>(null);

  const queue = useQuery({ queryKey: ['support', 'queue'], queryFn: api.support.queue });

  const tickets = useQuery({
    queryKey: ['support', 'tickets', filter, search],
    queryFn: () =>
      api.support.list({
        status: filter === 'all' ? undefined : filter,
        search: search || undefined,
      }),
  });

  const done = () => void queries.invalidateQueries({ queryKey: ['support'] });

  // Reopening is one click with no dialog: the reason is almost always that
  // the customer rang back, and making somebody explain how to undo a mistake
  // is how mistakes get left alone.
  const reopen = useMutation({
    mutationFn: (id: string) =>
      api.support.setStatus(id, { status: 'open' }, 'customer came back'),
    onSuccess: done,
  });

  const tabs: { key: Filter; label: string }[] = [
    { key: 'open', label: t('sup.filterOpen') },
    { key: 'pending', label: t('sup.filterPending') },
    { key: 'resolved', label: t('sup.filterResolved') },
    { key: 'all', label: t('sup.filterAll') },
  ];

  const rows = tickets.data?.items ?? [];
  const q = queue.data;

  return (
    <>
      <PageHeader
        title={t('nav.support')}
        subtitle={
          q && q.oldestOpenHours !== undefined
            ? t('sup.oldestWaiting').replace('{n}', String(q.oldestOpenHours))
            : t('sup.subtitle')
        }
      />

      <div className="mb-4 flex flex-wrap items-center gap-1">
        {tabs.map((tab) => (
          <Button
            key={tab.key}
            compact
            variant={filter === tab.key ? 'secondary' : 'ghost'}
            onClick={() => setFilter(tab.key)}
          >
            {tab.label}
            {tab.key === 'open' && q && q.open > 0 && (
              <span className="ms-1.5 tabular-nums text-ink-faint">{q.open}</span>
            )}
          </Button>
        ))}

        <form
          className="ms-auto flex items-center gap-1.5"
          onSubmit={(e) => {
            e.preventDefault();
            setSearch(typed.trim());
          }}
        >
          <Input
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            placeholder={t('sup.searchPlaceholder')}
            aria-label={t('sup.searchPlaceholder')}
          />
          <Button compact variant="ghost" type="submit">
            <Search className="size-3.5" />
          </Button>
        </form>
      </div>

      {tickets.isPending && <Loading />}
      {tickets.error && <ErrorNote error={tickets.error} onRetry={() => tickets.refetch()} />}

      {tickets.data && rows.length === 0 && (
        <Empty>{filter === 'open' ? t('sup.emptyOpen') : t('sup.emptyOther')}</Empty>
      )}

      {rows.length > 0 && (
        <Table
          head={[
            t('sup.reference'),
            t('sup.who'),
            t('sup.about'),
            t('sup.waiting'),
            t('sup.state'),
            '',
          ]}
        >
          {rows.map((tk) => (
            <Row key={tk.id}>
              <Cell>
                {/* dir=ltr so NL-1000 is not reversed in Arabic. This is the
                    string the customer reads out, so it has to match. */}
                <div dir="ltr" className="text-start font-medium tabular-nums text-ink">
                  {tk.reference}
                </div>
              </Cell>

              <Cell>
                <div className="text-ink">{tk.fullName}</div>
                <div dir="ltr" className="mt-0.5 text-start text-micro tabular-nums text-ink-faint">
                  {tk.phone}
                </div>
                {tk.userRole !== 'customer' && (
                  <div className="mt-0.5 text-micro text-ink-muted">{tk.userRole}</div>
                )}
              </Cell>

              <Cell>
                <div className="max-w-sm text-ink">{tk.subject}</div>
                <div className="mt-0.5 text-micro text-ink-faint">
                  {categoryLabel(tk.category, t)}
                  {tk.hasOrder && ` · ${t('sup.hasOrder')}`}
                  {tk.hasCard && ` · ${t('sup.hasCard')}`}
                </div>
              </Cell>

              <Cell>
                {/* Amber past a day. Not a threshold with meaning behind it —
                    it is a prompt, and the number beside it is the fact. */}
                <span
                  className={
                    tk.status !== 'resolved' && tk.waitingHours >= 24
                      ? 'tabular-nums text-warning'
                      : 'tabular-nums text-ink-muted'
                  }
                >
                  {tk.status === 'resolved' ? '—' : waitLabel(tk.waitingHours, t)}
                </span>
              </Cell>

              <Cell>
                <Pill tone={toneOf(tk.status)}>{statusLabel(tk.status, t)}</Pill>
              </Cell>

              <Cell>
                <div className="flex flex-nowrap items-center justify-end gap-1.5">
                  <Button compact variant="secondary" onClick={() => setOpen(tk)}>
                    {t('sup.read')}
                  </Button>
                  {tk.status === 'resolved' && can('support.write') && (
                    <Button
                      compact
                      variant="ghost"
                      loading={reopen.isPending && reopen.variables === tk.id}
                      onClick={() => reopen.mutate(tk.id)}
                    >
                      <RotateCcw className="size-3.5" />
                      {t('sup.reopen')}
                    </Button>
                  )}
                </div>
              </Cell>
            </Row>
          ))}
        </Table>
      )}

      {open && (
        <TicketDialog
          ticket={open}
          onClose={() => setOpen(null)}
          onDone={() => {
            setOpen(null);
            done();
          }}
        />
      )}
    </>
  );
}

// ─── Reading one ─────────────────────────────────────────────────────────

function TicketDialog({
  ticket,
  onClose,
  onDone,
}: {
  ticket: Ticket;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const { can } = useAuth();
  const [note, setNote] = useState('');

  // Fetched again rather than passed down, because the list does not carry
  // the body and reading it is the entire point of opening this.
  const detail = useQuery({
    queryKey: ['support', 'ticket', ticket.id],
    queryFn: () => api.support.get(ticket.id),
  });

  const d: TicketDetail | undefined = detail.data;
  const resolved = ticket.status === 'resolved';

  // Reading a ticket is support.read, which is what opened this panel.
  // Resolving it is support.write — a separate grant, so somebody can be
  // given the queue to read without being given the power to close cases.
  const mayResolve = can('support.write');

  return (
    <FormDialog
      open
      onOpenChange={(o) => {
        if (!o) onClose();
      }}
      title={ticket.reference}
      description={ticket.subject}
      submitLabel={
        resolved
          ? t('sup.alreadyResolved')
          : mayResolve
            ? t('sup.resolve')
            : t('common.close')
      }
      onSubmit={async (reason) => {
        // Read-only: the dialog closes, which is the only thing its one
        // button can honestly do for somebody who may not change the status.
        if (resolved || !mayResolve) return;

        // Required here AND on the server. The server is what makes it true;
        // this is what makes the agent see which field is missing instead of
        // a generic refusal.
        if (note.trim() === '') throw new Error(t('sup.noteRequired'));

        await api.support.setStatus(
          ticket.id,
          { status: 'resolved', note: note.trim() },
          reason,
        );
        onDone();
      }}
    >
      {detail.isPending && <Loading />}
      {detail.error && <ErrorNote error={detail.error} onRetry={() => detail.refetch()} />}

      {d && (
        <div className="space-y-4">
          <div>
            <div className="text-micro text-ink-faint">{t('sup.from')}</div>
            <div className="text-ink">{d.fullName}</div>
            {/* dir=ltr so "+967…" keeps its plus on the left in Arabic. */}
            <div dir="ltr" className="text-start tabular-nums text-ink-muted">
              {d.phone}
            </div>
          </div>

          <div>
            <div className="text-micro text-ink-faint">{t('sup.theyWrote')}</div>
            {/* whitespace-pre-wrap: they typed it on a phone keyboard and the
                line breaks are part of what they meant. */}
            <div className="mt-1 whitespace-pre-wrap rounded-lg bg-surface-sunken p-3 leading-relaxed text-ink">
              {d.body}
            </div>
          </div>

          {/* The screenshot, if they sent one.
              A data URI already in this response, so there is nothing to
              fetch and nothing to authenticate a second time. Opening it in
              a new tab is the whole interaction — an agent needs to read the
              error in it, and the panel is too narrow for that. */}
          {d.screenshotUrl && (
            <div>
              <div className="text-micro text-ink-faint">{t('sup.screenshot')}</div>
              <a
                href={d.screenshotUrl}
                target="_blank"
                rel="noreferrer"
                className="mt-1 block w-fit rounded-lg border border-subtle p-1 hover:border-brand"
              >
                <img
                  src={d.screenshotUrl}
                  alt={t('sup.screenshot')}
                  className="max-h-64 rounded"
                />
              </a>
            </div>
          )}

          {(d.orderId || d.cardId) && (
            <div>
              <div className="text-micro text-ink-faint">{t('sup.attached')}</div>
              <div className="mt-1 space-y-1 text-micro">
                {d.orderId && (
                  <div className="text-ink-muted">
                    {t('sup.order')}{' '}
                    <span dir="ltr" className="tabular-nums">{d.orderId.slice(0, 8)}</span>
                    {d.orderStatus ? ` · ${d.orderStatus}` : ''}
                  </div>
                )}
                {d.cardId && (
                  <div className="text-ink-muted">
                    {t('sup.card')}{' '}
                    <span dir="ltr" className="tabular-nums">{d.cardId.slice(0, 8)}</span>
                    {d.cardStatus ? ` · ${d.cardStatus}` : ''}
                  </div>
                )}
              </div>
            </div>
          )}

          {d.internalNote && (
            <div>
              <div className="text-micro text-ink-faint">{t('sup.lastNote')}</div>
              <div className="mt-1 whitespace-pre-wrap text-micro leading-relaxed text-ink-muted">
                {d.internalNote}
              </div>
            </div>
          )}

          {!resolved && mayResolve && (
            <Field label={t('sup.note')} hint={t('sup.noteHint')} required>
              <Input
                value={note}
                onChange={(e) => setNote(e.target.value)}
                placeholder={t('sup.notePlaceholder')}
              />
            </Field>
          )}
        </div>
      )}
    </FormDialog>
  );
}

// ─── Labels ──────────────────────────────────────────────────────────────

type T = (key: string) => string;

function statusLabel(s: Ticket['status'], t: T) {
  return t(`sup.status.${s}`);
}

function categoryLabel(c: Ticket['category'], t: T) {
  return t(`sup.category.${c}`);
}

function toneOf(s: Ticket['status']): 'warning' | 'info' | 'success' {
  switch (s) {
    case 'open':
      return 'warning';
    case 'pending':
      return 'info';
    default:
      return 'success';
  }
}

// Hours up to two days, then days. "73 hours" is a number somebody has to
// divide in their head before it means anything.
function waitLabel(hours: number, t: T) {
  if (hours < 1) return t('sup.justNow');
  if (hours < 48) return t('sup.hoursN').replace('{n}', String(hours));
  return t('sup.daysN').replace('{n}', String(Math.floor(hours / 24)));
}
