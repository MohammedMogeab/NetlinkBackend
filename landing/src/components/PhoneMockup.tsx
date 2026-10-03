import { useEffect, useState } from 'react';
import { AnimatePresence, motion, useReducedMotion } from 'motion/react';
import { ArrowRight, Check, Wifi } from 'lucide-react';

import { cn } from '@/lib/utils';
import { useI18n } from '@/lib/i18n';

/**
 * The phone in the hero.
 *
 * Drawn, not photographed. A screenshot in a device frame is one fixed moment
 * at one fixed resolution: it goes soft on a retina screen, it has to be
 * re-cut every time the app changes a colour, and it cannot move. This is the
 * real UI in a real frame, so it stays sharp at any size, follows the brand
 * tokens automatically, and the screens can actually animate.
 *
 * The three screens are the three things a customer does: see what is left,
 * buy more, get online. In that order, because that is the order they happen.
 */

type Screen = 'balance' | 'packages' | 'connect';
const ORDER: Screen[] = ['balance', 'packages', 'connect'];

const WORDS = {
  ar: {
    balance: 'رصيدي',
    remaining: 'المتبقي',
    of: 'من',
    gb: 'غيغابايت',
    days: 'يومًا متبقيًا',
    code: 'رمزك',
    packages: 'الباقات',
    buy: 'شراء',
    popular: 'الأكثر طلبًا',
    connected: 'متصل',
    at: 'في',
    shop: 'شبكة النور — تعز',
    speed: 'السرعة',
    session: 'هذه الجلسة',
    rial: 'ريال',
    day: 'يوم',
    week: 'أسبوع',
    month: 'شهر',
  },
  en: {
    balance: 'My balance',
    remaining: 'remaining',
    of: 'of',
    gb: 'GB',
    days: 'days left',
    code: 'Your code',
    packages: 'Packages',
    buy: 'Buy',
    popular: 'Most popular',
    connected: 'Connected',
    at: 'at',
    shop: 'Al-Noor shop — Taiz',
    speed: 'Speed',
    session: 'This session',
    rial: 'YER',
    day: 'day',
    week: 'week',
    month: 'month',
  },
} as const;

