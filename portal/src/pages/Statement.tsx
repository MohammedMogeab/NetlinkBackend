import { useMemo, useRef, useState } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ApiError, Portal, newKey } from '../lib/api';
import type { Line, Statement as St } from '../lib/api';
import { useData } from '../lib/useData';
import { useI18n } from '../lib/i18n';
import {
  bytes as fmtBytes,
  dayShort,
  dayFull,
  gb,
  gbToBytes,
  majorToMinor,
  money,
  monthName,
  percent,
  rate as fmtRate,
} from '../lib/format';
import { Button, Card, Chip, Failed, Loading, Num, Table, Td, Th } from '../components/ui';
import { statusTone } from './Overview';

// One month's invoice.
//
// Three blocks, in this order and for this reason:
//
//   1. the number, big, with the rate it came from
//   2. why your router disagrees — BEFORE the breakdown
//   3. the breakdown, grouped by shop
//
// Block 2 is the whole design. Without it every operator disputes every month,
// because their router counts its own interface and we count what sessions
// reported, and those can never match. Explaining the gap before showing the
// number turns a monthly argument into a monthly non-event.

export function Statement() {
  const { id = '' } = useParams();
  const { status, data, error, reload } = useData(
    (signal) => Portal.statement(id, signal),
    [id],
  );

  if (status === 'loading') return <Loading />;
  if (status === 'failed') return <Failed error={error} onRetry={reload} />;

  return <StatementView initial={data} onChanged={reload} />;
}

