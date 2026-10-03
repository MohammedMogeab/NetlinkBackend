import { useCallback, useEffect, useRef, useState } from 'react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { Pause, Play, RotateCcw, Wifi } from 'lucide-react';

import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';

/**
 * Roaming, as something you do rather than something you read.
 *
 * ─── Why this exists ─────────────────────────────────────────────────────
 *
 * "One code works at every network and your balance follows you" is the whole
 * product, and it is a sentence people nod at without believing. Everyone has
 * been sold a card that only worked in one shop. So the page can assert it in
 * four languages and still not land.
 *
 * Here you move between three networks yourself and watch one number keep
 * counting down across all of them. The claim becomes an observation.
 *
 * ─── The one honest detail that makes it convincing ──────────────────────
 *
 * Each network keeps its own tally of what it carried, shown under the shop,
 * and those tallies always sum to what was spent. That is not decoration — it
 * is exactly what the real system does, and it is why an operator gets paid for
 * the traffic that crossed their network and not for the customer's whole
 * balance. Showing both numbers at once is what separates this from a toy.
 *
 * ─── Deliberately not a simulation of the real thing ─────────────────────
 *
 * The rate is ~18 MB/s so a 2 GB balance drains in under two minutes. Nobody
 * will wait for a realistic one. The numbers are illustrative and the caption
 * says so; what is accurate is the BEHAVIOUR — the balance never resets, never
 * splits, and never double-counts.
 */

const START_MB = 2000; // "2 GB", in the 10^9 sense this project uses
const TICK_MS = 90;
const MB_PER_TICK = 1.6;

const W = {
  ar: {
    eyebrow: 'جرّبها',
    title: 'رصيد واحد. انتقل بين الشبكات وشاهد.',
    body: 'اضغط على أي شبكة لتنتقل إليها. لاحظ أن الرصيد لا يبدأ من جديد — يكمل من حيث توقف، وكل شبكة تسجّل ما مرّ عبرها هي فقط.',
    nets: ['شبكة النور — تعز', 'شبكة السلام — صنعاء', 'شبكة الأمل — عدن'],
    code: 'رمزك',
    remaining: 'المتبقي',
    here: 'مرّ عبر هذه الشبكة',
    connected: 'متصل الآن',
    tapToMove: 'اضغط للانتقال',
    spent: 'المستهلك',
    empty: 'انتهى الرصيد',
    emptyNote: 'وعندها يتوقف الرمز في كل الشبكات — لا في واحدة فقط.',
    play: 'تشغيل',
    pause: 'إيقاف',
    reset: 'إعادة',
    note: 'أرقام توضيحية، والسرعة مُسرَّعة كثيرًا. ما هو دقيق هو السلوك: رصيد واحد لا يتكرر ولا ينقسم.',
    moved: 'انتقلت إلى',
  },
  en: {
    eyebrow: 'Try it',
    title: 'One balance. Move between networks and watch.',
    body: 'Tap any network to move to it. Notice the balance does not restart — it carries on, and each network records only what crossed it.',
    nets: ['Al-Noor — Taiz', 'Al-Salam — Sanaa', 'Al-Amal — Aden'],
    code: 'Your code',
    remaining: 'Remaining',
    here: 'Carried by this network',
    connected: 'Connected',
    tapToMove: 'Tap to move',
    spent: 'Spent',
    empty: 'Balance finished',
    emptyNote: 'And then the code stops at every network — not just this one.',
    play: 'Play',
    pause: 'Pause',
    reset: 'Reset',
    note: 'Illustrative numbers, heavily sped up. What is accurate is the behaviour: one balance, never duplicated, never split.',
    moved: 'Moved to',
  },
} as const;