export function PhoneMockup({ className }: { className?: string }) {
  const { lang } = useI18n();
  const reduce = useReducedMotion();
  const w = WORDS[lang];

  const [i, setI] = useState(0);
  const screen = ORDER[i % ORDER.length] ?? 'balance';

  // Somebody who asked for less motion gets the first screen and nothing that
  // changes under them. Pausing is not enough — the carousel simply does not
  // start.
  useEffect(() => {
    if (reduce) return;
    const id = setInterval(() => setI((n) => n + 1), 4200);
    return () => clearInterval(id);
  }, [reduce]);

  return (
    <div className={cn('relative mx-auto w-[300px] sm:w-[340px]', className)}>
      {/* The glow. Two blurred blobs rather than one, because a single radial
          gradient behind a dark phone reads as a halo; two offset ones read as
          light in a room. */}
      <div
        aria-hidden
        className="pointer-events-none absolute -inset-24 -z-10 animate-drift opacity-70"
        style={{
          background:
            'radial-gradient(38% 38% at 30% 25%, var(--color-gold) 0%, transparent 70%),' +
            'radial-gradient(45% 45% at 72% 70%, var(--color-ember) 0%, transparent 70%)',
          filter: 'blur(72px)',
        }}
      />

      {/* ─── The device ─────────────────────────────────────────────────── */}
      <div className="relative rounded-[2.75rem] border border-line/90 bg-[#0b0b0c] p-2.5 shadow-[0_40px_120px_-30px_rgba(0,0,0,0.9),inset_0_1px_0_rgba(255,255,255,0.07)]">
        {/* Side buttons, on the correct physical edges regardless of text
            direction — a phone does not flip when the language does, so these
            are left/right and never start/end. */}
        <span className="absolute left-[-2px] top-28 h-12 w-[3px] rounded-full bg-line" aria-hidden />
        <span className="absolute left-[-2px] top-44 h-12 w-[3px] rounded-full bg-line" aria-hidden />
        <span className="absolute right-[-2px] top-36 h-16 w-[3px] rounded-full bg-line" aria-hidden />

        <div className="relative aspect-[9/19.5] w-full overflow-hidden rounded-[2.25rem] bg-black">
          {/* Dynamic island */}
          <div
            className="absolute left-1/2 top-3 z-20 h-7 w-24 -translate-x-1/2 rounded-full bg-black ring-1 ring-white/5"
            aria-hidden
          />

          {/* Status bar */}
          <div className="absolute inset-x-0 top-0 z-10 flex items-center justify-between px-6 pt-4 text-[11px] font-medium text-ink-muted">
            <span>9:41</span>
            <span className="flex items-center gap-1">
              <Wifi className="size-3" />
              <span className="inline-block h-2.5 w-5 rounded-[3px] border border-ink-muted/70">
                <span className="block h-full w-3/4 rounded-[2px] bg-ink-muted" />
              </span>
            </span>
          </div>

          <div className="absolute inset-0 px-5 pb-6 pt-14">
            <AnimatePresence mode="wait">
              <motion.div
                key={screen}
                initial={reduce ? false : { opacity: 0, y: 14, scale: 0.985 }}
                animate={{ opacity: 1, y: 0, scale: 1 }}
                exit={reduce ? undefined : { opacity: 0, y: -14, scale: 0.985 }}
                transition={{ duration: 0.45, ease: [0.22, 1, 0.36, 1] }}
                className="h-full"
              >
                {screen === 'balance' && <BalanceScreen w={w} />}
                {screen === 'packages' && <PackagesScreen w={w} />}
                {screen === 'connect' && <ConnectScreen w={w} />}
              </motion.div>
            </AnimatePresence>
          </div>

          {/* Home indicator */}
          <div
            className="absolute bottom-2 left-1/2 h-1 w-28 -translate-x-1/2 rounded-full bg-ink/25"
            aria-hidden
          />
        </div>
      </div>

      {/* Which screen, and a way to choose. Buttons rather than dots-as-divs,
          because this is interactive and somebody on a keyboard has to reach it. */}
      <div className="mt-6 flex items-center justify-center gap-2">
        {ORDER.map((s, n) => (
          <button
            key={s}
            onClick={() => setI(n)}
            aria-label={s}
            aria-current={n === i % ORDER.length}
            className={cn(
              'h-1.5 rounded-full transition-all',
              n === i % ORDER.length
                ? 'w-7 bg-[linear-gradient(90deg,var(--color-gold),var(--color-ember))]'
                : 'w-1.5 bg-line hover:bg-ink-faint',
            )}
          />
        ))}
      </div>
    </div>
  );
}

type Words = (typeof WORDS)['en'] | (typeof WORDS)['ar'];

function BalanceScreen({ w }: { w: Words }) {
  // 1.4 of 2 GB. The ring below is drawn from this one number so the arc and
  // the text can never disagree.
  const used = 0.3;

  return (
    <div className="flex h-full flex-col">
      <p className="text-xs text-ink-muted">{w.balance}</p>

      <div className="relative mx-auto mt-5 size-40">
        <svg viewBox="0 0 120 120" className="size-full -rotate-90">
          <circle cx="60" cy="60" r="52" fill="none" stroke="var(--color-elevated)" strokeWidth="9" />
          <defs>
            <linearGradient id="ring" x1="0" y1="0" x2="1" y2="1">
              <stop offset="0%" stopColor="var(--color-gold)" />
              <stop offset="100%" stopColor="var(--color-ember)" />
            </linearGradient>
          </defs>
          <motion.circle
            cx="60"
            cy="60"
            r="52"
            fill="none"
            stroke="url(#ring)"
            strokeWidth="9"
            strokeLinecap="round"
            pathLength={1}
            initial={{ strokeDasharray: '0 1' }}
            animate={{ strokeDasharray: `${1 - used} 1` }}
            transition={{ duration: 1.1, ease: 'easeOut' }}
          />
        </svg>
        <div className="absolute inset-0 flex flex-col items-center justify-center">
          <span className="text-3xl font-bold tabular-nums">1.4</span>
          <span className="text-[11px] text-ink-muted">
            {w.of} 2 {w.gb}
          </span>
        </div>
      </div>

      <p className="mt-3 text-center text-[11px] text-ink-muted">24 {w.days}</p>

      <div className="mt-auto rounded-2xl border border-line bg-raised p-4">
        <p className="text-[10px] text-ink-muted">{w.code}</p>
        <p className="mt-1 font-mono text-lg tracking-[0.18em] text-ink">NLGG4TRVKT</p>
      </div>
    </div>
  );
}