function StatementView({ initial, onChanged }: { initial: St; onChanged: () => void }) {
  const { t, locale } = useI18n();
  const [st, setSt] = useState(initial);

  const lines = st.lines ?? [];

  // Grouped by shop, because an operator thinks per shop and not per day. The
  // per-day rows stay inside each group — that is where they look when one
  // month is odd.
  const groups = useMemo(() => {
    const byRouter = new Map<string, { name: string; lines: Line[]; bytes: number; minor: number }>();
    for (const l of lines) {
      const g = byRouter.get(l.routerId) ?? { name: l.routerName, lines: [], bytes: 0, minor: 0 };
      g.lines.push(l);
      g.bytes += l.inBytes + l.outBytes;
      g.minor += l.amountMinor;
      byRouter.set(l.routerId, g);
    }
    return [...byRouter.entries()]
      .map(([id, g]) => ({ id, ...g }))
      .sort((a, b) => b.bytes - a.bytes);
  }, [lines]);

  // Every distinct rate in the month. More than one means the price changed
  // partway through, which is the most likely cause of "this is less than last
  // month" and is already in the data.
  const rates = useMemo(() => [...new Set(lines.map((l) => l.minorPerGb))], [lines]);

  // The day a rate first differs from the one before it, so the row can be
  // marked. Computed over the whole month, not per group.
  const changeDays = useMemo(() => {
    const byDay = new Map<string, number>();
    for (const l of [...lines].sort((a, b) => a.day.localeCompare(b.day))) {
      if (!byDay.has(l.day)) byDay.set(l.day, l.minorPerGb);
    }
    const out = new Set<string>();
    let prev: number | null = null;
    for (const [day, rate] of byDay) {
      if (prev !== null && rate !== prev) out.add(day);
      prev = rate;
    }
    return out;
  }, [lines]);

  const unbilled = st.unbilledBytes;

  return (
    <>
      <div className="no-print mb-5">
        <Link to="/statements" className="text-sm text-ink-muted hover:text-ink">
          ← {t('statement.back')}
        </Link>
      </div>

      {/* ─── 1. The number ──────────────────────────────────────────────── */}
      <Card className="print-break">
        <div className="flex flex-wrap items-start justify-between gap-4 px-5 pt-5">
          <div>
            <h1 className="text-xl font-semibold tracking-tight text-ink">
              {monthName(st.period.start, locale)}
            </h1>
            <p className="mt-1 text-xs text-ink-muted">
              {t('statement.issuedOn', { date: dayFull(st.issuedAt.slice(0, 10), locale) })}
              {st.paidAt && ` · ${t('statement.paidOn', { date: dayFull(st.paidAt.slice(0, 10), locale) })}`}
            </p>
          </div>
          <div className="flex items-center gap-3">
            <Chip tone={statusTone(st.status)}>{t(`status.${st.status}`)}</Chip>
            <Button onClick={() => window.print()}>{t('statement.print')}</Button>
          </div>
        </div>

        <div className="px-5 pt-6 pb-6">
          <div className="tnum text-3xl font-semibold tracking-tight text-flame sm:text-4xl">
            {money(st.amount.minor, locale, st.amount.currency)}
          </div>
          <p className="tnum mt-1.5 text-sm text-ink-muted">
            {rates.length === 1 && rates[0] !== undefined
              ? t('statement.atRate', {
                  gb: gb(st.totalBytes, locale),
                  rate: fmtRate(rates[0], locale, st.amount.currency),
                })
              : `${gb(st.totalBytes, locale)} ${t('common.gb')}`}
          </p>
          {st.note && <p className="mt-3 text-sm text-ink-muted">{st.note}</p>}
        </div>
      </Card>

      {/* ─── 2. Why your router says something else ─────────────────────── */}
      <Card className="print-break mt-4" title={t('reconcile.title')}>
        <dl className="px-5 pb-1 text-sm">
          <div className="flex items-baseline justify-between border-b border-line/60 py-2.5">
            <dt className="text-ink-muted">{t('reconcile.billed')}</dt>
            <dd className="font-medium text-ink">
              <Num>{gb(st.totalBytes, locale)} {t('common.gb')}</Num>
            </dd>
          </div>
          <div className="flex items-baseline justify-between border-b border-line/60 py-2.5">
            <dt className="text-ink-muted">{t('reconcile.unbilled')}</dt>
            <dd className={`font-medium ${unbilled > 0 ? 'text-warning' : 'text-ink'}`}>
              <Num>{gb(unbilled, locale)} {t('common.gb')}</Num>
            </dd>
          </div>
          {/* The SUM, not our billed figure again.
              The first version repeated totalBytes here, so the panel read
              "668.31 + 8.30 = 668.31" — arithmetic that is correct (unbilled
              bytes are not invoiced) and looks broken, which on a page about
              money is worse than saying nothing. The sum is also the number
              the operator actually wants: a floor on what crossed their
              router, to compare their own counter against. */}
          <div className="flex items-baseline justify-between py-3">
            <dt className="font-medium text-ink">{t('reconcile.atLeast')}</dt>
            <dd className="font-semibold text-ink">
              <Num>
                {gb(st.totalBytes + unbilled, locale)} {t('common.gb')}
              </Num>
            </dd>
          </div>
        </dl>

        <p className="px-5 pb-5 text-sm leading-relaxed text-ink-muted">{t('reconcile.note')}</p>

        {/* Not a footnote when it is not zero. A non-zero figure here means
            usage was served at this operator's routers for codes we could not
            match — our fault, with a byte count attached. */}
        {unbilled > 0 && (
          <p className="mx-5 mb-5 rounded-xl border border-warning/30 bg-warning/5 px-4 py-3 text-sm leading-relaxed text-ink">
            {t('reconcile.warning', { gb: gb(unbilled, locale) })}
          </p>
        )}
      </Card>

      {/* ─── 3. The breakdown ───────────────────────────────────────────── */}
      <Card className="mt-4" title={t('lines.title')}>
        {groups.length === 0 ? (
          <p className="px-5 py-10 text-center text-sm text-ink-muted">{t('lines.empty')}</p>
        ) : (
          <div className="space-y-6 pb-5">
            {groups.map((g) => (
              <div key={g.id} className="print-break">
                <div className="flex items-baseline justify-between px-5 pb-2">
                  <h3 className="text-sm font-semibold text-ink">{g.name}</h3>
                  <span className="tnum text-sm text-ink-muted">
                    {gb(g.bytes, locale)} {t('common.gb')} ·{' '}
                    {money(g.minor, locale, st.amount.currency)}
                  </span>
                </div>
                <Table>
                  <thead>
                    <tr>
                      <Th>{t('lines.day')}</Th>
                      <Th align="end">{t('lines.down')}</Th>
                      <Th align="end">{t('lines.up')}</Th>
                      <Th align="end">{t('lines.total')}</Th>
                      <Th align="end">{t('lines.rate')}</Th>
                      <Th align="end">{t('lines.amount')}</Th>
                    </tr>
                  </thead>
                  <tbody>
                    {g.lines.map((l) => (
                      <tr key={`${l.day}-${l.routerId}`}>
                        <Td numeric>{dayShort(l.day, locale)}</Td>
                        {/* Output is what the customer downloaded; input is
                            what they uploaded. RFC 2866 names them from the
                            router's point of view, which is the opposite of
                            what a person means by "download". */}
                        <Td align="end" numeric>{fmtBytes(l.outBytes, locale)}</Td>
                        <Td align="end" numeric>{fmtBytes(l.inBytes, locale)}</Td>
                        <Td align="end" numeric>{fmtBytes(l.inBytes + l.outBytes, locale)}</Td>
                        <Td align="end" numeric>
                          <span className={changeDays.has(l.day) ? 'text-gold' : undefined}>
                            {fmtRate(l.minorPerGb, locale, st.amount.currency)}
                            {changeDays.has(l.day) && (
                              <span title={t('lines.rateChanged')} className="ms-1">
                                ⚑
                              </span>
                            )}
                          </span>
                        </Td>
                        <Td align="end" numeric>{money(l.amountMinor, locale, st.amount.currency)}</Td>
                      </tr>
                    ))}
                  </tbody>
                </Table>
              </div>
            ))}
          </div>
        )}

        {rates.length > 1 && (
          <p className="border-t border-line px-5 py-3 text-xs text-gold">
            ⚑ {t('lines.rateChanged')}
          </p>
        )}
      </Card>

      {/* ─── The one thing an operator may write ────────────────────────── */}
      <ClaimPanel st={st} onSaved={(next) => { setSt(next); onChanged(); }} />
    </>
  );
}