export function RoamingDemo({ className }: { className?: string }) {
  const { lang } = useI18n();
  const reduce = useReducedMotion();
  const w = W[lang];

  const [at, setAt] = useState(0);
  const [left, setLeft] = useState(START_MB);
  const [perNet, setPerNet] = useState<number[]>([0, 0, 0]);
  const [running, setRunning] = useState(false);
  const [started, setStarted] = useState(false);

  // Only run while the section is on screen. A counter ticking in a tab nobody
  // is looking at is wasted battery on a phone, which is most of this audience.
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [visible, setVisible] = useState(false);
  useEffect(() => {
    const el = hostRef.current;
    if (!el) return;
    const io = new IntersectionObserver((es) => setVisible(!!es[0]?.isIntersecting), {
      threshold: 0.35,
    });
    io.observe(el);
    return () => io.disconnect();
  }, []);

  // Autostart once, when it is first seen — but never for somebody who asked
  // for less motion. They get the controls and a still scene.
  useEffect(() => {
    if (visible && !started && !reduce) {
      setStarted(true);
      setRunning(true);
    }
  }, [visible, started, reduce]);

  useEffect(() => {
    if (!running || !visible || left <= 0) return;
    const id = setInterval(() => {
      setLeft((v) => {
        const next = Math.max(0, v - MB_PER_TICK);
        if (next === 0) setRunning(false);
        return next;
      });
      setPerNet((p) => {
        const copy = [...p];
        copy[at] = (copy[at] ?? 0) + MB_PER_TICK;
        return copy;
      });
    }, TICK_MS);
    return () => clearInterval(id);
  }, [running, visible, left, at]);

  const reset = useCallback(() => {
    setLeft(START_MB);
    setPerNet([0, 0, 0]);
    setAt(0);
    setRunning(true);
  }, []);

  const spent = START_MB - left;
  const pct = (left / START_MB) * 100;
  const done = left <= 0;

  // The invariant this whole demo exists to show. If it ever fails, the thing
  // on screen is lying, so it is asserted rather than assumed.
  const tallied = perNet.reduce((a, b) => a + b, 0);
  const consistent = Math.abs(tallied - spent) < 1;

  return (
    <div ref={hostRef} className={cn('relative w-full', className)}>
      {/* ─── The card ──────────────────────────────────────────────── */}
      <div className="gradient-ring rounded-3xl border-transparent bg-raised/70 p-6 sm:p-8">
        {/* Balance */}
        <div className="flex flex-wrap items-end justify-between gap-4">
          <div>
            <p className="text-xs text-ink-muted">{w.code}</p>
            <p className="mt-1 font-mono text-lg tracking-[0.18em] text-ink">NLGG4TRVKT</p>
          </div>
          <div className="text-end">
            <p className="text-xs text-ink-muted">{w.remaining}</p>
            <p
              className={cn(
                'mt-1 text-3xl font-bold tabular-nums',
                done ? 'text-danger' : 'text-ink',
              )}
            >
              {(left / 1000).toFixed(2)}
              <span className="ms-1 text-sm font-normal text-ink-muted">GB</span>
            </p>
          </div>
        </div>

        {/* The bar. One bar for the whole balance, segmented by which network
            carried which part — the picture of "shared, not split". */}
        <div className="mt-5 h-3 w-full overflow-hidden rounded-full bg-elevated">
          <div className="flex h-full w-full">
            {perNet.map((mb, i) => (
              <div
                key={i}
                className={cn('h-full transition-[width] duration-100', SEG[i])}
                style={{ width: `${(mb / START_MB) * 100}%` }}
              />
            ))}
            <div
              className="h-full bg-transparent transition-[width] duration-100"
              style={{ width: `${pct}%` }}
            />
          </div>
        </div>
        <div className="mt-2 flex justify-between text-xs text-ink-faint">
          <span>
            {w.spent}: {(spent / 1000).toFixed(2)} GB
          </span>
          <span>2.00 GB</span>
        </div>

        {/* ─── The three networks ─────────────────────────────────── */}
        <div className="mt-7 grid gap-3 sm:grid-cols-3">
          {w.nets.map((name, i) => {
            const active = i === at;
            return (
              <button
                key={name}
                onClick={() => !done && setAt(i)}
                disabled={done}
                aria-pressed={active}
                className={cn(
                  'relative rounded-2xl border p-4 text-start transition-all',
                  active
                    ? 'border-flame/60 bg-elevated'
                    : 'border-line bg-raised/50 hover:border-flame/30 hover:bg-elevated/60',
                  done && 'cursor-not-allowed opacity-50',
                )}
              >
                <div className="flex items-center justify-between gap-2">
                  <Wifi className={cn('size-4', active ? 'text-flame' : 'text-ink-faint')} />
                  {active && !done && (
                    <span className="flex items-center gap-1.5 text-[10px] font-semibold text-success">
                      <span className="relative flex size-1.5">
                        <span className="absolute inline-flex size-full animate-ping-slow rounded-full bg-success" />
                        <span className="relative inline-flex size-1.5 rounded-full bg-success" />
                      </span>
                      {w.connected}
                    </span>
                  )}
                  {!active && !done && (
                    <span className="text-[10px] text-ink-faint">{w.tapToMove}</span>
                  )}
                </div>

                <p className="mt-2 text-sm font-semibold leading-tight">{name}</p>
                <p className="mt-3 text-[10px] text-ink-faint">{w.here}</p>
                <p className={cn('text-base font-bold tabular-nums', SEG_TEXT[i])}>
                  {((perNet[i] ?? 0) / 1000).toFixed(2)}
                  <span className="ms-1 text-[10px] font-normal text-ink-muted">GB</span>
                </p>

                {active && !reduce && (
                  <motion.span
                    layoutId="roam-cursor"
                    className="absolute inset-x-3 -bottom-px h-0.5 rounded-full bg-[linear-gradient(90deg,var(--color-gold),var(--color-ember))]"
                    transition={{ type: 'spring', stiffness: 350, damping: 30 }}
                  />
                )}
              </button>
            );
          })}
        </div>

        {/* ─── Controls ───────────────────────────────────────────── */}
        <div className="mt-6 flex flex-wrap items-center gap-2">
          <button
            onClick={() => (done ? reset() : setRunning((v) => !v))}
            className="inline-flex h-9 items-center gap-2 rounded-full border border-line px-4 text-xs font-medium text-ink-muted transition-colors hover:border-flame/40 hover:text-ink"
          >
            {done ? (
              <>
                <RotateCcw className="size-3.5" />
                {w.reset}
              </>
            ) : running ? (
              <>
                <Pause className="size-3.5" />
                {w.pause}
              </>
            ) : (
              <>
                <Play className="size-3.5" />
                {w.play}
              </>
            )}
          </button>
          {!done && spent > 0 && (
            <button
              onClick={reset}
              className="inline-flex h-9 items-center gap-2 rounded-full border border-line px-4 text-xs font-medium text-ink-muted transition-colors hover:border-flame/40 hover:text-ink"
            >
              <RotateCcw className="size-3.5" />
              {w.reset}
            </button>
          )}

          <AnimatePresence>
            {done && (
              <motion.span
                initial={{ opacity: 0, x: reduce ? 0 : -8 }}
                animate={{ opacity: 1, x: 0 }}
                className="text-xs font-semibold text-danger"
              >
                {w.empty} — {w.emptyNote}
              </motion.span>
            )}
          </AnimatePresence>
        </div>

        {/* If the per-network tallies ever stop summing to what was spent, the
            demo is showing something the real system would never do. Say so
            rather than letting it quietly mislead. */}
        {!consistent && (
          <p className="mt-4 text-xs text-danger">
            {lang === 'ar'
              ? 'خلل في العرض: مجموع ما سجّلته الشبكات لا يساوي المستهلك.'
              : 'Display fault: the networks’ tallies do not sum to what was spent.'}
          </p>
        )}
      </div>

      <p className="mt-4 text-center text-xs text-ink-faint">{w.note}</p>
    </div>
  );
}

const SEG = ['bg-gold', 'bg-flame', 'bg-ember'];
const SEG_TEXT = ['text-gold', 'text-flame', 'text-ember'];

export default RoamingDemo;