function PackagesScreen({ w }: { w: Words }) {
  const rows = [
    { name: `1 ${w.gb} · 1 ${w.day}`, price: '500', hot: false },
    { name: `5 ${w.gb} · 1 ${w.week}`, price: '2,000', hot: true },
    { name: `20 ${w.gb} · 1 ${w.month}`, price: '7,500', hot: false },
  ];

  return (
    <div className="flex h-full flex-col">
      <p className="text-xs text-ink-muted">{w.packages}</p>

      <div className="mt-4 space-y-3">
        {rows.map((r, n) => (
          <motion.div
            key={r.name}
            initial={{ opacity: 0, y: 10 }}
            animate={{ opacity: 1, y: 0 }}
            transition={{ delay: 0.08 * n + 0.1, duration: 0.35 }}
            className={cn(
              'rounded-2xl border p-3.5',
              r.hot ? 'gradient-ring border-transparent bg-raised' : 'border-line bg-raised/60',
            )}
          >
            {r.hot && (
              <span className="mb-1.5 inline-block rounded-full bg-flame/15 px-2 py-0.5 text-[9px] font-semibold text-flame">
                {w.popular}
              </span>
            )}
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">{r.name}</span>
              <span className="whitespace-nowrap text-sm font-semibold tabular-nums">
                {r.price}{' '}
                <span className="text-[10px] font-normal text-ink-muted">{w.rial}</span>
              </span>
            </div>
          </motion.div>
        ))}
      </div>

      <button className="mt-auto flex h-11 items-center justify-center gap-2 rounded-full bg-[linear-gradient(100deg,var(--color-gold),var(--color-ember))] text-sm font-semibold text-black">
        {w.buy}
        <ArrowRight className="size-4 rtl:rotate-180" />
      </button>
    </div>
  );
}

function ConnectScreen({ w }: { w: Words }) {
  return (
    <div className="flex h-full flex-col items-center">
      <div className="relative mt-8 flex size-28 items-center justify-center">
        <span className="absolute inset-0 animate-ping-slow rounded-full bg-success/25" aria-hidden />
        <span className="absolute inset-3 rounded-full bg-success/10" aria-hidden />
        <span className="relative flex size-16 items-center justify-center rounded-full bg-success/20 text-success">
          <Check className="size-8" strokeWidth={3} />
        </span>
      </div>

      <p className="mt-6 text-lg font-semibold text-success">{w.connected}</p>
      <p className="mt-1 text-center text-xs text-ink-muted">
        {w.at} {w.shop}
      </p>

      <div className="mt-auto grid w-full grid-cols-2 gap-3">
        <div className="rounded-2xl border border-line bg-raised p-3 text-center">
          <p className="text-[10px] text-ink-muted">{w.speed}</p>
          <p className="mt-0.5 text-sm font-semibold tabular-nums">4 Mbps</p>
        </div>
        <div className="rounded-2xl border border-line bg-raised p-3 text-center">
          <p className="text-[10px] text-ink-muted">{w.session}</p>
          <p className="mt-0.5 text-sm font-semibold tabular-nums">128 MB</p>
        </div>
      </div>
    </div>
  );
}

export default PhoneMockup;