// ─── Confirm or dispute ──────────────────────────────────────────────────

function ClaimPanel({ st, onSaved }: { st: St; onSaved: (next: St) => void }) {
  const { t, locale } = useI18n();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState<'agree' | 'dispute' | null>(null);
  const [error, setError] = useState<string | null>(null);

  const [gbValue, setGbValue] = useState(() => (st.totalBytes / 1_000_000_000).toFixed(2));
  const [amount, setAmount] = useState(() => (st.amount.minor / 100).toFixed(2));
  const [note, setNote] = useState('');

  // One key per intention, made when the panel mounts and reused for every
  // retry. Generating it at submit time would make a double-press two writes,
  // which is the entire failure the header exists to prevent.
  const agreeKey = useRef(newKey());
  const disputeKey = useRef(newKey());

  const live = gbToBytes(Number(gbValue) || 0);
  const drift = st.totalBytes > 0 ? ((live - st.totalBytes) / st.totalBytes) * 100 : 0;

  async function run(kind: 'agree' | 'dispute') {
    setBusy(kind);
    setError(null);
    try {
      const next =
        kind === 'agree'
          ? await Portal.agree(st.id, agreeKey.current)
          : await Portal.dispute(
              st.id,
              { bytes: live, amountMinor: majorToMinor(Number(amount) || 0), note: note.trim() },
              disputeKey.current,
            );
      // The server answers with the statement as it now stands, so the screen
      // shows what was stored rather than what was sent.
      onSaved({ ...next, lines: st.lines });
      setOpen(false);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : t('common.error'));
    } finally {
      setBusy(null);
    }
  }

  if (st.status === 'paid' && !st.claim) {
    return (
      <p className="mt-4 text-center text-xs text-ink-faint">{t('claim.paidLocked')}</p>
    );
  }

  const field =
    'w-full rounded-xl border border-line bg-raised px-4 py-2.5 text-sm text-ink placeholder:text-ink-faint outline-none focus:border-flame';

  return (
    <Card className="mt-4 print-break" title={t('claim.title')}>
      {st.claim ? (
        <div className="px-5 pb-5">
          <dl className="text-sm">
            <div className="flex items-baseline justify-between border-b border-line/60 py-2.5">
              <dt className="text-ink-muted">{t('claim.ourBytes')}</dt>
              <dd className="tnum text-ink">
                {gb(st.totalBytes, locale)} {t('common.gb')} ·{' '}
                {money(st.amount.minor, locale, st.amount.currency)}
              </dd>
            </div>
            <div className="flex items-baseline justify-between border-b border-line/60 py-2.5">
              <dt className="text-ink-muted">{t('claim.yourBytes')}</dt>
              <dd className="tnum text-ink">
                {gb(st.claim.bytes, locale)} {t('common.gb')} ·{' '}
                {money(st.claim.amount.minor, locale, st.claim.amount.currency)}
              </dd>
            </div>
            <div className="flex items-baseline justify-between py-2.5">
              <dt className="text-ink-muted">{t('claim.difference')}</dt>
              <dd
                className={`tnum font-medium ${
                  Math.abs(st.claim.driftPercent) < 0.05 ? 'text-success' : 'text-warning'
                }`}
              >
                {Math.abs(st.claim.driftPercent) < 0.05
                  ? t('claim.same')
                  : st.claim.driftPercent > 0
                    ? t('claim.above', { pct: percent(st.claim.driftPercent, locale) })
                    : t('claim.below', { pct: percent(Math.abs(st.claim.driftPercent), locale) })}
              </dd>
            </div>
          </dl>

          {st.claim.note && (
            <p className="mt-3 rounded-xl border border-line bg-elevated px-4 py-3 text-sm text-ink">
              {st.claim.note}
            </p>
          )}

          <p className="mt-3 text-xs text-ink-faint">
            {t('claim.recorded', { date: dayFull(st.claim.recordedAt.slice(0, 10), locale) })}
          </p>

          {st.status !== 'paid' && (
            <Button className="mt-4" onClick={() => setOpen(true)}>
              {t('claim.change')}
            </Button>
          )}
        </div>
      ) : (
        <div className="px-5 pb-5">
          <p className="text-sm leading-relaxed text-ink-muted">{t('claim.body')}</p>
          <div className="no-print mt-4 flex flex-wrap gap-3">
            <Button variant="primary" onClick={() => run('agree')} disabled={busy !== null}>
              {busy === 'agree' ? t('claim.agreeWorking') : t('claim.agree')}
            </Button>
            <Button onClick={() => setOpen(true)} disabled={busy !== null}>
              {t('claim.disagree')}
            </Button>
          </div>
        </div>
      )}

      {open && (
        <div className="no-print border-t border-line px-5 py-5">
          <h3 className="text-sm font-semibold text-ink">{t('claim.formTitle')}</h3>

          <div className="mt-4 grid gap-4 sm:grid-cols-2">
            <div>
              <label htmlFor="claim-gb" className="mb-1.5 block text-xs text-ink-muted">
                {t('claim.bytes')} ({t('claim.bytesUnit')})
              </label>
              <input
                id="claim-gb"
                type="number"
                min="0"
                step="0.01"
                dir="ltr"
                value={gbValue}
                onChange={(e) => setGbValue(e.target.value)}
                className={`${field} tnum text-start`}
              />
            </div>
            <div>
              <label htmlFor="claim-amount" className="mb-1.5 block text-xs text-ink-muted">
                {t('claim.amount')} ({t('claim.amountUnit')})
              </label>
              <input
                id="claim-amount"
                type="number"
                min="0"
                step="0.01"
                dir="ltr"
                value={amount}
                onChange={(e) => setAmount(e.target.value)}
                className={`${field} tnum text-start`}
              />
            </div>
          </div>

          {/* The difference, live, before they submit. Shown with the same
              arithmetic the server uses, so an operator can check their own
              figure first instead of discovering the gap in a phone call. */}
          <p className="tnum mt-3 text-xs text-ink-muted">
            {t('claim.difference')}:{' '}
            {Math.abs(drift) < 0.05
              ? t('claim.same')
              : drift > 0
                ? t('claim.above', { pct: percent(drift, locale) })
                : t('claim.below', { pct: percent(Math.abs(drift), locale) })}
          </p>

          <div className="mt-4">
            <label htmlFor="claim-note" className="mb-1.5 block text-xs text-ink-muted">
              {t('claim.note')}
            </label>
            <textarea
              id="claim-note"
              rows={3}
              value={note}
              onChange={(e) => setNote(e.target.value)}
              placeholder={t('claim.notePlaceholder')}
              className={field}
            />
            {note.trim() === '' && (
              <p className="mt-1.5 text-[11px] text-ink-faint">{t('claim.noteRequired')}</p>
            )}
          </div>

          <p className="mt-4 rounded-xl border border-line bg-elevated px-4 py-3 text-xs leading-relaxed text-ink-muted">
            {t('claim.frozen')}
          </p>

          {error && (
            <p role="alert" className="mt-3 text-sm text-danger">
              {error}
            </p>
          )}

          <div className="mt-4 flex gap-3">
            <Button
              variant="primary"
              onClick={() => run('dispute')}
              disabled={busy !== null || note.trim() === ''}
            >
              {busy === 'dispute' ? t('claim.agreeWorking') : t('claim.submit')}
            </Button>
            <Button variant="quiet" onClick={() => setOpen(false)} disabled={busy !== null}>
              {t('claim.cancel')}
            </Button>
          </div>
        </div>
      )}
    </Card>
  );
}
